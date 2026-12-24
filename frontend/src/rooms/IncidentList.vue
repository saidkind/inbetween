<script setup>
import { nextTick, ref, watch } from 'vue'
import { ChevronDown } from 'lucide-vue-next'
import { speedLabel } from './watchStatus.js'
import { clock } from './playbackClock.js'
import { wallTime, incidentTitle, evidence, reason, eventId, mbps } from './incidentLabels.js'

const props = defineProps({ events: Array, focus: String })
const emit = defineEmits(['inspect'])
const selected = ref('')
watch(selected, id => emit('inspect', id))
const list = ref()
watch(() => props.focus, async id => {
  if (!id) return
  selected.value = id
  await nextTick()
  list.value?.querySelector('[aria-expanded=true]')?.scrollIntoView({ block: 'nearest' })
}, { immediate: true })
const timing = n => n != null && n >= 0 ? n + ' ms' : '—'
</script>

<template>
  <div class="incidents" ref="list">
    <p v-if="!events.length">暂无卡顿记录</p>
    <article v-for="event in events" :key="eventId(event)">
      <button type="button" :aria-expanded="selected === eventId(event)"
        @click="selected = selected === eventId(event) ? '' : eventId(event)">
        <time>{{ wallTime(event.at) }}</time>
        <span><small v-if="event.id">{{ event.user }} · {{ event.name }} · {{ event.id.slice(0, 5) }}</small>
          {{ incidentTitle(event) }}<small>{{ reason(event)[0] }}</small></span>
        <ChevronDown :size="15"/>
      </button>
      <div v-if="selected === eventId(event)" class="finding">
        <strong>影片 {{ clock(event.sample.position) }} · {{ reason(event)[1] }}</strong>
        <p>{{ evidence(event) }}。{{ reason(event)[2] }}</p>
        <p v-if="event.synced">此次停顿随后进入房间同步等待。</p>
        <dl>
          <dt>近期接收 / 服务端发送</dt><dd>{{ speedLabel(event.sample.download) }} / {{ speedLabel(event.sample.upload) }}</dd>
          <dt>下载上限 / 近 3 秒限速等待</dt><dd>{{ event.sample.limit ? speedLabel(event.sample.limit) : '不限' }} / {{ timing(event.sample.wait) }}</dd>
          <template v-if="event.sample.seq">
            <dt>分片 / 重试</dt><dd>#{{ event.sample.seq }} / {{ event.sample.retries }} 次</dd>
            <dt>近期码率</dt><dd>{{ event.sample.rate ? mbps(event.sample.rate / 8) : '—' }}</dd>
            <dt>首字节 / 收齐 / 写入</dt><dd>{{ timing(event.sample.first) }} / {{ timing(event.sample.received) }} / {{ timing(event.sample.append) }}</dd>
            <dt v-if="event.sample.generated >= 0">生成耗时 / 已就绪</dt><dd v-if="event.sample.generated >= 0">{{ timing(event.sample.generated) }} / {{ timing(event.sample.ready) }}</dd>
          </template>
          <template v-if="event.sample.encode">
            <dt>近期转码速度</dt><dd>{{ event.sample.encode }}×{{ event.sample.held ? ' · 主动等待' : '' }}{{ event.sample.reused ? ' · 复用任务' : '' }}</dd>
          </template>
          <dt>画面状态</dt><dd>{{ event.sample.pip ? '画中画' : event.sample.hidden ? '后台或计时受限' : '前台' }} · {{ event.sample.frame == null ? '暂无帧时间' : clock(event.sample.frame) }}</dd>
          <dt>近期掉帧 / 主线程长任务</dt><dd>{{ event.sample.dropped ?? '—' }} / {{ timing(event.sample.blocked) }}</dd>
        </dl>
        <details v-if="event.trace?.length">
          <summary>前后采样 · {{ event.trace.length }} 条</summary>
          <div class="samples">
            <table><thead><tr><th>时间</th><th>可播</th><th>接收</th><th>发送</th></tr></thead>
              <tbody><tr v-for="p in event.trace" :key="p.at">
                <td>{{ wallTime(p.at) }}</td><td>{{ p.ahead.toFixed(1) }}s</td>
                <td>{{ speedLabel(p.download) }}</td><td>{{ speedLabel(p.upload) }}</td>
              </tr></tbody>
            </table>
          </div>
        </details>
      </div>
    </article>
  </div>
</template>

<style scoped>
.incidents { font-size: 12px; color: var(--muted); font-variant-numeric: tabular-nums; }
article { border-top: 1px solid var(--line); }
button { display: flex; align-items: center; text-align: left; width: 100%; padding: 8px 0; gap: 10px; color: var(--ink); background: none; border: none; }
button[aria-expanded=true] svg { transform: rotate(180deg); }
time { color: var(--accent); font: 12px var(--mono); }
svg { flex: none; margin-left: auto; }
button span { overflow-wrap: anywhere; }
button small { display: block; color: var(--muted); font-size: 12px; }
.finding { border-left: 2px solid var(--accent); padding: 5px 0 5px 10px; margin-bottom: 12px; }
strong, dd { color: var(--ink); }
p { margin: 5px 0; line-height: 1.55; }
dl { margin: 8px 0; display: grid; grid-template-columns: auto 1fr; gap: 3px; }
dd { margin: 0; text-align: right; }
summary, button:hover { cursor: pointer; color: var(--accent); }
.samples { max-height: 180px; overflow: auto; }
table { width: 100%; font-size: 11px; text-align: right; white-space: nowrap; }
th { text-align: right; }
</style>
