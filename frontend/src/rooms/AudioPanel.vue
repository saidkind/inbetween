<script setup>
import { onMounted, ref } from 'vue'
import { AudioLines, Check, X } from 'lucide-vue-next'
import { audioName } from './audioTrack.js'

defineProps({ tracks: Array, selected: Number, connected: Boolean })
defineEmits(['select', 'close'])
const panel = ref(null)
onMounted(() => panel.value.querySelector('[aria-pressed=true]')?.focus({ preventScroll: true }))
</script>

<template>
  <aside ref="panel" id="room-audio" role="dialog" aria-label="房间音轨" class="audio-panel" @wheel.stop>
    <header>
      <AudioLines :size="18"/><strong>音轨</strong><span>全员同步切换</span>
      <button type="button" aria-label="关闭音轨选择" @click="$emit('close')"><X :size="17"/></button>
    </header>
    <div class="choices">
      <button v-for="track in tracks" :key="track.id" type="button" :disabled="!connected"
        :aria-pressed="selected === track.id" @click="$emit('select', track.id)">
        <span class="number">{{ String(track.id).padStart(2, '0') }}</span>
        <span class="description">
          <b>{{ audioName(track) }}</b><small v-if="track.id === 1">默认</small>
          <span class="source">
            <template v-if="track.title">{{ track.title }} · </template>原轨 {{ track.codec.toUpperCase() }}<template v-if="track.channels"> · {{ track.channels }} 声道</template>
          </span>
        </span>
        <Check v-if="selected === track.id" :size="17"/>
      </button>
    </div>
  </aside>
</template>

<style scoped>
.audio-panel {
  position: absolute; right: 14px; bottom: 12px; z-index: 12; display: flex; flex-direction: column;
  width: min(320px, calc(100% - 28px)); max-height: calc(100% - 24px);
  background: #16221dfc; color: #f6ecd5; border: 1px solid #706a54; border-radius: 9px;
  box-shadow: 0 6px 24px #0006; text-align: left;
}
.expanded .audio-panel, .screen:fullscreen .audio-panel { bottom: 65px; max-height: calc(100% - 82px); }
header, button { display: flex; align-items: center; gap: 10px; }
header { border-bottom: 1px solid #ffffff24; padding: 9px 14px; font-size: 15px; }
header svg, button[aria-pressed=true] { color: var(--accent); }
header span, .source { color: #c1c6bd; font-size: 12px; }
header button { margin-left: auto; padding: 5px; }
.choices { overflow: auto; overscroll-behavior: contain; padding: 6px; }
button { color: inherit; border: 0; background: none; }
.choices button { width: 100%; padding: 9px 12px; text-align: left; font-size: 14px; }
button:hover { background: #ffffff10; }
button[aria-pressed=true] { background: #e3bd7c1c; }
.number { font: 12px ui-monospace, monospace; opacity: .75; }
.description { flex: 1; min-width: 0; overflow-wrap: anywhere; }
small { margin-left: 8px; font-size: 11px; opacity: .8; }
.source { display: block; margin-top: 2px; }
</style>
