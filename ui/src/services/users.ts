import { API_BASE, handleResponse } from './api'
import type { Role, User } from './auth'

export interface UserActivity extends User {
  last_seen_at: string | null
  sessions: number
}

export interface UserChange {
  display_name?: string
  role?: Role
  disabled?: boolean
}

const send = (method: string, body?: unknown): RequestInit => ({
  method,
  headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
  body: body === undefined ? undefined : JSON.stringify(body),
})

const expectNoContent = async (response: Response) => {
  if (!response.ok) await handleResponse(response)
}

const userURL = (id: string) => `${API_BASE}/users/${encodeURIComponent(id)}`

export const usersApi = {
  list: async () => handleResponse<{ users: UserActivity[] }>(await fetch(`${API_BASE}/users`)),
  create: async (account: { username: string; display_name: string; role: Role; password: string }) =>
    handleResponse<{ user: User }>(await fetch(`${API_BASE}/users`, send('POST', account))),
  update: async (id: string, change: UserChange) =>
    handleResponse<{ user: User }>(await fetch(userURL(id), send('PATCH', change))),
  setTemporaryPassword: async (id: string, password: string) =>
    expectNoContent(await fetch(`${userURL(id)}/password`, send('POST', { password }))),
  signOutEverywhere: async (id: string) => expectNoContent(await fetch(`${userURL(id)}/sessions`, send('DELETE'))),
  remove: async (id: string) => expectNoContent(await fetch(userURL(id), send('DELETE'))),
}

// No 0/o, 1/l/i, so a password read aloud or copied by hand comes out right.
const alphabet = 'abcdefghjkmnpqrstuvwxyz23456789'

/** A random temporary password such as "k7mp-x2rd-9qte-hwa4": about 79 bits. */
export function temporaryPassword(): string {
  const chars: string[] = []
  const bytes = new Uint8Array(32)
  while (chars.length < 16) {
    crypto.getRandomValues(bytes)
    for (const byte of bytes) {
      // Skip the bytes past the largest multiple of the alphabet's length,
      // so every character is equally likely.
      if (byte < 256 - (256 % alphabet.length) && chars.length < 16) chars.push(alphabet[byte % alphabet.length])
    }
  }
  return [0, 4, 8, 12].map((i) => chars.slice(i, i + 4).join('')).join('-')
}
