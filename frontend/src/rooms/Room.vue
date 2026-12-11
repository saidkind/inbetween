<script setup>
import MoviePicker from '../library/MoviePicker.vue'
import { apiFetch } from '../shared/session.js'
import { ref, reactive, computed, nextTick, watch, onMounted, onBeforeUnmount } from 'vue'
import { MonitorPlay, Captions, Play, Pause, Volume2, VolumeX, Maximize, Maximize2, PictureInPicture2, MessageSquare, Link2, Check, Copy, ArrowLeft, Clapperboard } from 'lucide-vue-next'

import { filmTitle } from '../library/filmTitle.js'
import SubtitleOverlay from '../subtitles/SubtitleOverlay.vue'
import VttTrack from '../subtitles/VttTrack.vue'
import { useSubtitleSize } from '../subtitles/useSubtitleSize.js'
import MovieUpload from '../library/MovieUpload.vue'
import { subtitleTracks } from '../subtitles/subtitleTracks.js'
import RoomSubtitles from './RoomSubtitles.vue'
import RoomChat from './RoomChat.vue'
import ChatDanmaku from './ChatDanmaku.vue'
import { useRoomChat } from './useRoomChat.js'
import { useFloatingPlayer } from './useFloatingPlayer.js'
import { useDocumentPip } from './useDocumentPip.js'
import { useRoomPlayback } from './useRoomPlayback.js'
import { useRoomInvite } from './useRoomInvite.js'
import VoiceChat from '../voice/VoiceChat.vue'
import RoomViewers from './RoomViewers.vue'

const props = defineProps({ room: {type:Object,required:true}, movies: {type:Array,required:true}, loadingMovies: Boolean, libraryError: String, username: {type:String,required:true}, canManage: Boolean })
const emit = defineEmits(['updated-movie','refresh-library','deleted'])
const movie = ref(props.room.movie)
const movieBase = computed(() => movie.value ? '/api/movies/' + movie.value.id : '')
const tracks = computed(() => subtitleTracks(movie.value))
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

const { player, duration, elapsed, draftTime, playing, connected, blocked, offset, subtitleId, viewerNames,
  error, mediaError, mediaRoute, directOrigin, inspectDirect, command, align, metadata, toggle, seek } = useRoomPlayback(base, movie, movieBase, {
  initialSubtitleId: props.room.subtitleId,
  onDeleted: () => emit('deleted'),
  onMovieChange(nextMovie) {
    subtitleFailed.value = false
    if (picker.value) {
      movieAtPickerOpen = nextMovie?.id || ''
      if (!picking.value) pickError.value = '房间里的电影已更换，请核对后再放映。'
    }
  },
})
const track = computed(() => tracks.value.find(t => t.id === subtitleId.value) || tracks.value[0])
const trackURL = computed(() => track.value ? movieBase.value + '/subtitles/' + track.value.id : '')
watch(trackURL, () => { subtitleFailed.value = false })
const { sharing, localInvite, shareUrl, copied, copyInput, copyLink } =
  useRoomInvite(props.room.id, message => { error.value = message })
const { size: subtitleSize } = useSubtitleSize(player)
const routeLabels = {
  checking: { label: '检测线路…', detail: '正在检查本机到影片服务器的 IPv6 连接' },
  direct: { label: 'IPv6 直连', detail: '影片通过 IPv6 直接加载' },
  server: { label: '服务器', detail: '影片通过当前放映室入口加载' },
  fallback: { label: '服务器', detail: 'IPv6 直连不可用，影片已切回当前放映室入口' },
}
const screen = ref(null)
const playerMode = ref('inline')
const floating = computed(() => playerMode.value === 'floating')
const fullscreen = computed(() => ['native', 'expanded'].includes(playerMode.value))
const muted = ref(false)
// In fullscreen the controls float over the picture and step aside while the
// film plays undisturbed.
const chatOpen = ref(false)
const chatPanel = ref(null)
const chatButton = ref(null)
const controls = ref(null)
const controlsIdle = ref(false)
let idleTimer = null

function controlsActivity() {
  controlsIdle.value = false
  clearTimeout(idleTimer)
  if (fullscreen.value && playing.value && !blocked.value && !mediaError.value && !chatOpen.value) {
    idleTimer = setTimeout(() => {
      controlsIdle.value = !controls.value?.querySelector(':focus-visible')
    }, 3000)
  }
}
function syncFullscreen() {
  if (screen.value && document.fullscreenElement === screen.value) playerMode.value = 'native'
  else if (playerMode.value === 'native') playerMode.value = 'inline'
  controlsActivity()
}
watch([fullscreen, playing, blocked, chatOpen, mediaError], controlsActivity)

const danmaku = ref(null)
const chat = reactive(useRoomChat(base, props.username, message => danmaku.value?.enqueue(message)))

async function openChat() {
  chatOpen.value = true
  await nextTick()
  chatPanel.value?.focusClose()
}
function closeChat() {
  chatOpen.value = false
  chatButton.value?.focus({ preventScroll: true })
}
watch(fullscreen, value => {
  if (!value) chatOpen.value = false
})
watch(screen, el => { if (!el) playerMode.value = 'inline' })

const { style: floatStyle, placement, minWidth, cornerLimit, startGesture, resizeWithKey } = useFloatingPlayer(screen, floating)
const { supported: supportsPip, body: pipBody, opening: openingPip, open: openPip, close: closePip } = useDocumentPip(screen)
const pipFallback = ref(false)
const floatLabel = computed(() => pipBody.value ? '退出画中画' : floating.value ? '退出悬浮窗' : supportsPip ? '浏览器画中画' : '网页悬浮窗')

async function toggleFloating() {
  if (pipBody.value) {
    closePip()
  } else if (floating.value) {
    playerMode.value = 'inline'
  } else {
    if (document.fullscreenElement) {
      try { await document.exitFullscreen() } catch { return }
    }
    if (!screen.value) return
    playerMode.value = 'inline'
    pipFallback.value = false
    if (supportsPip) {
      try {
        await openPip()
        return
      } catch {
        if (!screen.value) return
        pipFallback.value = true
      }
    }
    playerMode.value = 'floating'
  }
  controlsActivity()
}
function clock(t) {
  const n = Math.floor(Number.isFinite(t) ? Math.max(0, t) : 0)
  const mmss = [Math.floor(n % 3600 / 60), n % 60].map(v => String(v).padStart(2,'0')).join(':')
  return n >= 3600 ? Math.floor(n / 3600) + ':' + mmss : mmss
}

async function fullScreen() {
  if (document.fullscreenElement) {
    try { await document.exitFullscreen() } catch { /* Keep the current mode. */ }
    return
  }
  if (fullscreen.value) {
    playerMode.value = 'inline'
    return
  }
  playerMode.value = 'inline'
  if (screen.value.requestFullscreen) {
    try {
      await screen.value.requestFullscreen()
      return
    } catch { /* Some mobile browsers only allow native video fullscreen. */ }
  }
  // Keep the room controls available when element fullscreen is unsupported.
  playerMode.value = 'expanded'
}
function keydown(e) {
  if (e.key === 'Escape') {
    if (fullscreen.value && chatOpen.value) closeChat()
    else if (playerMode.value !== 'native') playerMode.value = 'inline'
  }
  controlsActivity()
}
onMounted(() => {
  window.addEventListener('keydown', keydown)
  document.addEventListener('fullscreenchange', syncFullscreen)
})
onBeforeUnmount(() => {
  window.removeEventListener('keydown', keydown)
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
        <a v-if="movie && mediaRoute === 'fallback' && directOrigin" :href="directOrigin" target="_blank" rel="noopener noreferrer"
          @click="inspectDirect" title="在新标签页检查直连地址，返回房间后会自动重试。">检查直连 ↗</a>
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
    <Teleport :to="pipBody || 'body'" :disabled="!pipBody">
    <section v-if="movie" ref="screen" class="screen" :class="{ expanded: playerMode === 'expanded', floating, 'with-chat': fullscreen && chatOpen, 'controls-idle': fullscreen && controlsIdle }" :style="floatStyle"
      @pointermove="controlsActivity" @pointerdown="controlsActivity" @touchstart.passive="controlsActivity">
      <div v-if="floating" class="float-bar" @pointerdown="startGesture($event)">
        <strong>{{ filmTitle(movie.videoName) }}</strong>
        <button type="button" aria-label="退出悬浮窗" @pointerdown.stop @click="toggleFloating"><Maximize2 :size="14" aria-hidden="true"/></button>
      </div>
      <template v-if="floating">
        <span v-for="corner in ['nw', 'se']" :key="corner" class="float-resize" :class="'float-resize-' + corner"
          role="slider" tabindex="0" :aria-label="corner === 'nw' ? '调整悬浮窗大小（左上角）' : '调整悬浮窗大小（右下角）'"
          :aria-valuemin="minWidth" :aria-valuemax="cornerLimit(corner)" :aria-valuenow="placement.width" :aria-valuetext="placement.width + ' 像素宽'"
          title="拖动调整大小，方向键微调" @pointerdown="startGesture($event, corner)" @keydown="resizeWithKey($event, corner)"></span>
      </template>
      <div class="screen-image">
        <video :key="movie.id" ref="player" :muted="muted" crossorigin="anonymous" playsinline preload="auto" disablepictureinpicture
          @loadedmetadata="metadata" @canplay="align()" @timeupdate="elapsed = $event.target.currentTime"
          @ended="command('ended', duration)">
          <VttTrack v-if="showSubtitles && track?.kind === 'vtt'" :key="trackURL" :src="trackURL" :label="track.name" :srt="/\.srt$/i.test(track.name)" :offset="offset" @error="subtitleFailed = true"/>
        </video>
        <SubtitleOverlay v-if="showSubtitles && track && track.kind !== 'vtt' && player && duration" :key="trackURL" :video="player" :src="trackURL" :kind="track.kind" :offset="offset" :scale="subtitleSize / 100" @error="subtitleFailed = true"/>
        <p v-if="mediaError" class="screen-message">{{ mediaError }}</p>
        <button v-else type="button" class="screen-toggle" :disabled="!connected || !duration" @click="toggle"
          :aria-label="blocked ? '加入同步播放' : playing ? '暂停影片' : '播放影片'">
          <span v-if="blocked || !playing" class="big-play" aria-hidden="true">
            <Play :size="24" fill="currentColor"/><span v-if="blocked">加入同步播放</span>
          </span>
        </button>
        <ChatDanmaku :key="movie.id" ref="danmaku" :messages="chat.messages"
          :interactive="fullscreen && !chatOpen" @open="openChat"/>
      </div>
      <div ref="controls" class="controls" @focusin="controlsActivity" @focusout="controlsActivity">
        <button :disabled="!connected || !duration || !!mediaError" @click="toggle" :aria-label="blocked ? '加入同步播放' : playing ? '暂停' : '播放'"><component :is="playing && !blocked ? Pause : Play" :size="19"/></button>
        <span class="elapsed">{{ clock(draftTime ?? elapsed) }}</span>
        <input type="range" class="seek" aria-label="播放进度" min="0" :max="duration || 1" step="0.01" :disabled="!connected || !duration" :value="draftTime ?? elapsed"
          @input="draftTime = Number($event.target.value)" @change="seek" @pointercancel="draftTime = null">
        <span class="elapsed">{{ clock(duration) }}</span>
        <span class="media-route" role="status" :data-route="mediaRoute" :title="routeLabels[mediaRoute].detail">{{ routeLabels[mediaRoute].label }}</span>
        <label v-if="tracks.length > 1 && (fullscreen || floating || pipBody)" class="player-subtitle-picker" title="选择房间字幕">
          <Captions :size="18" aria-hidden="true"/><select aria-label="选择房间字幕" :value="track.id" :disabled="!connected" @change="command('subtitle', $event.target.value)">
            <option v-for="item in tracks" :key="item.id" :value="item.id">{{ item.label }}</option>
          </select>
        </label>
        <button @click="player.muted = !muted; muted = player.muted" :aria-label="muted ? '取消静音' : '静音'"><component :is="muted ? VolumeX : Volume2" :size="19"/></button>
        <button v-if="fullscreen" ref="chatButton" :aria-expanded="chatOpen" aria-controls="room-chat" @click="chatOpen ? closeChat() : openChat()"
          :aria-label="chatOpen ? '收起聊天' : chat.unread.length ? '聊天，' + chat.unread.length + ' 条未读' : '聊天'">
          <MessageSquare :size="18"/><span v-if="chat.unread.length" class="chat-badge" aria-hidden="true">{{ chat.unread.length }}</span>
        </button>
        <button @click="toggleFloating" :disabled="openingPip" :aria-label="floatLabel" :title="floatLabel"><component :is="floating || pipBody ? Maximize2 : PictureInPicture2" :size="18"/></button>
        <button v-if="!pipBody" @click="fullScreen" :aria-label="fullscreen ? '退出全屏' : '全屏'"><Maximize :size="18"/></button>
      </div>
    </section>
    </Teleport>
    <section v-if="movie && (floating || pipBody)" class="screen empty-screen float-slot">
      <PictureInPicture2 :size="30" aria-hidden="true"/>
      <h2>{{ pipBody ? '已进入浏览器画中画' : '已进入网页悬浮窗' }}</h2>
      <p v-if="floating && pipFallback" role="status">浏览器未能打开画中画，已切换到网页悬浮窗。</p>
      <button class="secondary" @click="toggleFloating">恢复播放器</button>
    </section>
    <section v-if="!movie" class="screen empty-screen"><MonitorPlay :size="38" aria-hidden="true"/><h2>房间尚未选择电影</h2><button class="secondary" aria-haspopup="dialog" @click="openPicker">选择影片</button></section>
    <aside class="room-sidebar">
    <VoiceChat :base="base" :player="player"/>
    <Teleport :to="screen || 'body'" :disabled="!fullscreen">
      <RoomChat id="room-chat" ref="chatPanel" :chat="chat" :base="base" :username="username" :can-manage="canManage"
        :active="!fullscreen || chatOpen" :overlay="fullscreen" @close="closeChat"/>
    </Teleport>
    <RoomSubtitles v-if="movie" v-model="showSubtitles" v-model:size="subtitleSize" :movie="movie" :connected="connected" :offset="offset"
      :tracks="tracks" :selected-id="track?.id" :subtitle-failed="subtitleFailed" @clear-error="subtitleFailed = false" @command="command" @updated="emit('updated-movie', $event)"/>
    </aside>
  </div>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
</template>
