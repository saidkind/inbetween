import test from 'node:test'
import assert from 'node:assert/strict'
import { movieTransport } from './movieTransport.js'

const base = '/api/movies/test'
const origin = 'https://direct.example'
const grant = { origin, ticket: 'test-lease', expires: Date.now() / 1000 + 3600 }
const partial = (range, data) => new Response(data, { status: 206, headers: { 'Content-Range': 'bytes ' + range + '/900' } })
const probe = () => partial('0-0', Uint8Array.of(0))

test('direct and relayed requests both use the room audio track', async t => {
  const fetch = t.mock.method(globalThis, 'fetch', async url => url.endsWith('/direct') ? Response.json(grant) : probe())
  const transport = movieTransport(base, new AbortController().signal, () => {}, 'test', 3)
  await transport.connect()
  assert.match(fetch.mock.calls[1].arguments[0], /&audio=3$/)
  assert.equal(transport.videoURL(), origin + base + '/video?ticket=test-lease&view=test&audio=3')
  transport.relay()
  assert.equal(transport.videoURL(), base + '/video?view=test&audio=3')
})

test('a stalled fragment body is retried on the room origin and later fragments stay there', async t => {
  const signal = new AbortController().signal
  const routes = [], requests = []
  let expireStall
  const realTimer = setTimeout
  t.mock.method(globalThis, 'setTimeout', (fn, ms, ...args) => {
    if (ms === 6500) expireStall = fn
    return realTimer(fn, ms, ...args)
  })
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    requests.push([url.split('?')[0], options.headers?.Range])
    if (url.endsWith('/direct')) return Response.json(grant)
    if (!url.startsWith(origin)) return partial(options.headers.Range.slice(6), 'complete')
    assert.equal(options.credentials, 'omit')
    if (options.headers?.Range === 'bytes=0-0') return probe()
    return partial('8-15', new ReadableStream({
      start(controller) {
        controller.enqueue(Uint8Array.of(1))
        options.signal.addEventListener('abort', () => controller.error(new Error('connection lost')))
        realTimer(() => expireStall(), 0)
      },
    }))
  })
  const transport = movieTransport(base, signal, route => routes.push(route))
  await transport.connect()
  for (const offset of [8, 16]) {
    assert.equal(await (await transport.fragment({ offset, size: 8 }, 900, signal)).text(), 'complete')
  }
  assert.deepEqual(routes, ['checking', 'direct', 'fallback'])
  assert.deepEqual(requests, [
    [base + '/direct', undefined], [origin + base + '/video', 'bytes=0-0'],
    [origin + base + '/video', 'bytes=8-15'], [base + '/video', 'bytes=8-15'], [base + '/video', 'bytes=16-23'],
  ])
})

test('whole-file, replayed, truncated and oversized responses never reach the append queue', async t => {
  const signal = new AbortController().signal
  const transport = movieTransport(base, signal, () => {})
  const bad = [new Response('whole file'), partial('0-7', 'previous'), partial('8-15', 'short'), partial('8-15', 'oversized')]
  t.mock.method(globalThis, 'fetch', async () => bad.shift())
  while (bad.length) await assert.rejects(transport.fragment({ offset: 8, size: 8 }, 900, signal), /movie range/)
})

test('a rejected certificate or an invalid range response uses the original video URL', async t => {
  for (const result of [() => { throw new TypeError('certificate rejected') }, () => new Response('wrong origin')]) {
    const routes = []
    const fetch = t.mock.method(globalThis, 'fetch', async url => url.endsWith('/direct') ? Response.json(grant) : result())
    const transport = movieTransport(base, new AbortController().signal, route => routes.push(route))
    await transport.connect()
    assert.equal(transport.videoURL(), base + '/video')
    assert.deepEqual(routes, ['checking', 'fallback'])
    fetch.mock.restore()
  }
})
