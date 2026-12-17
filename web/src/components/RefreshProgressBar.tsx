import type { RefreshBarState } from '../types'

export function RefreshStatusBadge({
  refreshBar,
  surface = 'light',
}: {
  refreshBar?: RefreshBarState | null
  surface?: 'light' | 'muted'
}) {
  if (!refreshBar) return null
  const inactiveCls =
    surface === 'muted'
      ? 'bg-stone-200/80 text-stone-600 dark:bg-zinc-800 dark:text-zinc-300'
      : 'bg-stone-100 text-stone-600 dark:bg-zinc-800 dark:text-zinc-300'
  return (
    <span
      className={`shrink-0 truncate rounded-full px-1.5 py-0.5 text-[10px] font-medium tabular-nums transition-opacity duration-300 ${
        refreshBar.active
          ? 'bg-teal-50 text-teal-700 dark:bg-teal-950/60 dark:text-teal-300'
          : inactiveCls
      }`}
    >
      {refreshBar.label}
    </span>
  )
}

export function RefreshProgressLine({ refreshBar }: { refreshBar?: RefreshBarState | null }) {
  if (!refreshBar?.active) return null
  const pct = Math.max(5, Math.min(100, Math.round((refreshBar.completed / Math.max(1, refreshBar.total)) * 100)))
  return (
    <div className="pointer-events-none absolute bottom-0 left-0 right-0 h-0.5 overflow-hidden bg-teal-500/15">
      <div
        style={{ width: refreshBar.indeterminate ? '100%' : `${pct}%` }}
        className={`h-full bg-teal-500 transition-[width] duration-300 ${refreshBar.indeterminate ? 'animate-pulse' : ''}`}
      />
    </div>
  )
}
