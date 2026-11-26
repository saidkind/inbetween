<script setup>
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { MessageSquare, MoreHorizontal, Send, X } from 'lucide-vue-next'
import { formatChatTime } from './chatTime.js'
import UserAvatar from '../shared/UserAvatar.vue'
import DeleteItem from '../shared/DeleteItem.vue'

const props = defineProps({
  chat: { type: Object, required: true }, base: String, username: String, canManage: Boolean,
  active: Boolean, overlay: Boolean,
})
const emit = defineEmits(['close'])
const list = ref(null)
const menuId = ref(null)
const closeButton = ref(null)
const following = ref(true)
let inView = false
let visibility
let resize

function seen() {
  if (props.active && inView && !document.hidden && following.value) props.chat.markRead()
}
function followLatest() {
  const el = list.value
  if (!props.active) return
  following.value = true
  if (!el?.clientHeight) return
  el.scrollTop = el.scrollHeight
  seen()
}
function onScroll() {
  const el = list.value
  if (!props.active || !el?.clientHeight) return
  following.value = el.scrollHeight - el.scrollTop - el.clientHeight <= 4
  seen()
}
function fitList() {
  if (following.value) followLatest()
}
watch(() => props.chat.messages, fitList, { flush: 'post' })
watch([() => props.active, () => props.overlay], followLatest, { flush: 'post' })
onMounted(() => {
  visibility = new IntersectionObserver(([entry]) => {
    inView = entry.isIntersecting
    seen()
  })
  visibility.observe(list.value)
  resize = new ResizeObserver(fitList)
  resize.observe(list.value)
  document.addEventListener('visibilitychange', seen)
  fitList()
})
onBeforeUnmount(() => {
  visibility?.disconnect()
  resize?.disconnect()
  document.removeEventListener('visibilitychange', seen)
})
defineExpose({ focusClose: () => closeButton.value?.focus({ preventScroll: true }) })
</script>

<template>
  <section v-show="active" class="panel sync-panel room-chat" :class="{ overlay }" aria-labelledby="chat-heading">
    <div class="panel-heading">
      <h2 id="chat-heading"><MessageSquare :size="20" aria-hidden="true"/>聊天室</h2>
      <button v-if="overlay" ref="closeButton" type="button" class="chat-close" aria-label="收起聊天" @click="emit('close')"><X :size="18"/></button>
    </div>
    <p v-if="chat.closed" class="voice-status" role="status">房间已删除，聊天结束。</p>
    <template v-else>
      <ul ref="list" class="chat-list" role="log" aria-live="polite" aria-relevant="additions" @scroll.passive="onScroll">
        <li v-if="!chat.messages.length" class="chat-empty">还没有消息，打个招呼吧。</li>
        <li v-for="message in chat.messages" :key="message.id" class="chat-item" :class="{ own: message.username === username }">
          <UserAvatar :name="message.nickname || message.username" :src="message.avatarUrl"/>
          <div class="chat-meta">
            <strong :title="message.nickname || message.username">{{ message.nickname || message.username }}</strong>
            <time :datetime="message.createdAt">{{ formatChatTime(message.createdAt) }}</time>
            <button v-if="canManage" type="button" class="chat-menu" :aria-label="'管理 ' + (message.nickname || message.username) + ' 的消息'"
              :aria-expanded="menuId === message.id" @click="menuId = menuId === message.id ? null : message.id">
              <MoreHorizontal :size="17" aria-hidden="true"/>
            </button>
          </div>
          <p class="chat-body">{{ message.body }}</p>
          <DeleteItem v-if="canManage && menuId === message.id" :endpoint="base + '/messages/' + message.id"
            label="删除消息" :name="message.body" consequence="删除后，房间里的所有人都看不到这条消息。" @deleted="chat.removed(message.id)"/>
        </li>
      </ul>
      <button v-if="!following" type="button" class="chat-more" @click="followLatest">{{ chat.unread.length ? chat.unread.length + ' 条新消息' : '回到最新消息' }} ↓</button>
      <form class="chat-form" @submit.prevent="chat.send">
        <input v-model="chat.draft" maxlength="500" placeholder="说点什么…" aria-label="聊天内容" autocomplete="off" enterkeyhint="send">
        <button class="secondary" :disabled="chat.sending || !chat.draft.trim()" :aria-label="chat.sending ? '正在发送' : '发送'"><Send :size="16" aria-hidden="true"/><span>发送</span></button>
      </form>
      <p v-if="chat.error" class="error" role="alert">{{ chat.error }}</p>
    </template>
  </section>
</template>
