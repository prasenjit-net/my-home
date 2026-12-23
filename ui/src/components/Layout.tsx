import { useEffect, useMemo, useState } from 'react'
import { NavLink, Outlet } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { BookOpen, DatabaseBackup, LayoutDashboard, ListChecks, LogOut, Menu, MessageSquare, Moon, Monitor, Settings, Sun, UserRound, Users, X } from 'lucide-react'
import clsx from 'clsx'
import { LogoFull } from './Logo'
import { useAuth } from '../auth/context'
import { metaApi } from '../services/api'
import { tasksApi } from '../services/tasks'
import { applyTheme, getInitialTheme, themeStorageKey, type ThemeMode } from '../theme'

const allNavItems = [
  { to: '/dashboard', label: 'Dashboard', icon: LayoutDashboard, adminOnly: false },
  { to: '/agent', label: 'Agent', icon: MessageSquare, adminOnly: false },
  { to: '/tasks', label: 'Tasks', icon: ListChecks, adminOnly: false },
  { to: '/users', label: 'People', icon: Users, adminOnly: true },
  { to: '/backup', label: 'Backup', icon: DatabaseBackup, adminOnly: true, notInAddOn: true },
  { to: '/settings', label: 'Settings', icon: Settings, adminOnly: false },
]

const appRepoUrl = 'https://github.com/prasenjit-net/my-home'

/** The signed-in user, linking to their account settings, and a sign-out button for a local account. */
function SignedInAs({ onNavigate }: { onNavigate: () => void }) {
  const { user, signOut } = useAuth()
  return (
    <div className="flex items-center gap-2 border-t border-gray-200 px-4 py-3 dark:border-slate-800">
      <NavLink to="/settings" onClick={onNavigate} className="flex min-w-0 flex-1 items-center gap-2 rounded-lg px-2 py-1.5 text-sm hover:bg-gray-100 dark:hover:bg-slate-800">
        <UserRound aria-hidden="true" className="h-5 w-5 shrink-0 text-gray-500 dark:text-slate-400" />
        <span className="min-w-0">
          <span className="block truncate font-medium text-gray-900 dark:text-slate-100">{user.display_name}</span>
          <span className="block text-xs text-gray-500 dark:text-slate-400">{user.role === 'admin' ? 'Admin' : 'User'}</span>
        </span>
      </NavLink>
      {/* Home Assistant signs its users in here, so only it can sign them out. */}
      {user.source === 'local' && <button
        type="button"
        onClick={() => void signOut()}
        className="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-100"
        aria-label="Sign out"
        title="Sign out"
      >
        <LogOut className="h-4 w-4" />
      </button>}
    </div>
  )
}

export default function Layout() {
  const { user } = useAuth()
  const [themeMode, setThemeMode] = useState<ThemeMode>(getInitialTheme)
  const [isDrawerOpen, setIsDrawerOpen] = useState(false)
  const { data: meta } = useQuery({
    queryKey: ['meta'],
    queryFn: metaApi.get,
    staleTime: Infinity,
  })
  // An add-on leaves backups to Home Assistant.
  const navItems = allNavItems.filter((item) =>
    (!item.adminOnly || user.role === 'admin') && !(item.notInAddOn && meta?.addon))

  const { data: problems } = useQuery({
    queryKey: ['tasks', 'problems'],
    queryFn: tasksApi.problems,
    refetchInterval: 30000,
    retry: false,
  })
  const badge = (to: string) => to === '/tasks' && problems && problems.total > 0 && (
    <span className="ml-auto rounded-full bg-red-600 px-2 py-0.5 text-xs font-semibold text-white" aria-label={`${problems.total} unacknowledged task problems`}>
      {problems.total}
    </span>
  )

  useEffect(() => {
    applyTheme(themeMode)
    window.localStorage.setItem(themeStorageKey, themeMode)
  }, [themeMode])

  useEffect(() => {
    document.title = meta?.name || 'my-home'
  }, [meta?.name])

  useEffect(() => {
    if (!isDrawerOpen) {
      return
    }

    document.body.style.overflow = 'hidden'
    return () => {
      document.body.style.overflow = ''
    }
  }, [isDrawerOpen])

  const themeOptions = useMemo(
    () => [
      { value: 'light' as const, label: 'Light', icon: Sun },
      { value: 'system' as const, label: 'System', icon: Monitor },
      { value: 'dark' as const, label: 'Dark', icon: Moon },
    ],
    [],
  )

  return (
    <div className="flex h-screen overflow-hidden bg-gray-50 text-gray-900 dark:bg-slate-950 dark:text-slate-100">
      <aside className="hidden h-screen w-64 flex-col border-r border-gray-200 bg-white lg:flex dark:border-slate-800 dark:bg-slate-900">
        <div className="flex h-16 items-center border-b border-gray-200 px-5 dark:border-slate-800">
          <LogoFull iconSize={36} />
        </div>

        <nav className="flex-1 overflow-y-auto px-4 py-6">
          <ul className="space-y-1">
            {navItems.map((item) => (
              <li key={item.to}>
                <NavLink
                  to={item.to}
                  onClick={() => setIsDrawerOpen(false)}
                  className={({ isActive }) =>
                    clsx(
                      'flex items-center rounded-lg px-4 py-2.5 text-sm font-medium transition-colors',
                      isActive
                        ? 'bg-primary-50 text-primary-700 dark:bg-primary-900/30 dark:text-primary-200'
                        : 'text-gray-600 hover:bg-gray-100 hover:text-gray-900 dark:text-slate-300 dark:hover:bg-slate-800 dark:hover:text-slate-100',
                    )
                  }
                >
                  <item.icon className="mr-3 h-5 w-5" />
                  {item.label}
                  {badge(item.to)}
                </NavLink>
              </li>
            ))}
            <li>
              <a
                href={appRepoUrl}
                target="_blank"
                rel="noreferrer"
                onClick={() => setIsDrawerOpen(false)}
                className="flex items-center rounded-lg px-4 py-2.5 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-slate-300 dark:hover:bg-slate-800 dark:hover:text-slate-100"
              >
                <BookOpen className="mr-3 h-5 w-5" />
                App Repo
              </a>
            </li>
          </ul>
        </nav>

        <div className="mt-auto">
          <div className="px-4 pb-4">
            <div className="mb-2 text-xs font-semibold text-gray-500 dark:text-slate-400">Theme</div>
            <div className="grid grid-cols-3 gap-1 rounded-lg bg-gray-100 p-1 dark:bg-slate-800">
              {themeOptions.map((option) => (
                <button
                  key={option.value}
                  type="button"
                  onClick={() => setThemeMode(option.value)}
                  className={clsx(
                    'flex items-center justify-center gap-1 rounded-md px-2 py-1 text-xs font-medium transition-colors',
                    themeMode === option.value
                      ? 'bg-white text-gray-900 shadow-xs dark:bg-slate-700 dark:text-slate-100'
                      : 'text-gray-500 hover:text-gray-900 dark:text-slate-400 dark:hover:text-slate-100',
                  )}
                >
                  <option.icon className="h-3.5 w-3.5" />
                  {option.label}
                </button>
              ))}
            </div>
          </div>

          <SignedInAs onNavigate={() => setIsDrawerOpen(false)} />

          <div className="border-t border-gray-200 p-4 dark:border-slate-800">
            <div className="text-xs text-gray-500 dark:text-slate-400">
              <p className="font-medium">{meta?.name ?? 'my-home'}</p>
              <p>{meta?.description ?? 'Home automation, AI assistant, and voice conversations'}</p>
            </div>
          </div>
        </div>
      </aside>

      <div className="flex flex-1 flex-col overflow-hidden">
        <header className="border-b border-gray-200 bg-white px-4 py-3 lg:hidden dark:border-slate-800 dark:bg-slate-900">
          <div className="flex items-center justify-between gap-4">
            <button
              type="button"
              onClick={() => setIsDrawerOpen(true)}
              className="inline-flex h-10 w-10 items-center justify-center rounded-lg border border-gray-200 text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800 dark:hover:text-slate-100"
              aria-label="Open navigation"
              aria-expanded={isDrawerOpen}
              aria-controls="mobile-navigation"
            >
              <Menu className="h-5 w-5" />
            </button>
            <LogoFull iconSize={32} />
            <div className="flex items-center gap-1 rounded-lg bg-gray-100 p-1 dark:bg-slate-800">
              {themeOptions.map((option) => (
                <button
                  key={option.value}
                  type="button"
                  onClick={() => setThemeMode(option.value)}
                  className={clsx(
                    'rounded-md px-2 py-1 text-xs font-medium transition-colors',
                    themeMode === option.value
                      ? 'bg-white text-gray-900 dark:bg-slate-700 dark:text-slate-100'
                      : 'text-gray-500 dark:text-slate-400',
                  )}
                >
                  {option.label}
                </button>
              ))}
            </div>
          </div>
        </header>

        <div
          className={clsx(
            'fixed inset-0 z-40 bg-slate-950/40 backdrop-blur-xs transition-opacity lg:hidden',
            isDrawerOpen ? 'pointer-events-auto opacity-100' : 'pointer-events-none opacity-0',
          )}
          onClick={() => setIsDrawerOpen(false)}
        />

        <aside
          id="mobile-navigation"
          className={clsx(
            'fixed inset-y-0 left-0 z-50 flex w-72 max-w-[85vw] flex-col border-r border-gray-200 bg-white shadow-2xl transition-transform duration-200 ease-out lg:hidden dark:border-slate-800 dark:bg-slate-900',
            isDrawerOpen ? 'translate-x-0' : '-translate-x-full',
          )}
          aria-hidden={!isDrawerOpen}
        >
          <div className="flex h-16 items-center justify-between border-b border-gray-200 px-5 dark:border-slate-800">
            <LogoFull iconSize={34} />
            <button
              type="button"
              onClick={() => setIsDrawerOpen(false)}
              className="inline-flex h-9 w-9 items-center justify-center rounded-lg text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-100"
              aria-label="Close navigation"
            >
              <X className="h-5 w-5" />
            </button>
          </div>

          <nav className="flex-1 overflow-y-auto px-4 py-6">
            <ul className="space-y-1">
              {navItems.map((item) => (
                <li key={item.to}>
                  <NavLink
                    to={item.to}
                    onClick={() => setIsDrawerOpen(false)}
                    className={({ isActive }) =>
                      clsx(
                        'flex items-center rounded-lg px-4 py-2.5 text-sm font-medium transition-colors',
                        isActive
                          ? 'bg-primary-50 text-primary-700 dark:bg-primary-900/30 dark:text-primary-200'
                          : 'text-gray-600 hover:bg-gray-100 hover:text-gray-900 dark:text-slate-300 dark:hover:bg-slate-800 dark:hover:text-slate-100',
                      )
                    }
                  >
                    <item.icon className="mr-3 h-5 w-5" />
                    {item.label}
                    {badge(item.to)}
                  </NavLink>
                </li>
              ))}
              <li>
                <a
                  href={appRepoUrl}
                  target="_blank"
                  rel="noreferrer"
                  onClick={() => setIsDrawerOpen(false)}
                  className="flex items-center rounded-lg px-4 py-2.5 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-slate-300 dark:hover:bg-slate-800 dark:hover:text-slate-100"
                >
                  <BookOpen className="mr-3 h-5 w-5" />
                  App Repo
                </a>
              </li>
            </ul>
          </nav>

          <SignedInAs onNavigate={() => setIsDrawerOpen(false)} />

          <div className="border-t border-gray-200 p-4 text-xs text-gray-500 dark:border-slate-800 dark:text-slate-400">
            <p className="font-medium">{meta?.name ?? 'my-home'}</p>
            <p>{meta?.description ?? 'Home automation, AI assistant, and voice conversations'}</p>
          </div>
        </aside>

        <main className="flex-1 overflow-y-auto">
          <Outlet />
        </main>
      </div>
    </div>
  )
}
