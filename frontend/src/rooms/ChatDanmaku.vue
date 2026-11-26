<script setup>
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'

import UserAvatar from '../shared/UserAvatar.vue'

const props = defineProps({ messages: { type: Array, required: true }, interactive: Boolean })
const emit = defineEmits(['open'])
const lanes = ref([null, null, null])
let waiting = []

function enqueue(message) {
  if (document.hidden) return
  const free = lanes.value.indexOf(null)
  if (free === -1) waiting.push(message)
  else lanes.value[free] = message
}
function advance(lane, id) {
  if (lanes.value[lane]?.id === id) lanes.value[lane] = waiting.shift() || null
}
watch(() => props.messages, messages => {
  if (!lanes.value.some(Boolean)) return
  const retained = new Map(messages.map(message => [message.id, message]))
  waiting = waiting.map(message => retained.get(message.id)).filter(Boolean)
  lanes.value.forEach((message, lane) => {
    if (!message) return
    const current = retained.get(message.id)
    if (current) lanes.value[lane] = current
    else advance(lane, message.id)
  })
})
function visibilityChanged() {
  if (!document.hidden) return
  waiting = []
  lanes.value.fill(null)
}
onMounted(() => document.addEventListener('visibilitychange', visibilityChanged))
onBeforeUnmount(() => document.removeEventListener('visibilitychange', visibilityChanged))
defineExpose({ enqueue })
</script>

<template>
  <div class="danmaku" :aria-hidden="!interactive">
    <template v-for="(message, lane) in lanes" :key="lane">
      <component v-if="message" :is="interactive ? 'button' : 'div'" :key="message.id"
        class="danmaku-entry" :style="{ '--lane': lane }" :type="interactive ? 'button' : undefined"
        :aria-label="interactive ? '打开聊天，' + (message.nickname || message.username) + '：' + message.body : undefined"
        @click="interactive && emit('open')" @animationend.self="advance(lane, message.id)">
        <UserAvatar :name="message.nickname || message.username" :src="message.avatarUrl"/>
        <strong>{{ message.nickname || message.username }}</strong><span class="danmaku-text">{{ message.body }}</span>
      </component>
    </template>
  </div>
</template>

<style scoped>
.danmaku {
  position: absolute; inset: 0; z-index: 1; overflow: hidden; pointer-events: none;
  container-type: inline-size;
}
.danmaku-entry {
  --line-height: clamp(19px, 3.4cqw, 32px);
  position: absolute; left: 0; top: calc(clamp(4px, 3%, 24px) + var(--lane) * (var(--line-height) + 3px));
  display: flex; align-items: center; gap: .55em; width: max-content; max-width: min(94cqw, 48em);
  height: var(--line-height); padding: 0 .45em; border: 0; border-radius: 2px;
  color: #fff4d9; background: linear-gradient(90deg, #10181266, #10181233);
  font-family: inherit; font-size: clamp(14px, 2.4cqw, 22px); font-weight: 650; line-height: var(--line-height);
  text-shadow: 0 1px 3px #050805, 1px 0 2px #050805, -1px 0 2px #050805;
  white-space: nowrap; animation: danmaku-cross 9s linear both;
}
.danmaku-entry .avatar { width: calc(var(--line-height) - 3px); height: calc(var(--line-height) - 3px); font-size: .7em; text-shadow: none; }
.danmaku-entry strong, .danmaku-text { overflow: hidden; text-overflow: ellipsis; }
.danmaku-entry strong { flex: none; max-width: min(25cqw, 12em); color: var(--brass); font-size: .86em; }
button.danmaku-entry { pointer-events: auto; cursor: pointer; }
button.danmaku-entry:focus-visible {
  left: 6px; transform: none !important; animation-play-state: paused; outline-offset: 0;
}
@keyframes danmaku-cross {
  from { transform: translateX(100cqw); }
  to { transform: translateX(-100%); }
}
@container (min-width: 900px) { .danmaku-entry { animation-duration: 12s; } }
@media (prefers-reduced-motion: reduce) {
  .danmaku-entry { left: auto; right: 3%; animation: danmaku-still 5s linear both; }
  button.danmaku-entry:focus-visible { left: auto; }
  @keyframes danmaku-still { from, to { opacity: 1; } }
}
</style>
