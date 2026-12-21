import { Navigate, Route, Routes } from 'react-router-dom'
import AdminOnly from './auth/AdminOnly'
import Layout from './components/Layout'
import AgentPage from './pages/AgentPage'
import BackupPage from './pages/BackupPage'
import DashboardPage from './pages/DashboardPage'
import DashboardViewPage from './pages/DashboardViewPage'
import SettingsPage from './pages/SettingsPage'
import TaskDetailPage from './pages/TaskDetailPage'
import TasksPage from './pages/TasksPage'
import UsersPage from './pages/UsersPage'

function App() {
  return (
    <Routes>
      <Route path="d/:slug" element={<DashboardViewPage />} />
      <Route path="/" element={<Layout />}>
        <Route index element={<Navigate to="/dashboard" replace />} />
        <Route path="dashboard" element={<DashboardPage />} />
        <Route path="dashboards" element={<Navigate to="/dashboard" replace />} />
        <Route path="examples" element={<Navigate to="/dashboard" replace />} />
        <Route path="light-events" element={<Navigate to="/dashboard" replace />} />
        <Route path="agent" element={<AgentPage />} />
        <Route path="tasks" element={<TasksPage />} />
        <Route path="tasks/:id" element={<TaskDetailPage />} />
        <Route path="voice" element={<Navigate to="/agent" replace />} />
        <Route path="settings" element={<SettingsPage />} />
        <Route path="users" element={<AdminOnly><UsersPage /></AdminOnly>} />
        <Route path="backup" element={<AdminOnly><BackupPage /></AdminOnly>} />
      </Route>
    </Routes>
  )
}

export default App
