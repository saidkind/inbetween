<script setup>
import { ref } from 'vue'
import FileDrop from '../shared/FileDrop.vue'
import { uploadSubtitle } from './subtitleTracks.js'

const props = defineProps({ movieId: { type: String, required: true } })
const emit = defineEmits(['added', 'complete', 'busy'])
const files = ref([])
const busy = ref(false)
const error = ref('')
async function save() {
  if (!files.value.length || busy.value) return
  busy.value = true
  emit('busy', true)
  error.value = ''
  try {
    while (files.value.length) {
      const updated = await uploadSubtitle(props.movieId, files.value[0])
      files.value = files.value.slice(1)
      emit('added', updated)
    }
    emit('complete')
  } catch (e) { error.value = files.value[0]?.name + '：' + (e.message || '字幕上传失败，请重试。') }
  finally { busy.value = false; emit('busy', false) }
}
</script>
<template>
  <form @submit.prevent="save">
    <FileDrop kind="subtitle" multiple :files="files" :disabled="busy" @pick="files = $event; error = ''" @error="error = $event"/>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <button class="primary upload-btn" :disabled="!files.length || busy">{{ busy ? '正在添加…' : '添加字幕' }}</button>
  </form>
</template>
