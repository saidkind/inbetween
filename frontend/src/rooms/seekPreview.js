// The actual rail ends at the centres of the two extreme thumb positions.
// Clamp only the picture so the marker can still touch either end.
export function previewPosition(clientX, rail, screen, duration) {
  const x = Math.max(rail.left, Math.min(rail.right, clientX))
  const width = Math.min(240, Math.max(128, Math.round(screen.width * 0.24)), screen.width - 16)
  const centre = Math.max(screen.left + width / 2 + 8, Math.min(screen.right - width / 2 - 8, x))
  return { time: (x - rail.left) / rail.width * duration, width, shift: centre - x }
}

// Keep fast requests serial while the pointer moves. Once it settles, only
// the precise result for that position may replace the provisional picture.
export function createPreviewLoader(base, paint) {
  const cache = new Map()
  let target, quick, precise, quickTimer, settleTimer
  let lastQuick = -Infinity

  function stop() {
    target = null
    clearTimeout(quickTimer)
    clearTimeout(settleTimer)
    quickTimer = null
    quick?.abort()
    precise?.abort()
    quick = precise = null
  }

  async function load(ms, fast) {
    const request = new AbortController()
    const { signal } = request
    if (fast) {
      quick = request
      lastQuick = performance.now()
    } else {
      precise = request
    }
    try {
      const url = base + '/preview?ms=' + ms + (fast ? '&quick=1' : '')
      const response = await fetch(url, { credentials: 'same-origin', signal })
      if (!response.ok || !response.headers.get('Content-Type')?.startsWith('image/jpeg')) {
        throw new Error('preview unavailable')
      }
      const blob = await response.blob()
      if (signal.aborted) return
      if (!blob.size) throw new Error('empty preview')
      if (fast) {
        if (!precise || target === ms) paint(blob)
      } else if (target === ms) {
        quick?.abort()
        if (cache.size >= 48) cache.delete(cache.keys().next().value)
        cache.set(ms, blob)
        paint(blob)
      }
    } catch {
      if (!signal.aborted && !fast && target === ms) paint(null)
    } finally {
      if (quick === request) {
        quick = null
        if (target !== ms && !precise) scheduleQuick()
      }
    }
  }

  function scheduleQuick() {
    if (quick || quickTimer || target == null) return
    quickTimer = setTimeout(() => {
      quickTimer = null
      load(target, true)
    }, Math.max(0, lastQuick + 120 - performance.now()))
  }

  function move(ms) {
    if (ms === target) return
    if (cache.has(ms)) {
      stop()
      target = ms
      paint(cache.get(ms))
      return
    }
    target = ms
    precise?.abort()
    precise = null
    clearTimeout(settleTimer)
    scheduleQuick()
    settleTimer = setTimeout(() => load(ms, false), 160)
  }

  return { move, stop }
}
