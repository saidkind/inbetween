import { computed, ref, onMounted, onBeforeUnmount } from 'vue'
import { apiFetch } from '../shared/session.js'
import { settings, loadSettings } from '../shared/settings.js'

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
  const invite = computed(() => new URL('/#room/' + roomId,
    invitationOrigin(settings.value.roomOrigin || import.meta.env.VITE_PUBLIC_ORIGIN)))
  const localInvite = computed(() => ['localhost', '127.0.0.1', '[::1]'].includes(invite.value.hostname))
  const lanHost = ref('')
  const shareUrl = computed(() => {
    const url = new URL(invite.value.href)
    if (localInvite.value && lanHost.value) url.hostname = lanHost.value
    return url.href
  })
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
    await loadSettings()
    if (localInvite.value) {
      try {
        const hosts = await (await apiFetch('/api/connection')).json()
        if (hosts.length) lanHost.value = hosts[0]
      } catch { /* The current URL remains available. */ }
    }
  })
  onBeforeUnmount(() => clearTimeout(copyTimer))
  return { sharing, localInvite, shareUrl, copied, copyInput, copyLink }
}
