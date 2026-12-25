<script setup>
import { computed, ref, watch } from 'vue'
import { Captions, RotateCcw, Minus, Plus } from 'lucide-vue-next'
import SubtitleForm from '../subtitles/SubtitleForm.vue'
import { SUBTITLE_SIZE_MAX, SUBTITLE_SIZE_MIN, SUBTITLE_SIZE_STEP } from '../subtitles/subtitleSize.js'

const props = defineProps({ movie: { type: Object, required: true }, offset: Number, connected: Boolean, message: String, loading: Boolean, tracks: { type: Array, required: true }, selectedId: String })
const emit = defineEmits(['updated', 'retry', 'command'])
const showSubtitles = defineModel({ type: Boolean, required: true })
const size = defineModel('size', { type: Number, required: true })
const uploadDetails = ref(null)
const offsetInput = ref(String(props.offset))
watch(() => props.offset, value => { offsetInput.value = String(value) })
const formattedOffset = computed(() => (props.offset > 0 ? '+' : '') + props.offset.toFixed(3).replace(/0+$/, '').replace(/\.$/, '') + ' s')

function setOffset() {
  if (offsetInput.value === '' || !Number.isFinite(Number(offsetInput.value))) return
  emit('command', 'offset', Number(offsetInput.value))
}
</script>
<template>
  <section class="panel sync-panel">
    <div class="panel-heading"><h2><Captions :size="20"/>字幕</h2></div>
    <template v-if="tracks.length">
      <label class="room-track-picker"><span class="field-label">房间字幕</span>
        <select :value="selectedId" :disabled="!connected || tracks.length < 2" @change="emit('command', 'subtitle', $event.target.value)">
          <option v-for="track in tracks" :key="track.id" :value="track.id">{{ track.label }}</option>
        </select>
      </label>
      <label class="subtitle-switch"><input type="checkbox" v-model="showSubtitles">本机显示字幕</label>
      <p v-if="message" :class="loading ? 'sync-note' : 'error'" role="status">
        {{ message }}
        <button v-if="!loading" type="button" class="reset" @click="emit('retry')">重试字幕</button>
      </p>
      <div class="subtitle-size">
        <label for="subtitle-size">本机字幕大小</label><output for="subtitle-size">{{ size }}%</output>
        <input id="subtitle-size" class="console-slider" type="range" :min="SUBTITLE_SIZE_MIN" :max="SUBTITLE_SIZE_MAX" :step="SUBTITLE_SIZE_STEP"
          :style="{ '--divisions': (SUBTITLE_SIZE_MAX - SUBTITLE_SIZE_MIN) / SUBTITLE_SIZE_STEP }"
          :value="size" :aria-valuetext="size + '%'" @input="size = Number($event.target.value)">
      </div>
      <p class="offset-value">{{ formattedOffset }}</p>
      <p class="offset-note">{{ offset > 0 ? '字幕延后显示' : offset < 0 ? '字幕提前显示' : '使用字幕原始时间轴' }}</p>
      <div class="shift-buttons">
        <button class="secondary" :disabled="!connected" @click="emit('command', 'shift', -0.5)"><Minus :size="15"/>提前 0.5 秒</button>
        <button class="secondary" :disabled="!connected" @click="emit('command', 'shift', 0.5)"><Plus :size="15"/>延后 0.5 秒</button>
      </div>
      <details class="calibration-details"><summary>精确校准</summary>
      <form class="exact-offset" @submit.prevent="setOffset">
        <label for="offset">指定偏移（秒）</label><div><input id="offset" type="number" step="0.001" v-model="offsetInput" required :disabled="!connected"><button class="secondary" :disabled="!connected">应用</button></div>
      </form>
      <button class="reset" :disabled="!connected || offset === 0" @click="emit('command', 'offset', 0)"><RotateCcw :size="14"/>恢复原始时间轴</button>
      </details>
      <small class="sync-note">字幕选择和时间偏移会同步给房间里的所有人。</small>
    </template>
    <details :key="movie.id" ref="uploadDetails" class="calibration-details" :open="!tracks.length">
      <summary>添加字幕</summary>
      <SubtitleForm :movie-id="movie.id" @added="emit('updated', $event)" @complete="uploadDetails.open = false"/>
    </details>
  </section>
</template>
