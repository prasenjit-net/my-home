import { createContext } from 'react'
import type { HomeStore } from './store'

export const HomeStoreContext = createContext<HomeStore | null>(null)
