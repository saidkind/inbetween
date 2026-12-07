// Progressive <video> playback keeps only about 50 seconds ahead of the
// playhead: the browser decides that, not the page. Playing the fragmented
// rendition through Media Source Extensions lets us keep minutes buffered
// instead, which is what survives a shaky connection.

const AHEAD_SECONDS = 300
const BEHIND_SECONDS = 60

export function streamEnabled() {
  if (new URLSearchParams(location.search).get('stream') === 'off') return false
  try {
    return localStorage.getItem('inbetween.stream') !== 'off'
  } catch {
    return true
  }
}

const segmentUrl = (base, index) => base + '/stream/seg' + String(index).padStart(5, '0') + '.m4s'

// Returns null when the server has no fragmented rendition or the browser cannot
// take it; the caller then stays on the plain video source.
export async function attachStream({ video, base, onFallback }) {
  if (!streamEnabled() || !window.MediaSource) return null
  let info
  try {
    const response = await fetch(base + '/stream', { credentials: 'same-origin' })
    if (!response.ok) return null
    info = await response.json()
  } catch {
    return null
  }
  if (!info || info.status !== 'ready' || !Array.isArray(info.segments) || !info.segments.length) return null
  const mime = 'video/mp4; codecs="' + info.codecs + '"'
  if (!MediaSource.isTypeSupported(mime)) return null

  const starts = []
  let total = 0
  for (const segment of info.segments) {
    starts.push(total)
    total += segment.d
  }

  let source = null
  let buffer = null
  let objectUrl = ''
  let next = 0
  let inflight = false
  let disposed = false
  let tryAgain = 0

  const segmentAt = time => {
    for (let i = starts.length - 1; i >= 0; i -= 1) {
      if (starts[i] <= time) return i
    }
    return 0
  }
  const covered = time => {
    const ranges = video.buffered
    for (let i = 0; i < ranges.length; i += 1) {
      if (time >= ranges.start(i) - 0.1 && time <= ranges.end(i) - 0.1) return true
    }
    return false
  }

  function giveUp(reason) {
    if (disposed) return
    disposed = true
    console.warn('stream playback unavailable:', reason)
    onFallback?.(reason)
  }

  function append(data) {
    return new Promise((resolve, reject) => {
      const done = () => {
        buffer.removeEventListener('updateend', done)
        buffer.removeEventListener('error', failed)
        resolve()
      }
      const failed = () => {
        buffer.removeEventListener('updateend', done)
        buffer.removeEventListener('error', failed)
        reject(new Error('append failed'))
      }
      buffer.addEventListener('updateend', done)
      buffer.addEventListener('error', failed)
      buffer.appendBuffer(data)
    })
  }

  async function pump() {
    if (disposed || !buffer || inflight || buffer.updating) return
    if (next >= starts.length || starts[next] > video.currentTime + AHEAD_SECONDS) return
    inflight = true
    const index = next
    try {
      const response = await fetch(segmentUrl(base, index), { credentials: 'same-origin' })
      if (!response.ok) throw new Error('segment ' + index)
      const data = await response.arrayBuffer()
      if (disposed) return
      await append(data)
      next = index + 1
    } catch (e) {
      giveUp(e.message)
      return
    } finally {
      inflight = false
    }
    if (disposed) return
    evict()
    pump()
  }

  function evict() {
    if (!buffer || buffer.updating || !buffer.buffered.length) return
    const keepFrom = video.currentTime - BEHIND_SECONDS
    if (keepFrom <= 0) return
    const start = buffer.buffered.start(0)
    if (start + 5 < keepFrom) {
      try { buffer.remove(start, keepFrom) } catch { /* already gone */ }
    }
  }

  function restartAt(time) {
    next = segmentAt(time)
    try { buffer.abort() } catch { /* nothing pending */ }
    pump()
  }

  video.addEventListener('seeking', () => {
    if (disposed || !buffer || buffer.updating) return
    if (!covered(video.currentTime)) restartAt(video.currentTime)
  })
  video.addEventListener('timeupdate', () => { if (!disposed) pump() })
  video.addEventListener('error', () => giveUp('media error'))

  try {
    source = new MediaSource()
    objectUrl = URL.createObjectURL(source)
    video.src = objectUrl
    await new Promise((resolve, reject) => {
      source.addEventListener('sourceopen', resolve, { once: true })
      setTimeout(() => reject(new Error('sourceopen timeout')), 10000)
    })
    buffer = source.addSourceBuffer(mime)
    buffer.mode = 'segments'
    try { source.duration = total } catch { /* Chrome settles it after the first append */ }
    const init = await fetch(base + '/stream/init', { credentials: 'same-origin' })
    if (!init.ok) throw new Error('init segment')
    await append(await init.arrayBuffer())
    const at = video.currentTime || 0
    next = segmentAt(at)
    video.dataset.stream = 'on'
    pump()
  } catch (e) {
    clearTimeout(tryAgain)
    giveUp(e.message)
    return null
  }

  return {
    dispose() {
      disposed = true
      try { buffer?.abort() } catch { /* already gone */ }
      if (source?.readyState === 'open') {
        try { source.endOfStream() } catch { /* already closed */ }
      }
      if (objectUrl) URL.revokeObjectURL(objectUrl)
    },
  }
}
