<script setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { LoaderCircle } from 'lucide-vue-next'
import { clock } from './playbackClock.js'
import { bufferedAhead } from './playbackBuffer.js'
import { createPreviewLoader, previewPosition } from './seekPreview.js'

const props = defineProps({
  movieBase: { type: String, required: true },
  elapsed: Number,
  duration: Number,
  buffer: { type: Object, required: true },
  disabled: Boolean,
})
const draft = defineModel({ type: Number, default: null })
const emit = defineEmits(['seek'])
const position = computed(() => draft.value ?? props.elapsed)
const ahead = computed(() => bufferedAhead(props.buffer.buffered, position.value, props.duration))
const queued = computed(() => props.buffer.queued.reduce((total, { start, end }) =>
  total + Math.max(0, Math.min(end, props.duration) - Math.max(start, position.value)), 0))

const rail = ref(null)
const preview = ref(null)
const picture = ref('')
const unavailable = ref(false)
const loader = createPreviewLoader(props.movieBase, blob => {
  if (picture.value) URL.revokeObjectURL(picture.value)
  picture.value = blob ? URL.createObjectURL(blob) : ''
  unavailable.value = !blob
})

function showPreview(event) {
  if (props.disabled || !props.duration || event.pointerType === 'touch') return
  const rect = rail.value.getBoundingClientRect()
  if (!rect.width) return
  const screen = rail.value.closest('.screen').getBoundingClientRect()
  const point = previewPosition(event.clientX, rect, screen, props.duration)
  preview.value = point
  const ms = Math.max(0, Math.min(Math.round(point.time * 1000), Math.ceil(props.duration * 1000) - 1))
  loader.move(ms)
}
function hidePreview() {
  loader.stop()
  preview.value = null
  if (picture.value) URL.revokeObjectURL(picture.value)
  picture.value = ''
  unavailable.value = false
}
watch(() => props.disabled, hidePreview)
onBeforeUnmount(hidePreview)

function percent(t) {
  return props.duration ? Math.min(100, Math.max(0, t / props.duration * 100)) + '%' : '0%'
}
function rangeStyle({ start, end }) {
  return { left: percent(start), right: percent(props.duration - end) }
}
</script>

<template>
  <div class="play-timeline">
    <span class="elapsed">{{ clock(position) }}</span>
    <div class="seek-area" @pointerenter="showPreview" @pointermove="showPreview" @pointerleave="hidePreview" @pointercancel="hidePreview">
      <div ref="rail" class="seek-rail" aria-hidden="true">
        <span v-for="range in buffer.queued" :key="'q' + range.start" class="seek-queued" :style="rangeStyle(range)"></span>
        <span v-for="range in buffer.buffered" :key="range.start" class="seek-buffered" :style="rangeStyle(range)"></span>
        <span class="seek-played" :style="{ width: percent(position) }"></span>
      </div>
      <input type="range" class="seek" aria-label="播放进度" min="0" :max="duration || 1" step="0.01"
        :disabled="disabled" :value="position" :aria-valuetext="clock(position) + ' / ' + clock(duration) + '，已缓冲 ' + clock(ahead)"
        @input="draft = Number($event.target.value)" @change="emit('seek', Number($event.target.value))" @pointercancel="draft = null">
      <div v-if="preview" class="seek-preview" aria-hidden="true">
        <div class="seek-marker" :style="{ left: percent(preview.time) }">
          <div class="seek-frame" :style="{ width: preview.width + 'px', left: preview.shift + 'px' }">
            <img v-if="picture && !unavailable" :src="picture" alt="" draggable="false" @error="unavailable = true">
            <span v-else-if="unavailable">暂无预览</span>
            <LoaderCircle v-else class="spin" :size="18"/>
            <time>{{ clock(preview.time) }}</time>
          </div>
        </div>
      </div>
    </div>
    <span class="elapsed">{{ clock(duration) }}</span>
    <span class="buffer-time">已缓冲 <span>{{ clock(ahead) }}</span></span>
    <span v-if="queued >= 1" class="queued-time preload-time">另有 {{ clock(queued) }} 已预载</span>
    <div v-if="duration && !preview" class="buffer-tip" aria-hidden="true">
      <span>已缓冲 {{ clock(ahead) }}</span>
      <span v-if="ahead > 0">至 {{ clock(position + ahead) }}</span>
      <span v-if="queued >= 1" class="queued-time">另有 {{ clock(queued) }} 已预载</span>
    </div>
  </div>
</template>
