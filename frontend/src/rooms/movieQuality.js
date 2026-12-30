import { requestProblem, transientRequest } from '../shared/mediaErrors.js'
import { attachMoviePlayback } from './attachMoviePlayback.js'
import { fetchQualities, qualitySession } from './qualitySession.js'

export const original = { id: 'original' }
export const qualityDefaults = () => ({
  info: null, current: original, limit: 0, pending: null, loading: false, changing: false, returning: false, stats: null,
  issue: '', recovery: '', offerTranscode: false, stopped: false, slow: false, holding: false, hardware: false, speed: null, remember: false,
})
export function qualityName(q) {
  if (q.id === 'compatible') return '兼容 H.264'
  return q.id === 'original' ? '原画' : q.bitrate / 1e6 + ' Mbps'
}

function qualityProblem(error, fallback) {
  if (error.detail && (error.videoFailure === 'encoder' || [400, 409, 422].includes(error.status))) return error.detail
  if (error.name === 'SyntaxError') return '服务器返回的画质信息无效。'
  return requestProblem(error, error.message || fallback)
}

function preference(username, base) {
  const key = 'inbetween.quality.' + encodeURIComponent(username)
  const filmKey = key + '.' + base
  return {
    read() {
      try {
        const saved = JSON.parse(localStorage.getItem(key))
        if (saved?.remember) return { id: localStorage.getItem(filmKey) || original.id, limit: saved.limit }
      } catch { /* Browser storage can be unavailable. */ }
    },
    write(state) {
      try {
        if (state.remember) {
          localStorage.setItem(key, JSON.stringify({ remember: true, limit: state.limit }))
          localStorage.setItem(filmKey, state.current.id)
        } else {
          localStorage.removeItem(key)
          localStorage.removeItem(filmKey)
        }
      } catch { /* The current setting still applies. */ }
    },
  }
}

// Only the owner of the current generation may replace the media element.
// Keeping the old player alive during preparation also keeps audio and cues
// on their original clock until the single, explicit point of handoff.
export function attachQualityPlayer(video, base, state, hooks) {
  Object.assign(state, qualityDefaults())
  const store = preference(hooks.username, base)
  const saved = store.read()
  let audioId = hooks.audioId || 0
  state.remember = !!saved
  if (saved) state.limit = saved.limit
  const lifetime = new AbortController()
  let active, candidate, loading, controlled = false, long = hooks.long()
  let nativeFailed = false
  const canPlayFile = () => !hooks.onDemand || (!long && !nativeFailed && hooks.directType && video.canPlayType?.(hooks.directType))
  const initial = saved || { id: original.id, limit: 0 }
  let epoch = 0, revision = 0, selected, retry, connection, interrupted = false
  let release = Promise.resolve()
  let frameId, lastFrame = 0, awaitingFrame = false
  const events = []
  function record(event, fields = {}) {
    const now = Date.now()
    events.push({ time: now, event, current: state.current.id, limit: state.limit,
      frame: lastFrame, position: hooks.position(), ...fields })
    while (events.length && now - events[0].time > 300000) events.shift()
  }
  function diagnostics() {
    record('sample', { ...active?.stats?.(), download: state.speed })
    const url = URL.createObjectURL(new Blob([JSON.stringify({ playback: events, ...hooks.observer?.export() }, null, 2)], { type: 'application/json' }))
    const link = document.createElement('a')
    link.href = url
    link.download = 'inbetween-playback.json'
    link.click()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  }
  function trackFrame(_, frame) {
    hooks.observer?.frame(frame.mediaTime)
    if (!state.changing && !state.returning && !video.seeking) {
      if (!state.stopped) {
        lastFrame = frame.mediaTime
        if (awaitingFrame) {
          record('first-frame')
          awaitingFrame = false
        }
      } else if (Math.abs(frame.mediaTime - hooks.position()) < .1) lastFrame = Math.max(lastFrame, frame.mediaTime)
    }
    frameId = video.requestVideoFrameCallback(trackFrame)
  }
  frameId = video.requestVideoFrameCallback?.(trackFrame)
  const disposed = () => lifetime.signal.aborted
  function load() {
    if (state.info) return Promise.resolve(state.info)
    if (!loading) {
      state.loading = true
      loading = fetchQualities(base, lifetime.signal).then(info => {
        if (!disposed()) { state.info = info; state.issue = '' }
        return info
      }).catch(error => {
        if (!disposed()) state.issue = qualityProblem(error, '无法获取可用画质。')
      }).finally(() => {
        loading = null
        if (!disposed()) state.loading = false
      })
    }
    return loading
  }
  function drop(session) {
    if (session) release = Promise.all([release, session.dispose()]).then(() => {})
  }
  function ordinary() {
    if (controlled || state.changing || state.stopped) {
      hooks.freeze(lastFrame)
      hooks.onReload()
      video.pause()
      awaitingFrame = true
      state.returning = controlled || !!video.readyState
      video.removeAttribute('src')
      video.load()
    }
    drop(active)
    controlled = false
    state.stopped = state.changing = false
    state.current = original
    state.limit = 0
    state.hardware = false
    state.stats = state.speed = null
    hooks.onReload()
    active = attachMoviePlayback(video, base, { ...hooks, audioId, onRecovery: message => { state.recovery = message } })
    if (long) active.setStreaming(true)
    else hooks.onStreamStatus('off')
  }
  function cancel() {
    epoch++
    drop(candidate)
    candidate = null
    state.pending = selected = null
    state.holding = false
    active?.suspend?.(false)
  }
  function fail(error, request) {
    record('failed', { profile: request.id, reason: error.name })
    hooks.observer?.failure(error)
    cancel()
    if (active && controlled && request.limit !== state.limit) active.limit(state.limit, ++revision).catch(runningError)
    interrupted = transientRequest(error)
    state.issue = qualityProblem(error, '画质切换失败，请重试。')
    retry = request
    state.slow = !!error.slow
    if (state.changing || !active || (controlled && video.seeking && video.readyState < 2)) {
      drop(active)
      active = null
      video.pause()
      state.changing = false
      state.stopped = true
      hooks.onBufferChange({ buffered: [], queued: [] })
    }
  }
  function compatibility() {
    if (!hooks.onDemand || disposed() || selected || state.current.id !== 'original') return false
    nativeFailed = true
    hooks.freeze(lastFrame)
    video.pause()
    state.changing = true
    if (connection) change('compatible', state.limit, hooks.position())
    else state.pending = { id: 'compatible', limit: state.limit }
    return true
  }
  function runningError(error) {
    if (disposed() || !controlled || state.stopped) return
    if ((error.videoFailure === 'encoder' || video.error?.code === 3 || video.error?.code === 4) && compatibility()) return
    hooks.freeze(lastFrame)
    hooks.onReload()
    drop(active)
    active = null
    fail(error, { id: state.current.id, limit: state.limit })
  }
  function setStreaming(value) {
    long = value
    if (hooks.onDemand && !controlled && active && value) return change(original.id, 0, hooks.position())
    active?.setStreaming(value)
    candidate?.setStreaming(value)
    if (controlled) hooks.onStreamStatus(long ? 'active' : 'off')
  }
  function commit() {
    if (state.remember) store.write(state)
    state.issue = ''
    retry = null
    interrupted = false
    state.pending = selected = null
    state.changing = state.stopped = state.holding = false
  }
  function seek(to) {
    lastFrame = 0
    if (!controlled && !selected && !state.changing && !state.stopped) return
    const next = selected || (state.stopped && retry) || { id: state.current.id, limit: state.limit }
    change(next.id, next.limit, to)
  }
  async function change(id, limit, seekTo, { recovering = false, hold = false } = {}) {
    if (disposed() || !connection) return
    cancel()
    const started = performance.now()
    const token = epoch
    record(recovering ? 'restore' : seekTo != null ? 'seek' : 'select', { profile: id, requestedLimit: limit })
    const request = selected = { id, limit }
    const stale = () => disposed() || token !== epoch
    state.issue = ''
    state.slow = false
    if (hold) {
      state.holding = true
      video.pause()
      hooks.onReload()
    }
    if (id === original.id && !limit && canPlayFile()) {
      if (controlled || state.changing || state.stopped || !active) {
        ordinary()
      }
      commit()
      return
    }
    if (seekTo == null && controlled && active && state.current.id === id && !state.stopped) {
      try {
        state.pending = request
        await active.limit(limit, ++revision)
        if (!stale()) {
          state.limit = limit
          state.speed = null
          active.suspend(false)
          commit()
        }
      } catch (e) { if (!stale()) fail(e, request) }
      return
    }
    state.pending = request
    active?.suspend?.(true)
    let session
    try {
      await release
      const info = await load()
      if (stale()) return
      if (!info) throw new Error(state.issue || '无法读取画质设置。')
      if (info.locked && limit) throw new Error('服务器已关闭限速。请选择「不限速」后继续播放。')
      const option = info.options.find(q => q.id === id)
      if (!option && info.onDemand && id === original.id && info.options.some(q => q.id === 'compatible')) {
        return change('compatible', limit, seekTo)
      }
      if (!option || !globalThis.MediaSource?.isTypeSupported) throw new Error('该档位暂不可用，请重新选择画质。')
      const position = () => Math.min(info.duration, hooks.position())
      const params = { audioId, room: hooks.room, connection, version: info.version, profile: id, limit, position: seekTo ?? position(),
        revision: ++revision, request: connection + '-' + revision }
      session = candidate = qualitySession(video, base, info, params, {
        position, long: () => long, buffer: hooks.onBufferChange,
        seek(to) {
          if (session !== active) return
          // Nothing in this buffer can play the new position. Free its
          // worker first so even two concurrent viewers can seek together.
          hooks.onJump(to)
          state.changing = true
          drop(active)
          active = null
          seek(to)
        },
        recovery(message) {
          if (session === active) state.recovery = message
        },
        failed(error) {
          if (session === active) runningError(error)
          else if (session === candidate) fail(error, request)
        },
      })
      await session.prepare()
      if (stale()) return
      hooks.freeze(lastFrame)
      video.pause()
      hooks.onReload()
      const at = Math.min(info.duration, Math.max(position(), lastFrame > 0 ? lastFrame + .001 : 0))
      state.returning = false
      state.changing = true
      record('handoff', { at, profile: id, ...session.stats() })
      drop(active)
      active = null
      hooks.onBufferChange({ buffered: [], queued: [] })
      await session.mount(at)
      if (stale()) return
      active = session
      candidate = null
      controlled = true
      state.current = option
      state.limit = limit
      state.hardware = session.hardware
      state.stats = session.stats()
      state.speed = session.speed()
      hooks.onRoute('server')
      hooks.onStreamStatus(long ? 'active' : 'off')
      commit()
      awaitingFrame = true
      hooks.ready()
      record('mounted', { at, elapsedMs: Math.round(performance.now() - started) })
    } catch (e) {
      if (stale()) return
      // A positive codec support result is only a hint. The decoder may
      // reject a particular profile or the file may lack a usable seek point.
      if (hooks.onDemand && id === original.id && state.info?.options.some(q => q.id === 'compatible') &&
          (e.incompatible || e.videoFailure === 'encoder' || (state.changing && !active && !e.status))) {
        nativeFailed = true
        return change('compatible', limit, seekTo)
      }
      // Recover only to the last verified controlled source. Moving up to
      // original quality or removing a cap always requires an explicit choice.
      const restore = !recovering && state.changing && controlled && state.current.id !== original.id &&
        state.current.id !== id && (state.limit === limit || !limit || (state.limit > 0 && state.limit < limit))
      fail(e, request)
      if (restore) {
        const restoring = change(state.current.id, state.limit, hooks.position(), { recovering: true })
        const recoveryEpoch = epoch
        await restoring
        if (!disposed() && epoch === recoveryEpoch && !state.stopped) {
          state.issue = '新画质无法播放，已恢复上一个档位。'
          retry = request
        }
      }
    }
  }
  function connect(next, track = audioId) {
    if (!next || (connection === next && track === audioId)) return
    const reconnect = !!connection
    connection = next
    if (track !== audioId) {
      // Replace the source on the shared room clock, preserving this viewer's
      // quality and cap. A failed switch must never resume the previous audio.
      audioId = track
      const nextSource = selected || (state.stopped && retry) || (!active && saved) || { id: state.current.id, limit: state.limit }
      hooks.freeze(lastFrame)
      video.pause()
      state.returning = false
      state.changing = true
      lastFrame = 0
      change(nextSource.id, nextSource.limit, hooks.position())
      return
    }
    if (!reconnect && nativeFailed) return change('compatible', state.limit, hooks.position())
    if (reconnect && (controlled || selected || interrupted)) {
      const nextRequest = selected || (state.stopped && retry) || { id: state.current.id, limit: state.limit }
      change(nextRequest.id, nextRequest.limit, hooks.position())
    }
    else if (!active && (saved || hooks.onDemand)) change(initial.id, initial.limit)
  }
  if (initial.id === original.id && !initial.limit && canPlayFile()) ordinary()
  else state.pending = initial
  // Browsers can keep an established SSE connection open through a short
  // outage. In that case there will be no new connection id to resume on.
  globalThis.addEventListener?.('online', () => {
    if (state.stopped && interrupted && !selected && retry) change(retry.id, retry.limit, hooks.position())
  }, { signal: lifetime.signal })
  connect(hooks.connection())
  return {
    load, change, connect, setStreaming, diagnostics, compatibility,
    async updateStatus() {
      const session = active
      await session?.updateStatus?.()
      if (!disposed() && session === active && controlled) state.stats = session?.stats?.() ?? null
    },
    retryTransfer: () => active?.retryTransfer(),
    observe: at => active?.observe?.(at),
    remember(value) { state.remember = value; store.write(state) },
    inspectDirect: () => active?.inspectDirect?.(),
    retry(hold = false) {
      if (retry) change(retry.id, retry.limit, undefined, { hold })
      else load()
    },
    cancel() {
      if (state.changing || !active) return
      cancel()
      if (controlled) active.limit(state.limit, ++revision).catch(runningError)
    },
    jump(to) { lastFrame = 0; if (candidate || state.pending || state.changing || state.stopped) seek(to) },
    speed() {
      state.stats = active?.stats?.() ?? null
      state.speed = active?.speed() ?? null
      return state.speed
    },
    dispose() {
      lifetime.abort()
      video.cancelVideoFrameCallback?.(frameId)
      cancel()
      drop(active)
    },
  }
}
