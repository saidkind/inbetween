// Both indexed and on-demand playback fetch complete fragments up to this horizon.
export const longBufferSeconds = 300

export function bufferedRanges(ranges) {
  return Array.from({ length: ranges.length }, (_, i) => ({
    start: ranges.start(i), end: ranges.end(i),
  }))
}

// Seeking can leave other, disconnected ranges later in the movie.
export function bufferedAhead(ranges, position, duration) {
  const current = ranges.find(({ start, end }) => start <= position && position < end)
  return current ? Math.max(0, Math.min(current.end, duration) - position) : 0
}

// Downloaded fragments waiting for SourceBuffer space are not playable yet.
export function queuedRanges(pending, starts, duration) {
  const ranges = []
  for (const i of [...pending.keys()].sort((a, b) => a - b)) {
    const start = starts[i]
    const end = starts[i + 1] ?? duration
    const previous = ranges.at(-1)
    if (previous?.end === start) previous.end = end
    else ranges.push({ start, end })
  }
  return ranges
}
