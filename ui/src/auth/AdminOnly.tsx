import type { ReactNode } from 'react'
import { Navigate } from 'react-router-dom'
import { useAuth } from './context'

/** Shows children to admins and sends anyone else to the dashboard. The server refuses them anyway. */
export default function AdminOnly({ children }: { children: ReactNode }) {
  const { user } = useAuth()
  return user.role === 'admin' ? children : <Navigate to="/dashboard" replace />
}
