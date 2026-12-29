import { mediaProblem, requestProblem } from '../shared/mediaErrors.js'
import { createPartTrace } from './diagnosis.js'
import { transferMeter } from './watchStatus.js'
import { movieTransport } from './movieTransport.js'
import { attachStream } from './useStreamPlayback.js'
import { bufferedRanges } from './playbackBuffer.js'

export function attachMoviePlayback(video, base, { onRoute, onReload, onMediaError, onRecovery, onStreamStatus, onBufferChange, view, audioId }) {
  const controller = new AbortController()
  const { signal } = controller
  const route = movieTransport(base, signal, onRoute, view, audioId)
  let stopStream, stallTimer, nativeDirectURL
  let routeReady = false, streamRequested = false
  let queued = []

  function reportBuffer() {
    onBufferChange({ buffered: bufferedRanges(video.buffered), queued })
  }

  for (const event of ['progress', 'loadedmetadata', 'timeupdate', 'seeking', 'seeked', 'emptied']) {
    video.addEventListener(event, reportBuffer, { signal })
  }

  function clearStall() {
    clearTimeout(stallTimer)
    stallTimer = null
  }

  function loadFile() {
    clearStall()
    const url = route.videoURL()
    nativeDirectURL = url.startsWith('https://') ? new URL(url).href : null
    onReload()
    video.src = url
    video.load()
    watchStall()
  }

  function recoverFile() {
    if (!nativeDirectURL || video.src !== nativeDirectURL) return false
    route.relay()
    loadFile() // loadedmetadata aligns the new source to the shared room clock.
    return true
  }

  function watchStall() {
    if (stallTimer || !nativeDirectURL || video.src !== nativeDirectURL) return
    stallTimer = setTimeout(() => {
      stallTimer = null
      if (video.readyState < 3 && (!video.paused || video.seeking || video.readyState < 2)) recoverFile()
    }, 7000)
  }

  for (const event of ['waiting', 'stalled', 'seeking', 'play']) video.addEventListener(event, watchStall, { signal })
  for (const event of ['playing', 'canplay']) video.addEventListener(event, clearStall, { signal })
  video.addEventListener('error', async () => {
    const error = video.error
    if (!error || video.src.startsWith('blob:') || recoverFile()) return
    onMediaError(mediaProblem(error.code), error.code === 3)
    if (error.code !== 4 && error.code !== 2) return
    // A failed HTTP request and an unsupported format can both give code 4.
    // Probe headers only, and ignore replies for a source the viewer has left.
    let problem
    try {
      const response = await fetch(route.videoURL(), {
        method: 'HEAD', cache: 'no-store', signal: AbortSignal.any([signal, AbortSignal.timeout(5000)]),
      })
      if (!response.ok) problem = requestProblem(response)
    } catch (err) { problem = requestProblem(err, mediaProblem(error.code)) }
    if (!signal.aborted && video.error === error) {
      onMediaError(problem || mediaProblem(error.code), !problem && error.code === 4)
    }
  }, { signal })

  // A viewer can inspect a self-signed endpoint in its own tab. Retest only
  // after that explicit action, without rejoining the room or changing its clock.
  let inspecting = false
  function inspectDirect() {
    if (inspecting) return
    inspecting = true
    const returned = async () => {
      if (document.visibilityState === 'hidden') return
      window.removeEventListener('focus', returned)
      document.removeEventListener('visibilitychange', returned)
      try {
        await route.connect()
        if (!signal.aborted && !video.src.startsWith('blob:') && route.videoURL().startsWith('https://')) {
          loadFile()
        }
      } finally {
        inspecting = false
      }
    }
    window.addEventListener('focus', returned, { signal })
    document.addEventListener('visibilitychange', returned, { signal })
  }

  function streamStatus(status, reason) {
    // While fragments are being prepared the original file is still playing.
    // Only replace the source if we actually switched to MediaSource.
    if (status === 'off' || status === 'fallback') {
      stopStream = null
      queued = []
      if (video.src.startsWith('blob:') || (routeReady && !video.src)) loadFile()
      reportBuffer()
    }
    onStreamStatus(status, reason)
  }

  let meter, trace
  function startStream() {
    trace = createPartTrace()
    const transfers = meter = transferMeter()
    async function fragment(...args) {
      const start = performance.now()
      const data = await route.fragment(...args)
      transfers.add(data.size, start, performance.now())
      return data
    }
    // MediaSource appends can finish while paused without a video progress event.
    stopStream = attachStream(video, base, streamStatus, fragment, ranges => {
      queued = ranges
      reportBuffer()
    }, onReload, trace, onRecovery, audioId)
  }

  function setStreaming(enabled) {
    streamRequested = enabled
    if (!enabled) {
      stopStream?.()
      streamStatus('off')
    } else if (!stopStream) {
      streamStatus('preparing')
      if (routeReady) startStream()
    }
  }

  route.connect().then(() => {
    if (signal.aborted) return
    routeReady = true
    if (streamRequested) startStream()
    else loadFile()
  })
  function dispose() {
    controller.abort()
    clearStall()
    stopStream?.()
    video.removeAttribute('src')
    video.load()
  }
  function retryTransfer() {
    if (stopStream) stopStream.retryTransfer()
    else if (routeReady && !signal.aborted) loadFile()
  }
  return { inspectDirect, setStreaming, retryTransfer, dispose, observe: at => stopStream ? trace?.snapshot(at) : null, suspend: value => stopStream?.suspend?.(value), speed: () => stopStream ? meter.speed(performance.now()) : null }
}
