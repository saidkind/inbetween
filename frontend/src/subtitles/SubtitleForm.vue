<script setup>
import { ref } from 'vue'
import FileDrop from '../shared/FileDrop.vue'
import { apiFetch } from '../shared/session.js'

const props = defineProps({ movieId: { type: String, required: true } })
const emit = defineEmits(['added', 'busy'])
const file = ref(null)
const busy = ref(false)
const error = ref('')
async function save() {
  if (!file.value || busy.value) return
  busy.value = true
  emit('busy', true)
  error.value = ''
  const data = new FormData()
  data.append('subtitle', file.value)
  try {
    const r = await apiFetch('/api/movies/' + props.movieId + '/subtitles', {method:'POST', body:data})
    const m = await r.json()
    if (!r.ok) throw new Error(m.error)
    emit('added', m)
  } catch (e) { error.value = e.message || '字幕上传失败，请重试。' }
  finally { busy.value = false; emit('busy', false) }
}
</script>
<template>
  <form @submit.prevent="save">
    <FileDrop kind="subtitle" :file="file" :disabled="busy" @pick="file = $event; error = ''" @error="error = $event"/>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <button class="primary upload-btn" :disabled="!file || busy">{{ busy ? '正在添加…' : '添加字幕' }}</button>
  </form>
</template>
