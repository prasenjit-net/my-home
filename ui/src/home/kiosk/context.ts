import { createContext, useContext } from 'react'

export interface KioskSettings {
  /** True when the dashboard was opened with ?kiosk. */
  enabled: boolean
}

export const KioskContext = createContext<KioskSettings>({ enabled: false })

/** Whether the dashboard is running as a wall tablet. Dashboards hide links
 * away from it, such as back to the list, while it is. */
export const useKiosk = () => useContext(KioskContext)
