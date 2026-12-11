<script setup>
import { ref, computed } from 'vue'
import { Film, Captions, Upload, Check } from 'lucide-vue-next'
import formats from '../../../shared/formats/media-formats.json'
import { formatBytes } from './bytes.js'
import { DEFAULT_MAX_UPLOAD_BYTES } from './settings.js'
const props = defineProps({ kind: String, file: File, files: { type: Array, default: () => [] }, multiple: Boolean, disabled: Boolean, optional: Boolean, maxBytes: { type: Number, default: 0 } })
const emit = defineEmits(['pick', 'error'])
const input = ref(null)
const depth = ref(0)
const selection = computed(() => props.multiple ? props.files : props.file ? [props.file] : [])
const extensions = computed(() => Object.keys(formats[props.kind]))
const accept = computed(() => extensions.value.map(ext => '.' + ext).join(','))
// Movies follow the administrator's upload limit; subtitle limits are fixed.
const videoLimit = computed(() => props.maxBytes > 0 ? props.maxBytes : DEFAULT_MAX_UPLOAD_BYTES)
function pick(files) {
  if (!files?.length || props.disabled) return
  const picked = Array.from(files)
  if (!props.multiple && picked.length !== 1) return emit('error', '每个位置请选择一个文件。')
  for (const file of picked) {
    const video = props.kind === 'video'
    const ext = file.name.split('.').pop().toLowerCase()
    if (!file.name.includes('.') || !extensions.value.includes(ext)) {
      return emit('error', file.name + '：不支持此类型。可选格式为 ' + extensions.value.join('、') + '。')
    }
    if (!file.size) return emit('error', file.name + ' 为空，请重新选择。')
    const limit = video ? videoLimit.value : (ext === 'sup' ? 128 : 16) * 1024 ** 2
    if (file.size > limit) return emit('error', file.name + ' 超过 ' + formatBytes(limit) + ' 的上传上限。')
  }
  emit('pick', props.multiple ? picked : picked[0])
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
      <button v-if="optional && selection.length" type="button" class="clear-subtitle" :disabled="disabled" @click="emit('pick', multiple ? [] : null)">移除字幕</button>
    </span>
    <details class="formats"><summary>支持的格式</summary><span>{{ extensions.join(' · ').toUpperCase() }}</span></details>
  </div>
  <button class="drop" :class="{ over: depth > 0, filled: selection.length }" type="button" :disabled="disabled"
    :aria-label="(selection.length ? '更换' : '选择') + (kind === 'video' ? '电影' : '字幕')"
    @click="input.click()" @dragover.prevent @dragenter.prevent="depth++"
    @dragleave.prevent="depth = Math.max(0, depth - 1)"
    @drop.prevent="depth = 0; pick($event.dataTransfer.files)">
    <span class="file-icon"><component :is="kind === 'video' ? Film : Captions" :size="24" /></span>
    <span class="drop-copy">
      <strong>{{ selection.length > 1 ? '已选 ' + selection.length + ' 份字幕' : selection[0]?.name || (kind === 'video' ? '选择或拖入电影' : multiple ? '选择或拖入字幕（可多选）' : '选择或拖入字幕') }}</strong>
      <small>{{ selection.length ? (selection.length > 1 ? selection.map(f => f.name).join('、') : size(selection[0].size) + ' · 点击更换') : (kind === 'video' ? '单个文件最大 ' + formatBytes(videoLimit) : '文本最大 16 MiB · SUP 最大 128 MiB') }}</small>
    </span>
    <component :is="selection.length ? Check : Upload" class="drop-action" :size="17"/>
  </button>
  <input ref="input" type="file" :multiple="multiple" :disabled="disabled" :name="kind" :accept="accept" hidden @change="change">
</template>
