import { transferRetry } from './transferRetry.js'
import { mediaProblem, requestProblem } from '../shared/mediaErrors.js'
import { queuedRanges } from './playbackBuffer.js'

// Fetch whole fragments until the start of the next one is over five minutes ahead.
const AHEAD_SECONDS = 300
const BEHIND_SECONDS = 60

const preferenceKey = 'inbetween.stream'

export function readStreamPreference() {
  try {
    return globalThis.localStorage?.getItem(preferenceKey) === 'on'
  } catch {
    return false
  }
}

export function saveStreamPreference(enabled) {
  try {
    if (enabled) localStorage.setItem(preferenceKey, 'on')
    else localStorage.removeItem(preferenceKey)
  } catch { /* The switch still works for this room without storage. */ }
}

export function updateBuffer(buffer, operation, signal) {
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

// Native playback and MediaSource use the same indexed MP4.
export function attachStream(video, movieBase, onStatus, fetchFragment, onBufferChange, onReload, trace, onRecovery, audioId) {
  const url = movieBase + '/stream' + (audioId ? '?audio=' + audioId : '')
  const controller = new AbortController()
  const { signal } = controller
  let timer, objectUrl, source, buffer
  let suspended = false
  let active = false
  const startupTimer = setTimeout(() => fallback('启动超时，请检查网络连接后重试。'), 30000)
  const starts = []
  let next = 0
  let appending = false
  let downloading = false
  let transfer
  let movie
  let retries = 0
  const appended = new Set()
  let quotaRetryAt = 0
  let retryTimer
  const recovery = transferRetry(signal, download, onRecovery)
  // Keep overflow as compressed blobs until the browser has room to append them.
  // Only this player holds them, and only inside its five-minute lookahead.
  const pending = new Map()

  function reportBuffer() {
    onBufferChange(queuedRanges(pending, starts, source.duration))
  }

  function dispose() {
    if (signal.aborted) return
    controller.abort()
    transfer?.request.abort()
    clearTimeout(startupTimer)
    clearTimeout(timer)
    clearTimeout(retryTimer)
    pending.clear()
    delete video.dataset.stream
    if (objectUrl) URL.revokeObjectURL(objectUrl)
  }

  function fallback(reason, error) {
    if (signal.aborted) return
    dispose()
    if (error) console.warn('stream playback unavailable:', error)
    onStatus('fallback', reason)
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

  function segmentAt(time) {
    return Math.max(0, starts.findLastIndex(start => start <= time))
  }

  // Use committed segment IDs, not rounded audio/video buffer ends, to
  // advance. A browser can evict old frames without notifying the player.
  function resident(index) {
    if (!appended.has(index)) return false
    const middle = starts[index] + movie.segments[index].d / 2
    const ranges = buffer.buffered
    for (let i = 0; i < ranges.length; i++) {
      if (ranges.start(i) <= middle && middle < ranges.end(i)) return true
    }
    appended.delete(index)
    return false
  }

  function skipResident() {
    while (resident(next)) next++
  }

  function reposition() {
    const time = video.currentTime
    next = segmentAt(time)
    // Include the preceding keyframe when audio starts just after a cut.
    if (next > 0 && time - starts[next] < 0.25 && !resident(next)) next--
    skipResident()
    for (const index of pending.keys()) {
      if (index < next || starts[index] > time + AHEAD_SECONDS) pending.delete(index)
    }
    if (transfer && (transfer.index < next || starts[transfer.index] > time + AHEAD_SECONDS)) {
      transfer.request.abort()
    }
    clearTimeout(retryTimer)
    retryTimer = null
    recovery.reset()
    retries = 0
    quotaRetryAt = 0
    reportBuffer()
    pump()
  }

  async function download() {
    if (downloading || retryTimer || recovery.waiting || signal.aborted) return
    downloading = true
    try {
      while (!signal.aborted) {
        let index = next
        while (pending.has(index) || resident(index)) index++
        if (index >= starts.length || starts[index] > video.currentTime + (suspended ? 8 : AHEAD_SECONDS)) break
        const request = new AbortController()
        transfer = { index, request }
        const timing = trace?.begin({ seq: index + 1, start: starts[index], end: starts[index] + movie.segments[index].d, size: movie.segments[index].size })
        try {
          const data = await fetchFragment(movie.segments[index], movie.size, request.signal, timing)
          timing?.finish()
          // Our muxer writes a moof starting with mfhd, numbered from one.
          // Check the body too, in case a cache reused bytes under new headers.
          const header = new DataView(await data.slice(0, 24).arrayBuffer())
          if (request.signal.aborted) continue
          if (header.byteLength < 24 || header.getUint32(4) !== 0x6d6f6f66 ||
              header.getUint32(12) !== 0x6d666864 || header.getUint32(20) !== index + 1) {
            throw new Error('unexpected MP4 fragment sequence')
          }
          recovery.reset()
          retries = 0
          if (index >= next && starts[index] <= video.currentTime + AHEAD_SECONDS) {
            pending.set(index, data)
            if (appending || quotaRetryAt) reportBuffer()
            appendPending()
          }
        } catch (err) {
          if (request.signal.aborted) continue
          timing?.fail(err)
          if (active && recovery.schedule(err)) break
          if ((err.status >= 400 && err.status < 500) || ++retries > 2) fallback(requestProblem(err, '无法加载有效的视频分片，请稍后重试。'), err)
          else retryTimer = setTimeout(() => { retryTimer = null; download() }, 2000)
          break
        } finally {
          transfer = null
        }
      }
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
        // Removal runs up to the following keyframe. Keep the entire
        // playing fragment even when quota pressure shortens the history.
        const keepFrom = starts[segmentAt(video.currentTime - (quotaRetryAt ? 2 : BEHIND_SECONDS))] - 0.25
        if (buffer.buffered.length && buffer.buffered.start(0) + 6 < keepFrom) {
          await updateBuffer(buffer, () => buffer.remove(0, keepFrom), signal)
          if (!signal.aborted) reportBuffer()
        }
        if (index !== next || !pending.has(index) || signal.aborted) continue
        const data = await pending.get(index).arrayBuffer()
        if (index !== next || !pending.has(index) || signal.aborted) continue
        trace?.append(index + 1, 'start')
        await updateBuffer(buffer, () => buffer.appendBuffer(data), signal)
        trace?.append(index + 1, 'end')
        if (signal.aborted) return
        if (!active) {
          active = true
          clearTimeout(startupTimer)
          video.dataset.stream = 'on'
          onStatus('active')
        }
        pending.delete(index)
        appended.add(index)
        if (next === index) next++
        skipResident()
        quotaRetryAt = 0
        reportBuffer()
      }
      if (!signal.aborted && next === starts.length && source.readyState === 'open') source.endOfStream()
    } catch (err) {
      trace?.append(next + 1, 'error', err)
      if (err.name === 'QuotaExceededError') {
        quotaRetryAt = video.currentTime + 1
        reportBuffer()
      } else fallback('浏览器无法继续写入视频缓冲区。', err)
    } finally {
      appending = false
    }
  }

  function pump() {
    download()
    appendPending()
  }

  async function openStream(info, mime) {
    movie = info
    let end = info.initSize
    if (!Number.isSafeInteger(end) || end <= 0 || !Number.isSafeInteger(info.size)) throw new Error('invalid MP4 header')
    const total = info.segments.reduce((time, segment, i) => {
      if (!Number.isSafeInteger(segment.offset) || (i ? segment.offset !== end : segment.offset < end) ||
          !Number.isSafeInteger(segment.size) || segment.size <= 0 ||
          !(segment.d > 0) || !Number.isFinite(segment.d)) throw new Error('invalid MP4 index')
      end = segment.offset + segment.size
      if (end > info.size) throw new Error('invalid MP4 range')
      starts.push(time)
      return time + segment.d
    }, 0)
    // Keep normal playback going until the initialization range is verified.
    let init
    try {
      init = await (await fetchFragment({ offset: 0, size: info.initSize }, info.size, signal)).arrayBuffer()
    } catch (err) {
      return fallback(requestProblem(err, '无法加载影片的初始化数据。'), err)
    }
    if (signal.aborted) return
    source = new MediaSource()
    objectUrl = URL.createObjectURL(source)
    source.addEventListener('sourceopen', async () => {
      clearTimeout(timer)
      try {
        if (signal.aborted) return
        const sb = source.addSourceBuffer(mime)
        source.duration = total
        await updateBuffer(sb, () => sb.appendBuffer(init), signal)
        if (signal.aborted) return
        buffer = sb
        video.addEventListener('seeking', reposition, { signal })
        video.addEventListener('timeupdate', pump, { signal })
        reposition()
      } catch (err) { fallback('浏览器无法初始化视频缓冲区。', err) }
    }, { once: true, signal })
    timer = setTimeout(() => fallback('浏览器启动分片播放超时。'), 10000)
    video.addEventListener('error', () => fallback(mediaProblem(video.error?.code)), { signal })
    onReload?.()
    video.src = objectUrl
  }

  async function checkStream() {
    let info
    try {
      info = await (await get(url)).json()
      if (signal.aborted) return
      if (info.status === 'building') {
        timer = setTimeout(checkStream, 2000)
        return
      }
    } catch (err) {
      return fallback(requestProblem(err, '无法获取影片信息。'), err)
    }
    if (info.status !== 'ready' || !info.codecs || !info.segments?.length) {
      return fallback('这部影片没有可用的分片索引。')
    }
    const mime = 'video/mp4; codecs="' + info.codecs + '"'
    if (!globalThis.MediaSource?.isTypeSupported?.(mime)) {
      return fallback('当前浏览器不支持这部影片的分片编码。')
    }
    try {
      await openStream(info, mime)
    } catch (err) { fallback('无法使用这部影片的分片索引。', err) }
  }

  dispose.retryTransfer = recovery.retry
  dispose.suspend = value => { suspended = value; if (buffer && !value) pump() }
  checkStream()
  return dispose
}
