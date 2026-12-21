import { useQuery } from '@tanstack/react-query'
import { useAuth } from '../auth/context'
import { homeAssistantApi } from '../services/homeAssistant'

export default function HomeAssistantHealth() {
  const { user } = useAuth()
  const status = useQuery({ queryKey: ['home-assistant', 'status'], queryFn: homeAssistantApi.status, refetchInterval: 10000 })
  const data = status.data
  const label = !data ? 'Checking…' : !data.configured ? 'Not configured' : data.synced ? 'Connected' : data.connected ? 'Syncing…' : 'Disconnected'
  const tone = data?.synced ? 'bg-emerald-500' : data?.connected ? 'animate-pulse bg-amber-500' : 'bg-red-500'
  return (
    <div className="space-y-1">
      <p role="status" className="flex items-center gap-2 text-sm text-gray-600 dark:text-slate-300">
        <span className={`h-2 w-2 rounded-full ${tone}`} />
        Home Assistant: {label}
        {data?.error && !data.connected && <span className="text-xs text-red-700 dark:text-red-300">· {data.error}</span>}
      </p>
      {user.role === 'admin' && data?.token_is_admin && (
        <p className="text-xs text-amber-800 dark:text-amber-300">
          The Home Assistant token belongs to {data.token_user ? `${data.token_user}, ` : ''}an administrator. Give my-home a token from a
          user that isn't one, so a stolen token can't change Home Assistant's own settings.
        </p>
      )}
    </div>
  )
}
