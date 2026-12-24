<script setup>
import IncidentList from './IncidentList.vue'
import TrafficPanel from '../settings/TrafficPanel.vue'
import { computed, ref, watch } from 'vue'
import { Activity, ChevronDown, X } from 'lucide-vue-next'
import { clock } from './playbackClock.js'
import { progressGap, speedLabel } from './watchStatus.js'

const props = defineProps({ audience: Object, username: String, overlay: Boolean, connected: Boolean,
  observer: Object, roomId: String, canManage: Boolean, focus: String })
const emit = defineEmits(['command', 'close', 'export'])
const expanded = ref(false)
watch(() => props.focus, id => { if (id) expanded.value = true }, { immediate: true })
const local = computed(() => props.observer.state)
const states = { playing: '播放中', paused: '已暂停', buffering: '缓冲中', loading: '加载中', blocked: '待加入播放', ended: '播放结束', error: '无法播放', aligning: '同步中' }
const routes = { checking: '检测线路中', direct: 'IPv6 直连', server: '服务器', fallback: '服务器 · 已回退' }
const modes = { active: '已生效', off: '已关闭', preparing: '准备中', fallback: '未生效' }
const settings = [
  { key: 'waitEnabled', label: '卡顿时一起暂停', hint: '卡顿 3 秒后暂停，双方缓冲充足再继续' },
  { key: 'readyEnabled', label: '准备就绪后开播', hint: '开场前逐人确认，单人可直接播放' },
]
const people = computed(() => [...(props.audience?.people || [])].sort((a,b) =>
  Number(b.username === props.username) - Number(a.username === props.username)))
const gap = computed(() => progressGap(people.value))
const summary = computed(() => {
  if (!props.connected) return '连接中…'
  if (props.audience?.phase === 'ready') return '准备开场'
  if (props.audience?.phase === 'buffer') return '同步等待中'
  if (people.value.some(p => p.state === 'buffering')) return '有人在缓冲'
  if (people.value.length === 1) return '单人观看'
  return gap.value === null ? '状态更新中' : '相差 ' + gap.value.toFixed(2) + ' 秒'
})
</script>

<template>
  <section class="panel watch-status" :class="{ overlay }" aria-label="观影状态">
    <button type="button" class="watch-heading" :aria-expanded="expanded || overlay"
      :aria-label="overlay ? '收起观影状态' : '观影状态'" @click="overlay ? emit('close') : expanded = !expanded">
      <Activity :size="19"/><strong>观影状态</strong><span>{{ summary }}</span>
      <X v-if="overlay" :size="17"/><ChevronDown v-else :size="16" :class="{ up: expanded }"/>
    </button>
    <div v-if="expanded || overlay" class="watch-details">
      <p v-if="!connected" role="status">与房间的连接已断开，正在重连…</p>
      <section class="personal">
        <div class="reading-heading"><strong>最近卡顿 · 本机</strong>
          <button type="button" @click="observer.mark">刚才有卡顿</button>
          <button type="button" @click="emit('export')">导出诊断</button>
        </div>
        <div class="reading-line"><span>连续可播 <b>{{ clock(local.ahead) }}</b></span><span>另有预载 {{ clock(local.queued) }}</span></div>
        <div class="reading-line"><span>接收 {{ speedLabel(local.download) }}</span><span>发送 {{ speedLabel(local.upload) }}</span></div>
        <IncidentList :events="local.history" :focus="focus"/>
      </section>
      <article v-for="person in people" :key="person.username" class="watch-person">
        <div class="reading-heading">
          <strong>{{ person.username === username ? '自己' : person.username }}</strong>
          <span :class="person.state">{{ states[person.state] || '状态更新中' }}</span>
          <time v-if="person.state">{{ clock(person.position) }}</time>
        </div>
        <template v-if="person.state">
          <div class="reading-line"><span>{{ routes[person.route] || '—' }}</span><span>近期下载 {{ speedLabel(person.speed) }}</span></div>
          <div class="reading-line" v-if="person.quality"><span>播放画质</span><span>{{ person.quality }}</span></div>
          <div class="reading-line"><span>5 分钟缓冲 · {{ modes[person.stream] || '—' }}</span><span>连续可播 <b>{{ clock(person.ahead) }}</b></span></div>
        </template>
      </article>
      <p v-if="gap !== null">观众进度相差约 {{ gap.toFixed(2) }} 秒</p>
      <button v-for="option in settings" :key="option.key" type="button" class="watch-setting" role="switch"
        :aria-label="option.label" :aria-checked="!!audience?.[option.key]" :disabled="!connected || !audience"
        @click="emit('command', option.key, audience[option.key] ? 0 : 1)">
        <span>{{ option.label }}<small>{{ option.hint }}</small></span>
        <span class="stream-track" aria-hidden="true"></span>
      </button>
      <p>两项设置对整个房间生效。</p>
      <TrafficPanel v-if="canManage" :room="roomId"/>
    </div>
  </section>
</template>

<style scoped>
.personal { padding: 8px 0; }
.personal button { border: none; background: none; color: var(--accent); padding: 3px 0; font-size: 12px; }
.personal button:first-of-type { margin-left: auto; }
.personal button:hover { text-decoration: underline; }
.personal .incidents { max-height: 320px; overflow-y: auto; margin-top: 8px; }
.watch-status { min-width: 0; padding: 0 18px; }
.watch-status.overlay {
  position: absolute; z-index: 5; top: 20px; right: 20px; width: min(360px, 92%);
  max-height: calc(100% - 108px); overflow: auto; overscroll-behavior: contain;
  background: #18211df7; box-shadow: 0 6px 24px #0005;
}
.watch-heading, .watch-setting {
  display: flex; align-items: center; width: 100%; padding: 13px 0; border: 0;
  color: var(--ink); background: none; gap: 8px; text-align: left;
}
.watch-heading strong { font: 700 19px var(--display); }
.watch-heading span { margin-left: auto; color: var(--muted); font-size: 12px; font-variant-numeric: tabular-nums; }
.watch-heading svg:first-child, .watch-heading:hover { color: var(--accent); }
.up { transform: rotate(180deg); }
.watch-details { padding-bottom: 14px; }
.watch-details p { color: var(--muted); font-size: 12px; margin: 2px 0 8px; }
.watch-person, .watch-setting { padding: 11px 0; border-top: 1px solid var(--line); }
.reading-heading, .reading-line { display: flex; align-items: baseline; gap: 8px; font-size: 13px; }
.reading-heading strong { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.reading-heading span { flex: none; color: var(--muted); font-size: 12px; }
.reading-heading .playing { color: var(--live); }
.reading-heading .buffering, .reading-heading .blocked { color: var(--accent); }
.reading-heading .error { color: var(--danger); }
.reading-heading time { margin-left: auto; font: 13px var(--mono); }
.reading-line { justify-content: space-between; flex-wrap: wrap; gap: 3px 8px; font-size: 12px; color: var(--muted); margin-top: 4px; }
.reading-line b { color: #90ceba; font: 12px var(--mono); }
.watch-setting { justify-content: space-between; font-size: 14px; }
.watch-setting small { display: block; color: var(--muted); margin-top: 3px; font-size: 12px; }
.watch-setting .stream-track { flex: none; }
.watch-setting[aria-checked=true] .stream-track { background: var(--accent); border-color: var(--accent); }
.watch-setting[aria-checked=true] .stream-track::before { transform: translateX(18px); background: var(--on-accent); }
</style>
