import assert from 'node:assert/strict'
import test from 'node:test'
import { DEAD_LEVEL, speaking } from './audio.js'

// A meter whose analyser reports `rms` until the test changes it.
function meter(rms) {
  const m = { rms, samples: new Float32Array(2048), lastSound: -Infinity, level: 0 }
  m.node = { getFloatTimeDomainData: target => target.fill(m.rms) }
  return m
}

test('speech above the bar counts as speaking and holds between syllables', () => {
  const m = meter(0.05)
  assert.equal(speaking(m, true, 1000), true)
  assert.ok(Math.abs(m.level - 0.05) < 1e-6, 'the meter keeps the level for the UI bar')
  m.rms = 0
  assert.equal(speaking(m, true, 1200), true, 'a short gap keeps the label')
  assert.equal(speaking(m, true, 1300), false, 'the hold ends')
})

test('quiet microphones still register while room tone does not', () => {
  assert.equal(speaking(meter(0.02), true, 0), true)
  assert.equal(speaking(meter(0.01), true, 0), true)
  assert.equal(speaking(meter(0.005), true, 0), false, 'below the speech bar')
  assert.equal(speaking(meter(DEAD_LEVEL / 2), true, 0), false, 'room tone stays quiet')
})

test('a disabled meter reports nothing and drops its hold', () => {
  const m = meter(0.1)
  assert.equal(speaking(m, true, 0), true)
  assert.equal(speaking(m, false, 100), false)
  assert.equal(m.level, 0)
  assert.equal(speaking(null, true, 200), false)
})
