// The input uses the device's sample rate. Send mono PCM at 16 kHz in 20 ms frames.
class VoiceCapture extends AudioWorkletProcessor {
  constructor() {
    super()
    this.frame = new Int16Array(320)
    this.active = false
    this.port.onmessage = ({ data }) => {
      this.active = data
      this.index = 0
      this.phase = 0
      this.sum = 0
      this.count = 0
    }
  }

  process(inputs) {
    const input = inputs[0]?.[0]
    if (!this.active || !input) return true
    for (const sample of input) {
      this.sum += sample
      this.count++
      this.phase += 16000
      if (this.phase < sampleRate) continue
      const average = Math.max(-1, Math.min(1, this.sum / this.count))
      this.count = 0
      this.sum = 0
      while (this.phase >= sampleRate) {
        this.phase -= sampleRate
        this.frame[this.index++] = Math.round(average * 32767)
        if (this.index === this.frame.length) {
          this.port.postMessage(this.frame.buffer, [this.frame.buffer])
          this.frame = new Int16Array(320)
          this.index = 0
        }
      }
    }
    return true
  }
}

registerProcessor('voice-capture', VoiceCapture)
