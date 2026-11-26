import { computed, ref, watch } from 'vue'

const storageKey = 'inbetween.room.float'
const pictureRatio = 9 / 16
const clamp = (value, min, max) => Math.max(min, Math.min(value, max))

function readPlacement() {
  try {
    const saved = JSON.parse(localStorage.getItem(storageKey))
    if (Number.isFinite(saved?.x) && Number.isFinite(saved?.y)) return saved
  } catch { /* Storage is optional. */ }
  return {}
}

export function useFloatingPlayer(screen, floating) {
  const placement = ref({ x: 0, y: 0, width: 0 })
  const viewport = ref({ width: 0, height: 0, bars: 0 })
  let preferred = readPlacement()
  let stopGesture

  function availableWidth(horizontal, vertical) {
    return Math.max(1, Math.floor(Math.min(horizontal, (vertical - viewport.value.bars) / pictureRatio)))
  }
  const maxWidth = computed(() => availableWidth(viewport.value.width, viewport.value.height))
  const minWidth = computed(() => Math.min(280, maxWidth.value))
  const style = computed(() => {
    if (!floating.value) return null
    const { x, y, width } = placement.value
    return { left: x + 'px', top: y + 'px', width: width + 'px' }
  })

  function move(x, y, width) {
    const view = viewport.value
    placement.value = {
      x: clamp(x, 0, view.width - width),
      y: clamp(y, 0, view.height - view.bars - width * pictureRatio),
      width,
    }
  }
  function fitViewport() {
    stopGesture?.()
    const bar = screen.value?.querySelector('.float-bar')
    if (!bar) return
    const width = document.documentElement.clientWidth
    const height = document.documentElement.clientHeight
    viewport.value = { width, height, bars: bar.offsetHeight + screen.value.querySelector('.controls').offsetHeight }
    const desiredWidth = Number.isFinite(preferred.width) ? preferred.width : Math.min(380, Math.round(width * 0.46))
    const fitted = clamp(desiredWidth, minWidth.value, maxWidth.value)
    move(preferred.x ?? width - fitted - 16, preferred.y ?? height - viewport.value.bars - fitted * pictureRatio - 16, fitted)
  }
  function save() {
    preferred = { ...placement.value }
    try { localStorage.setItem(storageKey, JSON.stringify(preferred)) } catch { /* Storage is optional. */ }
  }
  function cornerLimit(corner, start = placement.value) {
    if (corner === 'nw') {
      return availableWidth(start.x + start.width, start.y + start.width * pictureRatio + viewport.value.bars)
    }
    return availableWidth(viewport.value.width - start.x, viewport.value.height - start.y)
  }
  function resize(start, requested, corner) {
    const width = clamp(Math.round(requested), minWidth.value, cornerLimit(corner, start))
    // The opposite corner stays fixed as the picture and its two bars resize.
    const shift = corner === 'nw' ? start.width - width : 0
    move(start.x + shift, start.y + shift * pictureRatio, width)
  }
  function startGesture(event, corner) {
    if (!event.isPrimary || event.button !== 0 || stopGesture) return
    const target = event.currentTarget
    const id = event.pointerId
    const start = placement.value
    const listeners = new AbortController()
    const options = { signal: listeners.signal }
    target.setPointerCapture(id)
    target.addEventListener('pointermove', e => {
      if (e.pointerId !== id) return
      const dx = e.clientX - event.clientX
      const dy = e.clientY - event.clientY
      if (!corner) return move(start.x + dx, start.y + dy, start.width)
      const vertical = dy / pictureRatio
      const deltaWidth = Math.abs(dx) >= Math.abs(vertical) ? dx : vertical
      resize(start, start.width + (corner === 'nw' ? -deltaWidth : deltaWidth), corner)
    }, options)
    stopGesture = () => {
      listeners.abort()
      if (target.hasPointerCapture(id)) target.releasePointerCapture(id)
      stopGesture = null
      save()
    }
    const end = e => { if (e.pointerId === id) stopGesture() }
    for (const type of ['pointerup', 'pointercancel', 'lostpointercapture']) target.addEventListener(type, end, options)
  }
  function resizeWithKey(event, corner) {
    const width = placement.value.width
    const widths = {
      ArrowRight: width + 24, ArrowUp: width + 24, ArrowLeft: width - 24, ArrowDown: width - 24,
      Home: minWidth.value, End: cornerLimit(corner),
    }
    if (!Object.hasOwn(widths, event.key)) return
    event.preventDefault()
    resize(placement.value, widths[event.key], corner)
    save()
  }
  watch(floating, (active, _, onCleanup) => {
    if (!active) return
    fitViewport()
    window.addEventListener('resize', fitViewport)
    onCleanup(() => {
      window.removeEventListener('resize', fitViewport)
      stopGesture?.()
    })
  }, { flush: 'post' })
  return { style, placement, minWidth, cornerLimit, startGesture, resizeWithKey }
}
