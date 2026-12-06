import assert from 'node:assert/strict'
import test from 'node:test'
import { withScriptResolution } from './assResolution.js'

const body = '\n[V4+ Styles]\nStyle: Default,Arial,18\n\n[Events]\nDialogue: 0,0:00:01.00,0:00:03.00,Default,,0,0,0,,你好\n'

test('a script without PlayRes gets the classic 384x288 canvas', () => {
  const patched = withScriptResolution('[Script Info]\nScriptType: v4.00+' + body)
  assert.match(patched, /\[Script Info\]\nPlayResX: 384\nPlayResY: 288\nScriptType/)
  assert.match(patched, /Dialogue: 0,0:00:01\.00/)
})

test('a script that declares its resolution is left untouched', () => {
  const declared = '[Script Info]\nPlayResX: 1920\nPlayResY: 1038' + body
  assert.equal(withScriptResolution(declared), declared)
  const partial = '[Script Info]\nPlayResY: 288' + body
  assert.equal(withScriptResolution(partial), partial)
})

test('the header is matched regardless of case and spacing', () => {
  const patched = withScriptResolution('  [script info]  \nTitle: x' + body)
  assert.match(patched, /PlayResY: 288/)
})

test('unusable input is returned as-is', () => {
  assert.equal(withScriptResolution(''), '')
  assert.equal(withScriptResolution(undefined), undefined)
  assert.equal(withScriptResolution('no header here'), 'no header here')
})
