import { AudioLines, Hand, LoaderCircle, Mic, MicOff, PhoneOff, Volume2 } from 'lucide-react'
import type { VoiceStatus } from '../services/voice'
import type { useVoiceConversation, VoicePhase } from '../hooks/useVoiceConversation'

const phases: Record<VoicePhase, { label: string; hint: string }> = {
  off: { label: 'Voice conversation', hint: 'Start talking, then speak naturally. The agent answers out loud after you pause.' },
  connecting: { label: 'Connecting…', hint: 'Allow microphone access if your browser asks.' },
  listening: { label: 'Listening', hint: 'Go ahead. Pause when you finish and the agent will answer.' },
  hearing: { label: 'Hearing you…', hint: 'Pause when you finish speaking.' },
  thinking: { label: 'Thinking…', hint: 'Interrupt to ask something else.' },
  speaking: { label: 'Speaking', hint: 'Interrupt to stop the answer and speak again.' },
}

const orbTones: Record<VoicePhase, string> = {
  off: 'bg-gray-100 text-gray-600 dark:bg-slate-800 dark:text-slate-300',
  connecting: 'bg-gray-100 text-gray-600 dark:bg-slate-800 dark:text-slate-300',
  listening: 'bg-primary-50 text-primary-700 dark:bg-primary-900/40 dark:text-primary-200',
  hearing: 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-200',
  thinking: 'bg-amber-50 text-amber-700 dark:bg-amber-900/30 dark:text-amber-200',
  speaking: 'bg-primary-700 text-white',
}

const ringTones: Partial<Record<VoicePhase, string>> = {
  listening: 'bg-primary-100 dark:bg-primary-800/40',
  hearing: 'bg-emerald-200/70 dark:bg-emerald-700/40',
  speaking: 'animate-ping bg-primary-200/60 dark:bg-primary-700/40',
}

const primaryButton = 'inline-flex min-h-11 items-center gap-2 rounded-xl bg-primary-700 px-4 text-sm font-semibold text-white hover:bg-primary-800 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-600 disabled:cursor-not-allowed disabled:opacity-50'
const secondaryButton = 'inline-flex min-h-11 items-center gap-2 rounded-xl border border-gray-300 px-4 text-sm font-semibold hover:bg-gray-50 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-600 disabled:cursor-not-allowed disabled:opacity-50 dark:border-slate-700 dark:hover:bg-slate-800'

interface Props {
  voice: ReturnType<typeof useVoiceConversation>
  status: VoiceStatus | undefined
  statusError?: string
  /** False while a typed message is still being answered. */
  canStart: boolean
}

export default function VoiceControls({ voice, status, statusError, canStart }: Props) {
  const { phase, level, transcript, heard, notice, ended } = voice
  const live = phase !== 'off'
  const { label, hint } = phases[phase]
  const Icon = phase === 'off' ? Mic : phase === 'connecting' || phase === 'thinking' ? LoaderCircle : phase === 'speaking' ? Volume2 : AudioLines
  const scale = phase === 'listening' || phase === 'hearing' ? 1 + level * 0.35 : 1
  const unavailable = statusError ?? (status && !status.configured ? status.error : undefined)
  const showTranscript = phase === 'hearing' || (phase === 'thinking' && heard === null)

  return (
    <div>
      <div className="flex flex-wrap items-center gap-4">
        <div className="relative flex h-14 w-14 shrink-0 items-center justify-center">
          <span aria-hidden="true" className={`absolute inset-0 rounded-full transition-transform duration-100 ${ringTones[phase] ?? ''}`} style={{ transform: `scale(${scale})` }} />
          <div className={`relative flex h-12 w-12 items-center justify-center rounded-full ${orbTones[phase]}`}>
            <Icon aria-hidden="true" className={`h-5 w-5 ${phase === 'connecting' || phase === 'thinking' ? 'animate-spin' : ''}`} />
          </div>
        </div>
        <div className="min-w-0 flex-1">
          <p role="status" className="text-sm font-semibold">{unavailable ? 'Voice needs setup' : label}</p>
          <p aria-live="polite" className={`mt-0.5 wrap-break-word text-sm ${showTranscript ? 'italic text-gray-800 dark:text-slate-200' : 'text-gray-600 dark:text-slate-400'}`}>
            {unavailable ?? (showTranscript ? transcript || '…' : hint)}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          {live ? (
            <>
              {(phase === 'thinking' || phase === 'speaking') && (
                <button type="button" className={secondaryButton} onClick={voice.interrupt}>
                  <Hand aria-hidden="true" className="h-4 w-4" /> Interrupt
                </button>
              )}
              <button type="button" className={`${primaryButton} bg-red-700 hover:bg-red-800`} onClick={voice.end}>
                <PhoneOff aria-hidden="true" className="h-4 w-4" /> End
              </button>
            </>
          ) : (
            <button type="button" className={primaryButton} disabled={!status?.configured || !canStart} onClick={voice.start}>
              <Mic aria-hidden="true" className="h-4 w-4" /> Start talking
            </button>
          )}
        </div>
      </div>
      {notice && <p role="alert" className="mt-3 text-sm text-amber-800 dark:text-amber-300">{notice}</p>}
      {ended && (
        <p role="alert" className="mt-3 flex items-center gap-2 text-sm text-gray-700 dark:text-slate-300">
          <MicOff aria-hidden="true" className="h-4 w-4 shrink-0" /> {ended}
        </p>
      )}
      {status?.configured && (
        <p className="mt-3 text-xs text-gray-500 dark:text-slate-400">
          Up to {status.maxUtteranceSeconds} seconds at a time. Listening stops after {Math.round(status.idleSeconds / 60)} minutes of quiet. Use headphones in a noisy room.
        </p>
      )}
    </div>
  )
}
