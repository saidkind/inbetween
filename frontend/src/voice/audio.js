export function createMeter(ctx) {
  const node = ctx.createAnalyser()
  node.fftSize = 2048
  return { node, samples: new Float32Array(node.fftSize), lastSound: -Infinity }
}

export function speaking(meter, enabled, now) {
  if (!meter) return false
  if (!enabled) {
    meter.lastSound = -Infinity
    return false
  }
  meter.node.getFloatTimeDomainData(meter.samples)
  let energy = 0
  for (const sample of meter.samples) energy += sample * sample
  // Roughly -38 dBFS, with a short hold between syllables.
  if (energy / meter.samples.length > 0.0125 ** 2) meter.lastSound = now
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
