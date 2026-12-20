import { useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { AudioLines, Hand, LoaderCircle, Mic, MicOff, PhoneOff, Volume2 } from 'lucide-react'
import ChatMessage from '../components/ChatMessage'
import SectionHeader from '../components/SectionHeader'
import { agentApi, agentSessionQueryKey, agentSessionStorageKey } from '../services/agent'
import { startConversation, voiceApi, type ConversationState } from '../services/voice'

type Phase = ConversationState | 'off'

const phases: Record<Phase, { label: string; hint: string }> = {
  off: { label: 'Ready to talk', hint: 'Start a conversation, then speak naturally. The agent answers after you pause.' },
  connecting: { label: 'Connecting…', hint: 'Allow microphone access if your browser asks.' },
  listening: { label: 'Listening', hint: 'Go ahead. Pause when you finish and the agent will answer.' },
  hearing: { label: 'Hearing you…', hint: 'Pause when you finish speaking.' },
  thinking: { label: 'Thinking…', hint: 'The agent is working on it. Interrupt to ask something else.' },
  speaking: { label: 'Speaking', hint: 'Interrupt to stop the answer and speak again.' },
}

const orbTones: Record<Phase, string> = {
  off: 'bg-gray-100 text-gray-600 dark:bg-slate-800 dark:text-slate-300',
  connecting: 'bg-gray-100 text-gray-600 dark:bg-slate-800 dark:text-slate-300',
  listening: 'bg-primary-50 text-primary-700 dark:bg-primary-900/40 dark:text-primary-200',
  hearing: 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-200',
  thinking: 'bg-amber-50 text-amber-700 dark:bg-amber-900/30 dark:text-amber-200',
  speaking: 'bg-primary-700 text-white',
}

const primaryButton = 'inline-flex min-h-11 items-center gap-2 rounded-xl bg-primary-700 px-4 text-sm font-semibold text-white hover:bg-primary-800 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-600 disabled:cursor-not-allowed disabled:opacity-50'
const secondaryButton = 'inline-flex min-h-11 items-center gap-2 rounded-xl border border-gray-300 px-4 text-sm font-semibold hover:bg-gray-50 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-600 disabled:cursor-not-allowed disabled:opacity-50 dark:border-slate-700 dark:hover:bg-slate-800'

export default function VoicePage() {
  const cache = useQueryClient()
  const status = useQuery({ queryKey: ['voice', 'status'], queryFn: voiceApi.status, retry: false })
  const [sessionID, setSessionID] = useState(() => sessionStorage.getItem(agentSessionStorageKey))
  const session = useQuery({
    queryKey: agentSessionQueryKey(sessionID),
    queryFn: () => agentApi.get(sessionID!),
    enabled: sessionID !== null,
    retry: false,
  })
  const [phase, setPhase] = useState<Phase>('off')
  const [level, setLevel] = useState(0)
  const [transcript, setTranscript] = useState('')
  const [heard, setHeard] = useState<string | null>(null)
  const [notice, setNotice] = useState('')
  const [ended, setEnded] = useState('')
  const [starting, setStarting] = useState(false)
  const conversation = useRef<ReturnType<typeof startConversation> | null>(null)
  const logEnd = useRef<HTMLDivElement>(null)

  useEffect(() => () => conversation.current?.end(), [])

  const messages = session.data?.messages
  useEffect(() => {
    logEnd.current?.scrollIntoView({ block: 'end' })
  }, [messages?.length, heard])

  const refreshSession = (id: string) => cache.invalidateQueries({ queryKey: agentSessionQueryKey(id) })

  const start = async () => {
    const settings = status.data
    if (!settings?.configured || conversation.current || starting) return
    setStarting(true)
    setNotice('')
    setEnded('')
    try {
      // Continue this tab's agent session, so the conversation also shows on
      // the Agent page, or start one.
      const stored = sessionStorage.getItem(agentSessionStorageKey)
      let view = stored ? await agentApi.get(stored) : null
      if (!view) {
        view = await agentApi.create()
        sessionStorage.setItem(agentSessionStorageKey, view.id)
      }
      cache.setQueryData(agentSessionQueryKey(view.id), view)
      setSessionID(view.id)
      const id = view.id
      setPhase('connecting')
      conversation.current = startConversation(id, settings, {
        onState: setPhase,
        onLevel: setLevel,
        onTranscript: setTranscript,
        onHeard: (text) => {
          setHeard(text)
          setTranscript('')
          setNotice('')
        },
        onReply: () => void refreshSession(id).then(() => setHeard(null)),
        onNotice: (message) => {
          setNotice(message)
          setTranscript('')
          // A failed turn may still have saved a change; the session shows it.
          void refreshSession(id).then(() => setHeard(null))
        },
        onClosed: (message) => {
          conversation.current = null
          setPhase('off')
          setLevel(0)
          setTranscript('')
          setHeard(null)
          setEnded(message ?? '')
          void refreshSession(id)
        },
      })
    } catch (error) {
      setEnded(error instanceof Error ? error.message : 'Could not open an agent session.')
    } finally {
      setStarting(false)
    }
  }

  const settings = status.data
  const live = phase !== 'off'
  const { label, hint } = phases[phase]
  const OrbIcon = phase === 'off' ? Mic : phase === 'connecting' || phase === 'thinking' ? LoaderCircle : phase === 'speaking' ? Volume2 : AudioLines
  const ringScale = phase === 'listening' || phase === 'hearing' ? 1 + level * 0.2 : 1

  return (
    <div className="mx-auto max-w-5xl space-y-6 px-5 py-6 sm:px-8 sm:py-8">
      <SectionHeader title="Voice" description="Talk with the agent hands-free. It answers out loud in a few words, and the conversation stays in your Agent session." />

      <div className="grid items-start gap-5 md:grid-cols-[minmax(0,1fr)_minmax(0,1.3fr)]">
        <section aria-label="Conversation controls" className="rounded-2xl border border-gray-200 bg-white p-6 text-center shadow-sm dark:border-slate-800 dark:bg-slate-900">
          <div className="relative mx-auto mt-2 flex h-44 w-44 items-center justify-center">
            <span
              aria-hidden="true"
              className={`absolute inset-4 rounded-full transition-transform duration-100 ${phase === 'hearing' ? 'bg-emerald-200/60 dark:bg-emerald-700/30' : phase === 'listening' ? 'bg-primary-100/70 dark:bg-primary-800/30' : phase === 'speaking' ? 'animate-ping bg-primary-200/50 dark:bg-primary-700/30' : ''}`}
              style={{ transform: `scale(${ringScale})` }}
            />
            <div className={`relative flex h-28 w-28 items-center justify-center rounded-full shadow-sm ${orbTones[phase]}`}>
              <OrbIcon aria-hidden="true" className={`h-10 w-10 ${phase === 'connecting' || phase === 'thinking' ? 'animate-spin' : ''}`} />
            </div>
          </div>

          <p role="status" className="mt-2 text-lg font-semibold">
            {status.isPending ? 'Checking voice setup…' : status.isError ? 'Voice server unavailable' : settings?.configured ? label : 'Voice needs setup'}
          </p>
          {settings?.configured && <p className="mx-auto mt-1 max-w-xs text-sm text-gray-600 dark:text-slate-400">{hint}</p>}
          {settings && !settings.configured && <p className="mx-auto mt-2 max-w-xs text-sm text-gray-600 dark:text-slate-400">{settings.error}</p>}
          {status.isError && (
            <button type="button" onClick={() => void status.refetch()} className="mt-3 text-sm font-semibold text-primary-700 underline dark:text-primary-200">Retry</button>
          )}

          <div className="mt-5 flex flex-wrap items-center justify-center gap-3">
            {live ? (
              <>
                {(phase === 'thinking' || phase === 'speaking') && (
                  <button type="button" className={secondaryButton} onClick={() => conversation.current?.interrupt()}>
                    <Hand aria-hidden="true" className="h-4 w-4" /> Interrupt
                  </button>
                )}
                <button type="button" className={`${primaryButton} bg-red-700 hover:bg-red-800`} onClick={() => conversation.current?.end()}>
                  <PhoneOff aria-hidden="true" className="h-4 w-4" /> End conversation
                </button>
              </>
            ) : (
              <button type="button" className={primaryButton} disabled={!settings?.configured || starting} onClick={() => void start()}>
                {starting ? <LoaderCircle aria-hidden="true" className="h-4 w-4 animate-spin" /> : <Mic aria-hidden="true" className="h-4 w-4" />}
                Start conversation
              </button>
            )}
          </div>

          <p aria-live="polite" className="mt-5 min-h-10 break-words text-sm italic leading-relaxed text-gray-700 dark:text-slate-300">
            {phase === 'hearing' || (phase === 'thinking' && heard === null) ? transcript || '…' : ''}
          </p>
          {notice && <p role="alert" className="mt-2 text-sm text-amber-800 dark:text-amber-300">{notice}</p>}
          {ended && (
            <p role="alert" className="mt-2 flex items-center justify-center gap-2 text-sm text-gray-700 dark:text-slate-300">
              <MicOff aria-hidden="true" className="h-4 w-4 shrink-0" /> {ended}
            </p>
          )}
          {settings?.configured && (
            <p className="mt-4 text-xs text-gray-500 dark:text-slate-400">
              Up to {settings.maxUtteranceSeconds} seconds at a time. Listening stops after {Math.round(settings.idleSeconds / 60)} minutes of quiet. Use headphones in a noisy room.
            </p>
          )}
        </section>

        <section aria-label="Conversation" className="overflow-hidden rounded-2xl border border-gray-200 bg-white shadow-sm dark:border-slate-800 dark:bg-slate-900">
          <div className="flex items-center justify-between gap-3 border-b border-gray-200 px-5 py-4 dark:border-slate-800">
            <h2 className="text-sm font-semibold">Conversation</h2>
            {session.data && <Link to="/agent" className="text-sm font-semibold text-primary-700 underline dark:text-primary-200">Open in Agent</Link>}
          </div>
          <div tabIndex={0} aria-label="Conversation history" className="min-h-48 max-h-[60vh] overflow-y-auto overscroll-contain px-5 py-5">
            {!messages?.length && heard === null && (
              <p className="text-sm text-gray-600 dark:text-slate-400">
                Try “Is the office desk light on?” or “Turn it off in ten minutes.”
              </p>
            )}
            <ol className="space-y-4">
              {messages?.map((message, index) => <ChatMessage key={index} message={message} />)}
              {heard !== null && <ChatMessage message={{ role: 'user', text: heard, spoken: true }} />}
            </ol>
            {heard !== null && phase === 'thinking' && (
              <p className="mt-4 flex items-center gap-2 text-sm text-gray-600 dark:text-slate-400">
                <LoaderCircle aria-hidden="true" className="h-4 w-4 animate-spin" /> Agent is working…
              </p>
            )}
            <div ref={logEnd} />
          </div>
        </section>
      </div>
    </div>
  )
}
