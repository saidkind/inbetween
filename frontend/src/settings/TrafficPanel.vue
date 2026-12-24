<script setup>
import { computed, ref, shallowRef, onBeforeUnmount, onMounted } from 'vue'
import { Activity, Download } from 'lucide-vue-next'
import { formatBytes } from '../shared/bytes.js'
import { clock } from '../rooms/playbackClock.js'
import { speedLabel } from '../rooms/watchStatus.js'
import { mbps, wallTime } from '../rooms/incidentLabels.js'
import IncidentList from '../rooms/IncidentList.vue'
import TrafficChart from './TrafficChart.vue'

const props = defineProps({ room: String })
const data = shallowRef(null)
const error = ref(false)
const reference = ref('')
const feedback = ref('')
const saving = ref(false)
const routes = ['公网入口', 'IPv6 直连', '本机回环', '局域网', '未知']
const focus = ref('')
const exporting = ref(false)
let trace = ''
const filters = ref({})
const choices = shallowRef([])
const dims = { room: '房间', user: '账号', id: '窗口' }
const remote = row => row[0] + row[1]
const sum = row => row.reduce((s, x) => s + x, 0)
const peak = computed(() => Math.max(...data.value.series.map(remote)))
const receiving = computed(() => data.value.viewers.filter(v => v.live && sum(v.current)).length)
const viewers = computed(() => data.value.viewers.filter(v => v.live || !props.room))
function path(v) {
  const paths = routes.filter((_, i) => v.current[i] > 0)
  if (paths.length) return paths.join('、')
  return routes[v.path] || ({ direct: 'IPv6 直连', server: '服务器', fallback: '服务器回退' }[v.route] || '待传输')
}
function options(dim) {
  const rows = choices.value.filter(v => dim === 'room' || ((!filters.value.room || v.room === filters.value.room) &&
    (dim === 'user' || !filters.value.user || v.user === filters.value.user)))
  return [...new Map(rows.map(v => [v[dim], dim === 'id' ? v.user + ' · ' + v.id.slice(0, 5) : dim === 'room' ? v.name : v.user]))]
}
function filter(dim, value) {
  const next = { ...filters.value, [dim]: value }
  if (dim !== 'id') delete next.id
  if (dim === 'room') delete next.user
  filters.value = next
  focus.value = ''
  trace = ''
  refresh()
}

let timer, current, disposed = false
function requestURL(full = false) {
  const params = new URLSearchParams()
  if (!full) params.set('trace', trace || 'none')
  const { room, user, id } = filters.value
  if (props.room) params.set('compact', '1')
  if (room || props.room) params.set('room', room || props.room)
  if (user) params.set('user', user)
  if (id) params.set('viewer', id)
  return '/api/admin/traffic?' + params
}
function inspect(id) {
  trace = id
  if (id) refresh()
}
async function refresh() {
  clearTimeout(timer)
  current?.abort()
  const req = current = new AbortController()
  try {
    timer = setTimeout(() => req.abort(), 5000)
    const response = await fetch(requestURL(), { signal: req.signal, cache: 'no-store' })
    if (!response.ok) throw new Error()
    const result = await response.json()
    if (req !== current || disposed) return
    if (!data.value) reference.value = result.reference || ''
    if (!props.room && !Object.values(filters.value).some(Boolean)) choices.value = result.viewers
    data.value = result
    error.value = false
  } catch {
    if (req === current) error.value = true
  } finally {
    if (!disposed && current === req) {
      clearTimeout(timer)
      timer = setTimeout(refresh, 2000)
    }
  }
}
onMounted(refresh)
onBeforeUnmount(() => { disposed = true; clearTimeout(timer); current?.abort() })

async function save() {
  if (saving.value) return
  const value = reference.value.toString().trim()
  if ((value && !/^\d+(\.\d{1,3})?$/.test(value)) || Number(value) > 1000000) {
    feedback.value = '请输入 0 至 1000000 的数值，最多三位小数。'
    return
  }
  saving.value = true
  try {
    const response = await fetch('/api/admin/traffic', { method: 'PUT', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ reference: Number(value) }) })
    if (!response.ok) throw new Error()
    const result = await response.json()
    reference.value = result.reference || ''
    feedback.value = result.reference ? '已保存参考值' : '已清除参考值'
    if (!disposed) refresh()
  } catch { feedback.value = '保存失败，请稍后重试。' }
  finally { saving.value = false }
}
async function download() {
  exporting.value = true
  try {
    const response = await fetch(requestURL(true), { signal: AbortSignal.timeout(8000), cache: 'no-store' })
    if (!response.ok) throw new Error()
    const report = await response.json()
    if (disposed) return
    const url = URL.createObjectURL(new Blob([JSON.stringify({ paths: routes, ...report }, null, 2)], { type: 'application/json' }))
    const a = document.createElement('a')
    a.href = url
    a.download = 'inbetween-traffic-' + report.now + '.json'
    a.click()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  } catch { feedback.value = '导出失败，请稍后重试。' }
  finally { exporting.value = false }
}
</script>

<template>
  <section class="traffic" :class="{ compact: room }">
    <header><Activity :size="18"/><strong>{{ room ? '本房间发送情况' : '上行与卡顿' }}</strong>
      <small v-if="data">{{ wallTime(data.now) }} 更新</small>
      <button v-if="!room && data" type="button" :disabled="exporting" @click="download"><Download :size="14"/>导出</button>
    </header>
    <p v-if="error" role="status">监控暂时无法更新，正在重试。播放不受影响。</p>
    <p v-else-if="!data">正在获取发送统计…</p>
    <template v-if="data">
      <template v-if="!room">
        <div v-if="choices.length" class="filters">
          <div v-for="(label, dim) in dims" :key="dim">
            <span>{{ label }}</span>
            <button :aria-pressed="!filters[dim]" type="button" @click="filter(dim, '')">全部</button>
            <button v-for="[value, text] in options(dim)" :key="value" type="button" :aria-pressed="filters[dim] === value"
              @click="filter(dim, value)">{{ text }}</button>
          </div>
        </div>
        <div class="metrics">
          <div>远端发送<strong>{{ mbps(remote(data.current)) }}</strong>
            <small v-if="data.reference">参考值的 {{ (remote(data.current) / 1250 / data.reference).toFixed(1) }}%</small></div>
          <div>5 分钟峰值<strong>{{ mbps(peak) }}</strong></div>
          <div>远端累计<strong>{{ formatBytes(remote(data.total)) }}</strong></div>
          <div>正在接收<strong>{{ receiving }} 个窗口</strong></div>
        </div>
        <TrafficChart :snapshot="data" @locate="focus = $event"/>
        <div class="paths"><div v-for="(label, i) in routes" :key="label">{{ label }}
          <b>{{ speedLabel(data.current[i]) }}</b><small>{{ formatBytes(data.total[i]) }}</small>
        </div></div>
        <p>远端仅含公网入口和 IPv6 直连。统计成功写出的视频数据，包含预载和重试。未筛选时从服务启动开始累计，筛选后只统计可关联的窗口。</p>
        <form @submit.prevent="save">
          <label>可用上行参考值 <input v-model="reference" inputmode="decimal" placeholder="选填" aria-label="可用上行参考值" @input="feedback = ''"> Mbps</label>
          <button type="submit" :disabled="saving">保存</button>
          <small role="status">{{ feedback || '留空清除，仅用于估算占比。' }}</small>
        </form>
        <h3>观看窗口</h3>
      </template>
      <p v-if="!viewers.length">暂无观看窗口</p>
      <article v-for="v in viewers" :key="v.id">
        <div><b>{{ v.user }} · {{ v.id.slice(0, 5) }}</b>
          <small>{{ room ? '' : v.name + ' · ' }}{{ v.live ? (v.fresh ? v.quality : '等待采样') : '已离开' }}</small></div>
        <div>{{ path(v) }}<b>发送 {{ speedLabel(sum(v.current)) }}</b></div>
        <div v-if="v.live && v.fresh"><span>可播 {{ clock(v.ahead) }}</span><span>预载 {{ clock(v.queued) }}</span></div>
      </article>
      <h3>{{ room ? '房间最近卡顿' : '最近卡顿与标记' }}</h3>
      <IncidentList :events="data.incidents" :focus="focus" @inspect="inspect"/>
    </template>
  </section>
</template>

<style scoped>
.traffic { border: 1px solid var(--line); background: var(--grain) var(--panel); background-blend-mode: soft-light;
  padding: clamp(18px, 2.5vw, 30px); margin-bottom: 24px; color: var(--muted); font-size: 13px; font-variant-numeric: tabular-nums; }
header, button, form, .filters div { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
header { color: var(--accent); margin-bottom: 14px; }
header strong { font: 700 21px var(--display); color: var(--ink); margin-right: auto; }
small { font-size: 12px; color: var(--muted); }
p { margin: 9px 0; font-size: 12px; line-height: 1.6; }
button { border: 1px solid var(--line); background: none; color: var(--ink); font-size: 12px; padding: 4px 10px; overflow-wrap: anywhere; }
button:hover, button[aria-pressed=true] { color: var(--on-accent); background: var(--accent); border-color: var(--accent); }
.filters { max-height: 155px; overflow: auto; margin-bottom: 14px; }
.filters div { gap: 5px; margin: 3px 0; }
.filters span { width: 38px; }
.filters button { border-color: transparent; padding: 3px 7px; }
.filters button[aria-pressed=true] { border-color: var(--line); }
.metrics, .paths { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 8px; padding-block: 14px; border-block: 1px solid var(--line); }
.metrics strong, .paths b { display: block; margin-top: 5px; color: var(--ink); }
.metrics strong { font: 600 clamp(14px, 1.45vw, 21px) var(--mono); }
.metrics div:first-child strong { color: var(--accent); }
.paths { grid-template-columns: repeat(5, 1fr); font-size: 12px; }
form { margin-top: 12px; }
input { width: 85px; color: var(--ink); border: 1px solid var(--edge); background: var(--field); font: 14px var(--mono); padding: 5px; }
h3 { margin: 20px 0 8px; font-size: 15px; color: var(--ink); }
article { border-top: 1px solid var(--line); padding: 10px 0; display: grid; grid-template-columns: 1.4fr 1fr 1fr; gap: 6px; overflow-wrap: anywhere; }
article div { display: grid; gap: 2px; }
article b { color: var(--ink); font-weight: 500; }
.compact { border: 0; border-top: 1px solid var(--line); padding: 14px 0 0; margin: 0; background: none; font-size: 12px; }
.compact header { margin-bottom: 9px; }
.compact header strong, .compact h3 { font-family: inherit; font-weight: 600; font-size: 13px; }
.compact article { grid-template-columns: 1fr 1fr; }
.compact article div:nth-child(2) { text-align: right; }
.compact article div:nth-child(3) { display: flex; justify-content: space-between; grid-column: span 2; }
.compact .incidents { max-height: 300px; overflow-y: auto; }
</style>
