import { ref, watch, onMounted, onBeforeUnmount } from 'vue'
import { apiFetch, checkSession } from '../shared/session.js'
import { attachMoviePlayback } from './attachMoviePlayback.js'

export function useRoomPlayback(base, movie, movieBase, { onMovieChange, onDeleted, initialSubtitleId }) {
  const player = ref(null)
  const duration = ref(0)
  const elapsed = ref(0)
  const draftTime = ref(null)
  const playing = ref(false)
  const connected = ref(false)
  const blocked = ref(false)
  const offset = ref(0)
  const subtitleId = ref(initialSubtitleId || '')
  const viewerNames = ref(null)
  const error = ref('')
  const mediaError = ref('')
  const mediaRoute = ref('checking')
  const directOrigin = ref('')
  let source, snapshot, receivedAt, activePlayback
  let queue = Promise.resolve()
  let disposed = false

  function command(action, value) {
    if (!connected.value) return
    const movieId = movie.value?.id
    if (!movieId) return
    const payload = { action, movieId }
    if (action === 'subtitle') payload.subtitleId = value
    else {
      payload.value = value
      if (action === 'shift' || action === 'offset') payload.subtitleId = subtitleId.value
    }
    queue = queue.then(async () => {
      if (disposed || movie.value?.id !== movieId) return
      const r = await apiFetch(base + '/control', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      })
      if (!r.ok) throw new Error()
      error.value = ''
    }).catch(() => { error.value = '同步操作失败，请检查连接后重试。' })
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
  function seek(e) {
    const t = Number(e.target.value)
    draftTime.value = null
    if (connected.value) {
      player.value.currentTime = t
      elapsed.value = t
      command('seek', t)
    }
  }
  watch([player, movieBase], ([video, filmBase], _, onCleanup) => {
    if (!video || !filmBase) return
    activePlayback = attachMoviePlayback(video, filmBase,
      (route, origin) => { mediaRoute.value = route; directOrigin.value = origin || '' },
      () => { mediaError.value = '' },
      () => { mediaError.value = '无法读取影片，请确认此浏览器支持影片的编码。' },
    )
    onCleanup(() => { activePlayback.dispose(); activePlayback = null })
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
      // The server samples position before delivery. A seek changes the revision,
      // so a late heartbeat on the same timeline must not move our clock back.
      if (wasConnected && !changedFilm && snapshot.playing && next.playing && next.revision === snapshot.revision) {
        next.position = Math.max(expected, next.position)
      }
      const jumped = Math.abs(next.position - expected) > 0.25
      if (changedFilm) {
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
      align(!wasConnected || jumped)
    }
    source.onerror = () => {
      if (source.readyState === EventSource.CLOSED) {
        apiFetch(base).then(response => { if (!disposed && response.status === 404) onDeleted() }).catch(() => {})
      } else checkSession().catch(() => {})
      connected.value = false
      player.value?.pause()
      draftTime.value = null
    }
  })
  onBeforeUnmount(() => {
    disposed = true
    source?.close()
  })
  return { player, duration, elapsed, draftTime, playing, connected, blocked, offset, subtitleId, viewerNames,
    error, mediaError, mediaRoute, directOrigin, inspectDirect: () => activePlayback?.inspectDirect(), command, align, metadata, toggle, seek }
}
