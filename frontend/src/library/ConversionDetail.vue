<script setup>
import { ref } from 'vue'
import { RotateCw } from 'lucide-vue-next'
import { apiFetch } from '../shared/session.js'
import { formatBytes } from '../shared/bytes.js'
import { clock } from '../rooms/playbackClock.js'
import { encoderName, conversionLabel, remaining } from './conversion.js'

const props = defineProps({ id: String, task: Object, canManage: Boolean })
const emit = defineEmits(['refresh'])
const busy = ref(false)
const error = ref('')
async function retry() {
  busy.value = true
  error.value = ''
  try {
    const res = await apiFetch('/api/movies/' + props.id + '/conversion/retry', { method: 'POST' })
    if (!res.ok) {
      if (res.status === 409) emit('refresh')
      throw new Error((await res.json()).error)
    }
    emit('refresh')
  } catch (e) { error.value = e instanceof TypeError ? '连接失败，请重试。' : e.message }
  finally { busy.value = false }
}
</script>
<template>
  <div class="task">
    <strong>{{ conversionLabel(task) }}</strong>
    <span v-if="task?.attempt > 1">第 {{ task.attempt }} 次处理</span>
    <span v-if="task?.durationSec && ['remuxing', 'transcoding'].includes(task.stage)">{{ clock(task.processedSec || 0) }} / {{ clock(task.durationSec) }}</span>
    <span v-if="task?.speed">{{ task.speed.toFixed(1) }}×</span>
    <span v-if="task?.fps && task.stage === 'transcoding'">{{ Math.round(task.fps) }} fps</span>
    <span v-if="task?.etaSec">{{ remaining(task.etaSec) }}</span>
    <span v-if="task?.outputBytes">已生成 {{ formatBytes(task.outputBytes) }}</span>
    <span v-if="task?.encoder">{{ task.codec?.toUpperCase() }} · <template v-if="task.acceleration">{{ task.acceleration === 'amf' ? 'AMF' : 'D3D11VA' }} 硬件解码 · </template><template v-else-if="task.encoder === 'h264_amf'">软件解码 · </template>{{ encoderName(task.encoder) }}</span>
    <p v-if="task?.reason">{{ task.reason }}</p>
    <template v-if="task?.canRetry">
      <button type="button" class="secondary" :disabled="busy" @click="retry"><RotateCw :size="14"/>重新检查并处理</button>
      <a v-if="canManage" href="#settings">管理磁盘空间</a>
    </template>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
  </div>
</template>
<style scoped>
.task { display: flex; flex-wrap: wrap; gap: 6px 16px; align-items:center; }
.task strong { color: var(--live); }
.task p { flex-basis:100%; }
.task a { text-decoration:underline; text-underline-offset:3px; }
.task button { min-height:34px; font-size:13px; }
</style>
