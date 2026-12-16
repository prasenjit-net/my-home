import { useEffect, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { AudioLines, LoaderCircle, Mic, Square } from 'lucide-react'
import SectionHeader from '../components/SectionHeader'
import { startVoiceTurn, voiceApi } from '../services/voice'

type Phase = 'idle' | 'connecting' | 'recording' | 'processing'
const phaseLabels: Record<Phase, string> = {
  idle: 'Ready to record',
  connecting: 'Connecting microphone…',
  recording: 'Listening…',
  processing: 'Preparing reply…',
}

export default function VoicePage() {
  const status = useQuery({ queryKey: ['voice', 'status'], queryFn: voiceApi.status, retry: false })
  const [phase, setPhase] = useState<Phase>('idle')
  const [transcript, setTranscript] = useState('')
  const [reply, setReply] = useState('')
  const [audioURL, setAudioURL] = useState('')
  const [error, setError] = useState('')
  const activeTurn = useRef<ReturnType<typeof startVoiceTurn> | null>(null)
  const player = useRef<HTMLAudioElement>(null)

  useEffect(() => () => activeTurn.current?.cancel(), [])

  useEffect(() => {
    if (!audioURL) return
    // The controls stay visible if the browser requires a click to play.
    void player.current?.play().catch(() => {})
    return () => URL.revokeObjectURL(audioURL)
  }, [audioURL])

  const start = () => {
    if (!status.data?.configured || activeTurn.current) return
    player.current?.pause()
    setAudioURL('')
    setTranscript('')
    setReply('')
    setError('')
    setPhase('connecting')
    activeTurn.current = startVoiceTurn({
      onRecording: () => setPhase('recording'),
      onProcessing: () => setPhase('processing'),
      onTranscript: setTranscript,
      onReply: (text, audio) => {
        activeTurn.current = null
        setReply(text)
        setAudioURL(URL.createObjectURL(new Blob([audio], { type: 'audio/wav' })))
        setPhase('idle')
      },
      onError: (message) => {
        activeTurn.current = null
        setError(message)
        setPhase('idle')
      },
    }, status.data.maxRecordingSeconds)
  }

  const cancel = () => {
    activeTurn.current?.cancel()
    activeTurn.current = null
    setPhase('idle')
  }

  const busy = phase === 'connecting' || phase === 'processing'
  const settings = status.data
  const configured = settings?.configured
  const Icon = phase === 'recording' ? Square : busy ? LoaderCircle : Mic

  return (
    <div className="mx-auto max-w-5xl space-y-6 px-5 py-6 sm:px-8 sm:py-8">
      <SectionHeader title="Voice" description="Speak into your microphone and hear your words read back." />

      <div className="grid items-start gap-5 md:grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)]">
        <section aria-label="Microphone controls" className="rounded-2xl border border-gray-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900">
          <div className="flex h-12 w-12 items-center justify-center rounded-xl bg-primary-50 text-primary-700 dark:bg-primary-900/40 dark:text-primary-200">
            <AudioLines aria-hidden="true" className="h-6 w-6" />
          </div>
          <p role="status" className="mt-4 text-lg font-semibold">
            {status.isPending ? 'Checking voice setup…' : status.isError ? 'Voice server unavailable' : configured ? phaseLabels[phase] : 'Voice needs setup'}
          </p>
          {settings?.configured && (
            <p className="mt-1 text-sm text-gray-600 dark:text-slate-400">
              {phase === 'recording' ? 'Select Stop recording when you finish speaking.' : `Record up to ${settings.maxRecordingSeconds} seconds per turn.`}
            </p>
          )}

          {status.isError && (
            <button type="button" onClick={() => void status.refetch()} className="mt-4 text-sm font-semibold text-primary-700 underline dark:text-primary-200">
              Retry
            </button>
          )}
          {configured === false && (
            <p className="mt-2 text-sm text-gray-600 dark:text-slate-400">
              Set <code>GEMINI_API_KEY</code> in the server’s <code>.env</code> file and restart it.
            </p>
          )}

          <div className="mt-5 flex flex-wrap items-center gap-3">
            <button
              type="button"
              disabled={!configured || busy}
              onClick={phase === 'recording' ? () => activeTurn.current?.stop() : start}
              className={`inline-flex min-h-11 items-center gap-2 rounded-xl px-4 text-sm font-semibold text-white focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-600 disabled:cursor-not-allowed disabled:opacity-50 ${phase === 'recording' ? 'bg-red-700 hover:bg-red-800' : 'bg-primary-700 hover:bg-primary-800'}`}
            >
              <Icon aria-hidden="true" className={`h-4 w-4 ${busy ? 'animate-spin' : ''}`} />
              {phase === 'recording' ? 'Stop recording' : 'Start recording'}
            </button>
            {phase !== 'idle' && (
              <button type="button" onClick={cancel} className="min-h-11 rounded-lg px-2 text-sm font-semibold text-gray-600 hover:text-gray-900 dark:text-slate-300 dark:hover:text-white">
                Cancel
              </button>
            )}
          </div>
          {error && <p role="alert" className="mt-4 text-sm text-red-700 dark:text-red-300">{error}</p>}
        </section>

        <section aria-label="Voice exchange" className="divide-y divide-gray-200 rounded-2xl border border-gray-200 bg-white shadow-sm dark:divide-slate-800 dark:border-slate-800 dark:bg-slate-900">
          <div className="p-6">
            <h2 className="text-sm font-semibold">Transcript</h2>
            <p className="mt-2 min-h-6 break-words text-sm leading-relaxed text-gray-600 dark:text-slate-300">
              {transcript || 'Your words will appear here.'}
            </p>
          </div>
          <div className="p-6">
            <h2 className="text-sm font-semibold">Spoken reply</h2>
            <p aria-live="polite" className="mt-2 min-h-6 text-sm leading-relaxed text-gray-600 dark:text-slate-300">
              {reply || 'Your transcript will be read back after recording.'}
            </p>
            {audioURL && <audio ref={player} src={audioURL} controls aria-label="Play the spoken transcript" className="mt-3 w-full" />}
          </div>
        </section>
      </div>
    </div>
  )
}
