export interface HealthResponse {
  status: string
  service: string
  env: string
  time: string
  version: {
    version: string
    commit: string
    buildDate: string
  }
  documents: string[]
}

export interface MetaResponse {
  name: string
  description: string
  environment: string
  url: string
  uiProxy: string
  /** my-home runs as a Home Assistant add-on, whose backups Home Assistant makes. */
  addon?: boolean
  version: {
    version: string
    commit: string
    buildDate: string
  }
}
