// ASS.js selects cues on the video timeline, but starts their Web Animations
// on the document clock. Capture the media origin it gave each new cue,
// including the applied subtitle offset and any seek into the middle of a cue.
export function syncAssAnimations(video, overlay, signal) {
  if (!overlay.getAnimations) return
  const starts = new WeakMap()
  const effects = new Map()

  function align() {
    if (!effects.size) return
    const now = video.currentTime * 1000
    for (const [effect, start] of effects) {
      if (effect.playbackRate !== video.playbackRate) effect.playbackRate = video.playbackRate
      // ASS.js handles normal play/pause. Also freeze effects created during
      // a stall, for example by resizing or adjusting the subtitle offset.
      if ((video.paused || video.readyState < 3) && effect.playState === 'running') effect.pause()
      const elapsed = Math.max(0, now - start)
      if (effect.playState !== 'finished' && Math.abs(effect.currentTime - elapsed) > 40) {
        effect.currentTime = elapsed
      }
    }
  }

  function collect() {
    const now = video.currentTime * 1000
    effects.clear()
    // ASS.js calls play() on every effect on resume. A finished fade-in
    // can restart at zero, so keep one origin for all effects of a line.
    for (const cue of overlay.querySelectorAll('.ASS-box > *')) {
      const animations = cue.getAnimations({ subtree: true })
      if (!animations.length) continue
      if (!starts.has(cue)) {
        const elapsed = animations.reduce((ms, a) => Math.max(ms, a.currentTime ?? 0), 0)
        starts.set(cue, now - elapsed)
      }
      for (const effect of animations) effects.set(effect, starts.get(cue))
    }
    align()
  }
  const observer = new MutationObserver(collect)
  observer.observe(overlay, { childList: true, subtree: true })
  signal.addEventListener('abort', () => observer.disconnect(), { once: true })
  for (const event of ['play', 'playing']) video.addEventListener(event, collect, { signal })
  for (const event of ['ratechange', 'pause', 'waiting', 'seeked', 'timeupdate']) {
    video.addEventListener(event, align, { signal })
  }
  collect()
}

// libpgs already handles timeupdate and progressive loading. Check the same
// timestamp on presented frames so short cues don't wait for the next tick.
export function syncPgsFrames(video, renderer, signal) {
  function render() {
    renderer.renderAtTimestamp(video.currentTime + renderer.timeOffset)
  }
  for (const event of ['ratechange', 'pause', 'playing', 'seeked']) {
    video.addEventListener(event, render, { signal })
  }
  if (!video.requestVideoFrameCallback) return
  function frame() {
    if (signal.aborted) return
    render()
    id = video.requestVideoFrameCallback(frame)
  }
  let id = video.requestVideoFrameCallback(frame)
  signal.addEventListener('abort', () => video.cancelVideoFrameCallback(id), { once: true })
}
