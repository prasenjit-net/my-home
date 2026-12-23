import { API_BASE, handleResponse } from './api'

export type Role = 'admin' | 'user'

/**
 * Where an account comes from: kept in my-home, with a password, or a Home
 * Assistant user, whom Home Assistant signs in through its sidebar.
 */
export type Source = 'local' | 'homeassistant'

export interface User {
  id: string
  username: string
  display_name: string
  role: Role
  source: Source
  disabled: boolean
  must_change_password: boolean
  created_at: string
  updated_at: string
}

export interface Session {
  id: string
  created_at: string
  last_seen_at: string
  expires_at: string
  ip: string
  user_agent: string
  current: boolean
}

/** Who is signed in, or, when no one is, whether an admin still has to be created. */
export interface AuthStatus {
  user?: User
  needs_admin?: boolean
}

const json = (body: unknown): RequestInit => ({
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(body),
})

export const authApi = {
  me: async (): Promise<AuthStatus> => {
    const response = await fetch(`${API_BASE}/auth/me`)
    if (response.status === 401) {
      const payload = (await response.json().catch(() => ({}))) as AuthStatus
      return { needs_admin: payload.needs_admin === true }
    }
    return handleResponse<AuthStatus>(response)
  },
  login: async (username: string, password: string) =>
    handleResponse<{ user: User }>(await fetch(`${API_BASE}/auth/login`, json({ username, password }))),
  logout: async () => {
    const response = await fetch(`${API_BASE}/auth/logout`, { method: 'POST' })
    if (!response.ok && response.status !== 401) await handleResponse(response)
  },
  changePassword: async (currentPassword: string, newPassword: string) => {
    const response = await fetch(`${API_BASE}/auth/password`, json({ current_password: currentPassword, new_password: newPassword }))
    if (!response.ok) await handleResponse(response)
  },
  sessions: async () => handleResponse<{ sessions: Session[] }>(await fetch(`${API_BASE}/auth/sessions`)),
  endSession: async (id: string) => {
    const response = await fetch(`${API_BASE}/auth/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' })
    if (!response.ok) await handleResponse(response)
  },
}

/**
 * Calls onSignedOut whenever an API request is refused for want of a session,
 * such as after the session expires or is ended from another device. It wraps
 * fetch once rather than every caller. Returns a function that unwraps it.
 */
export function watchForSignOut(onSignedOut: () => void): () => void {
  const original = window.fetch
  const apiRoot = new URL(`${API_BASE}/`, window.location.href).href
  const authRoot = new URL(`${API_BASE}/auth/`, window.location.href).href
  const wrapped: typeof window.fetch = async (input, init) => {
    const response = await original(input, init)
    if (response.status === 401) {
      const url = new URL(input instanceof Request ? input.url : String(input), window.location.href).href
      if (url.startsWith(apiRoot) && !url.startsWith(authRoot)) onSignedOut()
    }
    return response
  }
  window.fetch = wrapped
  return () => {
    if (window.fetch === wrapped) window.fetch = original
  }
}

/** Describes a session's browser and device from its User-Agent, such as "Safari on iPad". */
export function describeDevice(userAgent: string): string {
  const browser =
    /Edg\//.test(userAgent) ? 'Edge'
      : /Firefox\//.test(userAgent) ? 'Firefox'
        : /Chrome\/|CriOS\//.test(userAgent) ? 'Chrome'
          : /Safari\//.test(userAgent) ? 'Safari'
            : ''
  const device =
    /iPad/.test(userAgent) ? 'iPad'
      : /iPhone/.test(userAgent) ? 'iPhone'
        : /Android/.test(userAgent) ? 'Android'
          : /Mac OS X/.test(userAgent) ? 'Mac'
            : /Windows/.test(userAgent) ? 'Windows'
              : /Linux/.test(userAgent) ? 'Linux'
                : ''
  if (browser && device) return `${browser} on ${device}`
  return browser || device || 'Unknown device'
}
