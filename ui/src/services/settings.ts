import { API_BASE } from './api'

export interface SettingsValues {
  name: string
  env: string
  url: string
  host: string
  port: number
  logLevel: string
  database: string
  haURL: string
  haToken: string
  provider: string
  apiKey: string
  model: string
  gemini: string
}

export interface SettingsSecrets {
  haToken: boolean
  apiKey: boolean
  gemini: boolean
}

export type SecretName = keyof SettingsSecrets

export interface ProviderInfo {
  Name: string
  Label: string
  KeyEnv: string
  DefaultModel: string
}

export interface SettingsResponse {
  addon: boolean
  can_restart: boolean
  values: SettingsValues
  secrets: SettingsSecrets
  providers: ProviderInfo[]
}

/** A save the server refused: a message per field, keyed by the field's name. */
export class SettingsError extends Error {
  fields: Record<string, string>
  constructor(message: string, fields: Record<string, string> = {}) {
    super(message)
    this.fields = fields
  }
}

export const settingsApi = {
  get: async (): Promise<SettingsResponse> => {
    const response = await fetch(`${API_BASE}/settings`)
    if (!response.ok) throw new SettingsError(await message(response))
    return response.json()
  },
  /** Saves the settings. Blank secrets keep what is saved; `clear` removes some. */
  save: async (values: SettingsValues, clear: SecretName[]): Promise<{ restarting: boolean }> => {
    const response = await fetch(`${API_BASE}/settings`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ...values, clear }),
    })
    if (!response.ok) {
      let payload: { error?: string; fields?: Record<string, string> } = {}
      try {
        payload = await response.json()
      } catch {
        // not JSON
      }
      throw new SettingsError(payload.error ?? `HTTP ${response.status}`, payload.fields)
    }
    return response.json()
  },
}

async function message(response: Response): Promise<string> {
  try {
    const payload = await response.json()
    if (payload?.error) return payload.error
  } catch {
    // not JSON
  }
  return `HTTP ${response.status}`
}

/** Resolves once the server answers again after a restart, with any status. */
export async function waitForServer(signal: AbortSignal, attempts = 60): Promise<boolean> {
  // Give the old process time to stop answering before asking.
  await sleep(1200, signal)
  for (let i = 0; i < attempts && !signal.aborted; i++) {
    try {
      const response = await fetch(`${API_BASE}/auth/me`, { cache: 'no-store', signal })
      // A proxy in front, such as Home Assistant's, answers 502 to 504 while my-home is down.
      if (![502, 503, 504].includes(response.status)) return true
      await sleep(1000, signal)
    } catch {
      await sleep(1000, signal)
    }
  }
  return false
}

const sleep = (ms: number, signal: AbortSignal) =>
  new Promise<void>((resolve) => {
    const timer = setTimeout(resolve, ms)
    signal.addEventListener('abort', () => { clearTimeout(timer); resolve() }, { once: true })
  })
