<script setup>
import { apiFetch } from '../shared/session.js'
import { ref, onMounted, onBeforeUnmount, watch } from 'vue'
import { withScriptResolution } from './assResolution.js'
import { syncAssAnimations } from './subtitleClock.js'
import { attachPgs } from './pgsPlayback.js'
import { assText, buildAssIndex } from './assDialogue.js'
import { recentSubtitles } from './recentSubtitles.js'

const props = defineProps({ video: HTMLVideoElement, src: String, kind: String, offset: Number, scale: Number })
const emit = defineEmits(['error', 'status'])
const container = ref(null)
const abort = new AbortController()
let styled, bitmap
let dialogues

defineExpose({
  recent(time) {
    // undefined while preparing, null on failure, [] in a quiet scene.
    if (!dialogues) return dialogues
    return recentSubtitles(dialogues, time, assText, props.offset)
  },
})

function applyOffset() {
  if (styled) styled.delay = props.offset
  bitmap?.setOffset(props.offset)
}
watch(() => props.offset, applyOffset)

onMounted(async () => {
  try {
    if (props.kind === 'ass') {
      const [{ default: ASS }, response] = await Promise.all([
        import('assjs'), apiFetch(props.src, { signal: abort.signal }),
      ])
      if (!response.ok) throw new Error('subtitle unavailable')
      const script = await response.text()
      if (abort.signal.aborted) return
      // ASS.js normally installs its global style in the opener. A track can
      // also be enabled for the first time after the player has moved to PiP.
      const targetDoc = container.value.ownerDocument
      if (targetDoc !== document && !targetDoc.getElementById('ASS-global-style')) {
        const { default: css } = await import('assjs/src/global.css?inline')
        if (abort.signal.aborted) return
        for (const doc of [document, container.value.ownerDocument]) {
          if (doc.getElementById('ASS-global-style')) continue
          const style = doc.createElement('style')
          style.id = 'ASS-global-style'
          style.textContent = css
          doc.head.append(style)
        }
      }
      styled = new ASS(withScriptResolution(script), props.video, { container: container.value })
      applyOffset()
      // A track added mid-film missed the playing event that starts ASS.js's frame loop.
      if (!props.video.paused && props.video.readyState >= 3) props.video.dispatchEvent(new Event('playing'))
      syncAssAnimations(props.video, container.value, abort.signal)
      // The extra index must never delay or disable the ASS renderer.
      buildAssIndex(script, abort.signal).then(entries => {
        if (!abort.signal.aborted) dialogues = entries
      }).catch(() => { dialogues = null })
    } else {
      emit('status', { phase: 'loading' })
      const [{ PgsRenderer }, { default: workerUrl }] = await Promise.all([
        import('libpgs'), import('libpgs/dist/libpgs.worker.js?url'),
      ])
      if (abort.signal.aborted) return
      const create = (canvas, timeOffset) => new PgsRenderer({
        video: props.video, canvas, workerUrl, timeOffset, subUrl: new URL(props.src, location.href).href,
      })
      bitmap = attachPgs(props.video, container.value, create, props.offset, abort.signal, status => emit('status', status))
    }
  } catch {
    if (!abort.signal.aborted) emit('error')
  }
})
onBeforeUnmount(() => {
  abort.abort()
  styled?.destroy()
})
</script>

<template>
  <div ref="container" class="subtitle-overlay" :style="{ '--subtitle-scale': scale || 1 }"></div>
</template>

<style scoped>
.subtitle-overlay { position: absolute; inset: 0; pointer-events: none; overflow: hidden; }
.subtitle-overlay :deep(canvas) { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: contain; }
</style>
