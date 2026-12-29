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

test('audio selection waits for the room decision and ignores stale updates', async t => {
  const { room, receive } = mountRoom(t)
  const requests = []
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    requests.push([url, JSON.parse(options.body)])
    return new Response(null, { status: 204 })
  })
  receive(100, 120, 2, false, { audioId: 1, connection: 'member', seekRevision: 1 })
  await room.command('audio', 3)
  assert.deepEqual(requests, [['/room/control', { action: 'audio', movieId: 'test', connection: 'member', audioId: 3 }]])
  assert.equal(room.audioId.value, 1)
  receive(200, 120, 3, false, { audioId: 3, seekRevision: 1 })
  receive(210, 120, 2, false, { audioId: 1, seekRevision: 1 })
  assert.equal(room.audioId.value, 3)
  assert.equal(room.playing.value, false)
})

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

test('queued heartbeats keep the clock advancing and a small lag is corrected by speed', t => {
  const { video, receive } = mountRoom(t)
  video.currentTime = 128.1
  receive(8100, 123)
  receive(8120, 126)
  assert.equal(video.currentTime, 128.1)
  receive(9000, 130)
  assert.equal(video.currentTime, 128.1)
  assert.equal(video.playbackRate, 1.02)
  video.currentTime = 130.9
  receive(10000, 131)
  assert.equal(video.playbackRate, 1)
})

test('a stalled player catches up, and room seeks and pauses remain authoritative', t => {
  const { video, receive } = mountRoom(t)
  receive(4000, 123)
  assert.equal(video.currentTime, 120)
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

test('automatic pause, delayed reconnect and source reload cannot rewind a viewer ahead of the room', t => {
  const { video, events, room, receive } = mountRoom(t)
  t.mock.method(globalThis, 'fetch', async () => new Response())
  const timeline = { seekRevision: 1 }
  receive(0, 120, 1, true, timeline)
  video.currentTime = 124.5
  room.updateElapsed()
  receive(4500, 123.5, 2, false, timeline)
  assert.equal(video.currentTime, 124.5)
  assert.equal(video.paused, true)
  video.currentTime = 0
  room.metadata()
  assert.equal(video.currentTime, 124.5)
  receive(7500, 123.5, 3, true, timeline)
  assert.equal(video.currentTime, 124.5)
  assert.equal(video.playbackRate, 0.98)
  events.onerror()
  receive(8000, 124, 3, true, timeline)
  assert.equal(video.currentTime, 124.5)
  receive(9000, 88, 4, true, { seekRevision: 2 })
  assert.equal(video.currentTime, 88)
})

test('status-only events do not align, seek, pause or resume the player', t => {
  const { video, room, receive, events } = mountRoom(t)
  video.currentTime = 120.5
  receive(500, 120.5, 1, true, { watch: { round: 3 } })
  video.currentTime = 125
  for (const round of [3, 2]) {
    events.dispatchEvent(new MessageEvent('watch', { data: JSON.stringify({ round, phase: 'buffer', people: [] }) }))
  }
  assert.equal(room.audience.value.round, 3)
  assert.equal(video.currentTime, 125)
  assert.equal(video.paused, false)
  assert.equal(video.playbackRate, 1)
})

test('a buffering tab does not repeatedly seek after the moving room clock', t => {
  const { video, receive } = mountRoom(t)
  video.readyState = 2
  for (let i = 1; i <= 4; i++) receive(3000*i, 120+3*i)
  assert.equal(video.currentTime, 120)
  assert.equal(video.playbackRate, 1)
  video.readyState = 4
  receive(13000, 133)
  receive(14000, 134)
  assert.equal(video.currentTime, 134)
})

test('during recovery the stalled viewer finishes the missed frames; the leading viewer waits without replay', t => {
  const { video, receive } = mountRoom(t)
  const buffer = { seekRevision: 1, watch: { round: 1, phase: 'buffer' } }
  receive(0, 120, 1, true, { seekRevision: 1 })
  video.currentTime = 121
  receive(4000, 124, 2, false, buffer)
  assert.equal(video.paused, true)
  assert.equal(video.currentTime, 121)
  receive(7100, 124, 3, true, { seekRevision: 1, hold: 3 })
  assert.equal(video.paused, false)
  assert.equal(video.currentTime, 121)
  video.currentTime = 124
  receive(10100, 124, 3, true, { seekRevision: 1 })
  assert.equal(video.playbackRate, 1)
  receive(11100, 124, 4, false, buffer)
  receive(14100, 124, 5, true, { seekRevision: 1, hold: 3 })
  assert.equal(video.currentTime, 124)
  assert.equal(video.paused, true)
  receive(17100, 124, 5, true, { seekRevision: 1 })
  assert.equal(video.paused, false)
  assert.equal(video.currentTime, 124)
})

test('reaching the last frame slightly before the room never restarts the video', t => {
  const { video, receive } = mountRoom(t)
  video.currentTime = video.duration
  video.ended = video.paused = true
  receive(5000, 599.7, 1)
  assert.equal(video.paused, true)
  assert.equal(video.currentTime, video.duration)
})

test('handoff ignores empty metadata and restores the last viewed position before normal sync', t => {
  const { room, video, receive } = mountRoom(t)
  video.currentTime = 122.45
  room.updateElapsed()
  room.quality.changing = true
  video.paused = true
  video.currentTime = 0
  video.duration = NaN
  room.metadata()
  room.updateElapsed()
  receive(2900, 122.9)
  assert.equal(room.elapsed.value, 122.45)
  assert.equal(room.duration.value, 600)
  assert.equal(video.paused, true)
  room.quality.changing = false
  room.quality.returning = true
  video.duration = 600
  room.metadata()
  assert.equal(video.currentTime, 122.45)
  room.canPlay()
  assert.equal(video.currentTime, 122.45)
  assert.equal(video.paused, false)
  assert.equal(video.playbackRate, 1.02)
})

test('a room pause received while replacing a source wins over a stale play intent', t => {
  const { room, video, receive } = mountRoom(t)
  room.quality.changing = true
  video.paused = true
  receive(1200, 121.2, 2, false, { seekRevision: 1 })
  video.currentTime = 121.2
  room.quality.changing = false
  room.canPlay()
  assert.equal(video.paused, true)
  assert.equal(video.currentTime, 121.2)
  assert.equal(room.playing.value, false)
})

test('a local pause for a slow candidate does not restart on the next heartbeat', t => {
  const { room, video, receive } = mountRoom(t)
  room.quality.holding = true
  video.paused = true
  receive(7000, 127)
  room.canPlay()
  assert.equal(video.paused, true)
  assert.equal(video.currentTime, 120)
  assert.equal(room.playing.value, true)
})

test('AAC-only playback of an unsupported movie exposes the quality fallback and stays paused locally', t => {
  const { room, video, receive } = mountRoom(t)
  video.videoWidth = video.videoHeight = 0
  room.canPlay()
  assert.match(room.mediaError.value, /音轨/)
  receive(5000, 125)
  assert.equal(video.paused, true)
  assert.equal(room.playing.value, true)
  room.mediaError.value = ''
  video.videoWidth = 1280
  video.videoHeight = 720
  room.canPlay()
  assert.equal(video.paused, false)
})
