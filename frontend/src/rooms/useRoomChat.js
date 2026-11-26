import { onBeforeUnmount, ref } from 'vue'
import { apiFetch } from '../shared/session.js'

// One SSE connection per room drives every place the conversation is shown.
export function useRoomChat(base, roomId, attending = () => true) {
  const messages = ref([])
  const unread = ref(0)
  const sending = ref(false)
  const error = ref('')
  const closed = ref(false)
  let source = null

  function add(message) {
    if (messages.value.some(item => item.id === message.id)) return
    messages.value = [...messages.value, message]
    if (!attending()) unread.value++
  }

  function markRead() {
    unread.value = 0
  }

  async function send(text) {
    const body = String(text).trim()
    if (!body || sending.value) return false
    sending.value = true
    error.value = ''
    try {
      const response = await apiFetch(base + '/messages', {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ body }),
      })
      const data = await response.json()
      if (!response.ok) throw new Error(data.error)
      add(data)
      return true
    } catch (e) {
      error.value = e instanceof TypeError ? '连接失败，请稍后重试。' : e.message
      return false
    } finally {
      sending.value = false
    }
  }

  // EventSource reconnects on its own and resumes from Last-Event-ID, so the
  // server only has to send what the page missed.
  source = new EventSource(base + '/chat')
  source.onmessage = event => {
    try { add(JSON.parse(event.data)) } catch { /* A malformed frame is skipped. */ }
  }
  source.addEventListener('removed', event => {
    try {
      const { id } = JSON.parse(event.data)
      messages.value = messages.value.filter(item => item.id !== id)
    } catch { /* A malformed frame is skipped. */ }
  })
  source.addEventListener('deleted', () => {
    closed.value = true
    source.close()
  })
  // A browser that suspends EventSource leaves closed=false; reopening is automatic.
  onBeforeUnmount(() => source?.close())

  return { messages, unread, sending, error, closed, send, markRead }
}
