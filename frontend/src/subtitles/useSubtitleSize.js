import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { cueRule, readSubtitleSize, writeSubtitleSize } from './subtitleSize.js'

function browserStorage() {
  try {
    return window.localStorage
  } catch {
    return null
  }
}

// Native <track> cues accept no size hook except ::cue, and ::cue needs a
// concrete length, so one generated rule keeps following the rendered video
// height. ASS and PGS subtitles are sized through --subtitle-scale instead.
export function useSubtitleSize(video) {
  const size = ref(readSubtitleSize(browserStorage()))
  const rule = document.createElement('style')
  let observer = null

  function update() {
    const height = video.value?.clientHeight || 0
    rule.textContent = cueRule(height, size.value)
  }

  watch(size, value => {
    writeSubtitleSize(browserStorage(), value)
    update()
  })

  watch(video, element => {
    if (!observer) return
    observer.disconnect()
    if (element) observer.observe(element)
    update()
  })

  onMounted(() => {
    document.head.append(rule)
    observer = new ResizeObserver(update)
    if (video.value) observer.observe(video.value)
    update()
  })

  onBeforeUnmount(() => {
    observer?.disconnect()
    rule.remove()
  })

  return { size }
}
