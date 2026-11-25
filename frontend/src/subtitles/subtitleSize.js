// Subtitle size is a per-viewer preference: it only changes this browser,
// unlike the shared subtitle offset.
export const SUBTITLE_SIZE_MIN = 80
export const SUBTITLE_SIZE_MAX = 250
export const SUBTITLE_SIZE_STEP = 10
export const SUBTITLE_SIZE_DEFAULT = 100

const STORAGE_KEY = 'inbetween.subtitle.size'
// Native <track> cues can only be sized through ::cue, which needs a concrete
// length, so the room derives the cue height from the rendered video height.
// 5.6% tracks the browser's own caption size closely enough that 100% looks
// like the default.
const CUE_HEIGHT_RATIO = 0.056
const CUE_MIN_PX = 13

export function clampSubtitleSize(value) {
  if (value == null || value === '') return SUBTITLE_SIZE_DEFAULT
  const size = Math.round(Number(value))
  if (!Number.isFinite(size)) return SUBTITLE_SIZE_DEFAULT
  return Math.min(SUBTITLE_SIZE_MAX, Math.max(SUBTITLE_SIZE_MIN, size))
}

export function formatSubtitleSize(value) {
  return `${clampSubtitleSize(value)}%`
}

// Cue text has to follow the player surface, so it grows with the window and
// with fullscreen instead of staying at a fixed pixel size.
export function cueFontSize(heightPx, value) {
  const height = Number(heightPx)
  const size = clampSubtitleSize(value) / 100
  if (!(height > 0)) return CUE_MIN_PX
  return Math.max(CUE_MIN_PX, Math.round(height * CUE_HEIGHT_RATIO * size))
}

// The room keeps one generated rule in sync with the player surface: native
// cues offer no other sizing hook than ::cue, and ::cue needs a length.
export function cueRule(heightPx, value) {
  return `.screen video::cue { font-size: ${cueFontSize(heightPx, value)}px; line-height: 1.4; }`
}

export function readSubtitleSize(storage) {
  try {
    const raw = storage?.getItem(STORAGE_KEY)
    return raw == null ? SUBTITLE_SIZE_DEFAULT : clampSubtitleSize(raw)
  } catch {
    return SUBTITLE_SIZE_DEFAULT
  }
}

export function writeSubtitleSize(storage, value) {
  try {
    storage?.setItem(STORAGE_KEY, String(clampSubtitleSize(value)))
  } catch {
    // Storage is optional; the setting then lives as long as the page.
  }
}
