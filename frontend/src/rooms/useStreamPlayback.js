// Fetch whole fragments until the start of the next one is over five minutes ahead.
const AHEAD_SECONDS = 300
const BEHIND_SECONDS = 60

// The fragment player is opt-in: the plain video source stays the default, so a
// network hiccup can never turn into repeated picture or a stalled MediaSource.
// Turn it on with ?stream=on or localStorage 'inbetween.stream' = 'on'.
export function streamEnabled() {
  try {
    if (typeof location !== 'undefined' && new URLSearchParams(location.search).get('stream') === 'on') return true
    return globalThis.localStorage?.getItem('inbetween.stream') === 'on'
  } catch {
    return false
  }
}

function updateBuffer(buffer, operation, signal) {
  return new Promise((resolve, reject) => {
    const cleanup = () => {
      buffer.removeEventListener('updateend', done)
      buffer.removeEventListener('error', failed)
      signal.removeEventListener('abort', failed)
    }
    const done = () => { cleanup(); resolve() }
    const failed = () => { cleanup(); reject(new Error('stream buffer interrupted')) }
    signal.addEventListener('abort', failed, { once: true })
    buffer.addEventListener('updateend', done, { once: true })
    buffer.addEventListener('error', failed, { once: true })
    try { operation() } catch (err) { cleanup(); reject(err) }
  })
}

// The normal MP4 stays available while the server prepares the first set of fragments.
export function attachStream(video, movieBase, onFallback, fetchFragment) {
  if (!streamEnabled() || !window.MediaSource) return
  const url = movieBase + '/stream'
  const controller = new AbortController()
  const { signal } = controller
  let timer, objectUrl, source, buffer
  const starts = []
  let next = 0
  let appending = false
  let downloading = false
  let quotaRetryAt = 0
  let retryTimer
  // Keep overflow as compressed blobs until the browser has room to append them.
  // Only this player holds them, and only inside its five-minute lookahead.
  const pending = new Map()

  function dispose() {
    controller.abort()
    clearTimeout(timer)
    clearTimeout(retryTimer)
    pending.clear()
    delete video.dataset.stream
    if (objectUrl) URL.revokeObjectURL(objectUrl)
  }

  function fallback(error) {
    if (signal.aborted) return
    dispose()
    if (objectUrl) {
      console.warn('stream playback unavailable:', error)
      onFallback()
    }
  }

  async function get(path) {
    const response = await fetch(path, { signal, credentials: 'same-origin' })
    if (!response.ok) {
      const error = new Error('stream request returned ' + response.status)
      error.status = response.status
      throw error
    }
    return response
  }

  function fragment(name) {
    const path = '/stream/' + name
    if (fetchFragment) return fetchFragment(path, signal)
    return get(movieBase + path).then(response => response.blob())
  }

  function reposition() {
    let time = video.currentTime
    const ranges = video.buffered
    let atBufferEnd = false
    for (let i = 0; i < ranges.length; i++) {
      if (ranges.start(i) <= time && time < ranges.end(i)) {
        time = ranges.end(i)
        atBufferEnd = true
        break
      }
    }
    // Audio and video can end a few frames either side of the playlist boundary.
    if (!atBufferEnd || Math.abs((starts[next] ?? source.duration) - time) > 0.25) {
      next = Math.max(0, starts.findLastIndex(start => start <= time + (atBufferEnd ? 0.15 : 0)))
    }
    for (const index of pending.keys()) {
      if (index < next || starts[index] > video.currentTime + AHEAD_SECONDS) pending.delete(index)
    }
    quotaRetryAt = 0
    pump()
  }

  async function download() {
    if (downloading || retryTimer || signal.aborted) return
    downloading = true
    try {
      while (!signal.aborted) {
        let index = next
        while (pending.has(index)) index++
        if (index >= starts.length || starts[index] > video.currentTime + AHEAD_SECONDS) break
        const file = 'seg' + String(index).padStart(5, '0') + '.m4s'
        const data = await fragment(file)
        if (signal.aborted) return
        if (index >= next && starts[index] <= video.currentTime + AHEAD_SECONDS) {
          pending.set(index, data)
          appendPending()
        }
      }
    } catch (err) {
      if (signal.aborted) return
      if (err.status >= 400 && err.status < 500) fallback(err)
      else retryTimer = setTimeout(() => { retryTimer = null; download() }, 2000)
    } finally {
      downloading = false
    }
  }

  async function appendPending() {
    if (appending || signal.aborted || video.currentTime < quotaRetryAt) return
    appending = true
    try {
      while (pending.has(next) && !signal.aborted) {
        const index = next
        const keepFrom = video.currentTime - (quotaRetryAt ? 2 : BEHIND_SECONDS)
        if (buffer.buffered.length && buffer.buffered.start(0) + 6 < keepFrom) {
          await updateBuffer(buffer, () => buffer.remove(0, keepFrom), signal)
        }
        if (index !== next || signal.aborted) continue
        const data = await pending.get(index).arrayBuffer()
        if (index !== next || signal.aborted) continue
        await updateBuffer(buffer, () => buffer.appendBuffer(data), signal)
        pending.delete(index)
        if (next === index) next++
        quotaRetryAt = 0
      }
      if (!signal.aborted && next === starts.length && source.readyState === 'open') source.endOfStream()
    } catch (err) {
      if (err.name === 'QuotaExceededError') quotaRetryAt = video.currentTime + 1
      else fallback(err)
    } finally {
      appending = false
    }
  }

  function pump() {
    download()
    appendPending()
  }

  function openStream(info, mime) {
    const total = info.segments.reduce((time, segment) => {
      starts.push(time)
      return time + segment.d
    }, 0)
    source = new MediaSource()
    objectUrl = URL.createObjectURL(source)
    source.addEventListener('sourceopen', async () => {
      clearTimeout(timer)
      try {
        const init = await (await fragment('init')).arrayBuffer()
        if (signal.aborted) return
        const sb = source.addSourceBuffer(mime)
        source.duration = total
        await updateBuffer(sb, () => sb.appendBuffer(init), signal)
        if (signal.aborted) return
        buffer = sb
        video.dataset.stream = 'on'
        video.addEventListener('seeking', reposition, { signal })
        video.addEventListener('timeupdate', pump, { signal })
        reposition()
      } catch (err) { fallback(err) }
    }, { once: true, signal })
    timer = setTimeout(() => fallback('sourceopen timeout'), 10000)
    video.addEventListener('error', () => fallback('media error'), { signal })
    video.src = objectUrl
  }

  async function checkStream() {
    try {
      const info = await (await get(url)).json()
      if (signal.aborted) return
      if (info.status === 'building') {
        timer = setTimeout(checkStream, 2000)
        return
      }
      const mime = 'video/mp4; codecs="' + info.codecs + '"'
      if (info.status === 'ready' && info.segments?.length && MediaSource.isTypeSupported(mime)) {
        openStream(info, mime)
      }
    } catch (err) { fallback(err) }
  }

  checkStream()
  return dispose
}
