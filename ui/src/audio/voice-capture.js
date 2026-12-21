const outputRate = 16000
// 100 ms frames: the page measures loudness per frame to find pauses.
const frameSamples = outputRate / 10

class VoiceCapture extends AudioWorkletProcessor {
  constructor() {
    super()
    this.frame = new DataView(new ArrayBuffer(frameSamples * 2))
    this.length = 0
    this.weight = 0
    this.sum = 0
  }

  sendFrame() {
    const buffer = this.frame.buffer
    this.port.postMessage(buffer, [buffer])
    this.frame = new DataView(new ArrayBuffer(frameSamples * 2))
    this.length = 0
  }

  process(inputs) {
    const samples = inputs[0]?.[0]
    if (!samples) return true

    // Average each output sample's share of the input, including at 44.1 kHz.
    for (const sample of samples) {
      let remaining = outputRate
      while (remaining > 0) {
        const weight = Math.min(remaining, sampleRate - this.weight)
        this.sum += sample * weight
        this.weight += weight
        remaining -= weight

        if (this.weight === sampleRate) {
          const value = Math.max(-1, Math.min(1, this.sum / sampleRate))
          this.frame.setInt16(this.length * 2, value * (value < 0 ? 32768 : 32767), true)
          this.length++
          this.sum = 0
          this.weight = 0
          if (this.length === frameSamples) this.sendFrame()
        }
      }
    }

    return true
  }
}

registerProcessor('voice-capture', VoiceCapture)
