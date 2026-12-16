import captureURL from '../audio/voice-capture.js?url&no-inline'
import { API_BASE, handleResponse } from './api'

interface VoiceStatus {
  configured: boolean
  maxRecordingSeconds: number
}

type VoiceMessage =
  | { type: 'ready' }
  | { type: 'transcript' | 'reply' | 'error'; text: string }

interface VoiceCallbacks {
  onRecording: () => void
  onProcessing: () => void
  onTranscript: (text: string) => void
  onReply: (text: string, audio: ArrayBuffer) => void
  onError: (message: string) => void
}

export const voiceApi = {
  status: async () => handleResponse<VoiceStatus>(await fetch(`${API_BASE}/voice/status`)),
}

export function startVoiceTurn(callbacks: VoiceCallbacks, maxRecordingSeconds: number) {
  let socket: WebSocket | undefined
  let context: AudioContext | undefined
  let stream: MediaStream | undefined
  let capture: AudioWorkletNode | undefined
  let source: MediaStreamAudioSourceNode | undefined
  let mutedOutput: GainNode | undefined
  let recordingTimeout: number | undefined
  let turnTimeout: number | undefined
  let finished = false
  let recording = false
  let reply = ''
  let bytesSent = 0
  const byteLimit = maxRecordingSeconds * 16000 * 2

  const releaseMicrophone = () => {
    window.clearTimeout(recordingTimeout)
    stream?.getTracks().forEach((track) => track.stop())
    source?.disconnect()
    capture?.disconnect()
    capture?.port.close()
    mutedOutput?.disconnect()
    if (context && context.state !== 'closed') void context.close().catch(() => {})
  }

  const cancel = () => {
    if (finished) return
    finished = true
    window.clearTimeout(turnTimeout)
    releaseMicrophone()
    socket?.close()
  }

  const fail = (message: string) => {
    if (finished) return
    cancel()
    callbacks.onError(message)
  }

  const stop = () => {
    if (!recording || finished) return
    recording = false
    window.clearTimeout(recordingTimeout)
    callbacks.onProcessing()
    capture?.port.postMessage('flush')
  }

  const connectMicrophone = async () => {
    if (!navigator.mediaDevices?.getUserMedia || !window.AudioContext) {
      throw new Error('Microphone access requires a supported browser on localhost or HTTPS.')
    }
    context = new AudioContext()
    if (!context.audioWorklet) throw new Error('This browser cannot stream microphone audio.')

    stream = await navigator.mediaDevices.getUserMedia({
      audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true },
    })
    if (finished) {
      stream.getTracks().forEach((track) => track.stop())
      return
    }
    await context.resume()
    await context.audioWorklet.addModule(captureURL)
    if (finished) return

    source = context.createMediaStreamSource(stream)
    capture = new AudioWorkletNode(context, 'voice-capture', {
      channelCount: 1,
      channelCountMode: 'explicit',
      outputChannelCount: [1],
    })
    mutedOutput = context.createGain()
    mutedOutput.gain.value = 0
    capture.connect(mutedOutput).connect(context.destination)

    const endpoint = new URL(`${API_BASE}/voice/turn`, window.location.href)
    endpoint.protocol = endpoint.protocol === 'https:' ? 'wss:' : 'ws:'
    socket = new WebSocket(endpoint)
    socket.binaryType = 'arraybuffer'

    capture.port.onmessage = ({ data }: MessageEvent<ArrayBuffer | 'flushed'>) => {
      if (finished || socket?.readyState !== WebSocket.OPEN) return
      if (data === 'flushed') {
        releaseMicrophone()
        socket.send('stop')
        return
      }
      if (socket.bufferedAmount > 256 * 1024) {
        fail('The connection is too slow to stream audio. Try again.')
        return
      }

      // Keep the final partial frame within the server's recording limit.
      const length = Math.min(data.byteLength, byteLimit - bytesSent)
      if (length > 0) {
        socket.send(length === data.byteLength ? data : data.slice(0, length))
        bytesSent += length
      }
      if (bytesSent >= byteLimit) stop()
    }

    socket.onmessage = ({ data }: MessageEvent<string | ArrayBuffer>) => {
      if (finished) return
      if (typeof data !== 'string') {
        if (!reply || data.byteLength === 0) {
          fail('The voice server returned an incomplete reply.')
          return
        }
        cancel()
        callbacks.onReply(reply, data)
        return
      }

      const message = JSON.parse(data) as VoiceMessage
      switch (message.type) {
        case 'ready':
          if (!source || !capture) return
          recording = true
          source.connect(capture)
          recordingTimeout = window.setTimeout(stop, maxRecordingSeconds * 1000)
          callbacks.onRecording()
          break
        case 'transcript':
          callbacks.onTranscript(message.text)
          break
        case 'reply':
          reply = message.text
          break
        case 'error':
          fail(message.text)
          break
      }
    }
    socket.onclose = () => fail('The voice connection closed before the reply. Try again.')
    socket.onerror = () => fail('Could not connect to the voice server. Check that it is running.')
    turnTimeout = window.setTimeout(() => fail('The voice turn timed out. Try again.'), 55_000)
  }

  void connectMicrophone().catch((error: unknown) => {
    if (error instanceof DOMException && error.name === 'NotAllowedError') {
      fail('Microphone access was denied. Allow it in your browser and try again.')
    } else if (error instanceof DOMException && error.name === 'NotFoundError') {
      fail('No microphone was found.')
    } else {
      fail(error instanceof Error ? error.message : 'Could not start the microphone.')
    }
  })

  return { stop, cancel }
}
