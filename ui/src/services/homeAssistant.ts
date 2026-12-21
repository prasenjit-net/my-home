import type { HomeAssistantStatus } from '../home/types'
import { API_BASE, handleResponse } from './api'

export const homeAssistantApi = {
  status: async () => handleResponse<HomeAssistantStatus>(await fetch(`${API_BASE}/home-assistant/status`)),
}
