import { reactive, ref, shallowRef, watch, onMounted, onBeforeUnmount } from 'vue'
import { mediaProblem } from '../shared/mediaErrors.js'
import { createPlaybackSync } from './playbackSync.js'
import { playbackDiagnostics, queuedSeconds } from './playbackDiagnostics.js'
import { readWatchStatus } from './watchStatus.js'
import { apiFetch, checkSession } from '../shared/session.js'
import { attachQualityPlayer, qualityDefaults, qualityName } from './movieQuality.js'
import { readStreamPreference, saveStreamPreference } from './useStreamPlayback.js'

export function useRoomPlayback(base, movie, movieBase, { onMovieChange, onDeleted, initialSubtitleId, initialAudioId, username }) {
  const player = ref(null)
  const quality = reactive(qualityDefaults())
  const qualityControls = {
    load: () => activePlayback?.load(),
    updateStatus: () => activePlayback?.updateStatus?.(),
    change(id, limit) {
      if (quality.current.id !== id || (!quality.limit && limit)) observer.operation('switch')
      return activePlayback?.change(id, limit)
    },
    cancel: () => activePlayback?.cancel(),
    retry: () => activePlayback?.retry(),
    retryTransfer: () => activePlayback?.retryTransfer(),
    holdAndRetry: () => activePlayback?.retry(true),
    diagnostics: () => activePlayback?.diagnostics(),
    remember: value => activePlayback?.remember(value),
  }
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
  const audioId = ref(initialAudioId || (movie.value?.audioTracks?.length > 1 ? 1 : 0))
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
  let switchingAudio = false
  const observer = playbackDiagnostics(base, () => ({
    movie: movie.value?.id, video: player.value, connected: connected.value, connection: snapshot?.connection,
    playing: playing.value, blocked: blocked.value, stopped: quality.stopped,
    sync: sync.holding || catchingUp.value || quality.holding || audience.value?.phase === 'buffer',
    action: pendingSeek ? 'seek' : (quality.pending || quality.changing || quality.returning ? 'switch' : ''),
    route: mediaRoute.value, quality: qualityName(quality.current), limit: quality.limit,
    queued: buffer.value.queued, observe: activePlayback?.observe,
  }))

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
        route: mediaRoute.value, stream: streamStatus.value, speed: activePlayback?.speed() ?? null, holding: quality.holding || sync.holding || catchingUp.value,
      })
      reading.quality = quality.stopped ? '' : qualityName(quality.current)
      if (quality.changing || quality.returning || quality.stopped) {
        // The room can switch audio at a saved position before the first
        // MediaSource has metadata. Don't report a position past duration.
        reading.duration = duration.value || quality.info?.duration || 0
        reading.position = Math.min(reading.duration, elapsed.value)
        reading.ahead = 0
        reading.state = playing.value ? 'buffering' : 'loading'
      }
      const response = await apiFetch(base + '/watch', {
        method: 'POST', signal: request.signal, headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ ...reading, movieId: movie.value.id, connection: snapshot.connection, round: snapshot.watch.round,
          queued: queuedSeconds(buffer.value.queued, reading.position), limit: quality.limit }),
      })
      if (reportRequest === request) observer.server(response, reading.speed)
    } catch { /* Stale measurements expire on the server. Retry at the next sample. */ }
    finally {
      clearTimeout(timeout)
      if (reportRequest === request) reportRequest = null
    }
  }

  function updateElapsed() {
    const v = player.value
    if (!v || !v.readyState || quality.changing || quality.returning || quality.stopped) return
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
    else if (action === 'audio') payload.audioId = value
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
      else if (!mediaError.value && !v.src.startsWith('blob:')) mediaError.value = mediaProblem(v.error?.code)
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
    if (mediaError.value && v?.videoWidth === 0) return
    if ((quality.holding && !intentional) || quality.changing || quality.returning || quality.stopped || !v || v.readyState < 1 || !snapshot || !connected.value || !duration.value) return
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
    if (quality.changing || quality.stopped) return
    const d = player.value?.duration
    duration.value = Number.isFinite(d) ? d : 0
    if (quality.returning && duration.value) {
      // The room advanced while the old media element was being replaced.
      // Restore its last position first and let normal drift correction resume.
      player.value.currentTime = Math.min(duration.value, floor)
      return
    }
    align(true)
  }
  function canPlay() {
    // Some browsers accept the AAC track of an HEVC movie and report
    // canplay with no video track, without firing a media error.
    const video = player.value
    if (!quality.changing && !quality.stopped && quality.current.id === 'original' &&
      video?.readyState >= 3 && video.videoWidth === 0 && video.videoHeight === 0) {
      video.pause()
      quality.returning = false
      if (activePlayback?.compatibility()) return
      quality.offerTranscode = true
      mediaError.value = '浏览器只识别了音轨，无法显示原画。'
      return
    }
    if (quality.returning && player.value?.readyState >= 3 && !player.value.seeking) quality.returning = false
    if (switchingAudio && !quality.changing && !quality.returning && !quality.stopped) {
      switchingAudio = false
      align(true)
    } else align()
  }
  function toggle() {
    if (!connected.value || !duration.value || mediaError.value) return
    if ((quality.changing || quality.returning || quality.stopped || quality.holding) && !playing.value) return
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
      observer.operation('seek')
      floor = t
      if (player.value.readyState) player.value.currentTime = t
      activePlayback?.jump(t)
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
    activePlayback = attachQualityPlayer(video, filmBase, quality, {
      onDemand: movie.value?.stream === 'original', directType: movie.value?.directType,
      view: observer.view, observer, username, audioId: audioId.value, room: base.split('/').at(-1),
      long: () => streamEnabled.value,
      connection: () => snapshot?.connection,
      position: () => {
        if ((switchingAudio || !duration.value || mediaError.value) && snapshot) return positionAt(performance.now())
        if (pendingSeek || quality.returning || quality.stopped) return floor
        return Math.max(floor, video.readyState && !quality.changing ? video.currentTime : 0)
      },
      onJump(to) {
        floor = elapsed.value = to
        buffer.value = { buffered: [], queued: [] }
      },
      freeze(lastFrame) {
        if (quality.changing || quality.stopped || video.readyState < 2 || video.seeking) return
        // The compositor can already be displaying the next frame while
        // currentTime still reports the audio clock just before that frame.
        if (lastFrame > 0) floor = Math.max(floor, lastFrame + .001)
        const still = video.parentElement?.querySelector('.quality-still')
        if (!still) return
        still.width = video.videoWidth
        still.height = video.videoHeight
        still.getContext('2d')?.drawImage(video, 0, 0)
      },
      ready() {
        duration.value = quality.info.duration
        updateElapsed()
        resetSpeed()
        align(switchingAudio)
        switchingAudio = false
        report()
      },
      onRoute(route, origin) { mediaRoute.value = route; directOrigin.value = origin || '' },
      onReload() { updateElapsed(); mediaError.value = ''; quality.offerTranscode = false },
      onMediaError(message, offerTranscode) {
        quality.returning = false
        if (offerTranscode && activePlayback?.compatibility()) return
        quality.offerTranscode = offerTranscode
        mediaError.value = message
      },
      onStreamStatus(status, reason) {
        streamWarning.value = status === 'fallback'
          ? { interrupted: streamStatus.value === 'active', reason }
          : null
        streamStatus.value = status
      },
      onBufferChange(value) { buffer.value = value },
    })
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
    observer.start()
    source = new EventSource(base + '/events?view=' + observer.view)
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
      if (intentional && !pendingSeek) {
        observer.operation('seek')
        floor = next.position
      }
      const newRound = !wasConnected || snapshot?.watch?.round !== next.watch?.round
      if (changedFilm) {
        switchingAudio = false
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
      const nextAudio = next.audioId || 0
      const changedAudio = !changedFilm && audioId.value !== nextAudio
      audioId.value = nextAudio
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
      if (!changedFilm) {
        if (changedAudio) {
          switchingAudio = true
          observer.operation('switch')
          floor = elapsed.value = next.position
          buffer.value = { buffered: [], queued: [] }
        }
        activePlayback?.connect(next.connection, nextAudio)
        if (!changedAudio && intentional && !pendingSeek) activePlayback?.jump(next.position)
      }
      align(!wasConnected || intentional, intentional)
      if (newRound) {
        reportRequest?.abort()
        reportRequest = null
        if (!changedFilm) report()
      }
    }
    source.onerror = () => {
      observer.disconnected()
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
    observer.dispose()
    clearInterval(reportTimer)
    clearInterval(alignTimer)
    clearTimeout(holdWake)
    reportRequest?.abort()
    source?.close()
  })
  return { observer, quality, qualityControls, audience, catchingUp, report, updateElapsed, player, duration, elapsed, buffer, draftTime, playing, connected, blocked, offset, resumeAt, subtitleId, audioId, viewerNames,
    streamSupported, streamEnabled, streamStatus, streamWarning, toggleStream, retryStream,
    error, mediaError, mediaRoute, directOrigin, inspectDirect: () => activePlayback?.inspectDirect(), command, align, canPlay, metadata, toggle, seek }
}
