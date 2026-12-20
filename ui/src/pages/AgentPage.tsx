import { useEffect, useRef, useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { ArrowUp, Bot, LoaderCircle, Mic, Plus, Square } from 'lucide-react'
import ChatMessage from '../components/ChatMessage'
import SectionHeader from '../components/SectionHeader'
import { agentApi, agentSessionQueryKey, agentSessionStorageKey as storageKey } from '../services/agent'

const sessionKey = agentSessionQueryKey

const primaryButton = 'inline-flex min-h-11 items-center gap-2 rounded-xl bg-primary-700 px-4 text-sm font-semibold text-white hover:bg-primary-800 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-600 disabled:cursor-not-allowed disabled:opacity-50'
const secondaryButton = 'inline-flex min-h-11 items-center gap-2 rounded-xl border border-gray-300 px-4 text-sm font-semibold hover:bg-gray-50 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-600 disabled:cursor-not-allowed disabled:opacity-50 dark:border-slate-700 dark:hover:bg-slate-800'

export default function AgentPage() {
  const cache = useQueryClient()
  const [id, setID] = useState(() => sessionStorage.getItem(storageKey))
  const [draft, setDraft] = useState('')
  const form = useRef<HTMLFormElement>(null)
  const transcriptEnd = useRef<HTMLDivElement>(null)

  const setup = useQuery({ queryKey: ['agent', 'status'], queryFn: agentApi.status, retry: false })
  const session = useQuery({
    queryKey: sessionKey(id),
    queryFn: () => agentApi.get(id!),
    enabled: id !== null,
    retry: false,
  })
  const send = useMutation({
    mutationFn: agentApi.send,
    retry: false,
    onSuccess: (view) => {
      if (sessionStorage.getItem(storageKey) === view.id) cache.setQueryData(sessionKey(view.id), view)
    },
    // A turn can fail after a task change was saved. The server keeps that
    // exchange, so reload the transcript to show it.
    onError: (_, variables) => void cache.invalidateQueries({ queryKey: sessionKey(variables.id) }),
  })
  const create = useMutation({
    mutationFn: agentApi.create,
    onSuccess: (view) => {
      cache.setQueryData(sessionKey(view.id), view)
      sessionStorage.setItem(storageKey, view.id)
      setID(view.id)
      setDraft('')
      send.reset()
      close.reset()
    },
  })
  const close = useMutation({
    mutationFn: agentApi.close,
    onSuccess: (_, closedID) => {
      sessionStorage.removeItem(storageKey)
      setID(null)
      setDraft('')
      send.reset()
      cache.removeQueries({ queryKey: sessionKey(closedID), exact: true })
    },
  })

  const active = session.data != null
  const expired = id !== null && session.data === null
  const sending = send.isPending && send.variables?.id === id
  const sendError = send.variables?.id === id ? send.error?.message : undefined
  const messages = session.data?.messages
  const error = (create.error ?? close.error ?? session.error)?.message

  useEffect(() => {
    transcriptEnd.current?.scrollIntoView({ block: 'end' })
  }, [messages?.length, sending])

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const message = draft.trim()
    if (!id || !active || !message || sending || close.isPending) return
    send.mutate({ id, message }, { onSuccess: () => setDraft('') })
  }

  return (
    <div className="mx-auto max-w-5xl space-y-6 px-5 py-6 sm:px-8 sm:py-8">
      <SectionHeader
        title="Agent"
        description="Chat with OpenAI, create and manage home automation tasks, and use tools from configured MCP servers."
        action={
          <div className="flex flex-wrap gap-2">
            {setup.data?.configured && <Link to="/voice" className={secondaryButton}><Mic aria-hidden="true" className="h-4 w-4" /> Talk</Link>}
            {id && !expired
              ? <button type="button" className={secondaryButton} disabled={close.isPending} onClick={() => close.mutate(id)}><Square aria-hidden="true" className="h-4 w-4" /> Close session</button>
              : <button type="button" className={primaryButton} disabled={!setup.data?.configured || create.isPending} onClick={() => create.mutate()}><Plus aria-hidden="true" className="h-4 w-4" /> New session</button>}
          </div>
        }
      />

      {(setup.isError || setup.data?.error || error) && (
        <div role="alert" className="rounded-xl border border-red-200 bg-red-50 p-4 text-sm text-red-800 dark:border-red-900/40 dark:bg-red-950/30 dark:text-red-200">
          <p>{error ?? setup.data?.error ?? setup.error?.message}</p>
          {setup.isError && <button type="button" className="mt-2 font-semibold underline" onClick={() => void setup.refetch()}>Retry setup check</button>}
          {session.isError && <button type="button" className="mt-2 font-semibold underline" onClick={() => void session.refetch()}>Retry loading session</button>}
        </div>
      )}

      <section aria-label="Agent conversation" className="overflow-hidden rounded-2xl border border-gray-200 bg-white shadow-sm dark:border-slate-800 dark:bg-slate-900">
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-gray-200 px-5 py-4 dark:border-slate-800">
          <div className="flex items-center gap-3">
            <div className="rounded-xl bg-primary-50 p-2.5 text-primary-700 dark:bg-primary-900/40 dark:text-primary-200"><Bot aria-hidden="true" className="h-5 w-5" /></div>
            <div>
              <h2 className="text-sm font-semibold">{active ? 'Active session' : id && session.isPending ? 'Loading session…' : 'No active session'}</h2>
              {setup.data && <p className="mt-0.5 text-xs text-gray-600 dark:text-slate-400">OpenAI · {setup.data.model}</p>}
            </div>
          </div>
          {setup.data?.configured && (
            <details className="text-xs text-slate-600 dark:text-slate-300">
              <summary className="cursor-pointer font-semibold">Available tools</summary>
              <ul className="mt-1.5 space-y-1">
                {setup.data.nativeTools.map((tool) => <li key={tool}><code>{tool}</code></li>)}
                {setup.data.mcpServers.map((server) => <li key={server}>MCP · {server}</li>)}
              </ul>
            </details>
          )}
        </div>

        <div tabIndex={0} aria-label="Chat history" className="min-h-48 max-h-[55vh] overflow-y-auto overscroll-contain px-5 py-5">
          {messages?.length === 0 || !active ? (
            <p className="text-sm text-gray-600 dark:text-slate-400">
              {active ? 'Send a message to begin.' : expired ? 'This session expired or was closed. Start a new session to continue.' : id && session.isPending ? 'Loading conversation…' : 'Create a session to start chatting.'}
            </p>
          ) : null}
          <ol className="space-y-4">
            {messages?.map((message, index) => <ChatMessage key={index} message={message} />)}
            {sending && send.variables && <ChatMessage message={{ role: 'user', text: send.variables.message }} />}
          </ol>
          {sending && <p role="status" className="mt-4 flex items-center gap-2 text-sm text-gray-600 dark:text-slate-400"><LoaderCircle aria-hidden="true" className="h-4 w-4 animate-spin" /> Agent is working…</p>}
          <div ref={transcriptEnd} />
        </div>

        {active && (
          <form ref={form} onSubmit={submit} className="border-t border-gray-200 px-5 py-4 dark:border-slate-800">
            <label htmlFor="agent-message" className="sr-only">Message</label>
            <div className="flex items-end gap-3">
              <textarea
                id="agent-message"
                rows={2}
                maxLength={4000}
                value={draft}
                onChange={(event) => setDraft(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === 'Enter' && !event.shiftKey && !event.nativeEvent.isComposing) {
                    event.preventDefault()
                    form.current?.requestSubmit()
                  }
                }}
                disabled={sending || close.isPending}
                placeholder="Ask a question or try “What time is it in Los Angeles?”"
                className="min-h-11 min-w-0 flex-1 resize-y rounded-xl border border-gray-300 bg-gray-50 px-3 py-2.5 text-sm outline-primary-600 disabled:opacity-70 dark:border-slate-700 dark:bg-slate-950"
              />
              <button type="submit" className={primaryButton} disabled={!draft.trim() || sending || close.isPending}>
                <ArrowUp aria-hidden="true" className="h-4 w-4" /> Send
              </button>
            </div>
            {sendError && <p role="alert" className="mt-3 text-sm text-red-700 dark:text-red-300">{sendError}</p>}
          </form>
        )}
      </section>
    </div>
  )
}
