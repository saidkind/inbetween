<script setup>
import { computed } from 'vue'
import { Check, Pause, Play } from 'lucide-vue-next'
import { reason } from './incidentLabels.js'
import { clock } from './playbackClock.js'

const props = defineProps({ audience: { type: Object, required: true }, username: String, resumeAt: Number, diagnostic: Object, ahead: Number })
const emit = defineEmits(['command', 'details'])
const opening = computed(() => props.audience.phase === 'ready')
const offline = computed(() => props.audience.phase === 'offline')
const me = computed(() => props.audience.people.find(p => p.username === props.username))
const name = person => person === props.username ? '自己' : person
function progress(p) {
  if (!p.state) return '状态更新中'
  if (p.state === 'error') return '影片加载失败'
  if (p.state === 'blocked') return '等待加入播放'
  if (!p.duration) return '加载中'
  if (p.state === 'ended') return '已到片尾'
  if (p.state === 'loading' && p.ahead >= 10) return '加载中'
  const target = Math.min(10, p.duration - p.position)
  if (p.ahead + 0.05 < target) return '已缓冲 ' + Math.floor(p.ahead) + ' / ' + Math.ceil(target) + ' 秒'
  if (opening.value && !p.ready) return '等待确认'
  return '已就绪'
}
</script>
<template>
  <section class="watch-prompt" aria-label="同步放映">
    <div aria-live="polite">
      <strong v-if="offline">{{ audience.waitingFor }} {{ audience.people.some(p => p.username === audience.waitingFor) ? '已重新连接' : '已断开连接' }}</strong>
      <strong v-else-if="audience.countdown">{{ opening ? '即将同步开播' : '即将继续播放' }} <b>{{ audience.countdown }}</b></strong>
      <strong v-else-if="opening">准备放映<span v-if="resumeAt"> · {{ clock(resumeAt) }}</span></strong>
      <strong v-else>正在等待 {{ name(audience.waitingFor) }} 缓冲</strong>
    </div>
    <p v-if="offline">已停止倒计时，请手动继续。</p>
    <ul v-else>
      <li v-for="p in audience.people.filter(person => person.participating)" :key="p.username">
        <span>{{ name(p.username) }}</span>
        <span><Check v-if="p.ready" :size="14"/> {{ progress(p) }}</span>
      </li>
    </ul>
    <p v-if="!opening && !offline">
      本机连续可播 {{ clock(ahead) }}
      <button v-if="diagnostic && audience.waitingFor === username" type="button" class="watch-reason" @click="emit('details')">{{ reason(diagnostic)[0] }} · 详情</button>
    </p>
    <div class="watch-actions">
      <template v-if="opening">
        <button class="primary" type="button" @click="emit('command', me?.ready ? 'unready' : 'ready')">
          <Check :size="16"/>{{ me?.ready ? '取消准备' : '我准备好了' }}
        </button>
        <button v-if="resumeAt" type="button" class="secondary" @click="emit('command','restart')">从头准备</button>
      </template>
      <template v-else>
        <button class="primary" type="button" @click="emit('command','continue')"><Play :size="14"/>{{ offline ? '继续播放' : '不再等待，继续播放' }}</button>
        <button class="secondary" type="button" @click="emit('command','pause')"><Pause :size="14"/>保持暂停</button>
      </template>
    </div>
  </section>
</template>
<style scoped>
.watch-prompt {
  position: absolute; z-index: 2; top: 50%; left: 50%; transform: translate(-50%,-50%);
  width: min(370px,94%); max-height: 80%; overflow: auto; overscroll-behavior: contain;
  padding: 18px 22px; text-align: center; background: #18211df7; color: var(--ink);
  border: 1px solid #75816d; border-radius: 5px; box-shadow: 0 6px 24px #0005;
}
.watch-reason { background: none; border: 0; color: var(--accent); }
.watch-prompt strong { font: 700 20px/1.4 var(--display); overflow-wrap: anywhere; }
.watch-prompt b { color: var(--accent); font: 700 24px/1 var(--mono); }
.watch-prompt ul { list-style: none; padding: 0; margin: 10px 0 14px; max-height: 110px; overflow:auto; }
.watch-prompt li { display:flex; align-items:center; justify-content:space-between; gap:12px; margin: 5px 0; font-size: 14px; }
.watch-prompt li span:first-child { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.watch-prompt li span:last-child { display: flex; align-items: center; gap: 4px; color: #90ceba; flex: none; }
.watch-prompt p { font-size: 13px; margin: 7px 0 14px; color: var(--muted); }
.watch-actions { display: flex; flex-wrap: wrap; gap: 8px; justify-content: center; }
.watch-actions button { font-size: 13px; min-height: 35px; padding: 6px 12px; }
@container (max-width: 500px) {
  .watch-prompt { padding: 8px 10px; max-height: 96%; }
  .watch-reason { background: none; border: 0; color: var(--accent); }
.watch-prompt strong { font-size: 16px; }
  .watch-prompt ul { margin:4px 0; }
  .watch-actions button { padding: 3px 6px; min-height: 28px; }
}
</style>
