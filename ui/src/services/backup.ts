import { API_BASE, handleResponse } from './api'

/** Rows in each table, keyed by table name, such as users, tasks, and runs. */
export type TableCounts = Record<string, number>

export interface BackupSummary {
  created_at: string
  created_by: string
  app_version: string
  schema: { tasks: number; auth: number }
  counts: TableCounts
}

/** A backup the server checked and holds until it is confirmed or cancelled. */
export interface StagedRestore {
  token: string
  expires_at: string
  backup: BackupSummary
  /** Admins in the backup who can sign in. */
  admins: number
  /** What this server holds now. */
  current: TableCounts
  /** empty: nothing to lose yet. replace: the server's data is wiped. */
  mode: 'empty' | 'replace'
  requires_password: boolean
}

export interface RestoreResult {
  restored: true
  counts: TableCounts
  warning?: string
}

const json = { 'Content-Type': 'application/json' }

/** The upload expired, was cancelled, or was replaced: choose the file again. */
export class UploadExpiredError extends Error {}

export const backupApi = {
  /** Downloads a backup and hands it to the browser to save. Returns the file name. */
  download: async (): Promise<string> => {
    const response = await fetch(`${API_BASE}/admin/backup`)
    if (!response.ok) await handleResponse(response)
    const blob = await response.blob()
    const name = /filename="([^"]+)"/.exec(response.headers.get('Content-Disposition') ?? '')?.[1] ?? 'my-home-backup.zip'
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = name
    document.body.append(link)
    link.click()
    link.remove()
    // Some browsers start the download after click returns.
    setTimeout(() => URL.revokeObjectURL(url), 60_000)
    return name
  },
  /**
   * Uploads a backup, the zip file or the JSON file inside it, to be checked.
   * Nothing changes until it is confirmed. The server tells zip from JSON by
   * the file's contents, since browsers label zip files differently.
   */
  upload: async (file: File) =>
    handleResponse<StagedRestore>(
      await fetch(`${API_BASE}/admin/restore`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/octet-stream' },
        body: file,
      }),
    ),
  confirm: async (token: string, password: string) => {
    const response = await fetch(`${API_BASE}/admin/restore/${encodeURIComponent(token)}`, {
      method: 'POST',
      headers: json,
      body: JSON.stringify({ password }),
    })
    if (response.status === 404) {
      const message = await handleResponse(response).catch((error: Error) => error.message)
      throw new UploadExpiredError(String(message))
    }
    return handleResponse<RestoreResult>(response)
  },
  cancel: async (token: string) => {
    await fetch(`${API_BASE}/admin/restore/${encodeURIComponent(token)}`, { method: 'DELETE' })
  },
}

/** The upload limit, the same as the server's. */
export const maxUploadBytes = 100 * 1024 * 1024

const plural = (n: number, one: string, many: string) => (n === 1 ? `1 ${one}` : `${n.toLocaleString()} ${many}`)

/** Says what counts holds, such as "3 people, 12 tasks and 4,210 runs". */
export function describeCounts(counts: TableCounts): string {
  return `${plural(counts.users ?? 0, 'person', 'people')}, ${plural(counts.tasks ?? 0, 'task', 'tasks')} and ${plural(counts.runs ?? 0, 'run', 'runs')}`
}
