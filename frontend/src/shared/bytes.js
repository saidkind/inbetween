// Byte counts in this app are binary multiples: 1 GiB is 1024 ** 3 bytes.
const UNITS = [
  ['TiB', 1024 ** 4],
  ['GiB', 1024 ** 3],
  ['MiB', 1024 ** 2],
  ['KiB', 1024],
]

export function formatBytes(bytes) {
  const value = Number(bytes)
  if (!Number.isFinite(value) || value <= 0) return '0 B'
  for (const [unit, size] of UNITS) {
    if (value >= size) {
      const scaled = value / size
      return (Number.isInteger(scaled) ? scaled : Number(scaled.toFixed(1))) + ' ' + unit
    }
  }
  return Math.round(value) + ' B'
}

export function bytesToGiB(bytes) {
  return Number(bytes) / 1024 ** 3
}

export function gibToBytes(gib) {
  return Math.round(Number(gib) * 1024 ** 3)
}
