// A backward jump requires an explicit seek on the room timeline. A client
// ahead of the clock can slow down or wait, but must never replay frames.
export function createPlaybackSync() {
  let since = null, direction = 0, holding = false
  function reset() {
    since = null
    direction = 0
    holding = false
  }
  function correction(drift, now) {
    const gap = Math.abs(drift)
    if (gap <= 0.3 || Math.sign(drift) !== direction) {
      reset()
      if (gap <= 0.3) return { rate: 1 }
      direction = Math.sign(drift)
      since = now
    }
    if (holding) return { rate: 1, hold: true }
    if (gap > 3 && now - since >= 800) {
      if (drift > 0) {
        reset()
        return { rate: 1, catchUp: true }
      }
      holding = true
      return { rate: 1, hold: true }
    }
    const adjustment = gap > 1 && now - since >= 800 ? 0.05 : 0.02
    return { rate: 1 + direction * adjustment }
  }
  return { reset, correction, get holding() { return holding } }
}
