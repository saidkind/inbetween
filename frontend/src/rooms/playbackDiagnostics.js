import { shallowReactive } from 'vue'
import { createStallDetector, diagnose, failureCode } from './diagnosis.js'
import { bufferedAhead, bufferedRanges } from './playbackBuffer.js'

const round = n => Math.round((n || 0) * 100) / 100
export const queuedSeconds = (ranges, position) => round(ranges.reduce((s, r) => s + Math.max(0, r.end - Math.max(position, r.start)), 0))

// This observer owns only its timers, history and reporting requests. It
// never changes the media element, room clock, fetch queue or ABR choice.
export function playbackDiagnostics(base, read) {
  const state = shallowReactive({ history: [], notice: null, ahead: 0, queued: 0, upload: null, download: null })
  const pending = new Map()
  let timer, perf, detector, movie, lastFrame, frameTime, lastWall, counters, lastObservation, blocked = 0
  let current, action, signal, measured, retryAt = 0, posting, offlineAt, errorSeen, latestKey = 0
  let samples = [], operations = [], markers = [], lastPath
  let hideAt = 0
  const clock = () => performance.timeOrigin + performance.now()
  const view = globalThis.crypto?.getRandomValues ?
    Array.from(crypto.getRandomValues(new Uint8Array(16)), n => n.toString(16).padStart(2, '0')).join('') : ''
  const life = new AbortController()

  function reset(id) {
    movie = id
    detector = createStallDetector()
    samples = []
    operations = []
    markers = []
    current = action = offlineAt = measured = counters = lastFrame = frameTime = lastPath = errorSeen = null
    signal = lastObservation = null
    blocked = 0
    pending.clear()
    state.notice = state.upload = state.download = null
    state.history = []
    state.ahead = state.queued = 0
  }
  function send(event) {
    pending.set(event.key, event)
    if (pending.size > 20) pending.delete(pending.keys().next().value)
  }
  async function flush() {
    if (posting || !pending.size || clock() < retryAt || life.signal.aborted) return
    const s = read()
    if (!s.connected || !s.connection || s.movie !== movie) return
    const event = pending.values().next().value
    const { at, completed, ...fields } = event
    posting = true
    try {
      const response = await fetch(base + '/incidents', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        signal: AbortSignal.any([life.signal, AbortSignal.timeout(4000)]),
        body: JSON.stringify({ movie, connection: s.connection,
          event: { ...fields, age: Math.max(0, Math.round(clock() - at)) } }),
      })
      if (!response.ok && response.status !== 400) throw new Error()
      if (pending.get(event.key) === event) pending.delete(event.key)
    } catch { retryAt = clock() + 3000 }
    finally { posting = false }
  }
  function publish(event, popup = true) {
    state.history = [event, ...state.history.filter(e => e.key !== event.key)].sort((a, b) => b.key - a.key).slice(0, 20)
    if (popup) {
      state.notice = event
      hideAt = event.open ? Infinity : clock() + 6500
    }
    send(event)
  }
  function begin(kind, s, when, open, cause = diagnose(s)) {
    const key = latestKey = Math.max(latestKey + 1, Math.round(clock()))
    const event = { key, at: Math.round(when), kind, cause, sample: numeric(s), duration: 0,
      synced: false, open, trace: samples.filter(p => p.at >= when - 30000).slice(-30) }
    if (open) current = event
    publish(event)
  }
  function finish(end, synced = false, interrupted = false) {
    if (!current) return
    const event = { ...current, open: false, duration: Math.max(0, Math.round(end - current.at)), synced }
    current = null
    publish(event, !interrupted || synced)
    if (interrupted && !synced) state.notice = null
  }
  function numeric(s) {
    const { at, position, ahead, queued, download, upload, limit, rate, encode, wait, dropped,
      seq, pending, first, received, append, generated, ready, retries, blocked } = s
    return { at: Math.round(at), position: round(position), ahead: round(ahead), queued, download, upload,
      limit, rate, encode, wait, dropped, seq, pending, first, received, append, generated, ready, retries, blocked,
      offset: s.offset, bytes: s.bytes, request: s.request, held: s.held, reused: s.reused,
      frame: s.frame, hidden: s.hidden, pip: s.pip, sync: !!s.sync, pressure: !!s.pressure, missing: s.missing }
  }
  function saveSample(s) {
    const point = numeric(s)
    samples.push(point)
    if (samples.length > 300) samples.shift()
    // Capture the post-roll only once. A long stall keeps the pre-roll and
    // first symptoms, rather than growing an unbounded history.
    for (const e of state.history) {
      if (e.open || e.completed || s.at < e.at + e.duration + 10000) continue
      const ended = e.at + e.duration
      const trace = e.trace.concat(samples.filter(p => p.at > ended && p.at <= ended + 10000))
      publish({ ...e, trace, completed: true }, false)
    }
    const path = s.route + '/' + s.quality
    if (path !== lastPath) {
      markers.push({ at: point.at, route: s.route, quality: s.quality })
      lastPath = path
    }
    markers = markers.filter(m => point.at - m.at < 300000).slice(-100)
    operations = operations.filter(m => point.at - m.at < 300000).slice(-100)
  }
  function inspect() {
    const input = read()
    if (input.movie !== movie || !detector) reset(input.movie)
    const v = input.video
    if (!v || !movie) return
    const at = clock(), now = performance.now()
    if (at >= hideAt) state.notice = null
    const pip = v.ownerDocument?.pictureInPictureElement === v
    const hidden = !!v.ownerDocument?.hidden && !pip
    const position = v.currentTime
    const ahead = state.ahead = bufferedAhead(bufferedRanges(v.buffered), position, v.duration)
    const queued = state.queued = queuedSeconds(input.queued, position)
    const detail = input.observe?.(position)
    const fresh = signal && at - signal.at < 5000
    state.download = fresh ? signal.download : null
    state.upload = fresh ? signal.upload : null
    const sampleDue = !measured || at - measured.at >= 980
    if (sampleDue) {
      const frames = v.getVideoPlaybackQuality?.()
      const total = frames && counters ? frames.totalVideoFrames - counters.totalVideoFrames : 0
      const dropped = frames && counters ? Math.max(0, frames.droppedVideoFrames - counters.droppedVideoFrames) : null
      measured = { at, dropped, many: total >= 10 && dropped >= total * .35, blocked: perf ? Math.round(blocked) : null }
      counters = frames
      blocked = 0
    }
    // A suspended page or a delayed JS timer provides no frame evidence.
    const gap = lastWall && now - lastWall > 1500
    if (gap || hidden || v.paused || v.seeking) lastFrame = null
    lastWall = now
    const advancing = lastObservation && position > lastObservation.position + .005
    const expected = input.playing && input.connected && !input.blocked && !input.stopped
    const s = { at, position, ahead, queued, ...detail, expected, action: input.action || v.seeking,
      paused: v.paused, ended: v.ended || (v.duration && position >= v.duration - .08), hidden: hidden || gap,
      sync: input.sync, route: input.route, quality: input.quality,
      dropped: measured.dropped, blocked: measured.blocked, limit: input.limit,
      download: state.download, upload: state.upload, pressure: fresh && signal.pressure, wait: fresh ? signal.wait : 0,
      frame: frameTime, pip,
      frameStall: advancing && !hidden && !pip && ahead > 1 && (measured.many || (lastFrame != null && now - lastFrame > 1000)),
      fallback: input.route === 'fallback', offline: globalThis.navigator?.onLine === false }
    lastObservation = s
    if (sampleDue) saveSample(s)
    if (input.action || v.seeking || (action && v.readyState < 2 && !input.stopped && !v.error)) {
      const kind = input.action || 'seek'
      if (!action) action = { kind, at }
      if (!action.alerted && at - action.at > 8000 && !current) {
        action.alerted = true
        begin(action.kind, s, action.at, true, action.kind)
      }
    } else if (action) {
      operations.push({ ...action, ms: Math.round(at - action.at) })
      if (current?.kind === action.kind) finish(at)
      action = null
    }
    if (input.connected && offlineAt) {
      if (current?.kind === 'offline') finish(at)
      offlineAt = null
    }
    if (offlineAt && !current && at - offlineAt >= 1000) begin('offline', s, offlineAt, true, 'offline')
    if (v.error && !s.action && !errorSeen) {
      errorSeen = true
      if (!current && v.error.code === 3) begin('failure', s, at, false, 'decode')
    } else if (!v.error) errorSeen = false
    const change = detector(s)
    if (change?.start != null && !current) begin('stall', s, change.start, true)
    if (current?.kind === 'stall') {
      if (change?.end != null) finish(change.end, change.synced, change.interrupted)
      else if (sampleDue && current.cause === 'unknown' && diagnose(s) !== 'unknown') {
        current = { ...current, sample: numeric(s), cause: diagnose(s) }
        publish(current)
      }
    }
  }
  function tick() {
    try { inspect(); void flush() } catch { /* Incomplete browser metrics must not affect playback. */ }
  }
  return {
    view, state,
    start() {
      timer = setInterval(tick, 250)
      try {
        if (globalThis.PerformanceObserver?.supportedEntryTypes?.includes('longtask')) {
          perf = new PerformanceObserver(list => {
            for (const entry of list.getEntries()) blocked += entry.duration
          })
          perf.observe({ type: 'longtask' })
        }
      } catch { /* Optional on WebKit. */ }
    },
    dispose() { clearInterval(timer); perf?.disconnect(); life.abort(); pending.clear() },
    frame(time) { lastFrame = performance.now(); frameTime = time },
    operation(kind) {
      // Preserve the start even if seeked or the handoff happens between two samples.
      if (!action) action = { kind, at: clock() }
    },
    disconnected() { if (read().playing && !offlineAt) offlineAt = clock() },
    server(response, download) {
      if (!response?.ok) return
      const h = response.headers
      signal = { at: clock(), upload: h.has('X-Video-Sent-Bps') ? Number(h.get('X-Video-Sent-Bps')) : null,
        download, wait: Number(h.get('X-Video-Wait-Ms')), pressure: h.get('X-Video-Pressure') === '1' }
    },
    failure(error) {
      const code = failureCode(error)
      if (!lastObservation || !code) return
      if (!current) begin('failure', lastObservation, clock(), false, code)
      else if (current.kind === 'stall' && current.cause === 'unknown') {
        current = { ...current, cause: code }
        publish(current)
      }
    },
    mark() {
      tick()
      if (lastObservation && !current) begin('manual', lastObservation, clock(), false)
    },
    dismiss() { state.notice = null },
    export() {
      const clean = ({ key, completed, ...rest }) => rest
      return { samples, markers, operations, incidents: state.history.map(clean) }
    },
  }
}
