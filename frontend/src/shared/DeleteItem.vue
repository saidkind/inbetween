<script setup>
import { ref } from 'vue'
import { Trash2 } from 'lucide-vue-next'
import { apiFetch } from './session.js'

const props = defineProps({ endpoint: String, label: String, name: String, consequence: String })
const emit = defineEmits(['deleted'])
const busy = ref(false)
const error = ref('')
async function remove() {
  if (busy.value || !window.confirm(props.label + '「' + props.name + '」？\n' + props.consequence)) return
  busy.value = true
  error.value = ''
  try {
    const response = await apiFetch(props.endpoint, { method: 'DELETE' })
    if (!response.ok && response.status !== 404) throw new Error((await response.json()).error)
    emit('deleted')
  } catch (e) {
    error.value = e instanceof TypeError ? '连接失败，请重试。' : e.message
  } finally { busy.value = false }
}
</script>

<template>
  <div class="delete-item">
    <button type="button" class="delete-button" :disabled="busy" :aria-label="label + '「' + name + '」'" @click="remove"><Trash2 :size="15" aria-hidden="true"/>{{ busy ? '正在删除…' : label }}</button>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
  </div>
</template>
