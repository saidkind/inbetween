import { onBeforeUnmount, ref, shallowRef, watch } from 'vue'

export function useDocumentPip(screen) {
  const supported = typeof window.documentPictureInPicture?.requestWindow === 'function'
  const body = shallowRef(null)
  const opening = ref(false)
  let pipWindow
  let disposed = false

  function close() {
    body.value = null
    pipWindow?.close()
    pipWindow = null
  }

  async function open() {
    if (opening.value || body.value) return
    const playerScreen = screen.value
    opening.value = true
    try {
      const win = await window.documentPictureInPicture.requestWindow({ width: 480, height: 310 })
      if (disposed || !playerScreen || playerScreen !== screen.value || win.closed) {
        win.close()
        return
      }
      pipWindow = win
      win.addEventListener('pagehide', () => {
        if (pipWindow !== win) return
        body.value = null
        pipWindow = null
      }, { once: true })
      const doc = win.document
      doc.documentElement.lang = document.documentElement.lang
      doc.title = document.title
      // Keep the app theme and any already-loaded renderer styles in the new document.
      for (const sheet of document.head.querySelectorAll('link[rel~="stylesheet"], style')) {
        doc.head.append(sheet.cloneNode(true))
      }
      doc.body.classList.add('pip-room')
      body.value = doc.body
    } catch (error) {
      close()
      throw error
    } finally {
      opening.value = false
    }
  }

  watch(screen, element => { if (!element) close() })
  onBeforeUnmount(() => { disposed = true; close() })
  return { supported, body, opening, open, close }
}
