import assert from 'node:assert/strict'
import test from 'node:test'
import { createPlaybackSync } from './playbackSync.js'
import { readWatchStatus, progressGap, transferMeter, speedLabel } from './watchStatus.js'

test('ignore jitter, ease persistent drift and never seek backward for a large lead', () => {
  const sync = createPlaybackSync()
  assert.deepEqual(sync.correction(-0.2, 0), { rate: 1 })
  assert.equal(sync.correction(-0.9, 500).rate, 0.98)
  assert.equal(sync.correction(1.4, 1000).rate, 1.02)
  assert.equal(sync.correction(1.3, 2000).rate, 1.05)
  assert.equal(sync.correction(-5, 3000).rate, 0.98)
  assert.deepEqual(sync.correction(-4.5, 4000), { rate: 1, hold: true })
  assert.equal(sync.correction(-1.5, 7000).hold, true)
  assert.deepEqual(sync.correction(-0.1, 8400), { rate: 1 })
  assert.equal(sync.holding, false)
  assert.equal(sync.correction(5, 8500).catchUp, undefined)
  assert.equal(sync.correction(5, 9400).catchUp, true)
})

test('only playable continuous seconds count; loading, autoplay and stalling are distinct', () => {
  const video = { duration: 100, currentTime: 20, playbackRate: 1, readyState: 2,
    buffered: { length: 2, start: i => [0, 26][i], end: i => [21.75, 100][i] } }
  const read = (overrides = {}) => readWatchStatus(video, { playing: true, ...overrides })
  assert.equal(read().ahead, 1.75)
  assert.equal(read().state, 'buffering')
  assert.equal(read({ blocked: true }).state, 'blocked')
  video.seeking = true
  assert.equal(read().state, 'loading')
  video.seeking = false
  video.readyState = 4
  video.paused = true
  assert.equal(read({ playing: false }).state, 'paused')
  assert.equal(read({ holding: true }).state, 'aligning')
})

test('only recent fragment transfers are measured, stale progress is not compared', () => {
  const meter = transferMeter()
  assert.equal(speedLabel(meter.speed(0)), '—')
  meter.add(200000, 0, 100)
  meter.add(800000, 100, 400)
  assert.equal(speedLabel(meter.speed(1000)), '2.5 MB/s')
  assert.equal(meter.speed(6000), null)
  assert.equal(progressGap([{ state: 'paused', position: 1 }, { state: 'playing', position: 1.25 }]), 0.25)
  assert.equal(progressGap([{ state: 'playing', position: 1 }, {}]), null)
})
