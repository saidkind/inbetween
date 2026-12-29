export function vttText(cue, finished) {
  // getCueAsHTML includes the words after internal WebVTT timestamps.
  if (!finished && /<(?:\d+:)?\d{2}:\d{2}\.\d{3}>/.test(cue.text)) return ''
  return cue.getCueAsHTML().textContent.trim()
}

// Both sources are sorted by start time. Native cues have already been
// shifted by VttTrack, whereas ASS keeps its script times until this lookup.
export function recentSubtitles(cues, time, readText, offset = 0) {
  if (!Number.isFinite(time) || time < 0) return []
  const since = Math.max(0, time - 20)
  let lo = 0, hi = cues.length
  while (lo < hi) {
    const mid = (lo + hi) >>> 1
    if (Math.max(0, cues[mid].startTime + offset) < since) lo = mid + 1
    else hi = mid
  }

  const groups = new Map()
  for (let i = lo; i < cues.length; i++) {
    const cue = cues[i]
    const start = Math.max(0, cue.startTime + offset)
    if (start > time) break
    const end = cue.endTime + offset
    if (end <= start) continue
    const text = readText(cue, end <= time)
    if (!text) continue
    const key = start + '/' + end
    if (!groups.has(key)) groups.set(key, { start, lines: new Set() })
    groups.get(key).lines.add(text)
  }
  return [...groups.values()].slice(-3).map(({ start, lines }) => ({ start, text: [...lines].join('\n') }))
}
