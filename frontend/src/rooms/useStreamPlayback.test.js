import test from 'node:test'
import assert from 'node:assert/strict'
import { setImmediate } from 'node:timers/promises'
import { attachMoviePlayback } from './attachMoviePlayback.js'
import { readStreamPreference, saveStreamPreference } from './useStreamPlayback.js'

const base = '/api/movies/sample'

function mockGlobal(t, key, value) {
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, key)
  Object.defineProperty(globalThis, key, { configurable: true, value })
  t.after(() => descriptor ? Object.defineProperty(globalThis, key, descriptor) : delete globalThis[key])
}

function mountPlayback(t, onMediaError = () => assert.fail('media error')) {
  const loads = [], statuses = []
  let buffer, reason, recovery
  const video = Object.assign(new EventTarget(), {
    src: '', dataset: {}, currentTime: 0, buffered: { length: 0 },
    load() { loads.push(this.src) },
    removeAttribute(name) { this[name] = '' },
  })
  const playback = attachMoviePlayback(video, base, {
    onRoute() {}, onReload() {},
    onMediaError, onRecovery(value) { recovery = value },
    onStreamStatus(status, message) { statuses.push(status); reason = message },
    onBufferChange(value) { buffer = value },
  })
  t.after(playback.dispose)
  return { video, loads, statuses, setStreaming: playback.setStreaming, retryTransfer: playback.retryTransfer,
    get recovery() { return recovery },
    get buffer() { return buffer }, get reason() { return reason } }
}

test('ordinary playback reports all downloaded ranges and clears them on unload', async t => {
  t.mock.method(globalThis, 'fetch', async () => new Response(null, { status: 204 }))
  const playback = mountPlayback(t)
  await setImmediate()
  playback.video.buffered = { length: 2, start: i => [0, 40][i], end: i => [20, 90][i] }
  playback.video.dispatchEvent(new Event('progress'))
  assert.deepEqual(playback.buffer, { buffered: [{ start: 0, end: 20 }, { start: 40, end: 90 }], queued: [] })
  playback.video.buffered = { length: 0 }
  playback.video.dispatchEvent(new Event('emptied'))
  assert.deepEqual(playback.buffer, { buffered: [], queued: [] })
})

test('the buffer switch remembers the browser preference independently of the URL', t => {
  const storage = new Map()
  mockGlobal(t, 'location', { search: '?stream=on' })
  mockGlobal(t, 'localStorage', {
    getItem: key => storage.get(key),
    setItem: (key, value) => storage.set(key, value),
    removeItem: key => storage.delete(key),
  })
  assert.equal(readStreamPreference(), false)
  saveStreamPreference(true)
  assert.equal(storage.get('inbetween.stream'), 'on')
  assert.equal(readStreamPreference(), true)
  saveStreamPreference(false)
  assert.equal(readStreamPreference(), false)
})

test('turning the switch off cancels pending preparation without reloading the video', async t => {
  const pending = Promise.withResolvers()
  let request
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    if (url === base + '/direct') return new Response(null, { status: 204 })
    request = options.signal
    return pending.promise
  })
  const { video, loads, statuses, setStreaming } = mountPlayback(t)
  setStreaming(true)
  setStreaming(false)
  await setImmediate()
  assert.equal(request, undefined)
  setStreaming(true)
  assert.equal(statuses.at(-1), 'preparing')
  setStreaming(false)
  assert.ok(request.aborted)
  pending.resolve(Response.json({ status: 'failed' }))
  await setImmediate()
  assert.deepEqual(statuses, ['preparing', 'off', 'preparing', 'off'])
  assert.deepEqual(loads, [base + '/video'])
  assert.equal(video.src, base + '/video')
})

test('an unavailable index explains the failure and allows retry without switching off', async t => {
  t.mock.method(globalThis, 'fetch', async url => url.endsWith('/direct')
    ? new Response(null, { status: 204 })
    : Response.json({ status: 'failed' }))
  const playback = mountPlayback(t)
  const { loads, statuses, setStreaming } = playback
  await setImmediate()
  setStreaming(true)
  await setImmediate()
  assert.match(playback.reason, /分片索引/)
  setStreaming(true)
  assert.equal(playback.reason, undefined)
  await setImmediate()
  assert.deepEqual(statuses, ['preparing', 'fallback', 'preparing', 'fallback'])
  assert.deepEqual(loads, [base + '/video'])
})

test('an unsupported codec explains why the player stayed on the original file', async t => {
  mockGlobal(t, 'MediaSource', { isTypeSupported: () => false })
  t.mock.method(globalThis, 'fetch', async url => url.endsWith('/direct')
    ? new Response(null, { status: 204 })
    : Response.json({ status: 'ready', codecs: 'hvc1.2.4.L120.90', segments: [{ d: 6 }] }))
  const playback = mountPlayback(t)
  playback.setStreaming(true)
  await setImmediate()
  assert.match(playback.reason, /浏览器不支持/)
  assert.deepEqual(playback.loads, [base + '/video'])
})

test('a stalled index request times out once and a late reply cannot replace the warning', async t => {
  const pending = Promise.withResolvers()
  let expire
  const schedule = setTimeout
  t.mock.method(globalThis, 'setTimeout', (fn, ms, ...args) => {
    if (ms === 30000) expire = fn
    return schedule(fn, ms, ...args)
  })
  t.mock.method(globalThis, 'fetch', async url => url.endsWith('/direct')
    ? new Response(null, { status: 204 }) : pending.promise)
  const playback = mountPlayback(t)
  playback.setStreaming(true)
  await setImmediate()
  expire()
  pending.resolve(Response.json({ status: 'failed' }))
  await setImmediate()
  assert.match(playback.reason, /超时/)
  assert.deepEqual(playback.statuses, ['preparing', 'fallback'])
})

function mockStream(t, buffer, getSegment) {
  class MediaSource extends EventTarget {
    static isTypeSupported() { return true }
    constructor() {
      super()
      queueMicrotask(() => this.dispatchEvent(new Event('sourceopen')))
    }
    addSourceBuffer() { return buffer }
  }
  t.mock.method(URL, 'createObjectURL', () => 'blob:sample')
  t.mock.method(URL, 'revokeObjectURL', () => {})
  mockGlobal(t, 'MediaSource', MediaSource)
  const segments = Array.from({ length: 120 }, (_, i) => ({ offset: 24 * i + 2, size: 24, d: 6 }))
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    if (url === base + '/direct') return new Response(null, { status: 204 })
    if (url === base + '/stream') return Response.json({
      status: 'ready', codecs: 'hvc1.2.4.L120.90', initSize: 1, size: 2882, segments,
    })
    assert.equal(url, base + '/video')
    const start = Number(options.headers.Range.match(/^bytes=(\d+)-/)[1])
    const end = start === 0 ? 0 : start + 23
    assert.equal(options.headers.Range, 'bytes=' + start + '-' + end)
    const data = start === 0 ? Uint8Array.of(255) : new Uint8Array(24)
    if (start) {
      const index = await getSegment((start - 2) / 24, options.signal)
      const header = new DataView(data.buffer)
      header.setUint32(4, 0x6d6f6f66)
      header.setUint32(12, 0x6d666864)
      header.setUint32(20, index + 1)
    }
    return new Response(data, { status: 206, headers: { 'Content-Range': 'bytes ' + start + '-' + end + '/2882' } })
  })
}

test('a stale download after a seek is discarded and buffered keyframes are never appended twice', async t => {
  const delayed = Promise.withResolvers()
  const appended = []
  let stale
  const buffer = Object.assign(new EventTarget(), {
    buffered: { length: 0 },
    appendBuffer(data) {
      const index = data.byteLength === 1 ? 255 : new DataView(data).getUint32(20) - 1
      appended.push(index)
      if (index !== 255) this.buffered = { length: 1, start: () => 360, end: () => (index + 1) * 6 - 0.33 }
      queueMicrotask(() => this.dispatchEvent(new Event('updateend')))
    },
  })
  mockStream(t, buffer, async (index, signal) => {
    if (index !== 0) return index
    stale = signal
    return delayed.promise
  })
  const { video, setStreaming, statuses } = mountPlayback(t)
  setStreaming(true)
  await setImmediate()
  assert.deepEqual(statuses, ['preparing'])
  video.dispatchEvent(new Event('seeking'))
  assert.equal(stale.aborted, false)
  video.currentTime = 361
  video.dispatchEvent(new Event('seeking'))
  assert.ok(stale.aborted)
  delayed.resolve(0)
  await setImmediate()
  const expected = [255, ...Array.from({ length: 51 }, (_, i) => 60 + i)]
  assert.deepEqual(appended, expected)
  assert.deepEqual(statuses, ['preparing', 'active'])
  video.buffered = buffer.buffered
  video.dispatchEvent(new Event('seeking'))
  video.dispatchEvent(new Event('timeupdate'))
  await setImmediate()
  assert.deepEqual(appended, expected)
})

test('preloads five minutes even when the media buffer fills, then plays from the saved fragments', async t => {
  const requested = []
  const appended = []
  let full = true
  const buffer = Object.assign(new EventTarget(), {
    buffered: { length: 0 },
    appendBuffer(data) {
      const index = data.byteLength === 1 ? 255 : new DataView(data).getUint32(20) - 1
      if (full && index === 3) throw new DOMException('buffer full', 'QuotaExceededError')
      appended.push(index)
      queueMicrotask(() => this.dispatchEvent(new Event('updateend')))
    },
  })
  mockStream(t, buffer, index => {
    requested.push(index)
    return index
  })
  const playback = mountPlayback(t)
  const { video, loads, statuses, setStreaming } = playback
  await setImmediate()
  assert.deepEqual(requested, [])
  setStreaming(true)
  // setImmediate lets the fetch and source-buffer microtasks drain.
  await setImmediate()
  assert.equal(statuses.at(-1), 'active')
  assert.equal(video.src, 'blob:sample')
  assert.deepEqual(appended, [255, 0, 1, 2])
  const firstWindow = Array.from({ length: 51 }, (_, i) => i)
  assert.deepEqual(requested, firstWindow)
  assert.deepEqual(playback.buffer.queued, [{ start: 18, end: 306 }])
  full = false
  video.currentTime = 1.5
  video.dispatchEvent(new Event('timeupdate'))
  await setImmediate()
  assert.deepEqual(appended, [255, ...firstWindow])
  assert.deepEqual(requested, firstWindow)
  assert.deepEqual(playback.buffer.queued, [])
  setStreaming(false)
  assert.equal(video.dataset.stream, undefined)
  assert.equal(statuses.at(-1), 'off')
  assert.deepEqual(loads, [base + '/video', base + '/video'])
  video.currentTime = 12
  video.dispatchEvent(new Event('timeupdate'))
  await setImmediate()
  assert.deepEqual(requested, firstWindow)
})

test('a replayed fragment body with correct range headers is never appended', async t => {
  const appended = []
  const buffer = Object.assign(new EventTarget(), {
    buffered: { length: 0 },
    appendBuffer(data) {
      if (data.byteLength > 1) appended.push(new DataView(data).getUint32(20))
      queueMicrotask(() => this.dispatchEvent(new Event('updateend')))
    },
  })
  mockStream(t, buffer, index => index === 2 ? 1 : index)
  const { setStreaming } = mountPlayback(t)
  setStreaming(true)
  await setImmediate()
  assert.deepEqual(appended, [1, 2])
})

test('a seek during updateend cannot advance the new window or replay the old append', async t => {
  const appended = []
  const buffer = Object.assign(new EventTarget(), {
    buffered: { length: 0 },
    appendBuffer(data) {
      if (data.byteLength > 1) {
        const index = new DataView(data).getUint32(20) - 1
        appended.push(index)
        if (index === 0) return // Hold the first updateend until the seek has completed.
      }
      queueMicrotask(() => this.dispatchEvent(new Event('updateend')))
    },
  })
  mockStream(t, buffer, index => index)
  const { video, setStreaming } = mountPlayback(t)
  setStreaming(true)
  await setImmediate()
  assert.deepEqual(appended, [0])
  video.currentTime = 361
  video.dispatchEvent(new Event('seeking'))
  await setImmediate()
  buffer.dispatchEvent(new Event('updateend'))
  await setImmediate()
  assert.deepEqual(appended, [0, ...Array.from({ length: 51 }, (_, i) => i + 60)])
})

test('active stream retains its source and queued fragments across repeated proxy failures', async t => {
  const calls = [], appended = []
  let full = true, failures = 0
  const buffer = Object.assign(new EventTarget(), {
    buffered: { length: 0 },
    appendBuffer(data) {
      if (data.byteLength > 1) {
        const seq = new DataView(data).getUint32(20)
        if (full && seq === 3) throw new DOMException('full', 'QuotaExceededError')
        appended.push(seq)
        this.buffered = { length: 1, start: () => 0, end: () => seq * 6 }
      }
      queueMicrotask(() => this.dispatchEvent(new Event('updateend')))
    },
  })
  mockStream(t, buffer, index => {
    calls.push(index)
    if (index === 4 && failures++ < 4) {
      if (failures === 2) throw Object.assign(new Error(), { status: 502 })
      throw new TypeError('Failed to fetch')
    }
    return index
  })
  const playback = mountPlayback(t)
  const { video, retryTransfer } = playback
  playback.setStreaming(true)
  await setImmediate()
  assert.deepEqual(appended, [1, 2])
  assert.deepEqual(playback.buffer.queued, [{ start: 12, end: 24 }])
  retryTransfer()
  await setImmediate()
  assert.match(playback.recovery, /502/)
  full = false
  video.currentTime = 2
  video.dispatchEvent(new Event('timeupdate'))
  await setImmediate()
  assert.deepEqual(appended, [1, 2, 3, 4])
  for (let i = 0; i < 3; i++) {
    retryTransfer()
    retryTransfer() // Rapid clicks must not start a second transfer.
    await setImmediate()
  }
  const all = Array.from({ length: 51 }, (_, i) => i)
  assert.deepEqual(calls, [0, 1, 2, 3, 4, 4, 4, 4, ...all.slice(4)])
  assert.deepEqual(appended, all.map(i => i + 1))
  assert.equal(video.currentTime, 2)
  assert.equal(video.src, 'blob:sample')
  assert.deepEqual(playback.loads, [])
  assert.deepEqual(playback.statuses, ['preparing', 'active'])
  assert.equal(playback.recovery, '')
})

test('a native format error can be an HTTP failure and a late probe cannot override a new source', async t => {
  const pending = Promise.withResolvers()
  const messages = []
  let probes = 0
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    if (url === base + '/direct') return new Response(null, { status: 204 })
    assert.equal(options.method, 'HEAD')
    return ++probes === 1 ? new Response(null, { status: 502 }) : pending.promise
  })
  const { video } = mountPlayback(t, (message, transcode) => messages.push({ message, transcode }))
  await setImmediate()
  video.error = { code: 4 }
  video.dispatchEvent(new Event('error'))
  await setImmediate()
  assert.match(messages.at(-1).message, /502/)
  assert(!messages.some(m => m.transcode || /编码/.test(m.message)))
  video.error = { code: 4 }
  video.dispatchEvent(new Event('error'))
  video.error = { code: 3 }
  video.dispatchEvent(new Event('error'))
  pending.resolve(new Response(null, { status: 404 }))
  await setImmediate()
  assert.match(messages.at(-1).message, /解码/)
  assert.equal(messages.at(-1).transcode, true)
})
