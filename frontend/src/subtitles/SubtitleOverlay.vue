<script setup>
import { apiFetch } from '../shared/session.js'
import { ref, onMounted, onBeforeUnmount, watch } from 'vue'
import { withScriptResolution } from './assResolution.js'
import { syncAssAnimations, syncPgsFrames } from './subtitleClock.js'

const props = defineProps({ video: HTMLVideoElement, src: String, kind: String, offset: Number, scale: Number })
const emit = defineEmits(['error'])
const container = ref(null)
const canvas = ref(null)
const abort = new AbortController()
let styled, bitmap

function applyOffset() {
  if (styled) styled.delay = props.offset
  // libpgs advances the subtitle clock for a positive offset.
  if (bitmap) bitmap.timeOffset = -props.offset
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
    } else {
      const [{ PgsRenderer }, { default: workerUrl }] = await Promise.all([
        import('libpgs'), import('libpgs/dist/libpgs.worker.js?url'),
      ])
      if (abort.signal.aborted) return
      bitmap = new PgsRenderer({
        video: props.video, canvas: canvas.value, workerUrl,
        timeOffset: -props.offset,
        subUrl: new URL(props.src, location.href).href,
      })
      syncPgsFrames(props.video, bitmap, abort.signal)
      await bitmap.ready
    }
  } catch {
    if (!abort.signal.aborted) emit('error')
  }
})
onBeforeUnmount(() => {
  abort.abort()
  styled?.destroy()
  bitmap?.dispose()
})
</script>

<template>
  <div ref="container" class="subtitle-overlay" :style="{ '--subtitle-scale': scale || 1 }">
    <canvas v-if="kind === 'pgs'" ref="canvas"></canvas>
  </div>
</template>

<style scoped>
.subtitle-overlay { position: absolute; inset: 0; pointer-events: none; overflow: hidden; }
canvas { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: contain; }
</style>
