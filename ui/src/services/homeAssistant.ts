import { API_BASE, handleResponse, openAPIWebSocket } from './api'

interface HomeAssistantStatus {
  configured: boolean
  connected: boolean
  synced: boolean
  entities: number
  connected_at?: string
  error?: string
}

export interface LightState {
  state: string
  brightness: number | null
}

export interface LightChange {
  entityId: string
  name: string
  timeFired: string
  previous: LightState | null
  current: LightState | null
}

export type LightStreamMessage =
  | { type: 'ready' }
  | { type: 'light'; light: LightChange }
  | { type: 'error'; error: string }

export const homeAssistantApi = {
  status: async () => handleResponse<HomeAssistantStatus>(await fetch(`${API_BASE}/home-assistant/status`)),
  lightEvents: () => openAPIWebSocket('/home-assistant/light-events'),
  toggleOfficeDeskLight: async () => {
    const response = await fetch(`${API_BASE}/home-assistant/office-desk-light/toggle`, { method: 'POST' })
    if (!response.ok) await handleResponse<never>(response)
  },
}
