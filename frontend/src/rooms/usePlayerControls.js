import { onBeforeUnmount, ref, watch } from 'vue'

const volumeKey = 'inbetween.movie.volume'

function savedVolume() {
  try {
    const saved = Number(localStorage.getItem(volumeKey))
    if (Number.isInteger(saved) && saved > 0 && saved <= 100) return saved
  } catch { /* The player also works without storage. */ }
  return 100
}

// Leave form fields, text composition, browser shortcuts and keyboard-operated
// controls alone. The transparent picture button doubles as the player surface.
function playbackKey(event) {
  if (event.defaultPrevented || event.isComposing || event.ctrlKey || event.metaKey || event.altKey) return
  const target = event.target
  if (target?.isContentEditable || target?.closest?.('input, textarea, select, [role="textbox"], [role="slider"], dialog, [role="dialog"]')) return
  const key = event.key.toLowerCase()
  if (event.shiftKey && key !== 'arrowleft' && key !== 'arrowright') return
  if (key === ' ' && target?.closest?.('button:not(.screen-toggle), a, summary, [role="button"]')) return
  if (event.repeat && key === ' ') event.preventDefault()
  if (event.repeat && !key.startsWith('arrow')) return
  return key
}

export function usePlayerControls({ player, playing, connected, duration, mediaError, toggle, seek, command,
  track, showSubtitles, toggleRecent, fullScreen, pipBody, controlsActivity }) {
  const volume = ref(savedVolume())
  const muted = ref(false)
  const showDanmaku = ref(true)
  const infoOpen = ref(false)
  const notice = ref('')
  let noticeTimer, clickTimer
  let wheelDelta = 0, lastWheel = 0

  function hint(text) {
    clearTimeout(noticeTimer)
    notice.value = text
    noticeTimer = setTimeout(() => { notice.value = '' }, 1300)
  }
  function setVolume(value) {
    const next = Math.max(0, Math.min(100, Math.round(value)))
    muted.value = next === 0
    // Keep the previous audible level so M can always restore sound.
    if (next > 0) {
      volume.value = next
      try { localStorage.setItem(volumeKey, String(next)) } catch { /* Optional. */ }
    }
    hint('影片音量 ' + next + '%')
  }
  function toggleMute() {
    muted.value = !muted.value
    hint(muted.value ? '影片已静音' : '影片音量 ' + volume.value + '%')
  }
  function stepVolume(direction) {
    setVolume((muted.value ? 0 : volume.value) + direction * 5)
  }
  function wheel(event) {
    if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey || !event.deltaY ||
        Math.abs(event.deltaX) > Math.abs(event.deltaY) || event.target.closest('.stream-warning, .playback-info, .watch-prompt')) return
    event.preventDefault()
    controlsActivity()
    // Accumulate fine trackpad movement, but limit one wheel notch to 5%.
    if (event.timeStamp - lastWheel > 200 || wheelDelta * event.deltaY < 0) wheelDelta = 0
    lastWheel = event.timeStamp
    wheelDelta += event.deltaY
    if (event.deltaMode !== 0 || Math.abs(wheelDelta) >= 36) {
      stepVolume(-Math.sign(wheelDelta))
      wheelDelta = 0
    }
  }

  function cancelClick() {
    clearTimeout(clickTimer)
  }
  function pictureClick(event) {
    cancelClick()
    if (event.detail === 0) return toggle()
    if (event.detail === 1) clickTimer = setTimeout(toggle, 400)
  }
  function pictureDown(event) {
    // The second button press can precede dblclick by a long mouse hold.
    if (event.detail > 1) cancelClick()
  }
  function doubleClick() {
    cancelClick()
    if (!pipBody.value) fullScreen()
  }
  // A peer may pause or change films during the double-click interval.
  watch([player, playing, connected], cancelClick)
  onBeforeUnmount(() => {
    cancelClick()
    clearTimeout(noticeTimer)
  })

  function shortcut(event) {
    if (!player.value) return
    const key = playbackKey(event)
    switch (key) {
      case ' ':
        cancelClick()
        toggle()
        break
      case 'arrowleft':
      case 'arrowright': {
        if (!connected.value || !duration.value || mediaError.value) return
        const delta = (key === 'arrowleft' ? -1 : 1) * (event.shiftKey ? 30 : 5)
        seek(Math.min(duration.value, Math.max(0, player.value.currentTime + delta)))
        break
      }
      case 'arrowup':
      case 'arrowdown':
        stepVolume(key === 'arrowup' ? 1 : -1)
        break
      case 'm': toggleMute(); break
      case 'r': toggleRecent(); break
      case 'f':
        if (!pipBody.value) fullScreen()
        break
      case 'c':
        if (!track.value) hint('当前影片没有字幕')
        else {
          showSubtitles.value = !showSubtitles.value
          hint(showSubtitles.value ? '字幕已开启' : '字幕已关闭')
        }
        break
      case '[':
      case ']':
        if (!track.value) hint('当前影片没有字幕')
        else if (connected.value) {
          command('shift', key === '[' ? -0.5 : 0.5)
          hint(key === '[' ? '房间字幕提前 0.5 秒' : '房间字幕延后 0.5 秒')
        }
        break
      case 'd':
        showDanmaku.value = !showDanmaku.value
        hint(showDanmaku.value ? '弹幕已开启' : '弹幕已关闭')
        break
      case 'i': infoOpen.value = !infoOpen.value; break
      default: return
    }
    event.preventDefault()
  }
  return { volume, muted, showDanmaku, infoOpen, notice, hint, setVolume, toggleMute, wheel, pictureDown, pictureClick, doubleClick, shortcut }
}
