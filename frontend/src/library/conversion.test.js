import test from 'node:test'
import assert from 'node:assert/strict'
import { conversionLabel, encoderName, remaining } from './conversion.js'
import { mergeConversions } from './useLibrary.js'
import { catalogEntry } from './filmTitle.js'

test('stage labels keep publication separate from encoding and tolerate unknown durations', () => {
  assert.equal(conversionLabel({ stage: 'transcoding', progress: 100 }), '转码中 99%')
  assert.equal(conversionLabel({ stage: 'remuxing', progress: 0 }), '封装中 0%')
  assert.equal(conversionLabel({ stage: 'verifying', progress: 99 }), '校验中')
  assert.equal(conversionLabel({ stage: 'waiting_space' }), '等待空间')
  assert.equal(conversionLabel({ stage: 'transcoding' }), '转码中')
  assert.equal(encoderName('h264_amf'), 'AMD AMF 硬件编码')
  assert.equal(remaining(1140), '约剩 19 分钟')
  assert.equal(remaining(3660), '约剩 1 小时 1 分钟')
  assert.equal(remaining(null), '')
})

test('progress snapshots preserve film metadata and never revive or replace deleted entries', () => {
  const other = { id: 'b', videoName: 'ready.mp4', status: 'ready' }
  const movie = { id: 'a', videoName: 'movie.mkv', status: 'processing', subtitleName: 'text.srt', duplicateOf: 'b' }
  const task = { movieId: 'a', stage: 'waiting_space', canRetry: true }
  const { items, reload } = mergeConversions([movie, other], [task, { movieId: 'removed' }])
  assert.equal(reload, false)
  assert.equal(items.length, 2)
  assert.equal(items[1], other)
  assert.equal(items[0].subtitleName, 'text.srt')
  const entry = catalogEntry(items[0])
  assert.equal(entry.conversion.canRetry, true)
  assert.equal(entry.playable, false)
  assert.equal(entry.duplicateOf, 'b')
  assert.equal(mergeConversions(items, [{ ...task, stage: 'ready' }]).reload, true)
  assert.equal(mergeConversions(items, [{ ...task, stage: 'failed' }]).reload, true)
  assert.equal(mergeConversions(items, []).reload, true)
})
