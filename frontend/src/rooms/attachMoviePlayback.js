import { movieTransport } from './movieTransport.js'
import { attachStream } from './useStreamPlayback.js'

export function attachMoviePlayback(video, base, onRoute, onReload, onMediaError) {
  const controller = new AbortController()
  const { signal } = controller
  const route = movieTransport(base, signal, onRoute)
  let stopStream, stallTimer, nativeDirectURL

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
  video.addEventListener('error', () => {
    if (video.src.startsWith('blob:')) return // The fragment player owns this source and its fallback.
    if (!recoverFile()) onMediaError()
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

  route.connect().then(() => {
    if (signal.aborted) return
    loadFile()
    stopStream = attachStream(video, base, loadFile, route.fragment)
  })
  function dispose() {
    controller.abort()
    clearStall()
    stopStream?.()
    video.removeAttribute('src')
    video.load()
  }
  return { inspectDirect, dispose }
}
