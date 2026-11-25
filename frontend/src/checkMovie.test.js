import assert from 'node:assert/strict'
import test from 'node:test'
import { checkMovie } from './checkMovie.js'

const header = [0x1a, 0x45, 0xdf, 0xa3, 0x80]
const segment = [0x18, 0x53, 0x80, 0x67, 0xff]
const movie = bytes => new File([Uint8Array.from(bytes)], 'example.MKV')

test('identifies an unwritten header or a hole at a Segment child boundary', async () => {
  assert.match(await checkMovie(movie(new Array(24).fill(0))), /下载/)
  assert.match(await checkMovie(movie([...header, ...segment, ...new Array(12).fill(0)])), /下载/)
})

test('skips valid zero padding and leaves open-ended clusters to the demuxer', async () => {
  const padding = [0xec, 0x90, ...new Array(16).fill(0)]
  const cluster = [0x1f, 0x43, 0xb6, 0x75, 0xff]
  assert.equal(await checkMovie(movie([...header, ...segment, ...padding, ...cluster])), '')
})
