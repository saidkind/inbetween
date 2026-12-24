import test from 'node:test'
import assert from 'node:assert/strict'
import { syncAssAnimations, syncPgsFrames } from './subtitleClock.js'

function assFixture(t) {
  const video = Object.assign(new EventTarget(), { currentTime: 12, playbackRate: 1.05, readyState: 4, paused: false })
  const cues = []
  const controller = new AbortController()
  let changed
  const original = globalThis.MutationObserver
  globalThis.MutationObserver = class {
    constructor(callback) { changed = callback }
    observe() {}
    disconnect() { changed = null }
  }
  t.after(() => {
    controller.abort()
    if (original) globalThis.MutationObserver = original
    else delete globalThis.MutationObserver
  })
  const overlay = { getAnimations() {}, querySelectorAll: () => cues }
  syncAssAnimations(video, overlay, controller.signal)
  function cue(...animations) {
    cues.push({ getAnimations: () => animations })
    changed()
  }
  return { video, cue, controller, observing: () => !!changed }
}

function animation(currentTime) {
  return { currentTime, playbackRate: 1, playState: 'running', pause() { this.playState = 'paused' } }
}

test('current and newly added ASS effects track speed changes without rescaling cue offsets or seeking', t => {
  const { video, cue, controller, observing } = assFixture(t)
  const move = animation(1500)
  cue(move)
  assert.equal(move.playbackRate, 1.05)
  video.currentTime = 14
  video.playbackRate = 0.95
  video.dispatchEvent(new Event('ratechange'))
  assert.equal(move.playbackRate, 0.95)
  assert.equal(move.currentTime, 3500)
  const other = animation(500)
  cue(other)
  assert.equal(other.playbackRate, 0.95)
  video.playbackRate = 1
  video.dispatchEvent(new Event('ratechange'))
  assert.equal(move.playbackRate, 1)
  assert.equal(other.playbackRate, 1)
  assert.equal(other.currentTime, 500)
  assert.equal(video.currentTime, 14)
  controller.abort()
  assert.equal(observing(), false)
  video.currentTime = 20
  video.dispatchEvent(new Event('timeupdate'))
  assert.equal(other.currentTime, 500)
})

test('ASS effects freeze on stalls and a completed fade cannot restart on resume', t => {
  const { video, cue } = assFixture(t)
  video.readyState = 2
  const move = animation(3000), fade = animation(0)
  cue(move, fade)
  assert.equal(move.playState, 'paused')
  assert.equal(fade.currentTime, 3000)
  // The renderer calls play() on the whole line, including a finished fade.
  video.readyState = 4
  move.playState = fade.playState = 'running'
  fade.currentTime = 0
  video.dispatchEvent(new Event('playing'))
  assert.equal(fade.currentTime, 3000)
  video.paused = true
  video.dispatchEvent(new Event('pause'))
  assert.equal(fade.playState, 'paused')
  assert.equal(video.currentTime, 12)
})

test('PGS follows the actual media clock and offset on frames, rate changes and paused seeks', () => {
  let callback
  const video = Object.assign(new EventTarget(), {
    currentTime: 60, playbackRate: 1.05,
    requestVideoFrameCallback(next) { return callback = next },
    cancelVideoFrameCallback(id) { assert.equal(id, callback); callback = null },
  })
  const times = []
  const renderer = { timeOffset: -0.5, renderAtTimestamp(t) { times.push(t) } }
  const controller = new AbortController()
  syncPgsFrames(video, renderer, controller.signal)
  callback()
  video.playbackRate = 0.98
  video.dispatchEvent(new Event('ratechange'))
  video.currentTime = 61
  callback()
  video.paused = true
  video.currentTime = 30
  renderer.timeOffset = 0.5
  video.dispatchEvent(new Event('seeked'))
  controller.abort()
  assert.equal(callback, null)
  video.dispatchEvent(new Event('playing'))
  assert.deepEqual(times, [59.5, 59.5, 60.5, 30.5])
})
