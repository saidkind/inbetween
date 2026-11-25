import { ref } from 'vue'
import { apiFetch } from '../shared/session.js'

export function useRoomDraft(movies) {
  const name = ref('')
  const selection = ref('')
  const creating = ref(false)
  const createError = ref('')

  async function createRoom() {
    if (creating.value || !name.value.trim()) return
    if (selection.value && !movies.value.some(movie => movie.id === selection.value)) return
    creating.value = true
    createError.value = ''
    try {
      const response = await apiFetch('/api/rooms', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name: name.value, movieId: selection.value }),
      })
      const room = await response.json()
      if (!response.ok) throw new Error(room.error)
      name.value = selection.value = ''
      location.hash = 'room/' + room.id
    } catch (error) {
      createError.value = error.message || '创建房间失败。'
    } finally {
      creating.value = false
    }
  }

  return { name, selection, creating, createError, createRoom }
}
