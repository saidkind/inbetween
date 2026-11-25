<script setup>
import { ref, computed } from 'vue'
import { Film, Captions, Upload, Check } from 'lucide-vue-next'
import formats from '../../../shared/formats/media-formats.json'
const props = defineProps({ kind: String, file: File, disabled: Boolean, optional: Boolean })
const emit = defineEmits(['pick', 'error'])
const input = ref(null)
const depth = ref(0)
const extensions = computed(() => Object.keys(formats[props.kind]))
const accept = computed(() => extensions.value.map(ext => '.' + ext).join(','))
function pick(files) {
  if (!files?.length || props.disabled) return
  if (files.length !== 1) return emit('error', '每个位置请选择一个文件。')
  const file = files[0]
  const video = props.kind === 'video'
  const ext = file.name.split('.').pop().toLowerCase()
  if (!file.name.includes('.') || !extensions.value.includes(ext)) {
    return emit('error', '不支持此文件类型。可选格式为 ' + extensions.value.join('、') + '。')
  }
  if (!file.size) return emit('error', '文件为空，请重新选择。')
  const limitMiB = video ? 8192 : ext === 'sup' ? 128 : 16
  if (file.size > limitMiB * 1024 ** 2) {
    return emit('error', video ? '电影超过 8 GiB。' : '此字幕超过 ' + limitMiB + ' MiB。')
  }
  emit('pick', file)
}
function change(e) {
  pick(e.target.files)
  e.target.value = ''
}
function size(bytes) {
  return bytes >= 1024 ** 2 ? (bytes / 1024 ** 2).toFixed(1) + ' MiB' : Math.ceil(bytes / 1024) + ' KiB'
}
</script>

<template>
  <div class="field-label">
    <span>{{ kind === 'video' ? '电影文件' : '字幕文件' }}{{ optional ? '（选填）' : '' }}
      <button v-if="optional && file" type="button" class="clear-subtitle" :disabled="disabled" @click="emit('pick', null)">移除字幕</button>
    </span>
    <details class="formats"><summary>支持的格式</summary><span>{{ extensions.join(' · ').toUpperCase() }}</span></details>
  </div>
  <button class="drop" :class="{ over: depth > 0, filled: file }" type="button" :disabled="disabled"
    :aria-label="(file ? '更换' : '选择') + (kind === 'video' ? '电影' : '字幕')"
    @click="input.click()" @dragover.prevent @dragenter.prevent="depth++"
    @dragleave.prevent="depth = Math.max(0, depth - 1)"
    @drop.prevent="depth = 0; pick($event.dataTransfer.files)">
    <span class="file-icon"><component :is="kind === 'video' ? Film : Captions" :size="24" /></span>
    <span class="drop-copy">
      <strong>{{ file?.name || (kind === 'video' ? '选择或拖入电影' : '选择或拖入字幕') }}</strong>
      <small>{{ file ? size(file.size) + ' · 点击更换' : (kind === 'video' ? '单个文件最大 8 GiB' : '文本最大 16 MiB · SUP 最大 128 MiB') }}</small>
    </span>
    <component :is="file ? Check : Upload" class="drop-action" :size="17"/>
  </button>
  <input ref="input" type="file" :disabled="disabled" :name="kind" :accept="accept" hidden @change="change">
</template>
