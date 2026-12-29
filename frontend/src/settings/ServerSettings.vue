<script setup>
import { computed, onMounted, ref } from 'vue'
import StoragePanel from './StoragePanel.vue'
import TrafficPanel from './TrafficPanel.vue'
import { Check, HardDrive } from 'lucide-vue-next'
import { apiFetch } from '../shared/session.js'
import { applySettings, loadSettings, settings } from '../shared/settings.js'
import { bytesToGiB, formatBytes, gibToBytes } from '../shared/bytes.js'

const value = ref('')
const loading = ref(true)
const saving = ref(false)
const error = ref('')
const feedback = ref('')
const minGiB = computed(() => Math.ceil(bytesToGiB(settings.value.uploadRange.minBytes)))
const maxGiB = computed(() => Math.floor(bytesToGiB(settings.value.uploadRange.maxBytes)))
const readError = ref(false)

async function read() {
  loading.value = true
  readError.value = !(await loadSettings())
  if (!readError.value) value.value = bytesToGiB(settings.value.maxUploadBytes)
  loading.value = false
}
onMounted(read)

async function save() {
  if (saving.value || loading.value || readError.value) return
  const gib = Number(value.value)
  if (!Number.isInteger(gib) || gib < minGiB.value || gib > maxGiB.value) {
    error.value = '请输入 ' + minGiB.value + ' 到 ' + maxGiB.value + ' 之间的整数。'
    return
  }
  saving.value = true
  error.value = ''
  feedback.value = ''
  try {
    const response = await apiFetch('/api/admin/settings', {
      method: 'PUT', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ maxUploadBytes: gibToBytes(gib) }),
    })
    const body = await response.json()
    if (!response.ok) throw new Error(body.error)
    applySettings(body)
    value.value = bytesToGiB(body.maxUploadBytes)
    feedback.value = '上传上限已改为 ' + formatBytes(body.maxUploadBytes) + '。'
  } catch (e) {
    error.value = e instanceof TypeError ? '连接失败，请稍后重试。' : e.message
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <header class="page-heading"><h1>服务器设置</h1></header>
  <TrafficPanel/>
  <StoragePanel/>
  <section class="settings-sheet" aria-labelledby="limit-title">
    <div class="settings-plate">
      <h2 id="limit-title"><HardDrive :size="19" aria-hidden="true"/>电影上传上限</h2>
      <p>当前上限</p>
      <strong>{{ loading || readError ? '—' : bytesToGiB(settings.maxUploadBytes) }} <small>GiB</small></strong>
    </div>
    <form class="settings-edit" @submit.prevent="save">
      <label for="upload-limit">单个电影文件上限</label>
      <div class="limit-field">
        <input id="upload-limit" v-model="value" type="number" name="maxUploadGiB" inputmode="numeric" step="1"
          :min="minGiB" :max="maxGiB" required :disabled="loading || saving || readError" aria-describedby="limit-help limit-unit">
        <span id="limit-unit">GiB</span>
      </div>
      <p id="limit-help">{{ minGiB }}–{{ maxGiB }} GiB，适用于所有用户上传的电影。</p>
      <p v-if="loading" role="status">正在读取设置…</p>
      <div v-else-if="readError" class="error" role="alert">未能读取上传上限。<button class="secondary" type="button" @click="read">重试</button></div>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <footer>
        <button class="primary" :disabled="loading || saving || readError">{{ saving ? '正在保存…' : '保存设置' }}</button>
        <span v-if="feedback" role="status"><Check :size="15" aria-hidden="true"/>{{ feedback }}</span>
      </footer>
    </form>
  </section>
</template>

<style>
.page-settings { max-width: 820px; }
.settings-sheet {
  display: grid; grid-template-columns: minmax(190px, .85fr) minmax(0, 1.35fr);
  border: 1px solid var(--line); background: var(--grain) var(--panel); background-blend-mode: soft-light;
  box-shadow: 2px 3px 0 #8a765c30;
}
.settings-plate {
  display: flex; flex-direction: column; align-items: start; padding: clamp(22px, 3vw, 38px);
  background: linear-gradient(0deg, #15211df7, #192b25dd 49%, #1c3025a8), url('../assets/projection-booth-aged.webp') 72% center / cover;
  color: var(--cream); outline: 1px solid #debf8063; outline-offset: -7px;
}
.settings-plate h2 { display: flex; align-items: center; gap: 8px; font-size: 19px; }
.settings-plate svg, .settings-plate small { color: var(--brass); }
.settings-plate p { margin: auto 0 2px; padding-top: 40px; font-size: 13px; color: #e1d3ac; }
.settings-plate strong { font: 600 clamp(44px, 5vw, 66px)/1 var(--display); }
.settings-plate small { font: 17px var(--mono); }
.settings-edit { min-width: 0; padding: clamp(22px, 3vw, 38px); }
.settings-edit label { display: block; margin-bottom: 10px; font-size: 15px; font-weight: 600; }
.limit-field { display: inline-flex; max-width: 100%; align-items: center; border: 1px solid var(--edge); background: var(--field); }
.limit-field input { width: 6ch; min-width: 0; height: 44px; padding-inline: 8px; border: 0; background: transparent; font: 600 22px var(--mono); color: var(--ink); }
.limit-field span { padding-inline: 11px; border-left: 1px solid var(--line); font: 14px var(--mono); color: var(--muted); }
.settings-edit > p:not(.error) { margin-top: 8px; font-size: 13px; color: var(--muted); }
.settings-edit footer { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; margin-top: 24px; padding-top: 16px; border-top: 3px double var(--line); }
.settings-edit footer span { display: inline-flex; align-items: center; gap: 4px; color: var(--press); font-size: 13px; }
@media (max-width: 580px) {
  .settings-sheet { grid-template-columns: minmax(0, 1fr); }
  .settings-plate { padding: 19px 23px; background-position: right 48%; }
  .settings-plate p { padding-top: 14px; }
}
</style>
