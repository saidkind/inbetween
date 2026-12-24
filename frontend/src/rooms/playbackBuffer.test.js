import test from 'node:test'
import assert from 'node:assert/strict'
import { bufferedAhead, queuedRanges } from './playbackBuffer.js'

test('only the continuous buffer at the playhead contributes to the remaining time', () => {
  const ranges = [{ start: 0, end: 12.5 }, { start: 48, end: 60.25 }]
  assert.equal(bufferedAhead(ranges, 5.25, 60), 7.25)
  assert.equal(bufferedAhead(ranges, 12.5, 60), 0)
  assert.equal(bufferedAhead(ranges, 30, 60), 0)
  assert.equal(bufferedAhead(ranges, 48, 60), 12)
  assert.equal(bufferedAhead(ranges, 60, 60), 0)
  assert.equal(bufferedAhead([], 0, 60), 0)
})

test('preloaded fragments merge only across adjacent playlist entries', () => {
  const pending = new Map([[3, {}], [1, {}], [0, {}]])
  assert.deepEqual(queuedRanges(pending, [0, 5.75, 12, 18.25], 21), [
    { start: 0, end: 12 }, { start: 18.25, end: 21 },
  ])
})
