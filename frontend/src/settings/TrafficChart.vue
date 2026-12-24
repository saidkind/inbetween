<script setup>
import { computed, ref } from 'vue'
import { mbps, wallTime, reason, eventId } from '../rooms/incidentLabels.js'
import { clock } from '../rooms/playbackClock.js'

const props = defineProps({ snapshot: Object })
const emit = defineEmits(['locate'])
const cursor = ref(null)
const chosen = ref(null)
const values = computed(() => props.snapshot.series.map(row => row[0] + row[1]))
const ceiling = computed(() => Math.max(125000, Math.ceil(Math.max(...values.value) / 125000) * 125000))
function line(span) {
  let sum = 0
  return values.value.map((value, i) => {
    sum += value - (values.value[i - span] || 0)
    return (i ? 'L' : 'M') + i + ',' + (100 - 100 * sum / Math.min(span, i + 1) / ceiling.value).toFixed(2)
  }).join('')
}
const raw = computed(() => line(1))
const smooth = computed(() => line(5))
const start = computed(() => props.snapshot.now - 300000)
const markers = computed(() => [...props.snapshot.incidents, ...props.snapshot.markers]
  .filter(m => m.at >= start.value)
  .map(m => {
    const owner = props.snapshot.viewers.find(v => v.id === m.id)
    const label = m.kind === 'quality' ? '画质切至 ' + m.value : m.kind === 'route' ?
      '线路切至 ' + ({ server: '服务器', direct: 'IPv6 直连', fallback: '服务器回退' }[m.value] || '检测中') : reason(m)[0]
    return { ...m, index: Math.min(299, Math.floor((m.at - start.value) / 1000)),
      label: wallTime(m.at) + ' · ' + (m.user || owner?.user || '') + ' ' + m.id.slice(0, 5) + ' · ' + label }
  }))
function inspect(m) {
  chosen.value = { ...m, bytes: values.value[m.index] }
  if (m.key) emit('locate', eventId(m))
}
function move(event) {
  const box = event.currentTarget.getBoundingClientRect()
  cursor.value = Math.min(299, Math.max(0, Math.round((event.clientX - box.left) / box.width * 299)))
}
</script>
<template>
  <div class="plot">
    <div class="legend"><span>远端每秒发送</span><span>5 秒均值</span><span>卡顿与标记</span><span>切档与线路</span></div>
    <div class="graph" @pointermove="move" @pointerleave="cursor = null">
      <svg viewBox="0 0 299 100" preserveAspectRatio="none" role="img" aria-label="最近五分钟远端视频发送速度">
        <path class="area" :d="raw + 'L299,100 L0,100Z'"/>
        <path class="raw" :d="raw"/><path class="smooth" :d="smooth"/>
        <path v-if="cursor != null" class="guide" :d="'M' + cursor + ',0v100'"/>
      </svg>
      <span class="high">{{ mbps(ceiling) }}</span><span class="low">0</span>
      <span v-if="cursor != null" class="tip" :style="{ left: Math.min(78, Math.max(0, 100 * cursor / 299 - 10)) + '%' }">
        {{ wallTime(start + 1000 * cursor) }} · {{ mbps(values[cursor]) }}
      </span>
      <button v-for="m in markers" :key="m.id + m.kind + m.at" type="button" :title="m.label" :aria-label="m.label"
        :class="{ change: !m.key }" :style="{ left: 100 * m.index / 299 + '%' }" @click="inspect(m)"/>
    </div>
    <div class="ticks"><span v-for="i in 6" :key="i">{{ wallTime(start + 60000 * (i - 1)) }}</span></div>
    <div v-if="chosen" class="chosen">
      {{ chosen.label }} · 远端 {{ mbps(chosen.bytes) }}
      <template v-if="chosen.sample"> · 影片 {{ clock(chosen.sample.position) }} · 可播 {{ clock(chosen.sample.ahead) }}</template>
    </div>
    <details v-if="markers.length">
      <summary>时间标记 · {{ markers.length }}</summary>
      <div class="entries"><button type="button" v-for="m in markers" :key="m.id + m.kind + m.at" @click="inspect(m)">{{ m.label }}</button></div>
    </details>
  </div>
</template>
<style scoped>
.plot { --sea: #267861; --coral: #bd5b26; padding: 15px 0; font-size: 12px; color: var(--muted); }
.legend, .ticks { display: flex; flex-wrap: wrap; gap: 5px 16px; }
.legend span::before { content: ''; display: inline-block; width: 10px; height: 3px; vertical-align: middle; margin-right: 5px; background: var(--sea); }
.legend span:nth-child(2)::before { background: var(--accent); }
.legend span:nth-child(n+3)::before { height: 8px; width: 8px; border-radius: 50%; background: var(--coral); }
.legend span:nth-child(4)::before { background: var(--muted); }
.graph { position: relative; margin: 16px 8px 6px; height: 158px; cursor: crosshair; border-bottom: 1px solid var(--line); background: repeating-linear-gradient(to bottom, var(--line) 0 1px, transparent 1px 25%); }
svg { width: 100%; height: 100%; overflow: visible; }
path { vector-effect: non-scaling-stroke; fill: none; }
.area { fill: #80cdb61f; }
.raw { stroke: var(--sea); }
.smooth { stroke: var(--accent); stroke-width: 2; }
.guide { stroke: var(--muted); stroke-dasharray: 3 4; }
.high, .low, .tip { position: absolute; left: 1px; font: 11px var(--mono); }
.high { top: 4px; }
.low { bottom: 3px; }
.tip { top: 40%; padding: 5px 8px; background: var(--panel); color: var(--ink); pointer-events: none; border: 1px solid var(--line); }
.graph button { position: absolute; top: 3px; width: 14px; height: 14px; padding: 0; border: 2px solid var(--panel); border-radius: 50%; transform: translateX(-50%); background: var(--coral); }
.graph .change { top: 20px; background: var(--muted); }
.graph button:hover { box-shadow: 0 0 0 2px var(--ink); z-index: 1; }
.ticks { font: 11px var(--mono); justify-content: space-between; }
.chosen { color: var(--accent); margin-top: 10px; }
summary { cursor: pointer; margin-top: 8px; }
.entries { max-height: 120px; overflow: auto; }
.entries button { display: block; padding: 4px 0; background: none; border: none; color: var(--ink); }
</style>
