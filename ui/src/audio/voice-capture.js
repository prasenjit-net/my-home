const outputRate = 16000
const frameSamples = outputRate / 10

class VoiceCapture extends AudioWorkletProcessor {
  constructor() {
    super()
    this.frame = new DataView(new ArrayBuffer(frameSamples * 2))
    this.length = 0
    this.weight = 0
    this.sum = 0
    this.stopped = false

    this.port.onmessage = ({ data }) => {
      if (data === 'flush') {
        this.stopped = true
        this.sendFrame()
        this.port.postMessage('flushed')
      }
    }
  }

  sendFrame() {
    if (this.length === 0) return
    const buffer = this.length === frameSamples
      ? this.frame.buffer
      : this.frame.buffer.slice(0, this.length * 2)
    this.port.postMessage(buffer, [buffer])
    this.frame = new DataView(new ArrayBuffer(frameSamples * 2))
    this.length = 0
  }

  process(inputs) {
    const samples = inputs[0]?.[0]
    if (this.stopped || !samples) return true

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
