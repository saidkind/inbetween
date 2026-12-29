<script setup>
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { X } from 'lucide-vue-next'
import { clock } from '../rooms/playbackClock.js'

defineProps({ lines: { type: Array, required: true } })
const emit = defineEmits(['close'])
const list = ref(null)

let remaining = 8000
let timer, started
let hover = false
let focus = false

function updateTimer() {
  if (hover || focus) {
    if (timer == null) return
    clearTimeout(timer)
    timer = null
    remaining -= performance.now() - started
  } else if (timer == null) {
    started = performance.now()
    timer = setTimeout(() => emit('close'), remaining)
  }
}
// Keep the newest line visible in a small floating window. A very long
// final cue should still be readable from its first line.
let resize
onMounted(() => {
  updateTimer()
  const el = list.value
  resize = new ResizeObserver(() => {
    if (!focus && !hover) el.scrollTop = Math.min(el.lastElementChild.offsetTop, el.scrollHeight - el.clientHeight)
  })
  resize.observe(el)
})
onBeforeUnmount(() => {
  clearTimeout(timer)
  resize?.disconnect()
})
</script>

<template>
  <section id="recent-subtitles" class="recent-subtitles" aria-label="最近字幕"
    @pointerdown.stop @click.stop @dblclick.stop @wheel.stop
    @pointerenter="hover = true; updateTimer()" @pointerleave="hover = false; updateTimer()"
    @focusin="focus = true; updateTimer()" @focusout="focus = false; updateTimer()">
    <div class="recent-heading">
      <h3>最近字幕</h3>
      <button type="button" aria-label="关闭最近字幕" @click="emit('close')"><X :size="17"/></button>
    </div>
    <ol ref="list" tabindex="0" aria-label="最近 20 秒的字幕" @keydown.up.stop @keydown.down.stop @keydown.left.stop @keydown.right.stop @keydown.space.stop>
      <li v-for="(line, i) in lines" :key="i">
        <time>{{ clock(line.start) }}</time>
        <span dir="auto">{{ line.text }}</span>
      </li>
    </ol>
  </section>
</template>

<style scoped>
.recent-subtitles {
  position: absolute; top: 14px; right: 14px; z-index: 2; display: flex; flex-direction: column;
  width: min(400px, 54%); max-height: 66%; color: var(--ink);
  background: #18211dec; border: 1px solid #75816d; border-radius: 5px; box-shadow: 0 6px 24px #0005;
}
.recent-heading { display: flex; align-items: center; justify-content: space-between; margin: 4px 8px 0 16px; }
h3 { font-size: 14px; }
button { display: grid; place-items: center; width: 32px; height: 32px; padding: 0; border: none; background: none; color: var(--muted); }
button:hover { color: var(--accent); }
ol { position: relative; margin: 0; padding: 0 16px 6px; overflow: auto; overscroll-behavior: contain; list-style: none; }
ol:focus-visible { outline-offset: -2px; }
li {
  display: grid; grid-template-columns: auto 1fr; gap: 12px; align-items: baseline;
  padding: 8px 0; border-top: 1px solid #75816d66; font-size: 15px; line-height: 1.45;
}
time { font: 600 13px/1.4 var(--mono); color: var(--accent); }
span { white-space: pre-line; overflow-wrap: anywhere; }
@container (max-width: 620px) {
  .recent-subtitles { top: 6px; right: 6px; width: min(340px, 95%); max-height: 71%; }
  .recent-heading { margin: 0 3px 0 10px; }
  h3 { font-size: 13px; }
  ol { padding: 0 10px 3px; }
  li { padding: 4px 0; gap: 8px; font-size: 13px; }
  time { font-size: 12px; }
}
@container (max-width: 360px) {
  .recent-heading { height: 25px; }
  li { font-size: 12px; line-height: 1.3; padding-block: 3px; }
}
</style>
