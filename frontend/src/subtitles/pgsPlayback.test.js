import test from 'node:test'
import assert from 'node:assert/strict'
import { setImmediate } from 'node:timers/promises'
import { attachPgs } from './pgsPlayback.js'

function fixture(t) {
  const events = new EventTarget()
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, 'addEventListener')
  Object.defineProperty(globalThis, 'addEventListener', { configurable: true, value: events.addEventListener.bind(events) })
  const abort = new AbortController()
  t.after(() => {
    abort.abort()
    if (descriptor) Object.defineProperty(globalThis, 'addEventListener', descriptor)
    else delete globalThis.addEventListener
  })
  const video = Object.assign(new EventTarget(), { currentTime: 5079, paused: true, playbackRate: 1 })
  const layers = [], messages = [], canvases = new Set()
  const container = {
    ownerDocument: { createElement: () => ({ remove() { canvases.delete(this) } }) },
    append: canvas => canvases.add(canvas),
  }
  function create(canvas, timeOffset) {
    const { promise, resolve, reject } = Promise.withResolvers()
    const worker = new EventTarget()
    const layer = {
      canvas, timeOffset, implementation: { worker }, ready: promise, resolve, reject,
      renderAtTimestamp(time) { this.rendered = time },
      progress(time) {
        const data = { op: 'updateTimestamps', updateTimestamps: [time * 90000] }
        worker.dispatchEvent(new MessageEvent('message', { data }))
      },
      dispose() { this.disposed = true; resolve() },
    }
    layers.push(layer)
    return layer
  }
  const playback = attachPgs(video, container, create, .5, abort.signal, value => messages.push(value))
  return { video, layers, canvases, playback, abort, messages, online: () => events.dispatchEvent(new Event('online')) }
}

test('SUP retries a truncated 200, keeps the usable track and redraws at the latest paused time and offset', async t => {
  const { video, layers, canvases, playback, abort, messages, online } = fixture(t)
  const first = layers[0]
  first.progress(5080)
  assert.equal(messages.at(-1).through, 5080)
  assert.equal(first.rendered, 5078.5)
  first.reject(new Error('TypeError: network error'))
  await setImmediate()
  assert.equal(messages.at(-1).phase, 'retrying')
  online()
  online()
  const next = layers[1]
  assert.equal(layers.length, 2)
  assert.notEqual(first.canvas, next.canvas)
  next.progress(112)
  assert.deepEqual([...canvases], [first.canvas])
  video.currentTime = 5100.75
  playback.setOffset(-.25)
  next.resolve()
  await setImmediate()
  assert.equal(messages.at(-1), null)
  assert(first.disposed)
  assert.deepEqual([...canvases], [next.canvas])
  assert.equal(next.rendered, 5101)
  video.playbackRate = 1.04
  video.dispatchEvent(new Event('ratechange'))
  assert.equal(first.rendered, 5078.5)
  assert.equal(next.rendered, 5101)
  assert.equal(video.currentTime, 5100.75)
  assert(video.paused)
  abort.abort()
  assert.equal(canvases.size, 0)
  assert(next.disposed)
})

test('SUP does not retry a missing file or publish stale status after a track change', async t => {
  const { layers, messages, online, abort } = fixture(t)
  layers[0].reject(new Error('Error: HTTP error: 404'))
  await setImmediate()
  assert.equal(messages.at(-1).phase, 'failed')
  assert.match(messages.at(-1).reason, /404/)
  online()
  assert.equal(layers.length, 1)
  const count = messages.length
  abort.abort()
  layers[0].progress(700)
  assert.equal(messages.length, count)
})

test('SUP timeout resets on progress, retries with a limit, and stops when hidden', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const { layers, messages, abort, online } = fixture(t)
  t.mock.timers.tick(44000)
  layers[0].progress(1)
  t.mock.timers.tick(44000)
  await setImmediate()
  assert.equal(messages.at(-1).phase, 'loading')
  t.mock.timers.tick(1000)
  await setImmediate()
  assert.match(messages.at(-1).reason, /超时/)
  for (const ms of [1000, 3000, 8000]) {
    t.mock.timers.tick(ms)
    layers.at(-1).reject(new Error('TypeError: Failed to fetch'))
    await setImmediate()
  }
  assert.equal(layers.length, 4)
  assert.equal(messages.at(-1).phase, 'failed')
  online()
  assert.equal(layers.length, 5)
  const count = messages.length
  abort.abort()
  t.mock.timers.tick(60000)
  online()
  await setImmediate()
  assert.equal(layers.length, 5)
  assert.equal(messages.length, count)
})
