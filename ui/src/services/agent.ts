import { API_BASE, handleResponse } from './api'

interface AgentStatus {
  configured: boolean
  /** The model API in use, such as OpenAI or Anthropic. */
  provider: string
  model: string
  nativeTools: string[]
  mcpServers: string[]
  error?: string
}

interface AgentToolCall {
  name: string
  source: string
  ok: boolean
}

export interface AgentMessage {
  role: 'user' | 'assistant'
  text: string
  spoken?: boolean
  tools?: AgentToolCall[]
  notices?: string[]
}

export interface AgentSession {
  id: string
  messages: AgentMessage[]
}

/** The tab's agent session, shared by the Agent and Voice pages. */
export const agentSessionStorageKey = 'my-home-agent-session'
export const agentSessionQueryKey = (id: string | null) => ['agent', 'session', id] as const

const base = `${API_BASE}/agent`
const sessionURL = (id: string) => `${base}/sessions/${encodeURIComponent(id)}`

export const agentApi = {
  status: async () => handleResponse<AgentStatus>(await fetch(`${base}/status`)),
  create: async () => handleResponse<AgentSession>(await fetch(`${base}/sessions`, { method: 'POST' })),
  get: async (id: string) => {
    const response = await fetch(sessionURL(id))
    return response.status === 404 ? null : handleResponse<AgentSession>(response)
  },
  send: async ({ id, message }: { id: string; message: string }) =>
    handleResponse<AgentSession>(await fetch(`${sessionURL(id)}/messages`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ message }),
    })),
  close: async (id: string) => {
    const response = await fetch(sessionURL(id), { method: 'DELETE' })
    if (!response.ok) await handleResponse<never>(response)
  },
}
