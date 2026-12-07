<script setup>
import { ref, computed, watch, useId, onMounted, onBeforeUnmount } from 'vue'
import { ArrowUpRight, CircleAlert, LoaderCircle, MonitorPlay } from 'lucide-vue-next'
import FileDrop from '../shared/FileDrop.vue'
import { apiFetch, showLogin } from '../shared/session.js'
import { DEFAULT_MAX_UPLOAD_BYTES, loadSettings, settings } from '../shared/settings.js'
import { checkMovie } from './checkMovie.js'
const emit = defineEmits(['uploaded', 'subtitled', 'start', 'complete'])
const maxUploadBytes = computed(() => settings.value.maxUploadBytes || DEFAULT_MAX_UPLOAD_BYTES)
const formKey = ref(0)
const feedback = ref('')
const video = ref(null)
const hevcMode = ref('copy')
const encodingHintId = useId()
const subtitle = ref(null)
const preview = ref('')
const previewError = ref(false)
const movieIssue = ref('')
const checkingMovie = ref(false)
const error = ref('')
const progress = ref(null)
const canUpload = computed(() => !!video.value && !checkingMovie.value && !movieIssue.value && progress.value === null)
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
function picked(kind, file) {
  if (kind === 'video') video.value = file
  else subtitle.value = file
  error.value = ''
  feedback.value = ''
}
function upload() {
  if (!canUpload.value) return
  const data = new FormData()
  const selectedSubtitle = subtitle.value
  feedback.value = ''
  emit('start')
  data.append('video', video.value)
  const xhr = new XMLHttpRequest()
  xhr.open('POST', '/api/movies?hevc=' + hevcMode.value)
  xhr.responseType = 'json'
  progress.value = 0
  error.value = ''
  xhr.upload.onprogress = e => {
    if (e.lengthComputable) progress.value = Math.floor(e.loaded / e.total * 100)
  }
  xhr.onload = async () => {
    if (xhr.status === 401) { showLogin(); return }
    if (xhr.status !== 201 || !xhr.response?.id) {
      progress.value = null
      error.value = xhr.response?.error || '上传失败，请重试。'
      return
    }
    const item = xhr.response
    emit('uploaded', item)
    video.value = null
    hevcMode.value = 'copy'
    subtitle.value = null
    progress.value = null
    formKey.value++
    emit('complete')
    // The server answers as soon as the file is stored and converts it behind
    // the scenes, so the form is usable again right away.
    const converting = item.status === 'processing'
    feedback.value = converting ? '已加入片库，影片处理完成后即可放映。' : ''
    if (!selectedSubtitle) return
    try {
      const form = new FormData()
      form.append('subtitle', selectedSubtitle)
      const res = await apiFetch('/api/movies/' + item.id + '/subtitles', { method: 'POST', body: form })
      const updated = await res.json()
      if (!res.ok) throw new Error(updated.error)
      emit('subtitled', updated)
      if (converting) feedback.value = '已加入片库并添加字幕，服务器正在处理影片。'
    } catch (e) {
      error.value = e.message || '字幕上传失败，可稍后补传。'
      feedback.value = '影片已加入片库，可单独补传字幕。'
    }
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
      <label><span class="field-label">视频编码</span>
        <select v-model="hevcMode" :aria-describedby="encodingHintId" :disabled="progress !== null">
          <option value="copy">自动（优先保留原编码）</option>
          <option value="h264">统一输出 H.264</option>
        </select>
      </label>
      <p class="sync-note" :id="encodingHintId">{{ hevcMode === 'copy'
        ? 'H.265 和兼容的 H.264 视频直接保留，其他视频转为 H.264。'
        : '兼容的 H.264 视频直接保留，其他视频转为 H.264。' }}</p>
      <FileDrop kind="subtitle" optional :file="subtitle" :disabled="progress !== null" @pick="picked('subtitle', $event)" @error="error = $event"/>
      <p class="error" v-if="movieIssue || error" role="alert"><CircleAlert :size="17"/>{{ movieIssue || error }}</p>
      <button class="primary upload-btn" :disabled="!canUpload">
        <LoaderCircle v-if="progress !== null" class="spin" :size="17" />
        {{ checkingMovie ? '正在检查影片…' : progress === null ? '上传影片' : progress === 100 ? '正在确认上传…' : '正在上传 ' + progress + '%' }}
        <ArrowUpRight v-if="progress === null" :size="18"/>
      </button>
      <progress v-if="progress !== null" :value="progress" max="100" aria-label="上传进度"></progress>
      <p v-if="feedback" class="sync-note" role="status">{{ feedback }}</p>
    </form>
    <section class="preview-panel">
      <div class="panel-heading"><h2><MonitorPlay :size="19"/>画面预览</h2><i class="lamp" :class="{ on: preview }"></i></div>
      <div v-if="!preview" class="preview-empty" aria-hidden="true"><MonitorPlay :size="34"/></div>
      <div v-else class="video-preview">
        <p v-if="previewError" class="screen-message">浏览器无法预览原始电影文件</p>
        <video v-else :src="preview" controls playsinline preload="metadata" @error="previewError = true"></video>
      </div>
      <div class="monitor-footer"><span><span class="status-dot"></span>{{ preview ? (previewError ? '此文件需要服务器处理' : video.name) : movieIssue ? '等待完整的电影文件' : '等待载入电影' }}</span></div>
    </section>
  </div>
</template>
