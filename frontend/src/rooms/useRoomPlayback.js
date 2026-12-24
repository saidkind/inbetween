import { ref, shallowRef, watch, onMounted, onBeforeUnmount } from 'vue'
import { apiFetch, checkSession } from '../shared/session.js'
import { attachMoviePlayback } from './attachMoviePlayback.js'
import { readStreamPreference, saveStreamPreference } from './useStreamPlayback.js'

export function useRoomPlayback(base, movie, movieBase, { onMovieChange, onDeleted, initialSubtitleId }) {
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

  function command(action, value) {
    if (!connected.value) return
    const movieId = movie.value?.id
    if (!movieId) return
    const issued = generation
    const payload = { action, movieId, connection: snapshot.connection }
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
    return snapshot.position + (snapshot.playing ? (now - receivedAt) / 1000 : 0)
  }
  function targetPosition() {
    return Math.min(duration.value, Math.max(0, positionAt(performance.now())))
  }
  function align(force = false) {
    const v = player.value
    if (!v || v.readyState < 1 || !snapshot || !connected.value || !duration.value) return
    // canplay and heartbeats may still describe the old position. Wait for
    // both the latest seek response and its room snapshot before correcting.
    if (pendingSeek) {
      if (pendingSeek.revision == null || snapshot.seekRevision < pendingSeek.revision) return
      pendingSeek = null
      force = false
    }
    const target = targetPosition()
    const drift = target - v.currentTime
    // A viewer on the network buffers in chunks, so its clock lags by a fraction
    // of a second all the time. Chasing that drift seeks every second, which
    // stalls the picture and replays the same moment; only a real desync is
    // worth correcting, and nothing is gained by seeking while it buffers.
    const patience = !snapshot.playing ? 0.03 : v.readyState < 3 ? 3 : 1.2
    if (force || Math.abs(drift) > patience) {
      v.currentTime = target
      elapsed.value = target
    }
    if (!snapshot.playing) {
      v.pause()
      blocked.value = false
    } else if (v.paused && !blocked.value && target < duration.value) {
      localPlay()
    } else if (target >= duration.value && v.ended) {
      command('ended', duration.value)
    }
  }
  function metadata() {
    const d = player.value?.duration
    duration.value = Number.isFinite(d) ? d : 0
    align(true)
  }
  function toggle() {
    if (!connected.value || !duration.value || mediaError.value) return
    if (blocked.value && playing.value) {
      player.value.currentTime = targetPosition()
      localPlay()
    } else if (playing.value) {
      command('pause')
    } else {
      if (player.value.currentTime >= duration.value - 0.05) {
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
      onReload() { mediaError.value = '' },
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
      const expected = snapshot ? positionAt(now) : next.position
      // Subtitle changes and delayed heartbeats must not rewind the room clock.
      // Older servers only provide a general revision.
      const sameTimeline = (next.seekRevision ?? next.revision) === (snapshot?.seekRevision ?? snapshot?.revision)
      if (wasConnected && !changedFilm && snapshot.playing && next.playing && sameTimeline) {
        next.position = Math.max(expected, next.position)
      }
      const jumped = Math.abs(next.position - expected) > 0.25
      if (changedFilm) {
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
      align(!wasConnected || jumped)
    }
    source.onerror = () => {
      if (source.readyState === EventSource.CLOSED) {
        apiFetch(base).then(response => { if (!disposed && response.status === 404) onDeleted() }).catch(() => {})
      } else checkSession().catch(() => {})
      generation++
      pendingSeek = null
      connected.value = false
      player.value?.pause()
      draftTime.value = null
    }
  })
  onBeforeUnmount(() => {
    disposed = true
    source?.close()
  })
  return { player, duration, elapsed, buffer, draftTime, playing, connected, blocked, offset, resumeAt, subtitleId, viewerNames,
    streamSupported, streamEnabled, streamStatus, streamWarning, toggleStream, retryStream,
    error, mediaError, mediaRoute, directOrigin, inspectDirect: () => activePlayback?.inspectDirect(), command, align, metadata, toggle, seek }
}
