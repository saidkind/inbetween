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
  function receive(ms, position, revision = 1, playing = true, extra = {}) {
    now = ms
    events.onmessage({ data: JSON.stringify({ movie, position, revision, playing, ...extra }) })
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

test('a delayed subtitle change does not rewind while an intentional backward seek still works', t => {
  const { room, receive, video } = mountRoom(t)
  receive(0, 120, 1, true, { seekRevision: 0 })
  video.currentTime = 125
  receive(5000, 122, 2, true, { seekRevision: 0, offset: -0.5 })
  assert.equal(video.currentTime, 125)
  assert.equal(room.offset.value, -0.5)
  receive(5100, 115, 3, true, { seekRevision: 1 })
  assert.equal(video.currentTime, 115)
})

test('a restored position stays paused until the room starts; reconnect discards a queued stale seek', async t => {
  const { room, events, video, receive } = mountRoom(t)
  const posted = []
  t.mock.method(globalThis, 'fetch', async (_, options) => {
    if (options?.body) posted.push(JSON.parse(options.body))
    return new Response()
  })
  receive(500, 90.5, 2, false, { resume: true, connection: 'first' })
  assert.equal(room.resumeAt.value, 90.5)
  assert.equal(video.currentTime, 90.5)
  assert.equal(video.paused, true)
  const oldSeek = room.command('seek', 25)
  events.onerror()
  receive(1000, 103, 3, true, { connection: 'new' })
  await oldSeek
  assert.equal(room.resumeAt.value, 0)
  assert.equal(video.currentTime, 103)
  assert.equal(video.paused, false)
  await room.command('pause')
  assert.deepEqual(posted, [{ action: 'pause', movieId: 'test', connection: 'new' }])
})

test('canplay and a stale heartbeat cannot undo a delayed seek, with either response order', async t => {
  const { room, video, receive } = mountRoom(t)
  let revision = 0
  t.mock.method(globalThis, 'fetch', async () => new Response(null, {
    status: 204, headers: { 'X-Seek-Revision': String(++revision) },
  }))
  receive(0, 120, 1, false, { seekRevision: 0 })
  const first = room.seek(125)
  room.align()
  assert.equal(video.currentTime, 125)
  await first
  receive(100, 120, 1, false, { seekRevision: 0 })
  assert.equal(video.currentTime, 125)
  receive(420, 125, 2, false, { seekRevision: 1 })
  const second = room.seek(130)
  const third = room.seek(135)
  receive(500, 130, 3, false, { seekRevision: 2 })
  assert.equal(video.currentTime, 135)
  receive(800, 135, 4, false, { seekRevision: 3 })
  await Promise.all([second, third])
  assert.equal(video.currentTime, 135)
  receive(900, 90, 5, false, { seekRevision: 4 })
  assert.equal(video.currentTime, 90)
})
