import { CircleCheck, CircleX, Mic } from 'lucide-react'
import type { AgentMessage } from '../services/agent'

export default function ChatMessage({ message }: { message: AgentMessage }) {
  const isUser = message.role === 'user'
  return (
    <li className={`flex ${isUser ? 'justify-end' : 'justify-start'}`}>
      <article className={`max-w-[92%] rounded-2xl px-4 py-3 text-sm leading-relaxed sm:max-w-[85%] ${isUser ? 'bg-primary-700 text-white' : 'bg-gray-100 text-slate-900 dark:bg-slate-800 dark:text-slate-100'}`}>
        <h3 className="flex items-center gap-1.5 text-xs font-semibold">
          {isUser ? 'You' : 'Agent'}
          {message.spoken && <><Mic aria-hidden="true" className="h-3 w-3" /><span className="sr-only">(spoken)</span></>}
        </h3>
        <p className="mt-1 whitespace-pre-wrap wrap-break-word">{message.text}</p>
        {message.tools && message.tools.length > 0 && (
          <details className="mt-3 border-t border-slate-200 pt-2 dark:border-slate-700">
            <summary className="cursor-pointer text-xs font-semibold">Tools used ({message.tools.length})</summary>
            <ul className="mt-2 space-y-1.5 text-xs">
              {message.tools.map((call, index) => (
                <li key={index} className="flex flex-wrap items-center gap-2">
                  {call.ok ? <CircleCheck aria-label="Succeeded" className="h-3.5 w-3.5 text-emerald-700 dark:text-emerald-300" /> : <CircleX aria-label="Failed" className="h-3.5 w-3.5 text-red-700 dark:text-red-300" />}
                  <code className="break-all">{call.name}</code>
                  <span className="text-slate-600 dark:text-slate-300">{call.source}</span>
                </li>
              ))}
            </ul>
          </details>
        )}
        {message.notices?.map((notice) => (
          <p key={notice} className="mt-2 text-xs text-amber-800 dark:text-amber-300">{notice}</p>
        ))}
      </article>
    </li>
  )
}
