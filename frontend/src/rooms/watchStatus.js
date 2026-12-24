import { bufferedAhead, bufferedRanges } from './playbackBuffer.js'

// Measure successful media ranges only. Ordinary browser playback does not
// expose reliable byte counts and gets no synthetic speed estimate.
export function transferMeter() {
  let samples = []
  return {
    add(bytes, start, end) {
      samples.push({ bytes, start, end })
      samples = samples.filter(item => end - item.end < 5000).slice(-64)
    },
    speed(now) {
      const recent = samples.filter(item => now - item.end < 5000)
      const ms = recent.reduce((n, r) => n + r.end - r.start, 0)
      const bytes = recent.reduce((n, r) => n + r.bytes, 0)
      return ms > 0 ? Math.round(1000 * bytes / ms) : null
    },
  }
}

export function readWatchStatus(video, { playing, blocked, error, route, stream, speed, holding }) {
  const duration = Number.isFinite(video.duration) ? video.duration : 0
  const position = Math.min(duration, video.currentTime)
  const ahead = bufferedAhead(bufferedRanges(video.buffered), position, duration)
  let state
  if (error || video.error) state = 'error'
  else if (blocked) state = 'blocked'
  else if (video.ended) state = 'ended'
  else if (!duration || video.seeking || video.readyState < 1) state = 'loading'
  else if (playing && !video.paused && video.readyState < 3) state = 'buffering'
  else if (video.readyState < 3 || (playing && video.paused && !holding)) state = 'loading'
  else if (holding) state = 'aligning'
  else state = video.paused ? 'paused' : 'playing'
  return { position, duration, ahead, rate: video.playbackRate, speed, route, stream, state }
}

export function progressGap(people) {
  if (people.length < 2 || people.some(p => !p.state || ['error', 'loading', 'blocked'].includes(p.state))) return null
  const times = people.map(p => p.position)
  return Math.max(...times) - Math.min(...times)
}

export function speedLabel(bytes) {
  if (!Number.isFinite(bytes)) return '—'
  return bytes >= 1000000 ? (bytes / 1000000).toFixed(1) + ' MB/s' : Math.round(bytes / 1000) + ' KB/s'
}
