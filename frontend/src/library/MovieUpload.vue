<script setup>
import { ref, computed, watch, useId, onMounted, onBeforeUnmount } from 'vue'
import { ArrowUpRight, CircleAlert, LoaderCircle, MonitorPlay } from 'lucide-vue-next'
import FileDrop from '../shared/FileDrop.vue'
import { uploadSubtitle } from '../subtitles/subtitleTracks.js'
import { formatBytes } from '../shared/bytes.js'
import { showLogin, apiFetch } from '../shared/session.js'
import { DEFAULT_MAX_UPLOAD_BYTES, loadSettings, settings } from '../shared/settings.js'
import { checkMovie } from './checkMovie.js'
const emit = defineEmits(['uploaded', 'subtitled', 'start', 'complete'])
const maxUploadBytes = computed(() => settings.value.maxUploadBytes || DEFAULT_MAX_UPLOAD_BYTES)
const formKey = ref(0)
const feedback = ref('')
const video = ref(null)
const hevcMode = ref('original')
const modes = {
  original: { title: '原文件入库', hint: '上传后即可放映，保留原始画质和全部音轨。播放时优先直接播放，设备不兼容时按需转码。' },
  copy: { title: '自动 · 优先保留', hint: '提前封装。保留 H.265 和兼容的 H.264，其他视频转为 H.264。' },
  h264: { title: '统一 H.264', hint: '提前处理。兼容的 H.264 视频直接保留，其他视频转为 H.264。' },
}
const encodingHintId = useId()
const subtitles = ref([])
const preview = ref('')
const previewError = ref(false)
const movieIssue = ref('')
const checkingMovie = ref(false)
const error = ref('')
const progress = ref(null)
const check = ref(null)
const checkingSpace = ref(false)
const checkError = ref('')
const attempt = ref(0)
const uploadSpeed = ref(0)
const canUpload = computed(() => check.value?.canUpload && !checkingSpace.value && !!video.value && !checkingMovie.value && !movieIssue.value && progress.value === null)
watch(video, async (file, previous, onCleanup) => {
  const abort = new AbortController()
  onCleanup(() => abort.abort())
  if (preview.value) URL.revokeObjectURL(preview.value)
  preview.value = ''
  previewError.value = false
  movieIssue.value = ''
  checkingMovie.value = !!file
  if (!file) return
  const issue = await checkMovie(file, abort.signal)
  if (abort.signal.aborted) return
  movieIssue.value = issue
  checkingMovie.value = false
  if (!issue) preview.value = URL.createObjectURL(file)
}, { flush: 'sync' })
watch([video, subtitles, hevcMode, attempt], async ([file, tracks, hevc], _, cleanup) => {
  const controller = new AbortController()
  cleanup(() => controller.abort())
  check.value = null
  checkError.value = ''
  checkingSpace.value = !!file
  if (!file) return
  try {
    const res = await apiFetch('/api/movies/preflight', {
      method: 'POST', signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]),
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: file.name, size: file.size, hevc, subtitleBytes: tracks.reduce((n, f) => n + f.size, 0) }),
    })
    const body = await res.json()
    if (!res.ok) throw new Error(body.error)
    if (!controller.signal.aborted) check.value = body
  } catch (e) {
    if (!controller.signal.aborted) checkError.value = e instanceof TypeError || e.name === 'TimeoutError' ? '无法检查可用空间。' : e.message
  } finally {
    if (!controller.signal.aborted) checkingSpace.value = false
  }
}, { flush: 'sync' })
function picked(kind, file) {
  if (kind === 'video') video.value = file
  else subtitles.value = file
  error.value = ''
  feedback.value = ''
}
function upload() {
  if (!canUpload.value) return
  const data = new FormData()
  const selectedSubtitles = subtitles.value
  feedback.value = ''
  emit('start')
  data.append('video', video.value)
  const xhr = new XMLHttpRequest()
  const params = new URLSearchParams({ hevc: hevcMode.value, bytes: video.value.size })
  if (!check.value.canProcess) params.set('defer', '1')
  xhr.open('POST', '/api/movies?' + params)
  uploadSpeed.value = 0
  const start = performance.now()
  xhr.responseType = 'json'
  progress.value = 0
  error.value = ''
  xhr.upload.onprogress = e => {
    if (performance.now() - start > 300) uploadSpeed.value = e.loaded * 1000 / (performance.now() - start)
    if (e.lengthComputable) progress.value = Math.floor(e.loaded / e.total * 100)
  }
  xhr.onload = async () => {
    if (xhr.status === 401) { showLogin(); return }
    if (xhr.status !== 201 || !xhr.response?.id) {
      progress.value = null
      if (xhr.status === 507) attempt.value++
      error.value = xhr.response?.error || '上传失败，请重试。'
      return
    }
    const item = xhr.response
    emit('uploaded', item)
    video.value = null
    hevcMode.value = 'original'
    subtitles.value = []
    progress.value = null
    formKey.value++
    feedback.value = item.stage === 'waiting_space' ? '已保留源文件，请到片库的「文件信息」中重新检查并处理。' : item.status === 'processing' ? '已加入片库，影片处理完成后即可放映。' : '影片已加入片库。'
    for (const [index, file] of selectedSubtitles.entries()) {
      progress.value = 100
      feedback.value = '正在添加字幕 ' + (index + 1) + ' / ' + selectedSubtitles.length
      try {
        emit('subtitled', await uploadSubtitle(item.id, file))
      } catch (e) {
        error.value = file.name + '：' + (e.message || '字幕上传失败。')
        feedback.value = '电影已入库，已添加 ' + index + ' 份字幕。其余字幕可在片库继续添加。'
        progress.value = null
        return
      }
    }
    progress.value = null
    if (selectedSubtitles.length) feedback.value += ' 已添加 ' + selectedSubtitles.length + ' 份字幕。'
    if (item.duplicateOf) feedback.value += ' 片库已有相同源文件，已保留两个版本。'
    emit('complete')
  }
  xhr.onerror = () => { progress.value = null; error.value = '连接中断，请检查网络后重新上传。' }
  xhr.send(data)
}
onMounted(loadSettings)
onBeforeUnmount(() => { if (preview.value) URL.revokeObjectURL(preview.value) })
</script>

<template>
  <div class="workbench">
    <form :key="formKey" class="panel upload-panel" @submit.prevent="upload">
      <div class="panel-heading"><h2>导入文件</h2></div>
      <FileDrop kind="video" :file="video" :disabled="progress !== null" :max-bytes="maxUploadBytes" @pick="picked('video', $event)" @error="error = $event"/>
      <div role="group" class="encoding-choice" aria-label="入库方式" :aria-describedby="encodingHintId">
        <span class="field-label">入库方式</span>
        <button type="button" v-for="(mode, choice) in modes" :key="choice" :aria-pressed="hevcMode === choice"
          :disabled="progress !== null" @click="hevcMode = choice">{{ mode.title }}</button>
      </div>
      <p class="sync-note" :id="encodingHintId">{{ modes[hevcMode].hint }}</p>
      <FileDrop kind="subtitle" optional multiple :files="subtitles" :disabled="progress !== null" @pick="picked('subtitle', $event)" @error="error = $event"/>
      <div v-if="video && !movieIssue && progress === null" class="space-check" role="status">
        <span v-if="checkingSpace">正在检查存储空间…</span>
        <p v-else-if="checkError" class="warning">{{ checkError }}</p>
        <template v-else-if="check">
          <p v-if="hevcMode === 'original'">预计入库占用 {{ formatBytes(check.peakBytes) }} · 播放缓存按需生成</p>
          <p v-else>{{ formatBytes(video.size) }} · 预计处理峰值 {{ formatBytes(check.peakBytes) }}</p>
          <p v-if="!check.canUpload" class="warning">可用空间不足，请联系管理员释放空间。</p>
          <p v-else-if="!check.canProcess" class="warning">空间可能不足以完成处理。先上传后，可在片库中手动重新检查并处理。</p>
          <p v-if="check.possibleDuplicate && check.canUpload" class="warning">已有同名、同大小的影片。继续上传会保留新版本。</p>
        </template>
        <button v-if="!checkingSpace && !check?.canProcess" type="button" @click="attempt++">重新检查</button>
      </div>
      <p class="error" v-if="movieIssue || error" role="alert"><CircleAlert :size="17"/>{{ movieIssue || error }}</p>
      <button class="primary upload-btn" :disabled="!canUpload">
        <LoaderCircle v-if="progress !== null" class="spin" :size="17" />
        {{ checkingMovie ? '正在检查影片…' : progress === null ? check && check.canUpload && !check.canProcess ? '先上传，等待空间' : check?.possibleDuplicate ? '继续上传' : '上传影片' : progress === 100 ? '正在确认上传…' : '正在上传 ' + progress + '%' }}
        <ArrowUpRight v-if="progress === null" :size="18"/>
      </button>
      <p v-if="uploadSpeed && progress !== null && progress < 100" class="sync-note">上传速度 {{ formatBytes(uploadSpeed) }}/s</p>
      <progress v-if="progress !== null" :value="progress" max="100" aria-label="上传进度"></progress>
      <p v-if="feedback" class="sync-note" role="status">{{ feedback }}</p>
    </form>
    <section class="preview-panel">
      <div class="panel-heading"><h2><MonitorPlay :size="19"/>画面预览</h2><i class="lamp" :class="{ on: preview }"></i></div>
      <div v-if="!preview" class="preview-empty" aria-hidden="true"><MonitorPlay :size="34"/></div>
      <div v-else class="video-preview">
        <p v-if="previewError" class="screen-message">浏览器无法预览原始电影文件</p>
        <video v-else :src="preview" controls playsinline :preload="hevcMode === 'original' ? 'none' : 'metadata'" @error="previewError = true"></video>
      </div>
      <div class="monitor-footer"><span><span class="status-dot"></span>{{ preview ? (previewError ? '此文件需要服务器处理' : video.name) : movieIssue ? '等待完整的电影文件' : '等待载入电影' }}</span></div>
    </section>
  </div>
</template>

<style scoped>
.encoding-choice { margin: 18px 0 8px; display: flex; align-items: center; gap: 0; }
.encoding-choice .field-label { margin: 0 12px 0 0; }
.encoding-choice button { flex: 1; padding: 8px 6px; background: var(--field); color: var(--muted); border: 1px solid var(--edge); font-size:13px; }
.encoding-choice button[aria-pressed=true] { background:var(--ink); color:var(--panel); }
.space-check { margin-top: 14px; padding:8px 12px; border-left:3px solid var(--edge); color:var(--muted); background:var(--field); font-size:13px; }
.space-check .warning { color: var(--danger); }
.space-check button { border:0; padding:4px 0; color:var(--accent); background:none; text-decoration:underline; }
</style>
