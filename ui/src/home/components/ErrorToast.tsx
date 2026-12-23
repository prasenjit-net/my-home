import { useEffect } from 'react'
import { AlertTriangle, X } from 'lucide-react'
import { useHomeError } from '../hooks'

const DISMISS_AFTER_MS = 6000

/** Shows why the latest change failed. The dashboard has already gone back
 * to Home Assistant's state. */
export default function ErrorToast() {
  const [error, dismiss] = useHomeError()

  useEffect(() => {
    if (!error) {
      return
    }
    const timer = setTimeout(() => dismiss(error.id), DISMISS_AFTER_MS)
    return () => clearTimeout(timer)
  }, [error, dismiss])

  if (!error) {
    return null
  }
  return (
    <div
      role="alert"
      className="fixed inset-x-4 bottom-6 z-50 mx-auto flex max-w-md items-start gap-3 rounded-2xl bg-red-600 px-4 py-3 text-sm text-white shadow-2xl"
    >
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden />
      <p className="flex-1">{error.message}</p>
      <button type="button" onClick={() => dismiss(error.id)} className="-m-1 rounded-lg p-1 hover:bg-white/15" aria-label="Dismiss">
        <X className="h-4 w-4" />
      </button>
    </div>
  )
}
