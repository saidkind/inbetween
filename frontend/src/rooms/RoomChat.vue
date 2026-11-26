<script setup>
import { computed, nextTick, ref, watch } from 'vue'
import { MessageSquare, Send, X } from 'lucide-vue-next'
import { formatChatTime } from './chatTime.js'

const props = defineProps({
  messages: { type: Array, required: true },
  sending: Boolean,
  error: String,
  closed: Boolean,
  username: String,
  overlay: Boolean,
})
const emit = defineEmits(['send', 'seen', 'close'])
const draft = ref('')
const list = ref(null)
const atBottom = ref(true)
const pending = ref(0)

const canSend = computed(() => !props.sending && !!draft.value.trim())

async function toBottom() {
  await nextTick()
  const el = list.value
  if (el) el.scrollTop = el.scrollHeight
  pending.value = 0
  emit('seen')
}
function onScroll() {
  const el = list.value
  if (!el) return
  atBottom.value = el.scrollHeight - el.scrollTop - el.clientHeight < 40
  if (atBottom.value) emit('seen')
}
watch(() => props.messages.length, () => {
  if (atBottom.value) toBottom()
  else pending.value++
})
watch(atBottom, value => { if (value) pending.value = 0 })
function submit() {
  if (!canSend.value) return
  const text = draft.value
  draft.value = ''
  atBottom.value = true
  emit('send', text)
  toBottom()
}
defineExpose({ focus: () => list.value?.parentElement?.querySelector('input')?.focus() })
</script>

<template>
  <section class="panel sync-panel room-chat" :class="{ overlay }" aria-labelledby="chat-heading">
    <div class="panel-heading">
      <h2 id="chat-heading"><MessageSquare :size="20" aria-hidden="true"/>聊天室</h2>
      <button v-if="overlay" type="button" class="chat-close" aria-label="收起聊天" @click="emit('close')"><X :size="18"/></button>
    </div>
    <p v-if="closed" class="voice-status" role="status">房间已删除，聊天结束。</p>
    <template v-else>
      <ul ref="list" class="chat-list" role="log" aria-live="polite" aria-relevant="additions" @scroll.passive="onScroll">
        <li v-if="!messages.length" class="chat-empty">还没有消息，打个招呼吧。</li>
        <li v-for="message in messages" :key="message.id" class="chat-item" :class="{ own: message.username === username }">
          <div class="chat-meta">
            <strong>{{ message.username }}</strong>
            <time :datetime="message.createdAt">{{ formatChatTime(message.createdAt) }}</time>
          </div>
          <p class="chat-body">{{ message.body }}</p>
        </li>
      </ul>
      <button v-if="pending > 0" type="button" class="chat-more" @click="toBottom">{{ pending }} 条新消息 ↓</button>
      <form class="chat-form" @submit.prevent="submit">
        <input v-model="draft" maxlength="500" :disabled="sending" placeholder="说点什么…" aria-label="聊天内容" autocomplete="off" enterkeyhint="send">
        <button class="secondary" :disabled="!canSend" :aria-label="sending ? '正在发送' : '发送'"><Send :size="16" aria-hidden="true"/><span>发送</span></button>
      </form>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
    </template>
  </section>
</template>
