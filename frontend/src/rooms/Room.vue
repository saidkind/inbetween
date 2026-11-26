<script setup>
import MoviePicker from '../library/MoviePicker.vue'
import { apiFetch } from '../shared/session.js'
import { ref, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import { MonitorPlay, Play, Pause, Volume2, VolumeX, Maximize, Link2, Check, Copy, ArrowLeft, Clapperboard } from 'lucide-vue-next'

import { filmTitle } from '../library/filmTitle.js'
import SubtitleOverlay from '../subtitles/SubtitleOverlay.vue'
import VttTrack from '../subtitles/VttTrack.vue'
import { useSubtitleSize } from '../subtitles/useSubtitleSize.js'
import MovieUpload from '../library/MovieUpload.vue'
import RoomSubtitles from './RoomSubtitles.vue'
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
  if (fullscreen.value && playing.value && !blocked.value && !mediaError.value) {
    idleTimer = setTimeout(() => { controlsIdle.value = true }, 3000)
  }
}
function syncFullscreen() {
  elementFullscreen.value = document.fullscreenElement === screen.value
  controlsActivity()
}
watch([fullscreen, playing, blocked], controlsActivity)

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
  if (e.key === 'Escape') expanded.value = false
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
    <section v-if="movie" ref="screen" class="screen" :class="{ expanded, 'controls-idle': fullscreen && controlsIdle }"
      @pointermove="controlsActivity" @pointerdown="controlsActivity" @touchstart.passive="controlsActivity">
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
        <button @click="fullScreen" :aria-label="expanded ? '退出全屏' : '全屏'"><Maximize :size="18"/></button>
      </div>
    </section>
    <section v-else class="screen empty-screen"><MonitorPlay :size="38" aria-hidden="true"/><h2>房间尚未选择电影</h2><button class="secondary" aria-haspopup="dialog" @click="openPicker">选择影片</button></section>
    <aside class="room-sidebar">
    <VoiceChat :base="base" :player="player"/>
    <RoomSubtitles v-if="movie" v-model="showSubtitles" v-model:size="subtitleSize" :movie="movie" :connected="connected" :offset="offset"
      :subtitle-failed="subtitleFailed" @clear-error="subtitleFailed = false" @command="command" @updated="emit('updated-movie', $event)"/>
    </aside>
  </div>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
</template>
