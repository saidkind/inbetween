<script setup>
import MoviePicker from '../library/MoviePicker.vue'
import { apiFetch } from '../shared/session.js'
import { ref, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import { MonitorPlay, Play, Pause, Volume2, VolumeX, Maximize, Maximize2, PictureInPicture2, MessageSquare, Link2, Check, Copy, ArrowLeft, Clapperboard } from 'lucide-vue-next'

import { filmTitle } from '../library/filmTitle.js'
import SubtitleOverlay from '../subtitles/SubtitleOverlay.vue'
import VttTrack from '../subtitles/VttTrack.vue'
import { useSubtitleSize } from '../subtitles/useSubtitleSize.js'
import MovieUpload from '../library/MovieUpload.vue'
import RoomSubtitles from './RoomSubtitles.vue'
import RoomChat from './RoomChat.vue'
import { useRoomChat } from './useRoomChat.js'
import { useRoomPlayback } from './useRoomPlayback.js'
import { useRoomInvite } from './useRoomInvite.js'
import VoiceChat from '../voice/VoiceChat.vue'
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
  } catch (e) { pickError.value = e.message || '选择电影失败，请重试。'; return false }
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
  if (item.status === 'processing') return
  uploadSelection = selectMovie(item.id,movieAtUpload)
}
async function finishUpload() {
  const selection = uploadSelection
  const selected = await selection
  if (selection !== uploadSelection) return
  if (selected) uploading.value = false
}

const { player, duration, elapsed, draftTime, playing, connected, blocked, offset, viewerNames,
  error, mediaError, command, align, metadata, toggle, seek } = useRoomPlayback(base, movie, {
  onDeleted: () => emit('deleted'),
  onMovieChange(nextMovie) {
    subtitleFailed.value = false
    if (picker.value) {
      movieAtPickerOpen = nextMovie?.id || ''
      if (!picking.value) pickError.value = '房间里的电影已更换，请核对后再放映。'
    }
  },
})
const { sharing, localInvite, shareUrl, copied, copyInput, copyLink } =
  useRoomInvite(props.room.id, message => { error.value = message })
const { size: subtitleSize } = useSubtitleSize(player)
const screen = ref(null)
const expanded = ref(false)
const muted = ref(false)
// In fullscreen the controls float over the picture and step aside while the
// film plays undisturbed.
const elementFullscreen = ref(false)
const controlsIdle = ref(false)
let idleTimer = null
const fullscreen = computed(() => expanded.value || elementFullscreen.value)

function controlsActivity() {
  controlsIdle.value = false
  clearTimeout(idleTimer)
  if (fullscreen.value && playing.value && !blocked.value && !mediaError.value && !chatOpen.value) {
    idleTimer = setTimeout(() => { controlsIdle.value = true }, 3000)
  }
}
function syncFullscreen() {
  elementFullscreen.value = document.fullscreenElement === screen.value
  controlsActivity()
}
watch([fullscreen, playing, blocked], controlsActivity)

// Chat lives in the sidebar and, in fullscreen, as a panel inside the player so
// it stays reachable without leaving the film.
const chatOpen = ref(false)
const { messages: chatMessages, unread: chatUnread, sending: chatSending, error: chatError,
  closed: chatClosed, send: sendChat, markRead: markChatRead } =
  useRoomChat(base, props.room.id, () => !fullscreen.value || chatOpen.value)
function toggleChat() {
  chatOpen.value = !chatOpen.value
  if (chatOpen.value) markChatRead()
  controlsActivity()
}
watch(fullscreen, value => { if (!value) chatOpen.value = false })

// A fullscreen viewer with the panel closed would otherwise miss new messages
// until the controls come back, so the newest one surfaces as a small notice.
const chatToast = ref(null)
let toastTimer = null
function hideToast() {
  chatToast.value = null
  clearTimeout(toastTimer)
}
function openChatFromToast() {
  chatOpen.value = true
  markChatRead()
  hideToast()
}
watch(() => chatMessages.value.length, length => {
  if (!fullscreen.value || chatOpen.value) return
  const latest = chatMessages.value[length - 1]
  if (!latest) return
  clearTimeout(toastTimer)
  chatToast.value = chatToast.value
    ? { username: latest.username, body: latest.body, count: chatToast.value.count + 1 }
    : { username: latest.username, body: latest.body, count: 1 }
  toastTimer = setTimeout(hideToast, 5000)
})
watch([fullscreen, chatOpen], () => {
  if (!fullscreen.value || chatOpen.value) hideToast()
})

// Floating window: the same player, shrunk into a corner above the page, so the
// room can be left while the film keeps playing.
const FLOAT_KEY = 'inbetween.room.float'
const floating = ref(false)
const floatPosition = ref(readFloatPosition())
const floatDragging = ref(false)

function readFloatPosition() {
  try {
    const saved = JSON.parse(localStorage.getItem(FLOAT_KEY) || 'null')
    if (saved && Number.isFinite(saved.x) && Number.isFinite(saved.y)) return { x: saved.x, y: saved.y }
  } catch { /* Storage is optional. */ }
  return null
}
function floatWidth() {
  return Math.min(380, Math.max(220, Math.round(window.innerWidth * 0.46)))
}
function floatHeight() {
  return Math.round(floatWidth() * 9 / 16) + 96
}
function clampFloat(x, y) {
  return {
    x: Math.min(Math.max(0, x), Math.max(0, window.innerWidth - floatWidth())),
    y: Math.min(Math.max(0, y), Math.max(0, window.innerHeight - floatHeight())),
  }
}
function defaultFloatPosition() {
  return clampFloat(window.innerWidth - floatWidth() - 16, window.innerHeight - floatHeight() - 16)
}
const floatStyle = computed(() => {
  if (!floating.value) return null
  const p = floatPosition.value || defaultFloatPosition()
  return { left: p.x + 'px', top: p.y + 'px', width: floatWidth() + 'px' }
})
function toggleFloating() {
  floating.value = !floating.value
  if (floating.value) {
    if (document.fullscreenElement) document.exitFullscreen()
    expanded.value = false
    const p = floatPosition.value || defaultFloatPosition()
    floatPosition.value = clampFloat(p.x, p.y)
  } else {
    try { localStorage.setItem(FLOAT_KEY, JSON.stringify(floatPosition.value)) } catch { /* Storage is optional. */ }
  }
  controlsActivity()
}
function startFloatDrag(e) {
  if (!floating.value) return
  const start = floatPosition.value || defaultFloatPosition()
  const originX = e.clientX
  const originY = e.clientY
  floatDragging.value = true
  function move(event) {
    floatPosition.value = clampFloat(start.x + event.clientX - originX, start.y + event.clientY - originY)
  }
  function finish() {
    window.removeEventListener('pointermove', move)
    window.removeEventListener('pointerup', finish)
    floatDragging.value = false
    try { localStorage.setItem(FLOAT_KEY, JSON.stringify(floatPosition.value)) } catch { /* Storage is optional. */ }
  }
  window.addEventListener('pointermove', move)
  window.addEventListener('pointerup', finish)
  e.preventDefault()
}
function keepFloatOnScreen() {
  if (floating.value && floatPosition.value) {
    floatPosition.value = clampFloat(floatPosition.value.x, floatPosition.value.y)
  }
}

function clock(t) {
  const n = Math.floor(Number.isFinite(t) ? Math.max(0, t) : 0)
  const mmss = [Math.floor(n % 3600 / 60), n % 60].map(v => String(v).padStart(2,'0')).join(':')
  return n >= 3600 ? Math.floor(n / 3600) + ':' + mmss : mmss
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
  if (e.key === 'Escape') {
    if (fullscreen.value && chatOpen.value) {
      chatOpen.value = false
    } else {
      expanded.value = false
      floating.value = false
    }
  }
  controlsActivity()
}
onMounted(() => {
  window.addEventListener('keydown', keydown)
  window.addEventListener('resize', keepFloatOnScreen)
  document.addEventListener('fullscreenchange', syncFullscreen)
})
onBeforeUnmount(() => {
  window.removeEventListener('keydown', keydown)
  window.removeEventListener('resize', keepFloatOnScreen)
  document.removeEventListener('fullscreenchange', syncFullscreen)
  clearTimeout(idleTimer)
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
    <section v-if="movie" ref="screen" class="screen" :class="{ expanded, floating, 'controls-idle': fullscreen && controlsIdle }" :style="floatStyle"
      @pointermove="controlsActivity" @pointerdown="controlsActivity" @touchstart.passive="controlsActivity">
      <div v-if="floating" class="float-bar" @pointerdown="startFloatDrag">
        <span class="float-grip" aria-hidden="true"></span>
        <strong>{{ filmTitle(movie.videoName) }}</strong>
        <button type="button" aria-label="退出悬浮窗" @click="toggleFloating"><Maximize2 :size="14" aria-hidden="true"/></button>
      </div>
      <div class="screen-image">
        <video :key="movie.id" ref="player" :muted="muted" :src="movieBase + '/video'" playsinline preload="auto" disablepictureinpicture
          @loadedmetadata="metadata" @canplay="align()" @timeupdate="elapsed = $event.target.currentTime"
          @ended="command('ended', duration)" @error="mediaError = '无法读取影片，请确认此浏览器支持影片的编码。'">
          <VttTrack v-if="showSubtitles && movie.subtitleName && !overlayKind" :src="movieBase + '/subtitles'" :srt="/\.srt$/i.test(movie.subtitleName)" :offset="offset" @error="subtitleFailed = true"/>
        </video>
        <SubtitleOverlay v-if="showSubtitles && overlayKind && player && duration" :key="movie.id" :video="player" :base="movieBase" :kind="overlayKind" :offset="offset" :scale="subtitleSize / 100" @error="subtitleFailed = true"/>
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
        <button v-if="fullscreen" @click="toggleChat" :aria-label="chatOpen ? '收起聊天' : '聊天'">
          <MessageSquare :size="18"/><span v-if="chatUnread" class="chat-badge" aria-hidden="true">{{ chatUnread }}</span>
        </button>
        <button @click="toggleFloating" :aria-label="floating ? '退出悬浮窗' : '悬浮窗'"><component :is="floating ? Maximize2 : PictureInPicture2" :size="18"/></button>
        <button @click="fullScreen" :aria-label="expanded ? '退出全屏' : '全屏'"><Maximize :size="18"/></button>
      </div>
      <RoomChat v-if="fullscreen && chatOpen" overlay :messages="chatMessages" :sending="chatSending" :error="chatError"
        :closed="chatClosed" :username="username" @send="sendChat" @seen="markChatRead" @close="chatOpen = false"/>
      <button v-if="fullscreen && chatToast" type="button" class="chat-toast" @click="openChatFromToast">
        <strong>{{ chatToast.username }}</strong>
        <span>{{ chatToast.body }}</span>
        <em v-if="chatToast.count > 1">+{{ chatToast.count - 1 }}</em>
        <span class="chat-toast-hint">点开聊天</span>
      </button>
    </section>
    <section v-if="movie && floating" class="screen empty-screen float-slot">
      <PictureInPicture2 :size="30" aria-hidden="true"/>
      <h2>正在悬浮窗播放</h2>
      <button class="secondary" @click="toggleFloating">恢复播放器</button>
    </section>
    <section v-if="!movie" class="screen empty-screen"><MonitorPlay :size="38" aria-hidden="true"/><h2>房间尚未选择电影</h2><button class="secondary" aria-haspopup="dialog" @click="openPicker">选择影片</button></section>
    <aside class="room-sidebar">
    <VoiceChat :base="base" :player="player"/>
    <RoomChat :messages="chatMessages" :sending="chatSending" :error="chatError" :closed="chatClosed"
      :username="username" @send="sendChat" @seen="markChatRead"/>
    <RoomSubtitles v-if="movie" v-model="showSubtitles" v-model:size="subtitleSize" :movie="movie" :connected="connected" :offset="offset"
      :subtitle-failed="subtitleFailed" @clear-error="subtitleFailed = false" @command="command" @updated="emit('updated-movie', $event)"/>
    </aside>
  </div>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
</template>
