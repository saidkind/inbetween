import { ref } from 'vue'
import { apiFetch } from './session.js'

// Matches the server default, so the upload form can render before the request
// finishes and still shows a sensible limit if it fails.
export const DEFAULT_MAX_UPLOAD_BYTES = 8 * 1024 ** 3
export const DEFAULT_UPLOAD_RANGE = { minBytes: 1 * 1024 ** 3, maxBytes: 100 * 1024 ** 3 }

export const settings = ref({ maxUploadBytes: DEFAULT_MAX_UPLOAD_BYTES, uploadRange: DEFAULT_UPLOAD_RANGE })
let pending = null

export async function loadSettings() {
  if (!pending) {
    pending = apiFetch('/api/settings')
      .then(async response => {
        if (!response.ok) throw new Error('settings unavailable')
        applySettings(await response.json())
        return settings.value
      })
      .catch(() => {
        pending = null
        return null
      })
  }
  return pending
}

// The admin form gets the saved view back, so one request updates every reader.
export function applySettings(view) {
  if (!view || !(Number(view.maxUploadBytes) > 0)) return
  settings.value = {
    roomOrigin: view.roomOrigin || '',
    maxUploadBytes: Number(view.maxUploadBytes),
    uploadRange: view.uploadRange || settings.value.uploadRange || DEFAULT_UPLOAD_RANGE,
  }
}
