import assert from 'node:assert/strict'
import test from 'node:test'
import {
  SUBTITLE_SIZE_DEFAULT, SUBTITLE_SIZE_MAX, SUBTITLE_SIZE_MIN, clampSubtitleSize,
  cueFontSize, cueRule, formatSubtitleSize, readSubtitleSize, writeSubtitleSize,
} from './subtitleSize.js'

test('subtitle size stays inside the offered range and falls back to the default', () => {
  assert.equal(clampSubtitleSize(120), 120)
  assert.equal(clampSubtitleSize(SUBTITLE_SIZE_MIN - 40), SUBTITLE_SIZE_MIN)
  assert.equal(clampSubtitleSize(SUBTITLE_SIZE_MAX + 40), SUBTITLE_SIZE_MAX)
  assert.equal(clampSubtitleSize('140'), 140)
  assert.equal(clampSubtitleSize(139.6), 140)
  assert.equal(clampSubtitleSize(null), SUBTITLE_SIZE_DEFAULT)
  assert.equal(clampSubtitleSize(undefined), SUBTITLE_SIZE_DEFAULT)
  assert.equal(clampSubtitleSize('bigger'), SUBTITLE_SIZE_DEFAULT)
  assert.equal(formatSubtitleSize(120), '120%')
})

test('cue text follows the player height and never drops below a readable size', () => {
  const sizes = [SUBTITLE_SIZE_MIN, 100, 150, SUBTITLE_SIZE_MAX].map(size => cueFontSize(540, size))
  for (let i = 1; i < sizes.length; i += 1) assert.ok(sizes[i] > sizes[i - 1], `size ${sizes[i]} should grow`)
  assert.ok(cueFontSize(1080, 100) > cueFontSize(540, 100))
  assert.ok(cueFontSize(40, SUBTITLE_SIZE_MIN) >= 13)
  assert.ok(cueFontSize(0, 100) >= 13)
})

test('the generated cue rule sizes only the room player and follows the slider', () => {
  const small = cueRule(540, 100)
  const large = cueRule(540, 200)
  assert.match(small, /^\.screen video::cue \{ font-size: \d+px; line-height: 1\.4; \}$/)
  assert.match(large, /font-size: \d+px/)
  const px = rule => Number(/font-size: (\d+)px/.exec(rule)[1])
  assert.ok(px(large) > px(small))
  assert.equal(px(cueRule(1080, 100)) > px(cueRule(540, 100)), true)
})

test('stored size round-trips and broken storage keeps the default', () => {
  const store = new Map()
  const storage = { getItem: key => store.get(key) ?? null, setItem: (key, value) => store.set(key, value) }
  assert.equal(readSubtitleSize(storage), SUBTITLE_SIZE_DEFAULT)
  writeSubtitleSize(storage, 160)
  assert.equal(readSubtitleSize(storage), 160)
  writeSubtitleSize(storage, 9000)
  assert.equal(readSubtitleSize(storage), SUBTITLE_SIZE_MAX)
  storage.getItem = () => { throw new Error('denied') }
  storage.setItem = () => { throw new Error('denied') }
  assert.equal(readSubtitleSize(storage), SUBTITLE_SIZE_DEFAULT)
  assert.doesNotThrow(() => writeSubtitleSize(storage, 120))
  assert.doesNotThrow(() => writeSubtitleSize(null, 120))
  assert.equal(readSubtitleSize(null), SUBTITLE_SIZE_DEFAULT)
})
