import { API_BASE, handleResponse } from '../services/api'
import type { ActivityChange } from './activity'
import type { ForecastEntry, ForecastKind } from './media'
import type {
  Entity,
  HassState,
  HomeConnection,
  HomeError,
  Optimistic,
  ServiceData,
  Snapshot,
  StateChange,
  HomeAssistantStatus,
  StreamState,
} from './types'

type Listener = () => void

/** How long a tap's expected state is shown without word from Home Assistant. */
const OPTIMISTIC_MS = 5000

interface Override {
  state?: string
  attributes?: Record<string, unknown>
  /** last_updated of the real state when the call was made. */
  since: number
  timer: ReturnType<typeof setTimeout>
}

const updatedAt = (state: HassState | undefined) => (state ? Date.parse(state.last_updated) || 0 : 0)

/**
 * HomeStore holds what one dashboard knows about Home Assistant. Tiles read
 * single entities through useEntity, so a change re-renders only the tiles
 * that show it. Every value handed out is cached until it changes, as
 * useSyncExternalStore requires.
 */
export class HomeStore {
  private states = new Map<string, HassState>()
  private overrides = new Map<string, Override>()
  private views = new Map<string, Entity>()
  private entityListeners = new Map<string, Set<Listener>>()

  private connection: HomeConnection = { stream: 'connecting', stale: true }
  private connectionListeners = new Set<Listener>()

  private ids: string[] = []
  private idsListeners = new Set<Listener>()

  private error: HomeError | null = null
  private errorListeners = new Set<Listener>()
  private nextErrorId = 1

  private tracked = new Map<string, number>()
  private trackListeners = new Set<Listener>()

  build?: string

  /** Replaces the server for demo pages: called instead of POSTing. */
  serviceHandler?: (domain: string, service: string, data: ServiceData) => Promise<void>
  /** Replaces the server's history for demo pages. */
  demoHistory?: (entityId: string, hours: number) => [number, number][]
  /** Replaces the server's weather forecasts for demo pages. */
  demoForecast?: (entityId: string, kind: ForecastKind) => ForecastEntry[]
  /** Replaces the server's activity for demo pages. */
  demoActivity?: (entityIds: string[], hours: number) => ActivityChange[]

  // Entities

  getEntity(id: string): Entity | undefined {
    const cached = this.views.get(id)
    if (cached) {
      return cached
    }
    const state = this.states.get(id)
    if (!state) {
      return undefined
    }
    const override = this.overrides.get(id)
    const view: Entity = override
      ? {
          ...state,
          state: override.state ?? state.state,
          attributes: override.attributes ? { ...state.attributes, ...override.attributes } : state.attributes,
          pending: true,
        }
      : { ...state, pending: false }
    this.views.set(id, view)
    return view
  }

  subscribeEntity(id: string, listener: Listener) {
    let listeners = this.entityListeners.get(id)
    if (!listeners) {
      listeners = new Set()
      this.entityListeners.set(id, listeners)
    }
    listeners.add(listener)
    return () => {
      listeners.delete(listener)
      if (listeners.size === 0) {
        this.entityListeners.delete(id)
      }
    }
  }

  /** Every entity ID the page has, sorted. */
  getIds = () => this.ids

  subscribeIds = (listener: Listener) => subscribe(this.idsListeners, listener)

  applySnapshot(snapshot: Snapshot) {
    this.build = snapshot.build
    const previous = this.states
    this.states = new Map(snapshot.states.map((state) => [state.entity_id, state]))
    for (const [id, state] of this.states) {
      this.confirm(id, state)
    }
    const changed = new Set([...previous.keys(), ...this.states.keys()])
    for (const id of changed) {
      if (previous.get(id) !== this.states.get(id)) {
        this.changed(id)
      }
    }
    this.refreshIds()
    this.setConnection('live', snapshot.status)
  }

  applyChange(change: StateChange) {
    const id = change.entity_id
    const known = this.states.has(id)
    if (change.state) {
      this.states.set(id, change.state)
      this.confirm(id, change.state)
    } else {
      this.states.delete(id)
      this.clearOverride(id)
    }
    this.changed(id)
    if (known !== Boolean(change.state)) {
      this.refreshIds()
    }
  }

  applyStatus(status: HomeAssistantStatus) {
    this.setConnection(this.connection.stream, status)
  }

  // Connection

  getConnection = () => this.connection

  subscribeConnection = (listener: Listener) => subscribe(this.connectionListeners, listener)

  setStream(stream: StreamState) {
    this.setConnection(stream, this.connection.status)
  }

  private setConnection(stream: StreamState, status?: HomeAssistantStatus) {
    const stale = stream !== 'live' || !status?.synced
    const current = this.connection
    if (current.stream === stream && current.status === status && current.stale === stale) {
      return
    }
    this.connection = { stream, status, stale }
    notify(this.connectionListeners)
  }

  // Errors

  getError = () => this.error

  subscribeError = (listener: Listener) => subscribe(this.errorListeners, listener)

  reportError(message: string) {
    this.error = { id: this.nextErrorId++, message }
    notify(this.errorListeners)
  }

  dismissError(id: number) {
    if (this.error?.id === id) {
      this.error = null
      notify(this.errorListeners)
    }
  }

  // Control

  /**
   * Calls a Home Assistant service. While the call is under way and until
   * Home Assistant reports a newer state, entities in optimistic show what
   * the call should make them. Resolves false, and reports the error, when
   * the call fails.
   */
  async callService(domain: string, service: string, data: ServiceData, optimistic?: Optimistic): Promise<boolean> {
    for (const [id, expected] of Object.entries(optimistic ?? {})) {
      this.setOverride(id, expected)
    }
    try {
      if (this.serviceHandler) {
        await this.serviceHandler(domain, service, data)
        return true
      }
      await handleResponse(
        await fetch(`${API_BASE}/home/services/${domain}/${service}`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(data),
        }),
      )
      return true
    } catch (error) {
      for (const id of Object.keys(optimistic ?? {})) {
        this.clearOverride(id)
        this.changed(id)
      }
      this.reportError(error instanceof Error ? error.message : 'The change failed.')
      return false
    }
  }

  private setOverride(id: string, expected: Optimistic[string]) {
    const previous = this.overrides.get(id)
    if (previous) {
      clearTimeout(previous.timer)
    }
    const timer = setTimeout(() => {
      // Home Assistant had nothing newer to say, so its state stands.
      if (this.overrides.get(id)?.timer === timer) {
        this.overrides.delete(id)
        this.changed(id)
      }
    }, OPTIMISTIC_MS)
    this.overrides.set(id, {
      state: expected.state,
      attributes: expected.attributes,
      since: previous?.since ?? updatedAt(this.states.get(id)),
      timer,
    })
    this.changed(id)
  }

  /** A state newer than the one a call started from settles the call. */
  private confirm(id: string, state: HassState) {
    const override = this.overrides.get(id)
    if (override && updatedAt(state) > override.since) {
      this.clearOverride(id)
    }
  }

  private clearOverride(id: string) {
    const override = this.overrides.get(id)
    if (override) {
      clearTimeout(override.timer)
      this.overrides.delete(id)
    }
  }

  // Tracking: tiles say which entities they show, so the stream can follow
  // only those.

  track(id: string) {
    const count = this.tracked.get(id) ?? 0
    this.tracked.set(id, count + 1)
    if (count === 0) {
      notify(this.trackListeners)
    }
    return () => {
      const remaining = (this.tracked.get(id) ?? 1) - 1
      if (remaining > 0) {
        this.tracked.set(id, remaining)
      } else {
        this.tracked.delete(id)
      }
    }
  }

  trackedIds() {
    return [...this.tracked.keys()]
  }

  subscribeTracked = (listener: Listener) => subscribe(this.trackListeners, listener)

  dispose() {
    for (const override of this.overrides.values()) {
      clearTimeout(override.timer)
    }
    this.overrides.clear()
  }

  private changed(id: string) {
    this.views.delete(id)
    const listeners = this.entityListeners.get(id)
    if (listeners) {
      notify(listeners)
    }
  }

  private refreshIds() {
    const ids = [...this.states.keys()].sort(byId)
    if (ids.length !== this.ids.length || ids.some((id, index) => id !== this.ids[index])) {
      this.ids = ids
      notify(this.idsListeners)
    }
  }
}

function subscribe(listeners: Set<Listener>, listener: Listener) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

/** Orders entity IDs, for lists that must not change with arrival order. */
export const byId = (a: string, b: string) => a.localeCompare(b)

function notify(listeners: Set<Listener>) {
  for (const listener of [...listeners]) {
    listener()
  }
}
