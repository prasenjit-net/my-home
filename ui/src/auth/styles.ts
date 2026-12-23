export const primaryButton = 'inline-flex min-h-11 shrink-0 items-center justify-center gap-2 whitespace-nowrap rounded-xl bg-primary-700 px-4 text-sm font-semibold text-white hover:bg-primary-800 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-600 disabled:cursor-not-allowed disabled:opacity-50'

export const secondaryButton = 'inline-flex min-h-11 shrink-0 items-center justify-center gap-2 whitespace-nowrap rounded-xl border border-gray-300 px-4 text-sm font-semibold hover:bg-gray-50 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-600 disabled:cursor-not-allowed disabled:opacity-50 dark:border-slate-700 dark:hover:bg-slate-800'

/** The look of text boxes and selects, without a height or width. */
export const control = 'block rounded-xl border border-gray-300 bg-white px-3 text-sm text-gray-900 placeholder:text-gray-400 focus:border-primary-600 focus:outline-hidden focus:ring-2 focus:ring-primary-600/30 disabled:cursor-not-allowed disabled:bg-gray-100 disabled:text-gray-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100 dark:disabled:bg-slate-900 dark:disabled:text-slate-500'

/** A one-line text box. Its height is set, not left to padding, so it matches
 * the buttons and selects beside it: browsers size each kind of control
 * differently from the same padding. Use Select for a select. */
export const input = `${control} h-11 w-full`

export const label = 'block text-sm font-medium text-gray-700 dark:text-slate-300'

export const card = 'rounded-xl border border-gray-200 bg-white p-6 shadow-xs dark:border-slate-800 dark:bg-slate-900'

export const errorText = 'rounded-lg bg-red-50 px-3 py-2 text-sm text-red-700 dark:bg-red-950/50 dark:text-red-300'
