import test from 'node:test'
import assert from 'node:assert/strict'
import { setImmediate } from 'node:timers/promises'
import { checkNext, verifyPart, qualitySession } from './qualitySession.js'
import { attachQualityPlayer, qualityDefaults } from './movieQuality.js'

const base = '/api/movies/test'
const request = { position: 51, profile: '2000', limit: 500000, revision: 1 }
const info = { duration: 400, version: 'movie-v1', options: [{ id: 'original' }, { id: '2000', bitrate: 2000000 }] }
function header(seq) {
  const b = new DataView(new ArrayBuffer(24))
  b.setUint32(4, 0x6d6f6f66)
  b.setUint32(12, 0x6d666864)
  b.setUint32(20, seq)
  return b.buffer
}

test('reject repeated, missing and overlapping fragments even under fresh headers', () => {
  const previous = { seq: 3, start: 4, end: 8.004 }
  const part = { seq: 4, start: 8.004, end: 11.99, size: 240 }
  checkNext(previous, part)
  verifyPart(part, header(4), 240)
  assert.throws(() => verifyPart(part, header(3), 240))
  assert.throws(() => verifyPart(part, header(4), 239))
  assert.throws(() => verifyPart(part, new ArrayBuffer(12), 240))
  for (const change of [{ seq: 3 }, { seq: 5 }, { start: 8 }, { start: 8.01 }, { end: NaN }, { end: 7 }]) {
    assert.throws(() => checkNext(previous, { ...part, ...change }))
  }
})

test('cancelling during POST releases the lease before a rapid third selection', async t => {
  const created = Promise.withResolvers()
  const methods = []
  t.mock.method(globalThis, 'fetch', async (url, opt) => {
    methods.push([opt.method, url])
    return opt.method === 'POST' ? created.promise : new Response(null, { status: 204 })
  })
  const session = qualitySession({}, base, info, request, { long: () => false })
  const aborted = assert.rejects(session.prepare(), { name: 'AbortError' })
  const released = session.dispose()
  created.resolve(Response.json({ id: 'pending' }))
  await Promise.all([released, aborted])
  assert.deepEqual(methods, [['POST', base + '/playbacks'], ['DELETE', base + '/playbacks/pending']])
})

function replaceGlobal(t, name, value) {
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, name)
  Object.defineProperty(globalThis, name, { value, configurable: true })
  t.after(() => descriptor ? Object.defineProperty(globalThis, name, descriptor) : delete globalThis[name])
}

test('a rolling manifest must stay on the same run, even when sequence numbers match', async t => {
  let calls = 0
  replaceGlobal(t, 'MediaSource', { isTypeSupported: () => true })
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    if (options.method === 'POST') return Response.json({ id: 'temporary' })
    if (options.method === 'DELETE') return new Response(null, { status: 204 })
    if (url.includes('/manifest')) {
      calls++
      return Response.json({ run: 'run' + calls, origin: 50, hardware: true, encoder: 'h264_amf', acceleration: 'd3d11', init: { seq: 0, size: 24, codecs: 'avc1' },
        segments: [{ seq: calls, size: 24, start: 46 + calls * 4, end: 50 + calls * 4 }] })
    }
    const seq = url.endsWith('/init') ? 0 : 1
    return new Response(header(seq), { headers: { 'X-Playback-Run': 'run1', 'X-Playback-Seq': String(seq) } })
  })
  const session = qualitySession({}, base, info, request, { long: () => false, position: () => 51 })
  t.after(session.dispose)
  await assert.rejects(session.prepare(), /转码来源/)
  assert.equal(calls, 2)
  assert.equal(session.hardware, true)
  assert.equal(session.stats().encoder, 'h264_amf')
  assert.equal(session.stats().acceleration, 'd3d11')
})

test('remembered unavailable quality blocks all media downloads until an explicit selection', async t => {
  const requests = []
  replaceGlobal(t, 'localStorage', { getItem: key => key.endsWith(base) ? '800' : '{"remember":true,"limit":500000}' })
  t.mock.method(globalThis, 'fetch', async url => {
    requests.push(url)
    return Response.json(info)
  })
  const state = qualityDefaults()
  const player = attachQualityPlayer({ pause() {} }, base, state, {
    username: 'viewer', long: () => true, connection: () => 'viewer-1', position: () => 61, onBufferChange() {},
  })
  t.after(player.dispose)
  await setImmediate()
  assert.equal(state.stopped, true)
  assert.equal(state.limit, 500000)
  assert.match(state.issue, /不可用/)
  assert.deepEqual(requests, [base + '/qualities'])
})

test('an unsupported original switches to H.264 once, keeping the room audio, position and limit', async t => {
  const events = []
  replaceGlobal(t, 'MediaSource', { isTypeSupported: mime => !mime.includes('av01') })
  replaceGlobal(t, 'localStorage', { getItem: key => key.endsWith(base) ? 'original' : '{"remember":true,"limit":500000}' })
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    if (url.endsWith('/qualities')) return Response.json({ ...info, onDemand: true, options: [{ id: 'original' }, { id: 'compatible' }] })
    if (options.method === 'POST') {
      const req = JSON.parse(options.body)
      events.push([req.profile, req.audioId, req.position, req.limit])
      if (req.profile === 'compatible') return Response.json({ error: 'busy' }, { status: 429 })
      return Response.json({ id: 'video' })
    }
    if (options.method === 'DELETE') {
      events.push('released')
      return new Response(null, { status: 204 })
    }
    assert.match(url, /playbacks\/video\/manifest/)
    return Response.json({ run: 'one', origin: 48, encoder: 'copy', init: { seq: 0, size: 24, codecs: 'av01.0.08M.10' },
      segments: [{ seq: 1, start: 48, end: 54, size: 24 }] })
  })
  const state = qualityDefaults()
  const player = attachQualityPlayer({ pause() {} }, base, state, {
    username: 'test', onDemand: true, audioId: 3, long: () => false, connection: () => '', position: () => 51, onBufferChange() {},
  })
  t.after(player.dispose)
  await setImmediate()
  assert.deepEqual(events, [])
  player.connect('first')
  await setImmediate()
  assert.deepEqual(events, [['original', 3, 51, 500000], 'released', ['compatible', 3, 51, 500000]])
  assert.equal(state.stopped, true)
  assert.equal(state.limit, 500000)
})

test('a stored limit is not silently removed when extra quality settings are disabled', async t => {
  replaceGlobal(t, 'localStorage', { getItem: key => key.endsWith(base) ? 'original' : '{"remember":true,"limit":250000}' })
  const urls = []
  t.mock.method(globalThis, 'fetch', async url => {
    urls.push(url)
    return Response.json({ ...info, onDemand: true, locked: true })
  })
  const state = qualityDefaults()
  const player = attachQualityPlayer({ pause() {} }, base, state, {
    onDemand: true, long: () => false, connection: () => 'first', position: () => 0, onBufferChange() {},
  })
  t.after(player.dispose)
  await setImmediate()
  assert.equal(state.stopped, true)
  assert.match(state.issue, /不限速/)
  assert.deepEqual(urls, [base + '/qualities'])
})

test('handoff seeks before preroll, mounts the latest position once, then PATCH never seeks', async t => {
  const clock = [], appended = [], patches = [], polls = []
  let current = 51, offset
  class Source extends EventTarget {
    constructor() {
      super()
      this.readyState = 'open'
      queueMicrotask(() => this.dispatchEvent(new Event('sourceopen')))
    }
    static isTypeSupported() { return true }
    addSourceBuffer() {
      return Object.assign(new EventTarget(), {
        buffered: { length: 0 },
        appendBuffer(data) {
          offset = this.timestampOffset
          assert.equal(current, 53.125)
          appended.push(new DataView(data).getUint32(20))
          queueMicrotask(() => this.dispatchEvent(new Event('updateend')))
        },
      })
    }
    endOfStream() { this.readyState = 'ended' }
  }
  const video = new EventTarget()
  Object.assign(video, { readyState: 4, duration: 62, buffered: { length: 1, start: () => 50, end: () => 62 } })
  Object.defineProperty(video, 'currentTime', {
    get: () => current,
    set: t => { current = t; clock.push(t) },
  })
  replaceGlobal(t, 'MediaSource', Source)
  t.mock.method(URL, 'createObjectURL', () => 'blob:test')
  t.mock.method(URL, 'revokeObjectURL', () => {})
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    if (options.method === 'POST') return Response.json({ id: 'media' })
    if (options.method === 'PATCH') patches.push(JSON.parse(options.body))
    if (options.method === 'DELETE' || options.method === 'PATCH') return new Response(null, { status: 204 })
    if (url.includes('/manifest')) {
      polls.push(url)
      const seq = polls.length + 7
      const start = 50 + (seq - 8) * 4
      return Response.json({ run: 'one', origin: 22, produced: 62, recentSpeed: 2.5, reused: true, held: false, init: { seq: 0, size: 24, codecs: 'avc1' },
        segments: [{ seq, size: 24, start, end: start + 4 }], finished: seq === 10 })
    }
    const seq = url.endsWith('/init') ? 0 : Number(url.split('/').at(-1))
    return new Response(header(seq), { headers: { 'X-Playback-Run': 'one', 'X-Playback-Seq': String(seq) } })
  })
  const session = qualitySession(video, base, { ...info, duration: 62 }, request, {
    long: () => true, position: () => 53.125, buffer() {}, failed: assert.fail,
  })
  t.after(session.dispose)
  await session.prepare()
  assert.deepEqual(clock, [])
  assert.deepEqual(appended, [])
  await session.mount(53.125)
  assert.ok(session.speed() > 0)
  assert.equal(session.stats().produced, 62)
  assert.equal(session.stats().recentSpeed, 2.5)
  assert.equal(session.stats().finished, true)
  assert.equal(session.stats().reused, true)
  await session.updateStatus() // A fresh manifest should serve the panel without a new request.
  await session.limit(1000000, 4)
  assert.equal(session.speed(), null)
  assert.deepEqual(patches, [{ limit: 1000000, revision: 4 }])
  assert.deepEqual(clock, [53.125])
  assert.equal(offset, 22)
  assert.deepEqual(appended, [0, 8, 9, 10])
  assert.equal(polls.length, 3)
  assert.match(polls[2], /from=10$/)
})

test('paused on-demand playback fills five minutes even without timeupdate, with bounded quota retries', async t => {
  let end = 0, latest, tick, quotaFailures = 0
  const requested = []
  const ranges = { length: 1, start: () => 0, end: () => end }
  const video = Object.assign(new EventTarget(), {
    paused: true, videoWidth: 640, duration: 360, currentTime: 0, readyState: 4, buffered: ranges,
  })
  class Source extends EventTarget {
    static isTypeSupported() { return true }
    constructor() {
      super()
      queueMicrotask(() => this.dispatchEvent(new Event('sourceopen')))
    }
    addSourceBuffer() {
      return Object.assign(new EventTarget(), {
        buffered: ranges,
        appendBuffer(bytes) {
          const seq = new DataView(bytes).getUint32(20)
          if (video.paused && seq === 21) {
            quotaFailures++
            throw new DOMException('buffer full', 'QuotaExceededError')
          }
          end = seq * 10
          queueMicrotask(() => this.dispatchEvent(new Event('updateend')))
        },
      })
    }
  }
  replaceGlobal(t, 'MediaSource', Source)
  t.mock.method(URL, 'createObjectURL', () => 'blob:paused')
  t.mock.method(URL, 'revokeObjectURL', () => {})
  t.mock.method(globalThis, 'setInterval', (fn, ms) => { if (ms === 300) tick = fn })
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    if (options.method === 'POST') return Response.json({ id: 'media' })
    if (options.method === 'DELETE') return new Response(null, { status: 204 })
    if (url.includes('/manifest')) return Response.json({
      run: 'original', encoder: 'copy', origin: 0, init: { seq: 0, size: 24, codecs: 'avc1' }, finished: true,
      segments: Array.from({ length: 36 }, (_, i) => ({ seq: i + 1, size: 24, start: i * 10, end: i * 10 + 10 })),
    })
    const seq = url.endsWith('/init') ? 0 : Number(url.split('/').at(-1))
    requested.push(seq)
    return new Response(header(seq), { headers: { 'X-Playback-Run': 'original', 'X-Playback-Seq': String(seq) } })
  })
  const session = qualitySession(video, base, { ...info, onDemand: true, duration: 360 },
    { ...request, position: 0, profile: 'original' }, {
      long: () => false, position: () => video.currentTime, buffer(value) { latest = value }, failed: assert.fail,
    })
  t.after(session.dispose)
  await session.prepare()
  await session.mount(0)
  await setImmediate()
  assert.equal(end, 60)
  session.setStreaming(true)
  await setImmediate()
  assert.equal(video.currentTime, 0)
  assert.equal(video.paused, true)
  assert.deepEqual(latest, { buffered: [{ start: 0, end: 200 }], queued: [{ start: 200, end: 300 }] })
  await tick()
  await tick()
  assert.equal(quotaFailures, 1)
  assert.equal(requested.at(-1), 30)
  video.paused = false
  video.currentTime = 1.2
  await tick()
  assert.equal(end, 310)
  assert.deepEqual(latest.queued, [])
  video.paused = true
  video.currentTime = 25
  video.dispatchEvent(new Event('pause'))
  await setImmediate()
  assert.equal(end, 330)
  session.setStreaming(false)
  video.currentTime = 60
  video.dispatchEvent(new Event('seeked'))
  await setImmediate()
  assert.equal(end, 330)
  session.setStreaming(true)
  await setImmediate()
  assert.equal(end, 360)
  assert.equal(video.currentTime, 60)
  assert.deepEqual(requested, Array.from({ length: 37 }, (_, i) => i))
})

test('transcode retries the missing sequence on the same run and a lost lease heartbeat does not reset playback', async t => {
  const appended = [], requested = [], notices = [], failures = []
  let renewed, attempts = 0
  const video = Object.assign(new EventTarget(), {
    readyState: 4, duration: 70, buffered: { length: 1, start: () => 50, end: () => 62 },
  })
  class Source extends EventTarget {
    constructor() {
      super()
      queueMicrotask(() => this.dispatchEvent(new Event('sourceopen')))
    }
    static isTypeSupported() { return true }
    addSourceBuffer() {
      return Object.assign(new EventTarget(), {
        buffered: video.buffered,
        appendBuffer(bytes) {
          appended.push(new DataView(bytes).getUint32(20))
          queueMicrotask(() => this.dispatchEvent(new Event('updateend')))
        },
      })
    }
  }
  replaceGlobal(t, 'MediaSource', Source)
  t.mock.method(URL, 'createObjectURL', () => 'blob:one')
  t.mock.method(URL, 'revokeObjectURL', () => {})
  t.mock.method(globalThis, 'setInterval', (fn, ms) => { if (ms === 15000) renewed = fn })
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    if (options.method === 'POST') return Response.json({ id: 'media' })
    if (options.method === 'PATCH') throw new TypeError('Failed to fetch')
    if (options.method === 'DELETE') return new Response(null, { status: 204 })
    if (url.includes('/manifest')) {
      return Response.json({ run: 'run1', origin: 50, init: { seq: 0, size: 24, codecs: 'avc1' }, finished: true,
        segments: Array.from({ length: 5 }, (_, i) => ({ seq: i + 1, size: 24, start: 50 + 4 * i, end: 54 + 4 * i })) })
    }
    const seq = url.endsWith('/init') ? 0 : Number(url.split('/').at(-1))
    requested.push(seq)
    if (seq === 4 && ++attempts <= 3) return new Response(null, { status: 503 })
    return new Response(header(seq), { headers: { 'X-Playback-Run': 'run1', 'X-Playback-Seq': String(seq) } })
  })
  const session = qualitySession(video, base, info, request, {
    long: () => true, position: () => 51, buffer() {},
    failed: error => failures.push(error), recovery: message => notices.push(message),
  })
  t.after(session.dispose)
  await session.prepare()
  await session.mount(51)
  await setImmediate()
  assert.deepEqual(appended, [0, 1, 2, 3])
  video.currentTime = 53.875
  await renewed()
  for (let i = 0; i < 3; i++) {
    session.retryTransfer()
    await setImmediate()
  }
  assert.deepEqual(failures, [])
  assert.match(notices[0], /503/)
  assert.equal(notices.at(-1), '')
  assert.deepEqual(requested, [0, 1, 2, 3, 4, 4, 4, 4, 5])
  assert.deepEqual(appended, [0, 1, 2, 3, 4, 5])
  assert.equal(video.currentTime, 53.875)
  assert.equal(video.src, 'blob:one')
})
