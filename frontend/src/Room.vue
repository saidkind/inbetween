<script setup>
import MoviePicker from './MoviePicker.vue'
import { apiFetch, checkSession } from './auth.js'
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { MonitorPlay, Play, Pause, Volume2, VolumeX, Maximize, Link2, Captions, RotateCcw, Minus, Plus, Check, Copy, ArrowLeft, Clapperboard } from 'lucide-vue-next'

import { filmTitle } from './filmTitle.js'
import SubtitleOverlay from './SubtitleOverlay.vue'
import VttTrack from './VttTrack.vue'
import MovieUpload from './MovieUpload.vue'
import SubtitleForm from './SubtitleForm.vue'
import VoiceChat from './VoiceChat.vue'
import RoomViewers from './RoomViewers.vue'

const props = defineProps({ room: {type:Object,required:true}, movies: {type:Array,required:true}, loadingMovies: Boolean, libraryError: String, username: {type:String,required:true} })
const emit = defineEmits(['updated-movie','refresh-library','deleted'])
const movie = ref(props.room.movie)
const movieBase = computed(() => movie.value ? '/api/movies/' + movie.value.id : '')
const overlayKind = computed(() => ['ass', 'pgs'].includes(movie.value?.subtitleKind) ? movie.value.subtitleKind : null)
const showSubtitles = ref(true)
const subtitleFailed = ref(false)
const base = '/api/rooms/' + props.room.id
const picker = ref(false)
const uploading = ref(false)
const picking = ref(false)
const pickError = ref('')
let movieAtPickerOpen = ''
let movieAtUpload = ''
let uploadSelection
function startUpload() {
  movieAtUpload = movie.value?.id || ''
  uploadSelection = null
}
function openPicker() {
  movieAtPickerOpen = movie.value?.id || ''
  pickError.value = ''
  picker.value = true
  emit('refresh-library')
}
async function selectMovie(id, previous) {
  if (!id || picking.value) return
  picking.value = true
  pickError.value = ''
  try {
    const res = await apiFetch(base + '/movie', {method:'PUT', headers:{'Content-Type':'application/json'},body:JSON.stringify({movieId:id,previousMovieId:previous})})
    if (!res.ok) throw new Error((await res.json()).error)
    return true
  } catch (e) { pickError.value = e.message || '选片失败，请重试。'; return false }
  finally { picking.value = false }
}
async function confirmMovie(id) {
  if (await selectMovie(id, movieAtPickerOpen)) picker.value = false
}
function showUpload() {
  picker.value = false
  uploading.value = true
  pickError.value = ''
}
function uploaded(item) {
  emit('updated-movie',item)
  uploadSelection = selectMovie(item.id,movieAtUpload)
}
async function finishUpload() {
  const selection = uploadSelection
  const selected = await selection
  if (selection !== uploadSelection) return
  if (selected) uploading.value = false
}
const player = ref(null)
const screen = ref(null)
const expanded = ref(false)
const duration = ref(0)
const elapsed = ref(0)
const draftTime = ref(null)
const playing = ref(false)
const connected = ref(false)
const blocked = ref(false)
const muted = ref(false)
const offset = ref(0)
const offsetInput = ref('0')
const viewerNames = ref(null)
const error = ref('')
const mediaError = ref('')
const sharing = ref(false)
function invitationOrigin(configured) {
  if (configured) {
    try {
      const url = new URL(configured)
      if (['https:', 'http:'].includes(url.protocol) && !url.username && !url.password) return url.origin
    } catch { /* Fall back to the current origin for an invalid setting. */ }
  }
  return location.origin
}
const invite = new URL('/#room/' + props.room.id, invitationOrigin(import.meta.env.VITE_PUBLIC_ORIGIN))
const localInvite = ['localhost', '127.0.0.1', '[::1]'].includes(invite.hostname)
const shareUrl = ref(invite.href)
const copied = ref(false)
const copyInput = ref(null)
let source, snapshot, receivedAt, copyTimer
let queue = Promise.resolve()
let disposed = false
const formattedOffset = computed(() => (offset.value > 0 ? '+' : '') + offset.value.toFixed(3).replace(/0+$/, '').replace(/\.$/, '') + ' s')
function clock(t) {
  const n = Math.floor(Number.isFinite(t) ? Math.max(0, t) : 0)
  const mmss = [Math.floor(n % 3600 / 60), n % 60].map(v => String(v).padStart(2,'0')).join(':')
  return n >= 3600 ? Math.floor(n / 3600) + ':' + mmss : mmss
}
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
function setOffset() {
  if (offsetInput.value === '' || !Number.isFinite(Number(offsetInput.value))) return
  command('offset', Number(offsetInput.value))
}
async function fullScreen() {
  if (document.fullscreenElement) return document.exitFullscreen()
  if (expanded.value) {
    expanded.value = false
    return
  }
  if (screen.value.requestFullscreen) {
    try {
      await screen.value.requestFullscreen()
      return
    } catch { /* Some mobile browsers only allow native video fullscreen. */ }
  }
  // Keep the room controls available when element fullscreen is unsupported.
  expanded.value = true
}
function keydown(e) {
  if (e.key === 'Escape') expanded.value = false
}
async function copyLink() {
  copied.value = false
  copyInput.value?.select()
  try {
    if (navigator.clipboard?.writeText) await navigator.clipboard.writeText(shareUrl.value)
    else if (!document.execCommand('copy')) throw new Error()
    copied.value = true
    clearTimeout(copyTimer)
    copyTimer = setTimeout(() => copied.value = false, 2200)
  } catch { error.value = '请选中并手动复制放映链接。' }
}
onMounted(async () => {
  window.addEventListener('keydown', keydown)
  source = new EventSource(base + '/events')
  source.addEventListener('deleted', () => {
    source.close()
    player.value?.pause()
    emit('deleted')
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
      subtitleFailed.value = blocked.value = false
      if (picker.value) {
        movieAtPickerOpen = next.movie?.id || ''
        if (!picking.value) pickError.value = '房间已换片，请核对后再放映。'
      }
    }
    movie.value = next.movie
    snapshot = next
    receivedAt = performance.now()
    connected.value = true
    playing.value = next.playing
    viewerNames.value = next.viewerNames
    if (offset.value !== next.offset) {
      offset.value = next.offset
      offsetInput.value = String(next.offset)
    }
    align(!wasConnected || jumped)
  }
  source.onerror = () => {
    if (source.readyState === EventSource.CLOSED) {
      apiFetch(base).then(response => { if (!disposed && response.status === 404) emit('deleted') }).catch(() => {})
    } else checkSession().catch(() => {})
    connected.value = false
    player.value?.pause()
    draftTime.value = null
  }
  if (localInvite) {
    try {
      const hosts = await (await apiFetch('/api/connection')).json()
      if (hosts.length) {
        const url = new URL(invite)
        url.hostname = hosts[0]
        shareUrl.value = url.href
      }
    } catch { /* The current URL remains available. */ }
  }
})
onBeforeUnmount(() => {
  disposed = true
  source?.close()
  clearTimeout(copyTimer)
  window.removeEventListener('keydown', keydown)
})
</script>

<template>
  <a class="back-link" href="#rooms"><ArrowLeft :size="15"/>放映室大厅</a>
  <div class="room-heading page-heading">
    <div class="room-heading-copy"><h1>{{ room.name }}</h1>
      <div class="room-subline"><RoomViewers role="status" :names="connected ? viewerNames : null" :username="username"/>
        <span v-if="movie" :title="movie.videoName">当前影片 · {{ filmTitle(movie.videoName) }}</span>
      </div>
    </div>
    <div class="form-actions"><button v-if="movie" class="secondary" aria-haspopup="dialog" @click="openPicker"><Clapperboard :size="16"/>更换影片</button>
    <button class="primary" :aria-expanded="sharing" @click="sharing = !sharing"><Link2 :size="16"/>邀请同看</button></div>
  </div>
  <div v-if="sharing" class="share panel"><label for="share-url">{{ localInvite ? '异地邀请请先用双方都能访问的网址打开放映室。' : '把房间链接发给朋友，一起同步观看。' }}</label>
    <div><input id="share-url" ref="copyInput" :value="shareUrl" readonly @focus="$event.target.select()"><button class="secondary" @click="copyLink"><component :is="copied ? Check : Copy" :size="15"/>{{ copied ? '已复制' : '复制链接' }}</button></div>
  </div>
  <MoviePicker v-if="picker" in-room :movies="movies" :selected-id="movie?.id || ''" :loading="loadingMovies" :library-error="libraryError" :busy="picking" :action-error="pickError"
    @retry="emit('refresh-library')" @dismiss="picker = false" @upload="showUpload" @choose="confirmMovie"/>
  <p v-if="pickError && !picker" class="error" role="alert">{{ pickError }}</p>
  <section v-show="uploading" class="picker-wrap">
    <button type="button" class="secondary" @click="uploading = false">收起上传</button>
    <MovieUpload @start="startUpload" @uploaded="uploaded" @subtitled="emit('updated-movie', $event)" @complete="finishUpload"/>
  </section>
  <div class="room-layout">
    <section v-if="movie" ref="screen" class="screen" :class="{ expanded }">
      <div class="screen-image">
        <video :key="movie.id" ref="player" :muted="muted" :src="movieBase + '/video'" playsinline preload="auto" disablepictureinpicture
          @loadedmetadata="metadata" @canplay="align()" @timeupdate="elapsed = $event.target.currentTime"
          @ended="command('ended', duration)" @error="mediaError = '无法读取影片，请确认此浏览器支持影片的编码。'">
          <VttTrack v-if="showSubtitles && movie.subtitleName && !overlayKind" :src="movieBase + '/subtitles'" :srt="/\.srt$/i.test(movie.subtitleName)" :offset="offset" @error="subtitleFailed = true"/>
        </video>
        <SubtitleOverlay v-if="showSubtitles && overlayKind && player && duration" :key="movie.id" :video="player" :base="movieBase" :kind="overlayKind" :offset="offset" @error="subtitleFailed = true"/>
        <p v-if="mediaError" class="screen-message">{{ mediaError }}</p>
        <button v-else type="button" class="screen-toggle" :disabled="!connected || !duration" @click="toggle"
          :aria-label="blocked ? '加入同步播放' : playing ? '暂停影片' : '播放影片'">
          <span v-if="blocked || !playing" class="big-play" aria-hidden="true">
            <Play :size="24" fill="currentColor"/><span v-if="blocked">加入同步播放</span>
          </span>
        </button>
      </div>
      <div class="controls">
        <button :disabled="!connected || !duration || !!mediaError" @click="toggle" :aria-label="blocked ? '加入同步播放' : playing ? '暂停' : '播放'"><component :is="playing && !blocked ? Pause : Play" :size="19"/></button>
        <span class="elapsed">{{ clock(draftTime ?? elapsed) }}</span>
        <input type="range" class="seek" aria-label="播放进度" min="0" :max="duration || 1" step="0.01" :disabled="!connected || !duration" :value="draftTime ?? elapsed"
          @input="draftTime = Number($event.target.value)" @change="seek" @pointercancel="draftTime = null">
        <span class="elapsed">{{ clock(duration) }}</span>
        <button @click="player.muted = !muted; muted = player.muted" :aria-label="muted ? '取消静音' : '静音'"><component :is="muted ? VolumeX : Volume2" :size="19"/></button>
        <button @click="fullScreen" :aria-label="expanded ? '退出全屏' : '全屏'"><Maximize :size="18"/></button>
      </div>
    </section>
    <section v-else class="screen empty-screen"><MonitorPlay :size="38" aria-hidden="true"/><h2>房间尚未选片</h2><button class="secondary" aria-haspopup="dialog" @click="openPicker">选择影片</button></section>
    <aside class="room-sidebar">
    <VoiceChat :base="base" :player="player"/>
    <section v-if="movie" class="panel sync-panel">
      <div class="panel-heading"><h2><Captions :size="20"/>{{ movie.subtitleName ? '字幕校准' : '补传字幕' }}</h2></div>
      <SubtitleForm v-if="!movie.subtitleName" :key="movie.id" :movie-id="movie.id" @added="emit('updated-movie', $event)"/>
      <template v-else>
        <label class="subtitle-switch"><input type="checkbox" v-model="showSubtitles" @change="subtitleFailed = false">本机显示字幕</label>
        <p v-if="subtitleFailed" class="error" role="status">字幕加载失败，可关闭再开启字幕重试。</p>
        <p class="offset-value">{{ formattedOffset }}</p>
        <p class="offset-note">{{ offset > 0 ? '字幕延后显示' : offset < 0 ? '字幕提前显示' : '使用字幕原始时间轴' }}</p>
        <div class="shift-buttons">
          <button class="secondary" :disabled="!connected" @click="command('shift', -0.5)"><Minus :size="15"/>提前 0.5 秒</button>
          <button class="secondary" :disabled="!connected" @click="command('shift', 0.5)"><Plus :size="15"/>延后 0.5 秒</button>
        </div>
        <details class="calibration-details"><summary>精确校准</summary>
        <form class="exact-offset" @submit.prevent="setOffset">
          <label for="offset">指定偏移（秒）</label><div><input id="offset" type="number" step="0.001" v-model="offsetInput" required :disabled="!connected"><button class="secondary" :disabled="!connected">应用</button></div>
        </form>
        <button class="reset" :disabled="!connected || offset === 0" @click="command('offset', 0)"><RotateCcw :size="14"/>恢复原始时间轴</button>
        </details>
        <small class="sync-note">偏移调整会同步给房间里的所有人。</small>
      </template>
    </section>
    </aside>
  </div>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
</template>
