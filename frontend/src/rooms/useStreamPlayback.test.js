import test from 'node:test'
import assert from 'node:assert/strict'
import { setImmediate } from 'node:timers/promises'
import { attachStream } from './useStreamPlayback.js'

test('preloads five minutes even when the media buffer fills, then plays from the saved fragments', async t => {
  // The fragment player is opt-in, so the test asks for it the same way a viewer
  // would.
  globalThis.localStorage = { getItem: () => 'on' }
  t.after(() => { delete globalThis.localStorage })
  const base = '/api/movies/sample'
  const video = Object.assign(new EventTarget(), { dataset: {}, currentTime: 0, buffered: { length: 0 } })
  const requested = []
  const appended = []
  let full = true
  const buffer = Object.assign(new EventTarget(), {
    buffered: video.buffered,
    appendBuffer(data) {
      const index = new Uint8Array(data)[0]
      if (full && index === 3) throw new DOMException('buffer full', 'QuotaExceededError')
      appended.push(index)
      queueMicrotask(() => this.dispatchEvent(new Event('updateend')))
    },
  })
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
  for (const [key, value] of Object.entries({ window: { MediaSource }, MediaSource, location: { search: '' } })) {
    const descriptor = Object.getOwnPropertyDescriptor(globalThis, key)
    Object.defineProperty(globalThis, key, { configurable: true, value })
    t.after(() => descriptor ? Object.defineProperty(globalThis, key, descriptor) : delete globalThis[key])
  }
  t.mock.method(globalThis, 'fetch', async url => {
    if (url === base + '/stream') return Response.json({
      status: 'ready', codecs: 'hvc1.2.4.L120.90', segments: Array.from({ length: 90 }, () => ({ d: 6 })),
    })
    if (url === base + '/stream/init') return new Response(Uint8Array.of(255))
    const segment = url.match(/\/stream\/seg(\d+)\.m4s$/)
    assert.ok(segment)
    const index = Number(segment[1])
    requested.push(index)
    return new Response(Uint8Array.of(index))
  })
  const dispose = attachStream(video, base, () => assert.fail('unexpected fallback'))
  t.after(dispose)
  // setImmediate lets the fetch and source-buffer microtasks drain.
  await setImmediate()
  assert.deepEqual(appended, [255, 0, 1, 2])
  const firstWindow = Array.from({ length: 51 }, (_, i) => i)
  assert.deepEqual(requested, firstWindow)
  full = false
  video.currentTime = 1.5
  video.dispatchEvent(new Event('timeupdate'))
  await setImmediate()
  assert.deepEqual(appended, [255, ...firstWindow])
  assert.deepEqual(requested, firstWindow)
})
