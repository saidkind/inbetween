export function clock(t) {
  const n = Math.floor(Number.isFinite(t) ? Math.max(0, t) : 0)
  const mmss = [Math.floor(n % 3600 / 60), n % 60].map(v => String(v).padStart(2, '0')).join(':')
  return n >= 3600 ? Math.floor(n / 3600) + ':' + mmss : mmss
}
