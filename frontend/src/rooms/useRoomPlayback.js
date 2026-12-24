import { ref, shallowRef, watch, onMounted, onBeforeUnmount } from 'vue'
import { createPlaybackSync } from './playbackSync.js'
import { readWatchStatus } from './watchStatus.js'
import { apiFetch, checkSession } from '../shared/session.js'
import { attachMoviePlayback } from './attachMoviePlayback.js'
import { readStreamPreference, saveStreamPreference } from './useStreamPlayback.js'

export function useRoomPlayback(base, movie, movieBase, { onMovieChange, onDeleted, initialSubtitleId, username }) {
  const player = ref(null)
  const duration = ref(0)
  const elapsed = ref(0)
  const buffer = shallowRef({ buffered: [], queued: [] })
  const draftTime = ref(null)
  const playing = ref(false)
  const connected = ref(false)
  const blocked = ref(false)
  const offset = ref(0)
  const resumeAt = ref(0)
  const subtitleId = ref(initialSubtitleId || '')
  const viewerNames = ref(null)
  const error = ref('')
  const mediaError = ref('')
  const mediaRoute = ref('checking')
  const directOrigin = ref('')
  const streamSupported = typeof globalThis.MediaSource?.isTypeSupported === 'function'
  const streamEnabled = ref(streamSupported && readStreamPreference())
  const streamStatus = ref('off')
  const streamWarning = ref(null)
  let source, snapshot, receivedAt, activePlayback
  let queue = Promise.resolve()
  let disposed = false
  let generation = 0
  let pendingSeek = null
  const sync = createPlaybackSync()
  const audience = shallowRef(null)
  const catchingUp = ref(false)
  let reportTimer, alignTimer, holdWake, reportRequest
  let floor = 0

  // Status reports have their own request and event path. They never enter
  // the control queue or modify the local playback clock.
  async function report() {
    const v = player.value
    if (!v || !snapshot?.watch || !connected.value || !movie.value || disposed || reportRequest || pendingSeek) return
    const request = reportRequest = new AbortController()
    const timeout = setTimeout(() => request.abort(), 4000)
    try {
      const reading = readWatchStatus(v, {
        playing: playing.value, error: mediaError.value, blocked: blocked.value,
        route: mediaRoute.value, stream: streamStatus.value, speed: activePlayback?.speed() ?? null, holding: sync.holding || catchingUp.value,
      })
      await apiFetch(base + '/watch', {
        method: 'POST', signal: request.signal, headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ ...reading, movieId: movie.value.id, connection: snapshot.connection, round: snapshot.watch.round }),
      })
    } catch { /* Stale measurements expire on the server. Retry at the next sample. */ }
    finally {
      clearTimeout(timeout)
      if (reportRequest === request) reportRequest = null
    }
  }

  function updateElapsed() {
    const v = player.value
    if (!v || !v.readyState) return
    elapsed.value = v.currentTime
    floor = Math.max(floor, v.currentTime)
  }
  function resetSpeed() {
    sync.reset()
    if (player.value && player.value.playbackRate !== 1) player.value.playbackRate = 1
  }

  function command(action, value) {
    if (!connected.value) return
    const movieId = movie.value?.id
    if (!movieId) return
    const issued = generation
    const payload = { action, movieId, connection: snapshot.connection }
    if (snapshot.watch) payload.round = snapshot.watch.round
    if (action === 'subtitle') payload.subtitleId = value
    else {
      payload.value = value
      if (action === 'shift' || action === 'offset') payload.subtitleId = subtitleId.value
    }
    const seekRequest = action === 'seek' ? {} : null
    if (seekRequest) pendingSeek = seekRequest
    queue = queue.then(async () => {
      if (disposed || !connected.value || issued !== generation || movie.value?.id !== movieId) return
      const r = await apiFetch(base + '/control', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      })
      if (disposed || issued !== generation) return
      if (!r.ok) throw new Error()
      if (seekRequest && seekRequest === pendingSeek) {
        const revision = r.headers.get('X-Seek-Revision')
        if (revision === null) pendingSeek = null
        else {
          seekRequest.revision = Number(revision)
          align() // The matching SSE snapshot can arrive before the HTTP response.
        }
      }
      error.value = ''
    }).catch(() => {
      if (disposed || issued !== generation) return
      if (seekRequest && seekRequest === pendingSeek) pendingSeek = null
      align()
      error.value = '同步操作失败，请检查连接后重试。'
    })
    return queue
  }
  function localPlay() {
    const v = player.value
    v.play().then(() => { blocked.value = false }).catch(e => {
      if (disposed || v !== player.value || e.name === 'AbortError') return
      if (e.name === 'NotAllowedError') blocked.value = true
      else mediaError.value = '无法播放此影片，请检查浏览器是否支持它的视频和音频编码。'
    })
  }
  function positionAt(now) {
    const delta = Math.max(0, (now - receivedAt) / 1000 - (snapshot.hold || 0))
    return snapshot.position + (snapshot.playing ? delta : 0)
  }
  function targetPosition() {
    return Math.min(duration.value, Math.max(0, positionAt(performance.now())))
  }
  function align(force = false, intentional = false) {
    const v = player.value
    if (!v || v.readyState < 1 || !snapshot || !connected.value || !duration.value) return
    // canplay and heartbeats may still describe the old position. Wait for
    // both the latest seek response and its room snapshot before correcting.
    clearTimeout(holdWake)
    if (pendingSeek) {
      if (pendingSeek.revision == null || snapshot.seekRevision < pendingSeek.revision) return
      // A second viewer may already have chosen another position.
      intentional = force = snapshot.seekRevision > pendingSeek.revision
      pendingSeek = null
    }
    const target = targetPosition()
    const drift = target - v.currentTime
    if (intentional && force) floor = target
    const forward = Math.max(target, floor)
    const hold = (snapshot.hold || 0) - (performance.now() - receivedAt) / 1000
    catchingUp.value = false
    if (!force && snapshot.watch?.phase === 'buffer') {
      // Pause on the last frame actually seen. Do not skip the missed
      // seconds while the other viewers are waiting for this buffer.
      resetSpeed()
    } else if (!force && snapshot.playing && hold > 0) {
      resetSpeed()
      if (v.paused && Math.max(0, drift) < hold - 0.02) {
        catchingUp.value = true
        holdWake = setTimeout(() => align(), (hold - Math.max(0, drift)) * 1000)
        return
      }
    } else if (force || !snapshot.playing || blocked.value) {
      resetSpeed()
      const destination = intentional && force ? target : forward
      if ((intentional && force && Math.abs(drift) > 0.01) || destination - v.currentTime > 0.03) {
        v.currentTime = destination
        elapsed.value = destination
      }
    } else if (v.seeking || v.readyState < 3 || v.ended) {
      resetSpeed()
    } else {
      const plan = sync.correction(drift, performance.now())
      if (v.playbackRate !== plan.rate) v.playbackRate = plan.rate
      if (plan.hold) {
        v.pause()
        return
      }
      if (plan.catchUp) {
        v.currentTime = target
        elapsed.value = target
      }
    }
    if (!snapshot.playing) {
      v.pause()
      blocked.value = false
    } else if (v.ended) {
      // Calling play() at the end implicitly restarts the entire movie.
      if (target >= duration.value) command('ended', duration.value)
    } else if (v.paused && !blocked.value && target < duration.value) {
      localPlay()
    }
  }
  function metadata() {
    const d = player.value?.duration
    duration.value = Number.isFinite(d) ? d : 0
    align(true)
  }
  function toggle() {
    if (!connected.value || !duration.value || mediaError.value) return
    if (audience.value?.phase === 'ready') {
      const me = audience.value.people.find(p => p.username === username)
      return command(me?.ready ? 'unready' : 'ready')
    }
    if (audience.value?.phase) return command('continue')
    if (blocked.value && playing.value) {
      const target = targetPosition()
      if (target > player.value.currentTime) player.value.currentTime = target
      localPlay()
    } else if (playing.value) {
      command('pause')
    } else {
      if (player.value.currentTime >= duration.value - 0.05) {
        floor = 0
        player.value.currentTime = 0
        command('seek', 0)
      }
      localPlay()
      command('play')
    }
  }
  function seek(t) {
    draftTime.value = null
    if (connected.value) {
      resetSpeed()
      floor = t
      player.value.currentTime = t
      elapsed.value = t
      return command('seek', t)
    }
  }
  function toggleStream() {
    if (!streamSupported) return
    streamEnabled.value = !streamEnabled.value
    saveStreamPreference(streamEnabled.value)
    activePlayback?.setStreaming(streamEnabled.value)
  }
  function retryStream() {
    if (streamEnabled.value && streamStatus.value === 'fallback') activePlayback?.setStreaming(true)
  }
  watch([player, movieBase], ([video, filmBase], _, onCleanup) => {
    if (!video || !filmBase) return
    activePlayback = attachMoviePlayback(video, filmBase, {
      onRoute(route, origin) { mediaRoute.value = route; directOrigin.value = origin || '' },
      onReload() { updateElapsed(); mediaError.value = '' },
      onMediaError() { mediaError.value = '无法读取影片，请确认此浏览器支持影片的编码。' },
      onStreamStatus(status, reason) {
        streamWarning.value = status === 'fallback'
          ? { interrupted: streamStatus.value === 'active', reason }
          : null
        streamStatus.value = status
      },
      onBufferChange(value) { buffer.value = value },
    })
    activePlayback.setStreaming(streamEnabled.value)
    if (!streamSupported && readStreamPreference()) {
      streamWarning.value = { reason: '当前浏览器不支持分片播放。' }
    }
    onCleanup(() => {
      activePlayback.dispose()
      activePlayback = null
      streamWarning.value = null
      buffer.value = { buffered: [], queued: [] }
    })
  }, { flush: 'post' })
  onMounted(() => {
    source = new EventSource(base + '/events')
    reportTimer = setInterval(report, 1000)
    alignTimer = setInterval(() => {
      if (connected.value && playing.value && !blocked.value) align()
    }, 500)
    source.addEventListener('watch', e => {
      const next = JSON.parse(e.data)
      if (connected.value && next.round === snapshot?.watch?.round) audience.value = next
    })
    source.addEventListener('deleted', () => {
      source.close()
      player.value?.pause()
      onDeleted()
    })
    source.onmessage = e => {
      const next = JSON.parse(e.data)
      const now = performance.now()
      const wasConnected = connected.value
      const changedFilm = movie.value?.id !== next.movie?.id
      if (wasConnected && !changedFilm && next.revision < snapshot.revision) return
      const expected = snapshot ? positionAt(now) : next.position
      // Subtitle changes and delayed heartbeats must not rewind the room clock.
      // Older servers only provide a general revision.
      const sameTimeline = (next.seekRevision ?? next.revision) === (snapshot?.seekRevision ?? snapshot?.revision)
      if (wasConnected && !changedFilm && snapshot.playing && next.playing && sameTimeline) {
        next.position = Math.max(expected, next.position)
      }
      const intentional = snapshot && !changedFilm && !sameTimeline &&
        (next.seekRevision == null || next.seekRevision > snapshot.seekRevision)
      if (intentional && !pendingSeek) floor = next.position
      const newRound = !wasConnected || snapshot?.watch?.round !== next.watch?.round
      if (changedFilm) {
        floor = 0
        resetSpeed()
        generation++
        pendingSeek = null
        player.value?.pause()
        duration.value = elapsed.value = 0
        draftTime.value = null
        mediaError.value = ''
        blocked.value = false
        onMovieChange(next.movie)
      }
      subtitleId.value = next.subtitleId || ''
      movie.value = next.movie
      snapshot = next
      receivedAt = now
      connected.value = true
      playing.value = next.playing
      viewerNames.value = next.viewerNames
      offset.value = next.offset
      resumeAt.value = next.resume && !next.playing ? next.position : 0
      audience.value = next.watch ?? null
      align(!wasConnected || intentional, intentional)
      if (newRound) {
        reportRequest?.abort()
        reportRequest = null
        if (!changedFilm) report()
      }
    }
    source.onerror = () => {
      if (source.readyState === EventSource.CLOSED) {
        apiFetch(base).then(response => { if (!disposed && response.status === 404) onDeleted() }).catch(() => {})
      } else checkSession().catch(() => {})
      generation++
      pendingSeek = null
      connected.value = false
      audience.value = null
      catchingUp.value = false
      reportRequest?.abort()
      clearTimeout(holdWake)
      resetSpeed()
      player.value?.pause()
      draftTime.value = null
    }
  })
  onBeforeUnmount(() => {
    disposed = true
    clearInterval(reportTimer)
    clearInterval(alignTimer)
    clearTimeout(holdWake)
    reportRequest?.abort()
    source?.close()
  })
  return { audience, catchingUp, report, updateElapsed, player, duration, elapsed, buffer, draftTime, playing, connected, blocked, offset, resumeAt, subtitleId, viewerNames,
    streamSupported, streamEnabled, streamStatus, streamWarning, toggleStream, retryStream,
    error, mediaError, mediaRoute, directOrigin, inspectDirect: () => activePlayback?.inspectDirect(), command, align, metadata, toggle, seek }
}
