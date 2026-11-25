import { ref, onMounted, onBeforeUnmount } from 'vue'
import { apiFetch } from '../shared/session.js'

export function useRoomInvite(roomId, onError) {
  const sharing = ref(false)
  function invitationOrigin(configured) {
    if (configured) {
      try {
        const url = new URL(configured)
        if (['https:', 'http:'].includes(url.protocol) && !url.username && !url.password) return url.origin
      } catch { /* Fall back to the current origin for an invalid setting. */ }
    }
    return location.origin
  }
  const invite = new URL('/#room/' + roomId, invitationOrigin(import.meta.env.VITE_PUBLIC_ORIGIN))
  const localInvite = ['localhost', '127.0.0.1', '[::1]'].includes(invite.hostname)
  const shareUrl = ref(invite.href)
  const copied = ref(false)
  const copyInput = ref(null)
  let copyTimer
  async function copyLink() {
    copied.value = false
    copyInput.value?.select()
    try {
      if (navigator.clipboard?.writeText) await navigator.clipboard.writeText(shareUrl.value)
      else if (!document.execCommand('copy')) throw new Error()
      copied.value = true
      clearTimeout(copyTimer)
      copyTimer = setTimeout(() => copied.value = false, 2200)
    } catch { onError('请选中并手动复制放映链接。') }
  }
  onMounted(async () => {
    if (localInvite) {
      try {
        const hosts = await (await apiFetch('/api/connection')).json()
        if (hosts.length) {
          const url = new URL(invite)
          url.hostname = hosts[0]
          shareUrl.value = url.href
        }
      } catch { /* The current URL remains available. */ }
    }
  })
  onBeforeUnmount(() => clearTimeout(copyTimer))
  return { sharing, localInvite, shareUrl, copied, copyInput, copyLink }
}
