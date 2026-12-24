import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { createPreviewLoader, previewPosition } from './seekPreview.js'

test('edge clamping keeps the image inside without moving the selected timestamp', () => {
  const rail = { left: 40, right: 260, width: 220 }
  const screen = { left: 10, right: 290, width: 280 }
  const left = previewPosition(34, rail, screen, 7200)
  const right = previewPosition(266, rail, screen, 7200)
  assert.equal(left.time, 0)
  assert.equal(right.time, 7200)
  assert.equal(rail.left + left.shift - left.width / 2, screen.left + 8)
  assert.equal(rail.right + right.shift + right.width / 2, screen.right - 8)
  assert.equal(previewPosition(150, rail, screen, 7200).time, 3600)
})

const jpeg = text => new Response(text, { headers: { 'Content-Type': 'image/jpeg' } })

test('scrubbing coalesces requests, refines after settling and reuses the exact preview', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const requests = [], pictures = []
  t.mock.method(globalThis, 'fetch', async url => {
    requests.push(url)
    return jpeg(url)
  })
  const loader = createPreviewLoader('/movie', data => pictures.push(data))
  for (let ms = 0; ms <= 100; ms++) loader.move(ms)
  t.mock.timers.tick(1)
  await setImmediate()
  assert.deepEqual(requests, ['/movie/preview?ms=100&quick=1'])
  t.mock.timers.tick(160)
  await setImmediate()
  assert.deepEqual(requests, ['/movie/preview?ms=100&quick=1', '/movie/preview?ms=100'])
  assert.equal(await pictures.at(-1).text(), requests[1])
  loader.stop()
  loader.move(100)
  assert.equal(pictures.length, 3)
  assert.equal(pictures.at(-1), pictures[1])
  assert.equal(requests.length, 2)
  loader.stop()
})

test('leaving or seeking elsewhere prevents late frames from replacing the preview', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const requests = [], pictures = []
  t.mock.method(globalThis, 'fetch', (url, { signal }) => new Promise(resolve => {
    requests.push({ url, signal, resolve })
  }))
  const loader = createPreviewLoader('/movie', data => pictures.push(data))
  loader.move(10)
  t.mock.timers.tick(160)
  assert.equal(requests.length, 2)
  loader.move(25000)
  assert.ok(requests[1].signal.aborted)
  t.mock.timers.tick(160)
  requests[2].resolve(jpeg('current'))
  await setImmediate()
  requests[0].resolve(jpeg('late keyframe'))
  requests[1].resolve(jpeg('previous position'))
  await setImmediate()
  assert.equal(pictures.length, 1)
  assert.equal(await pictures[0].text(), 'current')
  loader.move(48000)
  t.mock.timers.tick(160)
  loader.stop()
  for (const request of requests.slice(3)) {
    assert.ok(request.signal.aborted)
    request.resolve(jpeg('after leaving'))
  }
  await setImmediate()
  assert.equal(pictures.length, 1)
})
