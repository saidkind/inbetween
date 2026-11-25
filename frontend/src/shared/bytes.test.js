import assert from 'node:assert/strict'
import test from 'node:test'
import { bytesToGiB, formatBytes, gibToBytes } from './bytes.js'

test('byte counts render in binary units without trailing zeros', () => {
  assert.equal(formatBytes(8 * 1024 ** 3), '8 GiB')
  assert.equal(formatBytes(1024 ** 3), '1 GiB')
  assert.equal(formatBytes(1.5 * 1024 ** 3), '1.5 GiB')
  assert.equal(formatBytes(512 * 1024 ** 2), '512 MiB')
  assert.equal(formatBytes(16 * 1024 ** 2), '16 MiB')
  assert.equal(formatBytes(1024), '1 KiB')
  assert.equal(formatBytes(700), '700 B')
  assert.equal(formatBytes(2 * 1024 ** 4), '2 TiB')
})

test('unusable byte counts degrade instead of printing NaN', () => {
  for (const value of [0, -1, NaN, undefined, null, 'big']) {
    assert.equal(formatBytes(value), '0 B')
  }
})

test('GiB conversions round-trip for the values the form accepts', () => {
  for (const gib of [1, 2, 8, 100]) {
    assert.equal(bytesToGiB(gibToBytes(gib)), gib)
    assert.equal(formatBytes(gibToBytes(gib)), gib + ' GiB')
  }
  assert.equal(gibToBytes(1.5), 1.5 * 1024 ** 3)
})
