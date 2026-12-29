// The room origin owns the login and the playback clock. Only movie bytes may use the direct origin.
async function timedRequest(signal, timeout, operation) {
  signal.throwIfAborted()
  const request = new AbortController()
  const abort = () => request.abort()
  signal.addEventListener('abort', abort, { once: true })
  let timer
  const reset = () => {
    clearTimeout(timer)
    timer = setTimeout(abort, timeout)
  }
  reset()
  try {
    return await operation(request.signal, reset)
  } finally {
    request.abort()
    clearTimeout(timer)
    signal.removeEventListener('abort', abort)
  }
}

function checked(response) {
  if (response.ok) return response
  const error = new Error('movie request returned ' + response.status)
  error.status = response.status
  throw error
}

export function movieTransport(base, signal, onRoute, view, audioId) {
  const tag = [view && 'view=' + encodeURIComponent(view), audioId && 'audio=' + audioId].filter(Boolean).join('&')
  const videoURL = () => direct ? directURL('/video') + (tag ? '&' + tag : '') : base + '/video' + (tag ? '?' + tag : '')
  let grant
  let direct = false
  const directURL = path => grant.origin + base + path + '?ticket=' + encodeURIComponent(grant.ticket)
  const options = { credentials: 'omit', redirect: 'error', referrerPolicy: 'no-referrer' }

  async function getGrant() {
    return timedRequest(signal, 3000, async request => {
      const response = checked(await fetch(base + '/direct', {
        method: 'POST', credentials: 'same-origin', signal: request,
      }))
      return response.status === 204 ? null : response.json()
    })
  }

  function relay() {
    if (signal.aborted) return
    direct = false
    onRoute(grant ? 'fallback' : 'server', grant?.origin)
  }

  async function connect() {
    onRoute('checking')
    try {
      grant = await getGrant()
      if (grant) {
        await timedRequest(signal, 3500, async request => {
          const response = await fetch(directURL('/video') + (audioId ? '&audio=' + audioId : ''), {
            ...options, signal: request, headers: { Range: 'bytes=0-0' },
          })
          if (response.status !== 206 || !/^bytes 0-0\/\d+$/.test(response.headers.get('Content-Range'))) {
            await response.body?.cancel()
            throw new Error('range probe failed')
          }
          if ((await response.arrayBuffer()).byteLength !== 1) throw new Error('incomplete range')
        })
        if (signal.aborted) return
        direct = true
        onRoute('direct')
        return
      }
    } catch { /* The original room URL is also the fallback for TLS or IPv6 failures. */ }
    relay()
  }

  // A proxy can ignore Range and return the entire movie, or replay a
  // cached response for another offset. Never append either to MediaSource.
  async function fragment({ offset, size }, total, streamSignal, timing) {
    const end = offset + size - 1
    const headers = { Range: 'bytes=' + offset + '-' + end }
    function read(url, init, timeout) {
      return timedRequest(streamSignal, timeout, async (request, reset) => {
        const response = checked(await fetch(url, { ...init, headers, signal: request }))
        const expected = 'bytes ' + offset + '-' + end + '/' + total
        if (response.status !== 206 || response.headers.get('Content-Range') !== expected) {
          await response.body?.cancel()
          throw new Error('incorrect movie range')
        }
        const reader = response.body.getReader()
        const parts = []
        let received = 0
        for (;;) {
          const { done, value } = await reader.read()
          if (done) break
          if (!received) timing?.first(response.headers)
          received += value.byteLength
          if (received > size) throw new Error('oversized movie range')
          parts.push(value)
          reset()
        }
        if (received !== size) throw new DOMException('incomplete movie range', 'NetworkError')
        return new Blob(parts)
      })
    }
    if (direct) {
      try {
        if (grant.expires * 1000 < Date.now() + 60000) {
          const renewed = await getGrant()
          if (!renewed) throw new Error('direct route disabled')
          grant = renewed
        }
        return await read(videoURL(), options, 6500)
      } catch (error) {
        if (streamSignal.aborted || signal.aborted) throw error
        relay()
      }
    }
    return read(videoURL(), { credentials: 'same-origin' }, 20000)
  }

  return { connect, relay, fragment, videoURL }
}
