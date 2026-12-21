import { useCallback, useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { agentSessionQueryKey } from '../services/agent'
import { startConversation, type ConversationState, type VoiceStatus } from '../services/voice'

export type VoicePhase = ConversationState | 'off'

/**
 * A spoken conversation in the agent session `sessionID`. Each answered turn
 * reloads the session, so spoken and typed messages share one transcript.
 * The conversation ends when the session changes or the component unmounts.
 */
export function useVoiceConversation(sessionID: string | null, status: VoiceStatus | undefined) {
  const cache = useQueryClient()
  const [phase, setPhase] = useState<VoicePhase>('off')
  const [level, setLevel] = useState(0)
  const [transcript, setTranscript] = useState('')
  const [heard, setHeard] = useState<string | null>(null)
  const [notice, setNotice] = useState('')
  const [ended, setEnded] = useState('')
  const conversation = useRef<ReturnType<typeof startConversation> | null>(null)

  // Leaving the session ends its conversation and clears what it reported.
  useEffect(() => () => {
    conversation.current?.end()
    setEnded('')
    setNotice('')
  }, [sessionID])

  const start = useCallback(() => {
    if (!sessionID || !status?.configured || conversation.current) return
    const id = sessionID
    const refresh = () => cache.invalidateQueries({ queryKey: agentSessionQueryKey(id) })
    setNotice('')
    setEnded('')
    setPhase('connecting')
    conversation.current = startConversation(id, status, {
      onState: setPhase,
      onLevel: setLevel,
      onTranscript: setTranscript,
      onHeard: (text) => {
        setHeard(text)
        setTranscript('')
        setNotice('')
      },
      onReply: () => void refresh().then(() => setHeard(null)),
      onNotice: (message) => {
        setNotice(message)
        setTranscript('')
        // A failed turn may still have saved a change; the session shows it.
        void refresh().then(() => setHeard(null))
      },
      onClosed: (message) => {
        conversation.current = null
        setPhase('off')
        setLevel(0)
        setTranscript('')
        setHeard(null)
        setEnded(message ?? '')
        void refresh()
      },
    })
  }, [cache, sessionID, status])

  const interrupt = useCallback(() => conversation.current?.interrupt(), [])
  const end = useCallback(() => conversation.current?.end(), [])

  return { phase, level, transcript, heard, notice, ended, start, interrupt, end }
}
