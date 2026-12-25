import { requestProblem, transientRequest } from '../shared/mediaErrors.js'
import { syncPgsFrames } from './subtitleClock.js'

const delays = [1000, 3000, 8000]

// libpgs forwards worker errors as strings, including HTTP status codes.
function subtitleError(error) {
  const status = /HTTP error:\s*(\d{3})/i.exec(error.message)
  if (status) return { status: Number(status[1]) }
  if (/Failed to fetch|Load failed|network ?error|network connection|fetch failed|aborted/i.test(error.message)) {
    return { name: 'NetworkError' }
  }
  return error
}

// Observe the existing progressive decoder. libpgs 0.9 sends its parsed PTS
// list to the renderer about once a second. Other modes still expose ready.
function observeLoad(renderer, signal, onProgress) {
  const worker = renderer.implementation?.worker
  if (!worker?.addEventListener) return renderer.ready
  return new Promise((resolve, reject) => {
    let idle
    function reset() {
      clearTimeout(idle)
      idle = setTimeout(() => reject(new DOMException('SUP', 'TimeoutError')), 45000)
    }
    signal.addEventListener('abort', () => clearTimeout(idle), { once: true })
    worker.addEventListener('message', ({ data }) => {
      if (data.op !== 'updateTimestamps') return
      reset()
      const through = data.updateTimestamps?.at(-1) / 90000
      if (Number.isFinite(through)) onProgress(through)
    }, { signal })
    worker.addEventListener('error', event => {
      reject(event.message ? new Error('SUP worker') : new DOMException('SUP worker', 'NetworkError'))
    }, { signal })
    renderer.ready.then(resolve, reject)
    reset()
  })
}

export function attachPgs(video, container, create, offset, signal, report) {
  let visible, pending, attempt = 0, retryTimer, waiting = false

  function remove(layer) {
    if (!layer) return
    layer.frames.abort()
    layer.renderer.dispose()
    layer.canvas.remove()
  }

  function display(layer) {
    if (visible !== layer) {
      remove(visible)
      visible = layer
      container.append(layer.canvas)
      syncPgsFrames(video, layer.renderer, layer.frames.signal)
    }
    // Read the live clock even when paused or after a seek during download.
    layer.renderer.renderAtTimestamp(video.currentTime + layer.renderer.timeOffset)
  }

  async function load() {
    if (signal.aborted || pending) return
    clearTimeout(retryTimer)
    waiting = false
    const observer = new AbortController()
    const layer = pending = { frames: new AbortController(), observer }
    report({ phase: 'loading', attempt })
    try {
      // An OffscreenCanvas can only be transferred once. Keep any usable
      // partial subtitles on screen until their replacement catches up.
      layer.canvas = container.ownerDocument.createElement('canvas')
      layer.renderer = create(layer.canvas, -offset)
      // Prime the empty timeline before the first cue (index 0) arrives,
      // including a paused video that won't issue a frame callback.
      layer.renderer.renderAtTimestamp(-1)
      await observeLoad(layer.renderer, observer.signal, through => {
        if (!visible || through > video.currentTime + layer.renderer.timeOffset) display(layer)
        report({ phase: 'loading', through, attempt })
      })
      if (signal.aborted) return
      display(layer)
      report(null)
    } catch (err) {
      if (signal.aborted) return
      const error = subtitleError(err)
      if (layer.renderer && (visible !== layer || error.name === 'TimeoutError')) {
        remove(layer)
        if (visible === layer) visible = null
      }
      waiting = transientRequest(error)
      const reason = requestProblem(error, '无法解析或显示 SUP 字幕。')
      if (waiting && attempt < delays.length) {
        retryTimer = setTimeout(load, delays[attempt++])
        report({ phase: 'retrying', reason, attempt })
      } else report({ phase: 'failed', reason })
    } finally {
      observer.abort()
      pending = null
    }
  }

  globalThis.addEventListener?.('online', () => {
    if (!waiting) return
    attempt = 0
    load()
  }, { signal })
  signal.addEventListener('abort', () => {
    clearTimeout(retryTimer)
    pending?.observer.abort()
    if (pending && pending !== visible) remove(pending)
    remove(visible)
  }, { once: true })
  load()
  return {
    setOffset(value) {
      offset = value
      if (visible) visible.renderer.timeOffset = -offset
      if (pending && pending !== visible) pending.renderer.timeOffset = -offset
    },
  }
}
