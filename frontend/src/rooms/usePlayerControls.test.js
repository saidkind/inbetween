import assert from 'node:assert/strict'
import test from 'node:test'
import { createRenderer, ref } from 'vue'
import { usePlayerControls } from './usePlayerControls.js'

function controls(t) {
  const calls = []
  const props = {
    player: ref({ currentTime: 4 }), playing: ref(false), connected: ref(true),
    duration: ref(33), mediaError: ref(''), track: ref({ id: 'sub' }),
    showSubtitles: ref(true), pipBody: ref(null),
    toggleRecent: () => calls.push('recent'),
    toggle: () => calls.push('toggle'), fullScreen: () => calls.push('fullscreen'),
    seek: time => calls.push(['seek', time]), command: (...args) => calls.push(args), controlsActivity() {},
  }
  let controls
  const renderer = createRenderer({ createComment: () => ({}), insert() {}, remove() {} })
  const app = renderer.createApp({
    setup() {
      controls = usePlayerControls(props)
      return () => null
    },
  })
  app.mount({})
  t.after(() => app.unmount())
  function key(key, options = {}) {
    let handled = false
    controls.shortcut({ key, preventDefault: () => { handled = true }, ...options })
    return handled
  }
  return { calls, props, controls, key }
}

test('player keys distinguish room commands from local settings and clamp seeks', t => {
  const { calls, props, controls: c, key } = controls(t)
  key(' ')
  key('ArrowLeft')
  key('ArrowRight')
  key('ArrowRight', { shiftKey: true })
  key('[')
  key(']')
  key('c')
  key('d')
  key('i')
  key('m')
  assert.equal(c.muted.value, true)
  assert.equal(props.showSubtitles.value, false)
  assert.equal(c.showDanmaku.value, false)
  assert.equal(c.infoOpen.value, true)
  assert.deepEqual(calls, ['toggle', ['seek', 0], ['seek', 9], ['seek', 33], ['shift', -0.5], ['shift', 0.5]])
})

test('R toggles a local snapshot without posting playback or subtitle commands', t => {
  const { calls, key } = controls(t)
  assert.equal(key('r'), true)
  assert.equal(key('r', { repeat: true }), false)
  assert.equal(key('R'), true)
  assert.deepEqual(calls, ['recent', 'recent'])
})

test('typing, slider focus, shortcuts and composition do not operate the player', t => {
  const { calls, key } = controls(t)
  for (const options of [{ ctrlKey: true }, { altKey: true }, { metaKey: true }, { isComposing: true },
    { target: { isContentEditable: true } }, { target: { closest: s => s.includes('input') } }, { defaultPrevented: true }]) {
    for (const k of [' ', 'ArrowLeft', 'f', 'm', 'r', ']']) assert.equal(key(k, options), false)
  }
  assert.equal(key(' ', { target: { closest: s => s.includes('button') } }), false)
  assert.equal(key('f', { repeat: true }), false)
  assert.deepEqual(calls, [])
})

test('wheel and arrows adjust the local film in 5% steps, with a restorable mute', t => {
  const { controls: c, key, calls } = controls(t)
  c.setVolume(50)
  key('ArrowUp')
  assert.equal(c.volume.value, 55)
  key('ArrowDown')
  assert.equal(c.volume.value, 50)
  const wheel = { target: { closest: () => false }, deltaY: 100, deltaX: 0, timeStamp: 1, preventDefault() {} }
  c.wheel({ ...wheel, ctrlKey: true })
  assert.equal(c.volume.value, 50)
  c.wheel(wheel)
  assert.equal(c.volume.value, 45)
  c.setVolume(0)
  assert.equal(c.muted.value, true)
  key('m')
  assert.equal(c.muted.value, false)
  assert.equal(c.volume.value, 45)
  assert.deepEqual(calls, [])
})

test('double click enters fullscreen without a delayed pause or play', t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const { calls, controls: c } = controls(t)
  c.pictureClick({ detail: 1 })
  t.mock.timers.tick(100)
  c.pictureClick({ detail: 2 })
  c.doubleClick()
  t.mock.timers.tick(600)
  assert.deepEqual(calls, ['fullscreen'])
  c.pictureClick({ detail: 1 })
  t.mock.timers.tick(600)
  assert.deepEqual(calls, ['fullscreen', 'toggle'])
})
