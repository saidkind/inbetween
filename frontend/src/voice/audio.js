// Roughly -42 dBFS: above ordinary room tone, below normal speech. The old
// -38 dBFS bar left quiet microphones showing nothing at all.
const SPEAK_LEVEL = 0.008
// A microphone that never reaches this level for a few seconds is not
// delivering audio, whatever the reason.
export const DEAD_LEVEL = 0.002

export function createMeter(ctx) {
  const node = ctx.createAnalyser()
  node.fftSize = 2048
  return { node, samples: new Float32Array(node.fftSize), lastSound: -Infinity, level: 0 }
}

function measure(meter) {
  meter.node.getFloatTimeDomainData(meter.samples)
  let energy = 0
  for (const sample of meter.samples) energy += sample * sample
  return Math.sqrt(energy / meter.samples.length)
}

export function speaking(meter, enabled, now) {
  if (!meter) return false
  if (!enabled) {
    meter.lastSound = -Infinity
    meter.level = 0
    return false
  }
  meter.level = measure(meter)
  // Keep a short hold between syllables so the label does not flicker.
  if (meter.level > SPEAK_LEVEL) meter.lastSound = now
  return now - meter.lastSound < 280
}

export function playFrame(session, data) {
  const ctx = session.context
  if (!session.peerMeter || ctx.state !== 'running' || data.byteLength !== 640) return
  const now = ctx.currentTime
  // Leave a small jitter buffer, and discard late bursts instead of building up delay.
  if (session.nextPlay > now + 0.18) return
  const pcm = new Int16Array(data)
  const buffer = ctx.createBuffer(1, pcm.length, 16000)
  const samples = buffer.getChannelData(0)
  for (let i = 0; i < pcm.length; i++) samples[i] = pcm[i] / 32768
  const output = ctx.createBufferSource()
  output.buffer = buffer
  output.connect(session.peerMeter.node)
  const start = session.nextPlay > now ? session.nextPlay : now + 0.06
  output.start(start)
  session.nextPlay = start + buffer.duration
}
