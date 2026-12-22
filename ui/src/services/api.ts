import type { HealthResponse, MetaResponse } from '../types'

/**
 * The path the app is served under: empty at the root, or Home Assistant's
 * ingress path. index.html's <base> says which, so the server can move the
 * app without rebuilding it.
 */
export const BASE_PATH = new URL(document.baseURI).pathname.replace(/\/+$/, '')

export const API_BASE = import.meta.env.VITE_API_BASE || `${BASE_PATH}/api`

export async function handleResponse<T>(response: Response): Promise<T> {
  if (!response.ok) {
    let message = `HTTP ${response.status}`
    try {
      const payload = await response.json()
      if (payload?.error) {
        message = payload.error
      }
    } catch {
      // ignore invalid JSON
    }
    throw new Error(message)
  }

  return response.json() as Promise<T>
}

export function openAPIWebSocket(path: string) {
  const endpoint = new URL(`${API_BASE}${path}`, window.location.href)
  endpoint.protocol = endpoint.protocol === 'https:' ? 'wss:' : 'ws:'
  return new WebSocket(endpoint)
}

export const healthApi = {
  get: async () => handleResponse<HealthResponse>(await fetch(`${API_BASE}/health`)),
}

export const metaApi = {
  get: async () => handleResponse<MetaResponse>(await fetch(`${API_BASE}/meta`)),
}
