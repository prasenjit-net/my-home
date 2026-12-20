import captureURL from '../audio/voice-capture.js?url&no-inline'
import { API_BASE, handleResponse, openAPIWebSocket } from './api'

export interface VoiceStatus {
  configured: boolean
  error?: string
  maxUtteranceSeconds: number
  silenceMilliseconds: number
  idleSeconds: number
}

export type ConversationState = 'connecting' | 'listening' | 'hearing' | 'thinking' | 'speaking'

type ServerEvent =
  | { type: 'ready' | 'ignored' }
  | { type: 'transcript' | 'heard' | 'reply' | 'error' | 'closed'; text: string }

export interface ConversationCallbacks {
  onState: (state: ConversationState) => void
  /** Microphone loudness from 0 to 1, about ten times a second. */
  onLevel: (level: number) => void
  onTranscript: (text: string) => void
  onHeard: (text: string) => void
  onReply: (text: string) => void
  /** A turn failed; the conversation goes on listening. */
  onNotice: (message: string) => void
  /** The conversation is over: by the server, an error, or the user. */
  onClosed: (message?: string) => void
}

export const voiceApi = {
  status: async () => handleResponse<VoiceStatus>(await fetch(`${API_BASE}/voice/status`)),
}

// Each frame from the capture worklet is 100 ms of 16 kHz, 16-bit audio.
const frameMilliseconds = 100
const preRollFrames = 4 // keep the start of the first word
const startFrames = 2 // loud frames in a row that count as speech
const minimumSpeechFrames = 4 // shorter sounds are dropped as noise
const resumeDelay = 300 // let the reply's echo fade before listening

function loudness(frame: ArrayBuffer) {
  const samples = new Int16Array(frame)
  let sum = 0
  for (const sample of samples) sum += sample * sample
  return samples.length ? Math.sqrt(sum / samples.length) / 32768 : 0
}

/**
 * Opens a hands-free conversation with the agent session `sessionID`. The
 * browser decides when the user starts and stops speaking: an utterance ends
 * after `silenceMilliseconds` of quiet and is then sent to the agent.
 */
export function startConversation(sessionID: string, status: VoiceStatus, callbacks: ConversationCallbacks) {
  let state: ConversationState = 'connecting'
  let socket: WebSocket | undefined
  let context: AudioContext | undefined
  let stream: MediaStream | undefined
  let capture: AudioWorkletNode | undefined
  let source: MediaStreamAudioSourceNode | undefined
  let mutedOutput: GainNode | undefined
  let playback: AudioBufferSourceNode | undefined
  let resumeTimer: number | undefined
  let finished = false
  let awaitingReply = false

  let preRoll: ArrayBuffer[] = []
  let noiseFloor = 0.004
  let loudRun = 0
  let quietRun = 0
  let speechFrames = 0
  let utteranceBytes = 0
  const silenceFrames = Math.ceil(status.silenceMilliseconds / frameMilliseconds)
  const byteLimit = status.maxUtteranceSeconds * 16000 * 2

  const setState = (next: ConversationState) => {
    state = next
    callbacks.onState(next)
  }

  const stopPlayback = () => {
    window.clearTimeout(resumeTimer)
    if (!playback) return
    playback.onended = null
    try { playback.stop() } catch { /* already stopped */ }
    playback.disconnect()
    playback = undefined
  }

  const listen = () => {
    if (finished) return
    preRoll = []
    loudRun = 0
    setState('listening')
  }

  const close = (message?: string) => {
    if (finished) return
    finished = true
    stopPlayback()
    stream?.getTracks().forEach((track) => track.stop())
    source?.disconnect()
    capture?.disconnect()
    capture?.port.close()
    mutedOutput?.disconnect()
    if (context && context.state !== 'closed') void context.close().catch(() => {})
    if (socket) {
      socket.onclose = null
      socket.close()
    }
    callbacks.onClosed(message)
  }

  const send = (data: string | ArrayBuffer) => {
    if (socket?.readyState !== WebSocket.OPEN) return
    if (socket.bufferedAmount > 256 * 1024) {
      close('The connection is too slow to stream audio. Start the conversation again.')
      return
    }
    socket.send(data)
  }

  const endUtterance = () => {
    if (speechFrames < minimumSpeechFrames) {
      send('cancel') // a cough or a door, not words
      listen()
      return
    }
    send('end')
    awaitingReply = true
    setState('thinking')
  }

  const onFrame = (frame: ArrayBuffer) => {
    const level = loudness(frame)
    callbacks.onLevel(Math.min(1, level / 0.12))

    if (state === 'listening') {
      preRoll.push(frame)
      if (preRoll.length > preRollFrames) preRoll.shift()
      if (level > Math.max(0.02, noiseFloor * 3.5)) {
        loudRun++
      } else {
        loudRun = 0
        noiseFloor = noiseFloor * 0.95 + level * 0.05
      }
      if (loudRun < startFrames) return
      send('start')
      utteranceBytes = 0
      for (const buffered of preRoll) {
        send(buffered)
        utteranceBytes += buffered.byteLength
      }
      preRoll = []
      speechFrames = loudRun
      quietRun = 0
      callbacks.onTranscript('')
      setState('hearing')
      return
    }

    if (state !== 'hearing') return
    send(frame)
    utteranceBytes += frame.byteLength
    if (level > Math.max(0.012, noiseFloor * 2)) {
      speechFrames++
      quietRun = 0
    } else {
      quietRun++
    }
    if (quietRun >= silenceFrames || utteranceBytes >= byteLimit) endUtterance()
  }

  const play = async (audio: ArrayBuffer) => {
    if (!context) return
    try {
      const buffer = await context.decodeAudioData(audio)
      if (finished || state !== 'thinking') return
      playback = context.createBufferSource()
      playback.buffer = buffer
      playback.connect(context.destination)
      playback.onended = () => {
        playback?.disconnect()
        playback = undefined
        resumeTimer = window.setTimeout(listen, resumeDelay)
      }
      setState('speaking')
      playback.start()
    } catch {
      callbacks.onNotice('The reply audio could not be played.')
      listen()
    }
  }

  const onEvent = (event: ServerEvent) => {
    switch (event.type) {
      case 'ready':
        if (!source || !capture) return
        source.connect(capture)
        listen()
        break
      case 'transcript':
        if (state === 'hearing' || awaitingReply) callbacks.onTranscript(event.text)
        break
      case 'heard':
        if (awaitingReply) callbacks.onHeard(event.text)
        break
      case 'ignored':
        if (!awaitingReply) return
        awaitingReply = false
        listen()
        break
      case 'reply':
        if (awaitingReply) callbacks.onReply(event.text)
        break
      case 'error':
        callbacks.onNotice(event.text)
        if (state === 'hearing' || awaitingReply) {
          awaitingReply = false
          listen()
        }
        break
      case 'closed':
        close(event.text)
        break
    }
  }

  const connect = async () => {
    if (!navigator.mediaDevices?.getUserMedia || !window.AudioContext) {
      throw new Error('Microphone access requires a supported browser on localhost or HTTPS.')
    }
    context = new AudioContext()
    if (!context.audioWorklet) throw new Error('This browser cannot stream microphone audio.')
    stream = await navigator.mediaDevices.getUserMedia({
      audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true, autoGainControl: true },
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
    capture.port.onmessage = ({ data }: MessageEvent<ArrayBuffer>) => {
      if (!finished && data instanceof ArrayBuffer) onFrame(data)
    }

    socket = openAPIWebSocket(`/voice/conversation?session=${encodeURIComponent(sessionID)}`)
    socket.binaryType = 'arraybuffer'
    socket.onmessage = ({ data }: MessageEvent<string | ArrayBuffer>) => {
      if (finished) return
      if (typeof data !== 'string') {
        if (!awaitingReply) return // the answer was interrupted
        awaitingReply = false
        void play(data)
        return
      }
      onEvent(JSON.parse(data) as ServerEvent)
    }
    socket.onclose = () => close(state === 'connecting'
      ? 'Could not start the conversation. Check that the agent session is still open.'
      : 'The voice connection closed. Start the conversation again.')
  }

  void connect().catch((error: unknown) => {
    if (error instanceof DOMException && error.name === 'NotAllowedError') {
      close('Microphone access was denied. Allow it in your browser and try again.')
    } else if (error instanceof DOMException && error.name === 'NotFoundError') {
      close('No microphone was found.')
    } else {
      close(error instanceof Error ? error.message : 'Could not start the microphone.')
    }
  })

  return {
    /** Stop the answer being prepared or spoken, and listen again. */
    interrupt: () => {
      if (finished) return
      if (state === 'thinking' || awaitingReply) send('cancel')
      awaitingReply = false
      stopPlayback()
      listen()
    },
    end: () => close(),
  }
}
