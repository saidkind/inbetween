<script setup>
import { apiFetch } from '../shared/session.js'
import { applySrtAlignment } from './srtAlignment.js'
import { recentSubtitles, vttText } from './recentSubtitles.js'
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'

const props = defineProps({ src: String, label: String, offset: Number, srt: Boolean })
const emit = defineEmits(['error'])
const url = ref('')
const request = new AbortController()
let cues = []
let track

defineExpose({
  recent(time) {
    if (track?.cues) return recentSubtitles(track.cues, time, vttText)
  },
})

function applyOffset() {
  for (const { cue, start, end } of cues) {
    cue.startTime = Math.max(0, start + props.offset)
    cue.endTime = Math.max(0, end + props.offset)
  }
}
watch(() => props.offset, applyOffset)
function loaded(event) {
  track = event.target.track
  track.mode = 'showing'
  cues = Array.from(track.cues || [], cue => {
    if (props.srt) applySrtAlignment(cue)
    return { cue, start: cue.startTime, end: cue.endTime }
  })
  if (props.offset) applyOffset()
}

onMounted(async () => {
  try {
    // A default <track> with a pending network request can hold up video readiness.
    const response = await apiFetch(props.src, { signal: request.signal })
    if (!response.ok) throw new Error('Subtitle unavailable')
    const blob = await response.blob()
    if (!request.signal.aborted) url.value = URL.createObjectURL(blob)
  } catch {
    if (!request.signal.aborted) emit('error')
  }
})
onBeforeUnmount(() => {
  request.abort()
  if (url.value) URL.revokeObjectURL(url.value)
})
</script>

<template>
  <track v-if="url" kind="subtitles" :label="label" :src="url" default @load="loaded" @error="emit('error')">
</template>
