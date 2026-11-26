import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { apiFetch } from '../shared/session.js'

export function useRoomChat(base, username, onIncoming) {
  const messages = shallowRef([])
  const draft = ref('')
  const sending = ref(false)
  const error = ref('')
  const closed = ref(false)
  const lastRead = ref(0)
  const unread = computed(() => messages.value.filter(m => m.id > lastRead.value && m.username !== username))
  let initialized = false
  let source

  function markRead() {
    lastRead.value = Math.max(lastRead.value, messages.value.at(-1)?.id || 0)
  }
  function removed(id) {
    messages.value = messages.value.filter(m => m.id !== id)
  }
  function history(event) {
    const batch = JSON.parse(event.data)
    const byId = new Map(messages.value.map(message => [message.id, message]))
    for (const message of batch.messages) {
      byId.set(message.id, message)
    }
    messages.value = batch.ids.map(id => byId.get(id)).filter(Boolean).map(message => {
      const profile = batch.profiles?.[message.userId]
      return profile ? { ...message, ...profile } : message
    })
    if (!initialized) markRead()
    initialized = true
  }
  function receive(event) {
    const message = JSON.parse(event.data)
    if (message.id <= (messages.value.at(-1)?.id || 0)) return
    messages.value = [...messages.value.slice(-499), message]
    if (message.username !== username) onIncoming(message)
  }

  async function send() {
    const text = draft.value
    if (!text.trim() || sending.value || closed.value) return
    sending.value = true
    error.value = ''
    try {
      const response = await apiFetch(base + '/messages', {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ body: text.trim() }),
      })
      if (!response.ok) throw new Error((await response.json()).error)
      if (draft.value === text) draft.value = ''
      // The stream delivers our messages in the same order as everyone else's.
    } catch (e) {
      error.value = e instanceof TypeError ? '连接失败，请稍后重试。' : e.message
    } finally {
      sending.value = false
    }
  }

  onMounted(() => {
    source = new EventSource(base + '/chat?history=sync')
    source.addEventListener('history', history)
    source.onmessage = receive
    source.addEventListener('profile', event => {
      const profile = JSON.parse(event.data)
      messages.value = messages.value.map(message => message.userId === profile.userId ? { ...message, ...profile } : message)
    })
    source.addEventListener('removed', event => removed(JSON.parse(event.data).id))
    source.addEventListener('deleted', () => {
      closed.value = true
      source.close()
    })
  })
  onBeforeUnmount(() => source?.close())
  return { messages, unread, draft, sending, error, closed, send, removed, markRead }
}
