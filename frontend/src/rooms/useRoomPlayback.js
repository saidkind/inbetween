import { ref, watch, onMounted, onBeforeUnmount } from 'vue'
import { apiFetch, checkSession } from '../shared/session.js'
import { attachStream } from './useStreamPlayback.js'

export function useRoomPlayback(base, movie, { onMovieChange, onDeleted }) {
  const player = ref(null)
  const duration = ref(0)
  const elapsed = ref(0)
  const draftTime = ref(null)
  const playing = ref(false)
  const connected = ref(false)
  const blocked = ref(false)
  const offset = ref(0)
  const viewerNames = ref(null)
  const error = ref('')
  const mediaError = ref('')
  let source, snapshot, receivedAt
  let queue = Promise.resolve()
  let disposed = false

  function command(action, value) {
    if (!connected.value) return
    const movieId = movie.value?.id
    if (!movieId) return
    queue = queue.then(async () => {
      if (disposed || movie.value?.id !== movieId) return
      const r = await apiFetch(base + '/control', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({action, value, movieId}),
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
  function targetPosition() {
    return Math.min(duration.value, Math.max(0, snapshot.position + (snapshot.playing ? (performance.now() - receivedAt) / 1000 : 0)))
  }
  function align(force = false) {
    const v = player.value
    if (!v || !snapshot || !connected.value || !duration.value) return
    const target = targetPosition()
    const drift = target - v.currentTime
    if (force || Math.abs(drift) > (snapshot.playing ? 0.35 : 0.03)) {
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
  // The fragmented rendition buffers minutes ahead; when it is missing or the
  // browser cannot take it, the plain video source keeps working unchanged.
  let stream = null
  async function attachFilmStream() {
    const video = player.value
    if (!video || disposed || !movie.value) return
    stream?.dispose()
    stream = null
    const handle = await attachStream({
      video,
      base,
      onFallback: () => {
        if (disposed || !player.value) return
        player.value.src = base + '/video'
        player.value.load()
      },
    })
    if (handle && !disposed) stream = handle
  }
  watch(() => movie.value?.id, (id, previous) => {
    if (id && id !== previous) attachFilmStream()
  }, { flush: 'post' })
  onMounted(() => {
    attachFilmStream()
    source = new EventSource(base + '/events')
    source.addEventListener('deleted', () => {
      source.close()
      player.value?.pause()
      onDeleted()
    })
    source.onmessage = e => {
      const next = JSON.parse(e.data)
      const wasConnected = connected.value
      const jumped = snapshot && Math.abs(next.position - (snapshot.position +
        (snapshot.playing ? (performance.now() - receivedAt) / 1000 : 0))) > 0.25
      const changedFilm = movie.value?.id !== next.movie?.id
      if (changedFilm) {
        player.value?.pause()
        duration.value = elapsed.value = 0
        draftTime.value = null
        mediaError.value = ''
        blocked.value = false
        onMovieChange(next.movie)
      }
      movie.value = next.movie
      snapshot = next
      receivedAt = performance.now()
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
    stream?.dispose()
  })
  return { player, duration, elapsed, draftTime, playing, connected, blocked, offset, viewerNames,
    error, mediaError, command, align, metadata, toggle, seek }
}
