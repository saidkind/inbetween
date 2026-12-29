import test from 'node:test'
import assert from 'node:assert/strict'
import { recentSubtitles, vttText } from './recentSubtitles.js'
import { assText, buildAssIndex } from './assDialogue.js'

const format = 'Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text'
const row = (start, end, text) => 'Dialogue: 0,0:00:' + start + ',0:00:' + end + ',Default,,0,0,0,,' + text
const index = lines => buildAssIndex(lines.join('\r\n'), new AbortController().signal)
const recent = (cues, time, offset) => recentSubtitles(cues, time, assText, offset)

test('ASS returns the last three real lines in chronological order, without paths, comments or duplicates', async () => {
  const cues = await index([
    '[Script Info]', 'Title: Example', '[Events]', format,
    row('08.00', '09.50', "{\\p1}m 0 0 l 10 10{\\p0}after drawing"),
    'Comment: 0,0:00:09.00,0:00:13.00,Default,,0,0,0,,hidden',
    row('09.00', '09.00', 'zero length'),
    row('01.00', '02.00', 'too early'),
    row('03.00', '04.00', "{\\pos(10,20)\\b1}早上好{\\b0}\\NHello, world"),
    row('06.00', '07.00', "{\\bord1}two languages"),
    row('06.00', '07.00', "{\\bord4}two languages"),
    row('06.00', '07.00', '双语'),
    row('09.00', '10.00', "{\\p1}m 1 2 l 3 4"),
    row('10.00', '11.00', '{comment}'),
    row('11.01', '15.00', 'future'),
    '[Fonts]', row('10.00', '11.00', 'not a subtitle'),
  ])
  assert.deepEqual(recent(cues, 11), [
    { start: 3, text: '早上好\nHello, world' },
    { start: 6, text: 'two languages\n双语' },
    { start: 8, text: 'after drawing' },
  ])
  assert.deepEqual(recent(cues, 2), [{ start: 1, text: 'too early' }])
})

test('legacy SSA and normalized output follow their declared fields, including Marked and commas', async () => {
  for (const field of ['Marked', 'Layer']) {
    const cues = await index(['[V4 Styles]', '[Events]',
      'Format: ' + field + ',Start,End,Style,Name,MarginL,MarginR,MarginV,Effect,Text',
      'Dialogue: ' + (field === 'Marked' ? 'Marked=0' : '0') +
        ',1:02:03.45,1:02:05.30,Default,,0,0,0,,{\\b1}你好,world\\N两行'])
    assert.deepEqual(recent(cues, 3724), [{ start: 3723.45, text: '你好,world\n两行' }])
  }
  const reordered = await index(['[events]', 'format: End, Start, Text',
    'Dialogue: 0:00:08.00,0:00:02.01,first,second',
    'Dialogue: 0:00:08.00,invalid,bad', 'Dialogue: missing fields'])
  assert.deepEqual(recent(reordered, 5), [{ start: 2.01, text: 'first,second' }])
})

test('ASS soft and hard line breaks, overrides and drawing state only affect their own text', async () => {
  const cues = await index(['[Script Info]', 'WrapStyle: 2', '[Events]',
    row('01.00', '02.00', 'A\\nB{\\q0}C\\nD\\NE\\hF'),
    row('02.00', '03.00', '{\\p1}m 10 0 l 0 1{\\r}after{\\p2}more paths{\\p0}wards'),
    row('04.00', '05.00', '{\\move(1,2,3,4)\\pbo2}next\\nline')])
  assert.deepEqual(recent(cues, 6).map(c => c.text), ['A\nBC D\nE F', 'afterwards', 'next\nline'])
})

test('time window includes its endpoints and handles negative offsets at the start without mutating the index', async () => {
  const cues = await index(['[Events]', row('01.00', '02.00', 'A'), row('02.00', '09.00', 'B'), row('22.00', '30.00', 'C')])
  assert.deepEqual(recent(cues, 22), [{ start: 2, text: 'B' }, { start: 22, text: 'C' }])
  assert.deepEqual(recent(cues, 0, -3), [{ start: 0, text: 'B' }])
  assert.deepEqual(recent(cues, 1, 2), [])
  assert.deepEqual(recent(cues, 3, 2), [{ start: 3, text: 'A' }])
  assert.deepEqual(recent(cues, 2.5).map(c => c.text), ['A', 'B'])
  assert.deepEqual(recent(cues, 42.01), [])
  assert.deepEqual(recent(cues, NaN), [])
})

test('progressive words wait for the end of their cue, including the room offset', async () => {
  for (const tag of ['k', 'K', 'kf', 'ko', 'kt']) {
    const cues = await index(['[Events]', row('03.00', '05.00', '{\\' + tag + '100}first{\\k100}second')])
    assert.deepEqual(recent(cues, 5.9, 1), [])
    assert.deepEqual(recent(cues, 6, 1), [{ start: 4, text: 'firstsecond' }])
  }
})

test('native tracks use browser plain text and calibrated times, skipping future segments and empty cues', () => {
  const cue = (startTime, endTime, text, plain) => ({
    startTime, endTime, text, getCueAsHTML: () => ({ textContent: plain }),
  })
  const cues = [
    cue(0, 0, 'clipped', 'clipped'),
    cue(1, 3, '<b>one</b>', 'one\n中文'),
    cue(2, 4, ' ', '  '),
    cue(3, 5, 'A<00:04.000>B', 'AB'),
    cue(5, 9, 'C<00:00:07.000>D', 'CD'),
  ]
  assert.deepEqual(recentSubtitles(cues, 4.9, vttText), [{ start: 1, text: 'one\n中文' }])
  assert.deepEqual(recentSubtitles(cues, 5, vttText).map(c => c.text), ['one\n中文', 'AB'])
  assert.deepEqual(recentSubtitles(cues, 9, vttText).map(c => c.text), ['one\n中文', 'AB', 'CD'])
})

test('a large script can be cancelled between batches and only in-window entries are read', async () => {
  const controller = new AbortController()
  const pending = buildAssIndex('[Events]\n' + (row('01.00', '03.00', 'example') + '\n').repeat(9000), controller.signal)
  setTimeout(() => controller.abort(), 0)
  assert.equal(await pending, undefined)
  const cues = Array.from({ length: 50000 }, (_, startTime) => ({ startTime, endTime: startTime + 1 }))
  let read = 0
  const result = recentSubtitles(cues, 30000, cue => { read++; return String(cue.startTime) })
  assert.equal(read, 21)
  assert.deepEqual(result.map(line => line.text), ['29998', '29999', '30000'])
})
