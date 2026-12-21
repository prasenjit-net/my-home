import { API_BASE, handleResponse } from './api'

interface HomeAssistantStatus {
  configured: boolean
  connected: boolean
  synced: boolean
  entities: number
  connected_at?: string
  error?: string
}

export const homeAssistantApi = {
  status: async () => handleResponse<HomeAssistantStatus>(await fetch(`${API_BASE}/home-assistant/status`)),
}
