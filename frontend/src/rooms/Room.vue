<script setup>
import { evidence, incidentTitle, reason, eventId } from './incidentLabels.js'
import AudioPanel from './AudioPanel.vue'
import { audioName } from './audioTrack.js'
import QualityPanel from './QualityPanel.vue'
import { qualityName } from './movieQuality.js'
import MoviePicker from '../library/MoviePicker.vue'
import { apiFetch } from '../shared/session.js'
import { ref, reactive, computed, nextTick, watch, onMounted, onBeforeUnmount } from 'vue'
import { AudioLines, MonitorPlay, Play, Pause, Volume2, VolumeX, Maximize, Maximize2, PictureInPicture2, MessageSquare, Link2, Check, Copy, ArrowLeft, Clapperboard, TriangleAlert, RotateCw, RotateCcw, Keyboard, Activity, Captions, X } from 'lucide-vue-next'

import { filmTitle } from '../library/filmTitle.js'
import SubtitleOverlay from '../subtitles/SubtitleOverlay.vue'
import VttTrack from '../subtitles/VttTrack.vue'
import RecentSubtitles from '../subtitles/RecentSubtitles.vue'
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
import PlaybackTimeline from './PlaybackTimeline.vue'
import { clock } from './playbackClock.js'
import { bufferedAhead } from './playbackBuffer.js'
import { usePlayerControls } from './usePlayerControls.js'
import { useRoomInvite } from './useRoomInvite.js'
import VoiceChat from '../voice/VoiceChat.vue'
import WatchStatus from './WatchStatus.vue'
import WatchPrompt from './WatchPrompt.vue'
import RoomViewers from './RoomViewers.vue'

const props = defineProps({ room: {type:Object,required:true}, movies: {type:Array,required:true}, loadingMovies: Boolean, libraryError: String, username: {type:String,required:true}, canManage: Boolean })
const emit = defineEmits(['updated-movie','refresh-library','deleted'])
const movie = ref(props.room.movie)
const movieBase = computed(() => movie.value ? '/api/movies/' + movie.value.id : '')
const tracks = computed(() => subtitleTracks(movie.value))
const showSubtitles = ref(true)
const subtitleState = ref(null)
const subtitleVersion = ref(0)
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

const { observer, quality, qualityControls, audience, catchingUp, report, updateElapsed, player, duration, elapsed, buffer, draftTime, playing, connected, blocked, offset, resumeAt, subtitleId, audioId, viewerNames,
  streamSupported, streamEnabled, streamStatus, streamWarning, toggleStream, retryStream,
  error, mediaError, mediaRoute, directOrigin, inspectDirect, command, canPlay, metadata, toggle, seek } = useRoomPlayback(base, movie, movieBase, {
  initialAudioId: props.room.audioId, initialSubtitleId: props.room.subtitleId, username: props.username,
  onDeleted: () => emit('deleted'),
  onMovieChange(nextMovie) {
    if (picker.value) {
      movieAtPickerOpen = nextMovie?.id || ''
      if (!picking.value) pickError.value = '房间里的电影已更换，请核对后再放映。'
    }
  },
})
const track = computed(() => tracks.value.find(t => t.id === subtitleId.value) || tracks.value[0])
const trackURL = computed(() => track.value ? movieBase.value + '/subtitles/' + track.value.id : '')
const subtitleKey = computed(() => trackURL.value + ':' + subtitleVersion.value)
const vttTrack = ref(null)
const overlay = ref(null)
const recent = ref(null)
watch([subtitleKey, showSubtitles], () => { subtitleState.value = null }, { flush: 'sync' })
function subtitleError() {
  subtitleState.value = { phase: 'failed', reason: '请检查连接和字幕文件。' }
}
const subtitleMessage = computed(() => {
  const state = subtitleState.value
  if (!state) return ''
  if (state.phase === 'failed') return '字幕加载失败。' + state.reason
  if (state.phase === 'retrying') return '字幕加载中断。' + state.reason + '即将自动重试。'
  const label = state.attempt ? `SUP 字幕重试中（第 ${state.attempt} 次）` : '正在加载 SUP 字幕'
  return state.through != null ? label + ' · 已解析至 ' + clock(state.through) : label + '…'
})
const subtitleLoading = computed(() => subtitleState.value?.phase === 'loading')
const showSubtitleNotice = computed(() => {
  const state = subtitleState.value
  if (!state) return false
  return !subtitleLoading.value || state.through == null || state.through <= elapsed.value - offset.value
})

const { sharing, localInvite, shareUrl, copied, copyInput, copyLink } =
  useRoomInvite(props.room.id, message => { error.value = message })
const { size: subtitleSize } = useSubtitleSize(player)
const streamLabels = {
  off: '本机已关闭',
  preparing: '正在准备…',
  active: '本机已开启',
  fallback: '未生效 · 普通播放',
}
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
const audioOpen = ref(false)
const audioButton = ref(null)
const selectedAudio = computed(() => movie.value?.audioTracks?.find(t => t.id === audioId.value))
function closeAudio() {
  audioOpen.value = false
  audioButton.value?.focus({ preventScroll: true })
}
function chooseAudio(id) {
  closeAudio()
  if (audioId.value !== id) command('audio', id)
}
watch(audioId, (id, previous) => {
  if (previous && selectedAudio.value) hint('房间音轨已切换至 ' + audioName(selectedAudio.value) + ' · ' + id)
})
const qualityOpen = ref(false)
const watchOpen = ref(false)
const diagnostic = computed(() => observer.state.notice)
const showDiagnostic = computed(() => diagnostic.value && !recent.value && !waiting.value && !audioOpen.value && !qualityOpen.value &&
  !watchOpen.value && !infoOpen.value && !chatOpen.value && !mediaError.value &&
  ((!quality.issue && !streamWarning.value) || ['stall', 'offline', 'manual'].includes(diagnostic.value.kind)))
const diagnosticFocus = ref('')
async function openDiagnostic() {
  const id = eventId(diagnostic.value)
  observer.dismiss()
  diagnosticFocus.value = ''
  if (fullscreen.value) watchOpen.value = true
  await nextTick()
  diagnosticFocus.value = id
}
const waiting = computed(() => connected.value && !playing.value && !!audience.value?.phase)
const stalled = computed(() => audience.value?.people.find(p => p.stallSeconds >= 3))
const playLabel = computed(() => {
  if (blocked.value) return '加入同步播放'
  if (audience.value?.phase === 'ready') return audience.value.people.find(p => p.username === props.username)?.ready ? '取消准备' : '我准备好了'
  if (waiting.value) return '继续播放'
  return playing.value ? '暂停' : '播放'
})
const canResume = computed(() => !waiting.value && connected.value && resumeAt.value > 0 && resumeAt.value < duration.value - 0.05 && !mediaError.value)
const { supported: supportsPip, body: pipBody, opening: openingPip, open: openPip, close: closePip } = useDocumentPip(screen)
const { volume, muted, showDanmaku, infoOpen, notice, hint, setVolume, toggleMute, wheel, pictureDown, pictureClick, doubleClick, shortcut } =
  usePlayerControls({ player, playing, connected, duration, mediaError, toggle, seek, command,
    track, showSubtitles, toggleRecent, fullScreen, pipBody, controlsActivity })
// In fullscreen the controls float over the picture and step aside while the
// film plays undisturbed.
const chatOpen = ref(false)
const chatPanel = ref(null)
const chatButton = ref(null)
const controls = ref(null)
const controlsIdle = ref(false)
let idleTimer = null

const recentBlocked = computed(() => waiting.value || canResume.value || blocked.value || !!mediaError.value ||
  quality.changing || quality.returning || quality.stopped)
function toggleRecent() {
  if (recent.value) return closeRecent()
  if (!track.value) return hint('当前影片没有字幕')
  if (track.value.kind === 'pgs') return hint('图像字幕暂不支持文字回看')
  if (!showSubtitles.value) return hint('字幕已关闭，按 C 开启')
  if (subtitleState.value?.phase === 'failed') return hint('字幕加载失败，请重试字幕')
  const video = player.value
  if (recentBlocked.value || !video || video.seeking || video.readyState < 2) return hint('请等画面就绪后再回看')
  const source = track.value.kind === 'vtt' ? vttTrack.value : overlay.value
  const lines = source?.recent(video.currentTime)
  if (lines === undefined) return hint('正在准备字幕回看')
  if (lines === null) return hint('无法读取最近字幕')
  if (!lines.length) return hint('最近 20 秒没有可回看的字幕')
  qualityOpen.value = infoOpen.value = watchOpen.value = chatOpen.value = false
  notice.value = ''
  recent.value = lines
}
function closeRecent() {
  recent.value = null
}
watch([subtitleKey, showSubtitles, offset, player, pipBody, picker], closeRecent)
watch([recentBlocked, audioOpen, qualityOpen, infoOpen, watchOpen, chatOpen], flags => {
  if (flags.some(Boolean)) closeRecent()
})

function controlsActivity() {
  controlsIdle.value = false
  clearTimeout(idleTimer)
  if (fullscreen.value && playing.value && !blocked.value && !mediaError.value && !chatOpen.value && !infoOpen.value && !watchOpen.value && !audioOpen.value && !qualityOpen.value && !recent.value) {
    idleTimer = setTimeout(() => {
      controlsIdle.value = !controls.value?.querySelector(':focus-visible, .seek-preview')
    }, 3000)
  }
}
function syncFullscreen() {
  if (screen.value && document.fullscreenElement === screen.value) playerMode.value = 'native'
  else if (playerMode.value === 'native') playerMode.value = 'inline'
  controlsActivity()
}
watch([fullscreen, playing, blocked, chatOpen, infoOpen, watchOpen, qualityOpen, audioOpen, recent, mediaError], controlsActivity)

watch(audioOpen, open => {
  if (open) qualityOpen.value = watchOpen.value = chatOpen.value = infoOpen.value = false
})
watch([qualityOpen, watchOpen, chatOpen, infoOpen, recent, picker], flags => {
  if (flags.some(Boolean)) audioOpen.value = false
})
watch(qualityOpen, open => {
  if (open) watchOpen.value = chatOpen.value = infoOpen.value = false
})
watch(movieBase, () => { audioOpen.value = qualityOpen.value = false })
watch(watchOpen, open => {
  if (open) qualityOpen.value = false
  if (open) chatOpen.value = infoOpen.value = false
})
watch(infoOpen, open => { if (open) qualityOpen.value = watchOpen.value = false })
const danmaku = ref(null)
const chat = reactive(useRoomChat(base, props.username, message => danmaku.value?.enqueue(message)))

async function openChat() {
  qualityOpen.value = infoOpen.value = watchOpen.value = false
  chatOpen.value = true
  await nextTick()
  chatPanel.value?.focusClose()
}
function closeChat() {
  chatOpen.value = false
  chatButton.value?.focus({ preventScroll: true })
}
watch(fullscreen, value => {
  if (!value) {
    closeRecent()
    chatOpen.value = watchOpen.value = false
  }
})
watch(screen, el => { if (!el) playerMode.value = 'inline' })

const { style: floatStyle, placement, minWidth, cornerLimit, startGesture, resizeWithKey } = useFloatingPlayer(screen, floating)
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
  if (e.defaultPrevented || e.isComposing || picker.value || document.querySelector('dialog[open], .account-menu[open]')) return
  controlsActivity()
  if (e.key === 'Escape') {
    if (recent.value) closeRecent()
    else if (audioOpen.value) closeAudio()
    else if (qualityOpen.value) qualityOpen.value = false
    else if (watchOpen.value) watchOpen.value = false
    else if (infoOpen.value) infoOpen.value = false
    else if (fullscreen.value && chatOpen.value) closeChat()
    else if (fullscreen.value) fullScreen()
    else if (floating.value) playerMode.value = 'inline'
    else return
    e.preventDefault()
    return
  }
  if (!audioOpen.value && !qualityOpen.value) shortcut(e)
}
watch(pipBody, (body, _, cleanup) => {
  if (!body) return
  const win = body.ownerDocument.defaultView
  win.addEventListener('keydown', keydown)
  cleanup(() => win.removeEventListener('keydown', keydown))
})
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
    <div class="form-actions">
      <button v-if="movie" type="button" class="stream-switch" role="switch" aria-label="5 分钟缓冲"
        :aria-checked="streamEnabled" :disabled="!streamSupported" :data-status="streamStatus"
        aria-describedby="stream-status" @click="toggleStream">
        <span class="stream-track" aria-hidden="true"></span>
        <span>5 分钟缓冲
          <small id="stream-status" aria-live="polite"><TriangleAlert v-if="streamStatus === 'fallback' || !streamSupported" :size="13" aria-hidden="true"/>{{ streamSupported ? streamLabels[streamStatus] : '浏览器不支持' }}</small>
        </span>
      </button>
      <button v-if="movie" class="secondary" aria-haspopup="dialog" @click="openPicker"><Clapperboard :size="16"/>更换影片</button>
      <button class="primary" :aria-expanded="sharing" @click="sharing = !sharing"><Link2 :size="16"/>邀请同看</button>
    </div>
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
      <div class="screen-image" :class="{ 'switching-quality': quality.changing || quality.returning || quality.stopped }" @wheel="wheel"
        @pointerdown="!$event.target.closest('.quality-panel, .audio-panel') && (audioOpen = qualityOpen = false)">
        <canvas class="quality-still" :key="movie.id + '-still'" aria-hidden="true"></canvas>
        <video :key="movie.id" ref="player" :volume.prop="volume / 100" :muted.prop="muted" :preservesPitch.prop="true" crossorigin="anonymous" playsinline preload="auto" disablepictureinpicture
          @loadedmetadata="metadata" @canplay="canPlay" @timeupdate="updateElapsed" @waiting="report" @playing="report" @seeked="report"
          @seeking="closeRecent" @emptied="closeRecent"
          @ended="!quality.changing && !quality.returning && !quality.stopped && player?.ended && command('ended', duration)">
          <VttTrack v-if="showSubtitles && track?.kind === 'vtt'" ref="vttTrack" :key="subtitleKey" :src="trackURL" :label="track.name" :srt="/\.srt$/i.test(track.name)" :offset="offset" @error="subtitleError"/>
        </video>
        <SubtitleOverlay v-if="showSubtitles && track && track.kind !== 'vtt' && player && duration" ref="overlay" :key="subtitleKey" :video="player" :src="trackURL" :kind="track.kind" :offset="offset" :scale="subtitleSize / 100"
          @error="subtitleError" @status="subtitleState = $event"/>
        <div v-if="mediaError" class="screen-message">
          {{ mediaError }}
          <button v-if="!quality.pending && !player?.src.startsWith('blob:')" type="button" class="stream-retry" @click="qualityControls.retryTransfer">重试播放</button>
          <button v-if="quality.offerTranscode && streamSupported && connected && !quality.pending" type="button" class="stream-retry"
            @click="qualityOpen = true">选择 H.264 转码画质</button>
        </div>
        <button v-else type="button" class="screen-toggle" :disabled="!connected || !duration" @mousedown="pictureDown" @click="pictureClick" @dblclick="doubleClick"
          :aria-label="waiting ? playLabel : blocked ? '加入同步播放' : playing ? '暂停影片' : '播放影片'">
          <span v-if="!waiting && !canResume && (blocked || !playing)" class="big-play" aria-hidden="true">
            <Play :size="24" fill="currentColor"/><span v-if="blocked">加入同步播放</span>
          </span>
        </button>
        <aside v-if="(showSubtitleNotice || quality.recovery) && !qualityOpen && !infoOpen"
          class="load-notices" @pointerdown.stop @wheel.stop @click.stop @dblclick.stop>
          <div v-if="quality.recovery" role="status">
            <span>{{ quality.recovery }}正在重试视频分片。</span>
            <button type="button" @click="qualityControls.retryTransfer">立即重试</button>
          </div>
          <div v-if="showSubtitleNotice" role="status" :class="{ loading: subtitleLoading }">
            <span>{{ subtitleMessage }}</span>
            <button v-if="!subtitleLoading" type="button" @click="subtitleVersion++">重试字幕</button>
          </div>
        </aside>
        <WatchPrompt v-if="waiting" :diagnostic="diagnostic" :ahead="observer.state.ahead" @details="openDiagnostic" :audience="audience" :username="username" :resume-at="resumeAt" @command="command"/>
        <output v-if="catchingUp && !notice" class="player-notice">正在等对方跟上进度…</output>
        <output v-else-if="playing && stalled && !notice && !streamWarning && !diagnostic" class="player-notice">{{ stalled.username === username ? '本机' : stalled.username }} 正在缓冲…</output>
        <div v-if="canResume" class="resume-film" role="group" aria-label="房间续播">
          <strong>{{ filmTitle(movie.videoName) }}</strong>
          <p>上次观看至 <time>{{ clock(resumeAt) }}</time>
            <span v-if="track && offset"> · 字幕{{ offset > 0 ? '延后' : '提前' }} {{ Math.abs(offset) }} 秒</span>
          </p>
          <div>
            <button type="button" class="primary" @click="toggle"><Play :size="15" fill="currentColor"/>继续播放</button>
            <button type="button" class="secondary" @click="command('restart')"><RotateCcw :size="15"/>从头开始</button>
          </div>
        </div>
        <ChatDanmaku v-if="showDanmaku" :key="movie.id" ref="danmaku" :messages="chat.messages"
          :interactive="fullscreen && !chatOpen" @open="openChat"/>
        <aside v-if="showDiagnostic"
          class="diagnostic-toast" role="status" @pointerdown.stop @click.stop @dblclick.stop>
          <button class="dismiss" type="button" aria-label="关闭诊断提示" @click="observer.dismiss"><X :size="15"/></button>
          <strong>{{ diagnostic.kind === 'stall' && !diagnostic.open ? '播放已恢复 · ' : '' }}{{ incidentTitle(diagnostic) }}</strong>
          <p>{{ reason(diagnostic)[0] }}。{{ evidence(diagnostic) }}。</p>
          <p>{{ reason(diagnostic)[2] }}</p>
          <button type="button" @click="openDiagnostic">查看详情</button>
          <button type="button" @click="qualityOpen = true">打开画质与带宽</button>
        </aside>
        <output v-if="notice" class="player-notice">{{ notice }}</output>
        <RecentSubtitles v-if="recent" :lines="recent" @close="closeRecent"/>
        <section v-if="infoOpen" class="playback-info" aria-label="播放信息与快捷键">
          <button type="button" aria-label="关闭播放信息" @click="infoOpen = false"><X :size="17"/></button>
          <h3>本机播放信息</h3>
          <p>{{ routeLabels[mediaRoute].label }} · {{ player?.videoWidth ? player.videoWidth + ' × ' + player.videoHeight : '正在读取影片' }}</p>
          <p>5 分钟缓冲 · {{ streamLabels[streamStatus] }}　已缓冲 {{ clock(bufferedAhead(buffer.buffered, elapsed, duration)) }}</p>
          <h3>房间同步</h3>
          <p><kbd>空格</kbd>播放 / 暂停　<kbd>← →</kbd>跳转 5 秒</p>
          <p><kbd>Shift + ← →</kbd>跳转 30 秒　<kbd>[ ]</kbd>字幕校准</p>
          <h3>本机操作</h3>
          <p><kbd>↑ ↓</kbd>音量　<kbd>M</kbd>静音　<kbd>F</kbd>全屏</p>
          <p><kbd>C</kbd>字幕　<kbd>R</kbd>最近字幕</p>
          <p><kbd>D</kbd>弹幕　<kbd>I</kbd>播放信息</p>
        </section>
        <AudioPanel v-if="audioOpen" :tracks="movie.audioTracks" :selected="audioId" :connected="connected" @close="closeAudio" @select="chooseAudio"/>
        <QualityPanel v-else-if="qualityOpen" :position="elapsed" :state="quality" :controls="qualityControls" :supported="streamSupported" :streaming="streamEnabled"
          :ahead="bufferedAhead(buffer.buffered, elapsed, duration)" :route="routeLabels[mediaRoute].label" @close="qualityOpen = false" @stream="toggleStream"/>
        <div v-else-if="quality.issue && !showDiagnostic" class="stream-warning">
          <TriangleAlert :size="20"/><div role="alert"><strong>画质设置未生效</strong><p>{{ quality.issue }}</p></div>
          <button class="stream-retry" type="button" @click="qualityOpen = true">查看设置</button>
          <button v-if="!quality.stopped" class="stream-dismiss" aria-label="关闭画质提示" type="button" @click="quality.issue = ''"><X :size="16"/></button>
        </div>
        <output v-else-if="(quality.pending || quality.returning) && !notice" class="player-notice">{{ quality.changing || quality.returning ? '正在对齐画面…' : duration ? '正在准备新画质…' : '正在准备播放…' }}</output>
        <div v-else-if="streamWarning && !showDiagnostic" class="stream-warning">
          <TriangleAlert :size="22" aria-hidden="true"/>
          <div role="alert">
            <strong>5 分钟缓冲{{ streamWarning.interrupted ? '已中断' : '开启失败' }}</strong>
            <p>{{ streamWarning.reason }}已切换到普通播放。</p>
          </div>
          <button v-if="streamSupported" type="button" class="stream-retry" aria-label="重试 5 分钟缓冲" @click="retryStream">
            <RotateCw :size="14" aria-hidden="true"/>重试
          </button>
          <button type="button" class="stream-dismiss" aria-label="关闭缓冲提示" @click="streamWarning = null">
            <X :size="18" aria-hidden="true"/>
          </button>
        </div>
      </div>
      <div ref="controls" class="controls" @focusin="controlsActivity" @focusout="controlsActivity">
        <button :disabled="!connected || !duration || !!mediaError" @click="toggle" :aria-label="playLabel"><component :is="playing && !blocked ? Pause : Play" :size="19"/></button>
        <PlaybackTimeline :key="movieBase" :movie-base="movieBase" v-model="draftTime" :duration="duration" :elapsed="elapsed" :buffer="buffer"
          :disabled="!connected || !duration" @seek="seek"/>
        <button v-if="movie.audioTracks?.length > 1" ref="audioButton" type="button" class="media-route audio-toggle" aria-label="切换房间音轨"
          :aria-expanded="audioOpen" :aria-controls="audioOpen ? 'room-audio' : undefined" :disabled="!connected"
          :title="'音轨 · 全员同步切换' + (selectedAudio ? ' · ' + audioName(selectedAudio) + ' ' + audioId : '')" @click="audioOpen = !audioOpen">
          <AudioLines :size="16"/>音轨
        </button>
        <button type="button" class="media-route quality-toggle" aria-label="画质与带宽" :aria-expanded="qualityOpen"
          :disabled="!connected" title="画质与带宽 · 仅本机" @click="qualityOpen = !qualityOpen">
          {{ quality.stopped ? '选择画质' : qualityName(quality.current) }}
        </button>
        <button type="button" class="media-route" :data-route="mediaRoute" :aria-expanded="infoOpen" aria-label="播放信息与快捷键"
          :title="routeLabels[mediaRoute].detail + ' · 播放信息与快捷键 (I)'" @click="infoOpen = !infoOpen">
          <Keyboard :size="15"/>{{ routeLabels[mediaRoute].label }}
        </button>
        <button v-if="track && track.kind !== 'pgs'" type="button" class="recent-toggle" aria-label="最近字幕"
          title="最近字幕 (R) · 仅本机" aria-keyshortcuts="R" :aria-expanded="!!recent" :aria-controls="recent ? 'recent-subtitles' : undefined" @click="toggleRecent">
          <Captions :size="19"/>
        </button>
        <div class="movie-volume">
          <button type="button" @click="toggleMute" :aria-label="muted ? '取消静音' : '静音'" title="影片静音 (M)"><component :is="muted ? VolumeX : Volume2" :size="19"/></button>
          <input class="console-slider" type="range" aria-label="影片音量" min="0" max="100" step="1"
            :aria-valuetext="(muted ? 0 : volume) + '%'" :value="muted ? 0 : volume" @input="setVolume(Number($event.target.value))">
        </div>
        <button v-if="fullscreen" type="button" :aria-expanded="watchOpen" aria-label="观影状态" title="观影状态" @click="watchOpen = !watchOpen">
          <Activity :size="19"/>
        </button>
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
    <Teleport :to="screen || 'body'" :disabled="!fullscreen">
      <WatchStatus v-if="movie && (!fullscreen || watchOpen)" :audience="audience" :username="username"
        :observer="observer" :room-id="room.id" :can-manage="canManage" :focus="diagnosticFocus"
        @export="qualityControls.diagnostics" :connected="connected" :overlay="fullscreen" @command="command" @close="watchOpen = false"/>
    </Teleport>
    <VoiceChat :base="base" :player="player"/>
    <Teleport :to="screen || 'body'" :disabled="!fullscreen">
      <RoomChat id="room-chat" ref="chatPanel" :chat="chat" :base="base" :username="username" :can-manage="canManage"
        :active="!fullscreen || chatOpen" :overlay="fullscreen" @close="closeChat"/>
    </Teleport>
    <RoomSubtitles v-if="movie" v-model="showSubtitles" v-model:size="subtitleSize" :movie="movie" :connected="connected" :offset="offset"
      :tracks="tracks" :selected-id="track?.id" :message="subtitleMessage" :loading="subtitleLoading"
      @retry="subtitleVersion++" @command="command" @updated="emit('updated-movie', $event)"/>
    </aside>
  </div>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
</template>

<style scoped>
.load-notices {
  position: absolute; z-index: 4; top: 12px; right: 12px; max-width: min(370px, calc(100% - 24px));
  display: grid; justify-items: end; gap: 6px; font-size: 13px; line-height: 1.5; pointer-events: none;
}
.load-notices > div {
  display: flex; gap: 10px; align-items: center; color: #f7f1df; background: #15201ef5;
  border-left: 3px solid #eac88b; padding: 8px 12px; box-shadow: 0 4px 24px #0005;
}
.load-notices button { pointer-events: auto; flex: none; border: none; padding: 3px 0; background: none; color: #eac88b; }
.load-notices button:hover { text-decoration: underline; }
.load-notices:has(~ .stream-warning) { top: auto; bottom: 66px; }
@container (max-width: 810px) {
  .load-notices:has(~ .diagnostic-toast) { top: auto; bottom: 66px; }
}
.load-notices .loading { border-color: var(--live); animation: reveal-loading 0s .65s backwards; }
@keyframes reveal-loading { from { visibility: hidden; } to { visibility: visible; } }
.diagnostic-toast {
  position: absolute; z-index: 3; top: 12px; left: 12px; width: min(395px, calc(100% - 24px));
  background: #15201ef5; color: #f7f1df; padding: 12px 16px; border-left: 3px solid #eac88b;
  box-shadow: 0 4px 24px #0005; font-size: 13px; line-height: 1.45; text-align: left;
}
.diagnostic-toast p { margin: 4px 0; color: #ded7c6; }
.diagnostic-toast button { background: none; color: #eac88b; padding: 4px 14px 0 0; border: none; }
.diagnostic-toast button:hover { text-decoration: underline; }
.diagnostic-toast .dismiss { float: right; padding: 2px; }
</style>
