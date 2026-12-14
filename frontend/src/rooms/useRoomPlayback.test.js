import assert from 'node:assert/strict'
import test from 'node:test'
import { createRenderer, ref } from 'vue'
import { useRoomPlayback } from './useRoomPlayback.js'

function mountRoom(t) {
  let now = 0, events, room
  t.mock.method(performance, 'now', () => now)
  const original = Object.getOwnPropertyDescriptor(globalThis, 'EventSource')
  globalThis.EventSource = class extends EventTarget {
    static CLOSED = 2
    constructor() { super(); events = this }
    close() {}
  }
  t.after(() => original ? Object.defineProperty(globalThis, 'EventSource', original) : delete globalThis.EventSource)

  // Run the Vue lifecycle with an already loaded video and no media downloads.
  const movie = { id: 'test' }
  const renderer = createRenderer({ createComment: () => ({}), insert() {}, remove() {} })
  const app = renderer.createApp({
    setup() {
      room = useRoomPlayback('/room', ref(movie), ref(''), {})
      return () => null
    },
  })
  app.mount({})
  t.after(() => app.unmount())
  const video = {
    currentTime: 0, duration: 600, readyState: 4, paused: false,
    pause() { this.paused = true },
    async play() { this.paused = false },
  }
  room.player.value = video
  room.metadata()
  function receive(ms, position, revision = 1, playing = true) {
    now = ms
    events.onmessage({ data: JSON.stringify({ movie, position, revision, playing }) })
  }
  receive(0, 120)
  return { room, video, events, receive }
}

test('a delayed room heartbeat cannot rewind playback or the next canplay alignment', t => {
  const { room, video, receive } = mountRoom(t)
  video.currentTime = 124.9
  receive(5000, 123) // Three-second heartbeat delivered two seconds late.
  assert.equal(video.currentTime, 124.9)
  room.align()
  assert.equal(video.currentTime, 124.9)
  video.currentTime = 125.9
  receive(6000, 126)
  assert.equal(video.currentTime, 125.9)
})

test('queued heartbeats keep the clock advancing and fresher timing can move it forward', t => {
  const { video, receive } = mountRoom(t)
  video.currentTime = 128.1
  receive(8100, 123)
  receive(8120, 126)
  assert.equal(video.currentTime, 128.1)
  receive(9000, 130)
  assert.equal(video.currentTime, 130)
})

test('a stalled player catches up, and room seeks and pauses remain authoritative', t => {
  const { video, receive } = mountRoom(t)
  receive(5000, 123)
  assert.equal(video.currentTime, 125)
  receive(6000, 96, 2)
  assert.equal(video.currentTime, 96)
  receive(7000, 96.5, 3, false)
  assert.equal(video.currentTime, 96.5)
  assert.equal(video.paused, true)
})

test('reconnecting resets the clock even if the room revision is unchanged', t => {
  const { events, video, receive } = mountRoom(t)
  t.mock.method(globalThis, 'fetch', async () => new Response())
  events.onerror()
  receive(10000, 128)
  assert.equal(video.currentTime, 128)
  assert.equal(video.paused, false)
})
