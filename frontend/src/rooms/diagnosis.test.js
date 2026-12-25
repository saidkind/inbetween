import test from 'node:test'
import assert from 'node:assert/strict'
import { createStallDetector, createPartTrace, diagnose, failureCode } from './diagnosis.js'
import { playbackDiagnostics, queuedSeconds } from './playbackDiagnostics.js'

function detector() {
  const observe = createStallDetector()
  let at = 0
  return (position, data) => observe({ at: at += 250, position, expected: true, ...data })
}

test('a real stall starts after one second and brief movement is not a recovery', () => {
  const sample = detector()
  sample(0)
  sample(.25)
  for (let i = 0; i < 3; i++) assert.equal(sample(.25), null)
  assert.deepEqual(sample(.25), { start: 500 })
  assert.equal(sample(.5), null)
  assert.equal(sample(.5), null)
  for (const p of [.75, 1, 1.25]) assert.equal(sample(p), null)
  assert.deepEqual(sample(1.5), { end: 2000 })
})

test('startup, seeks, switching, paused, hidden, sync, and the closing frame do not count as stalls', () => {
  for (const options of [{ action: 'seek' }, { action: 'switch' }, { paused: true }, { ended: true },
    { expected: false }, { sync: true }, { hidden: true }]) {
    const sample = detector()
    for (let i = 0; i < 10; i++) assert.equal(sample(0), null)
    sample(.25)
    for (let i = 0; i < 10; i++) assert.equal(sample(.25, options), null)
    for (let i = 0; i < 10; i++) assert.equal(sample(.25), null)
  }
})

test('only the affected viewer records a stall before shared waiting', () => {
  const sample = detector()
  sample(1)
  sample(1.25)
  for (let i = 0; i < 5; i++) sample(1.25)
  assert.deepEqual(sample(1.25, { sync: true }), { end: 2000, interrupted: true, synced: true })
  for (let i = 0; i < 20; i++) assert.equal(sample(1.25, { sync: true }), null)
})

test('a slow transfer alone cannot prove uplink saturation or deliberate rate limiting', () => {
  const slow = { pending: 4000, ahead: 0, rate: 5000000, download: 250000 }
  assert.equal(diagnose(slow), 'network')
  assert.equal(diagnose({ ...slow, limit: 250000 }), 'unknown')
  assert.equal(diagnose({ ...slow, pressure: true }), 'pressure')
  assert.equal(diagnose({ ...slow, limit: 250000, wait: 2700 }), 'limit')
  assert.equal(diagnose({ ...slow, limit: 1000000, wait: 2700 }), 'unknown')
  assert.equal(diagnose({ ...slow, pressure: true, ahead: 55 }), 'unknown')
  assert.equal(diagnose({ ahead: 32, frameStall: true }), 'frames')
  assert.equal(diagnose({ ahead: 0, appending: true, append: 1010 }), 'append')
  assert.equal(diagnose({ problem: 'quota', ahead: 0 }), 'quota')
})

test('transcode attribution requires a missing segment near the playhead and excludes demand waits', () => {
  const trace = createPartTrace()
  for (const [produced, held, recentSpeed, expected] of [
    [30, false, .6, 'encoding'], [30, true, .6, 'unknown'], [31, false, .6, 'unknown'],
    [30, false, 0, 'unknown'], [30, false, 1.5, 'unknown'],
  ]) {
    trace.manifest({ produced, held, recentSpeed, segments: [] })
    assert.equal(diagnose({ ...trace.snapshot(30), ahead: 0 }), expected)
  }
})

test('five minutes of short fragments do not evict the current segment or blame distant preload failures', () => {
  let t = 0
  const trace = createPartTrace(() => t)
  for (let i = 0; i <= 600; i++) {
    const seq = i + 1
    const timing = trace.begin({ seq, start: i / 2, end: (i + 1) / 2, size: 250000, offset: i * 250000 })
    if (i === 600) {
      timing.fail(new Error('收到重复或乱序分片，已阻止写入。'))
      break
    }
    t += 5
    timing.first()
    t += 10
    timing.finish()
    trace.append(seq, 'start')
    t += 3
    trace.append(seq, 'end')
  }
  const row = trace.snapshot(0)
  assert.equal(row.seq, 1)
  assert.equal(row.first, 5)
  assert.equal(row.received, 15)
  assert.equal(row.append, 3)
  assert.equal(row.rate, 4000000)
  assert.equal(diagnose(row), 'unknown')
  assert.equal(diagnose(trace.snapshot(299.98)), 'sequence')
  assert.equal(queuedSeconds([{ start: 4, end: 6 }, { start: 8, end: 12 }], 5), 5)
})

test('explicit errors use diagnostic codes only', () => {
  assert.equal(failureCode({ status: 410 }), 'expired')
  assert.equal(failureCode({ status: 429 }), 'busy')
  assert.equal(failureCode({ videoFailure: 'cache' }), 'cache')
  assert.equal(failureCode({ name: 'QuotaExceededError' }), 'quota')
  assert.equal(failureCode({ name: 'TimeoutError' }), 'timeout')
  assert.equal(failureCode({ status: 504 }), 'timeout')
  assert.equal(failureCode(new Error('影片解码失败，可重试或切换转码画质。')), 'decode')
  assert.equal(failureCode(new DOMException('incomplete movie range', 'NetworkError')), 'network')
  assert.equal(failureCode(new Error('incorrect movie range')), 'sequence')
  assert.equal(failureCode(new Error('random error')), '')
})

test('read-only observer cannot seek, control playback or send video requests even when reporting fails', async t => {
  let now = 0, tick
  const paths = []
  t.mock.method(globalThis, 'setInterval', fn => { tick = fn })
  t.mock.method(performance, 'now', () => now)
  t.mock.method(globalThis, 'fetch', async url => { paths.push(url); throw new Error('offline') })
  const state = { movie: 'movie', connected: true, connection: 'secret', playing: true, queued: [], route: 'server', quality: '原画' }
  let writes = 0, time = 0
  state.video = {
    duration: 600, buffered: { length: 0 }, get currentTime() { return time },
    set currentTime(v) { writes++ }, play() { writes++ }, pause() { writes++ },
  }
  const observer = playbackDiagnostics('/room', () => state)
  observer.start()
  function step() { now += 250; tick() }
  step()
  time = .25
  for (let i = 0; i < 8; i++) step()
  await Promise.resolve()
  assert.equal(observer.state.notice.kind, 'stall')
  assert.equal(observer.state.notice.open, true)
  for (let i = 0; i < 60; i++) { time += .25; step() }
  assert.equal(observer.state.history.length, 1)
  assert.equal(observer.state.history[0].open, false)
  assert(observer.state.history[0].trace.length >= 10)
  assert(!JSON.stringify(observer.export()).includes('secret'))
  assert.equal(writes, 0)
  assert(paths.length && paths.every(url => url === '/room/incidents'))
  observer.dispose()
})
