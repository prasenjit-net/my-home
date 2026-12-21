import { createContext, useContext } from 'react'
import type { KioskOptions } from './options'

export interface KioskSettings {
  /** True when the dashboard was opened with ?kiosk. */
  enabled: boolean
  options?: KioskOptions
}

export const KioskContext = createContext<KioskSettings>({ enabled: false })

/** Whether the dashboard is running as a wall tablet. Dashboards hide links
 * away from it, such as back to the list, while it is. */
export const useKiosk = () => useContext(KioskContext)
