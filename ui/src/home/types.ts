// Shapes sent by /api/home/stream. See internal/homeassistant/stream.go.

export interface HassState {
  entity_id: string
  state: string
  attributes: Record<string, unknown>
  last_changed: string
  last_updated: string
}

export interface HomeAssistantStatus {
  configured: boolean
  connected: boolean
  synced: boolean
  entities: number
  connected_at?: string
  error?: string
  /** The Home Assistant user the token belongs to, once known. */
  token_user?: string
  token_is_admin?: boolean
}

export interface Snapshot {
  build: string
  status: HomeAssistantStatus
  states: HassState[]
}

export interface StateChange {
  entity_id: string
  /** null when the entity was removed from Home Assistant. */
  state: HassState | null
}

/** An entity as a dashboard sees it: Home Assistant's state, or the state a tap
 * asked for until Home Assistant confirms it. */
export interface Entity extends HassState {
  /** True while a change this page asked for is waiting for confirmation. */
  pending: boolean
}

/** connecting: never reached the server yet. live: streaming. reconnecting:
 * the stream dropped and is being reopened. */
export type StreamState = 'connecting' | 'live' | 'reconnecting'

export interface HomeConnection {
  stream: StreamState
  status?: HomeAssistantStatus
  /** True when what the page shows cannot be vouched for. */
  stale: boolean
}

export interface HomeError {
  id: number
  message: string
}

/** Service data. entity_id names the targets; anything else is passed on. */
export interface ServiceData {
  entity_id: string | string[]
  [field: string]: unknown
}

/** What a tap expects each entity to become, shown until Home Assistant
 * reports back. */
export type Optimistic = Record<string, { state?: string; attributes?: Record<string, unknown> }>
