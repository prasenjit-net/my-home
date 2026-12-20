import { useQuery } from '@tanstack/react-query'
import { homeAssistantApi } from '../services/homeAssistant'

export default function HomeAssistantHealth() {
  const status = useQuery({ queryKey: ['home-assistant', 'status'], queryFn: homeAssistantApi.status, refetchInterval: 10000 })
  const data = status.data
  const label = !data ? 'Checking…' : !data.configured ? 'Not configured' : data.synced ? 'Connected' : data.connected ? 'Syncing…' : 'Disconnected'
  const tone = data?.synced ? 'bg-emerald-500' : data?.connected ? 'animate-pulse bg-amber-500' : 'bg-red-500'
  return (
    <p role="status" className="flex items-center gap-2 text-sm text-gray-600 dark:text-slate-300">
      <span className={`h-2 w-2 rounded-full ${tone}`} />
      Home Assistant: {label}
      {data?.error && !data.connected && <span className="text-xs text-red-700 dark:text-red-300">· {data.error}</span>}
    </p>
  )
}
