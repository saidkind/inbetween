import test from 'node:test'
import assert from 'node:assert/strict'
import { movieTransport } from './movieTransport.js'

const base = '/api/movies/test'
const origin = 'https://direct.example'
const grant = { origin, ticket: 'test-lease', expires: Date.now() / 1000 + 3600 }
const probe = () => new Response(Uint8Array.of(0), { status: 206, headers: { 'Content-Range': 'bytes 0-0/900' } })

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
    requests.push(url.split('?')[0])
    if (url.endsWith('/direct')) return Response.json(grant)
    if (!url.startsWith(origin)) return new Response('complete')
    assert.equal(options.credentials, 'omit')
    if (options.headers?.Range) return probe()
    return new Response(new ReadableStream({
      start(controller) {
        controller.enqueue(Uint8Array.of(1))
        options.signal.addEventListener('abort', () => controller.error(new Error('connection lost')))
        realTimer(() => expireStall(), 0)
      },
    }))
  })
  const transport = movieTransport(base, signal, route => routes.push(route))
  await transport.connect()
  for (const name of ['seg00012', 'seg00013']) {
    assert.equal(await (await transport.fragment('/stream/' + name + '.m4s', signal)).text(), 'complete')
  }
  assert.deepEqual(routes, ['checking', 'direct', 'fallback'])
  assert.deepEqual(requests, [base + '/direct', origin + base + '/video', origin + base + '/stream/seg00012.m4s',
    base + '/stream/seg00012.m4s', base + '/stream/seg00013.m4s'])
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
