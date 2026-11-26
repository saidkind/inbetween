import assert from 'node:assert/strict'
import test from 'node:test'
import { formatChatTime } from './chatTime.js'

test('today shows the clock, older days show the date too', () => {
  const now = new Date(2026, 10, 26, 21, 30)
  assert.equal(formatChatTime(new Date(2026, 10, 26, 9, 5).toISOString(), now), '09:05')
  assert.equal(formatChatTime(new Date(2026, 10, 25, 23, 59).toISOString(), now), '11/25 23:59')
  assert.equal(formatChatTime(new Date(2026, 0, 2, 7, 0).toISOString(), now), '1/2 07:00')
})

test('an unusable timestamp renders nothing instead of Invalid Date', () => {
  assert.equal(formatChatTime(''), '')
  assert.equal(formatChatTime('not a date'), '')
  assert.equal(formatChatTime(undefined), '')
})
