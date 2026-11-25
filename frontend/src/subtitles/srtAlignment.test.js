import assert from 'node:assert/strict'
import test from 'node:test'
import { applySrtAlignment } from './srtAlignment.js'

test('SRT numpad alignment positions the whole cue and preserves its content and timing', () => {
  for (let n = 1; n <= 9; n++) {
    const text = '（1990年6月）\n<i>第二行</i>'
    const cue = { text: '{\\an' + n + '}' + text, startTime: 959.11, endTime: 964.22, line: 'auto', snapToLines: true }
    applySrtAlignment(cue)
    assert.equal(cue.text, text)
    assert.equal(cue.align, ['left', 'center', 'right'][(n - 1) % 3])
    assert.equal(cue.line, n <= 3 ? 'auto' : n <= 6 ? 50 : 0)
    assert.equal(cue.snapToLines, n <= 3 || n >= 7)
    if (n >= 4 && n <= 6) assert.equal(cue.lineAlign, 'center')
    assert.deepEqual([cue.startTime, cue.endTime], [959.11, 964.22])
  }
})

test('ordinary dialogue and braces outside a leading alignment tag are preserved', () => {
  for (const text of ['普通对白', '{日期}', '示例 {\\an8}', '{\\an80}保留']) {
    const cue = { text }
    applySrtAlignment(cue)
    assert.deepEqual(cue, { text })
  }
})
