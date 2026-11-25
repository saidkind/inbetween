<script setup>
import { computed, onMounted, ref } from 'vue'
import { HardDrive } from 'lucide-vue-next'
import { apiFetch } from '../shared/session.js'
import { applySettings, loadSettings, settings } from '../shared/settings.js'
import { bytesToGiB, formatBytes, gibToBytes } from '../shared/bytes.js'

const value = ref(8)
const loading = ref(true)
const saving = ref(false)
const error = ref('')
const feedback = ref('')
const minGiB = computed(() => Math.ceil(bytesToGiB(settings.value.uploadRange.minBytes)))
const maxGiB = computed(() => Math.floor(bytesToGiB(settings.value.uploadRange.maxBytes)))
const current = computed(() => formatBytes(settings.value.maxUploadBytes))

onMounted(async () => {
  await loadSettings()
  value.value = bytesToGiB(settings.value.maxUploadBytes)
  loading.value = false
})

async function save() {
  if (saving.value || loading.value) return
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
  <div class="page-heading"><h1>服务器设置</h1><p>这里的改动对所有用户生效。</p></div>
  <form class="panel account-form room-form" @submit.prevent="save">
    <div class="panel-heading"><h2><HardDrive :size="19"/>上传上限</h2></div>
    <label>单个电影文件的最大大小（GiB）
      <input v-model="value" type="number" name="maxUploadGiB" inputmode="numeric" step="1" :min="minGiB" :max="maxGiB" required :disabled="loading || saving">
    </label>
    <small class="sync-note">
      范围 {{ minGiB }}–{{ maxGiB }} GiB，当前 {{ loading ? '正在读取…' : current }}。超过上限的电影在上传前就会被拦下，服务端也会拒绝。字幕的上传上限不受影响。
    </small>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <p v-if="feedback" role="status">{{ feedback }}</p>
    <button class="primary" :disabled="loading || saving">{{ saving ? '正在保存…' : '保存' }}</button>
  </form>
</template>
