import { useEffect } from 'react'
import type { ScopeState, ViewConfig, ViewLayout } from '../types'

interface Props {
  open: boolean
  scope: ScopeState
  config: ViewConfig
  isCustomFeed: boolean
  deviceKey: 'desktop' | 'mobile'
  onClose: () => void
  onChange: (next: ViewConfig, customForFeed: boolean) => void
  onResetToGlobal: () => void
}

const LAYOUTS: Array<{ value: ViewLayout; label: string }> = [
  { value: 'list', label: '列表' },
  { value: 'magazine', label: '杂志' },
  { value: 'columns', label: '多列' },
  { value: 'grid', label: '网格' },
]

export function ViewOptionsPopover({
  open,
  scope,
  config,
  isCustomFeed,
  deviceKey,
  onClose,
  onChange,
  onResetToGlobal,
}: Props) {
  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [open, onClose])

  if (!open) return null
  const canCustomFeed = scope.scope === 'feed' && scope.targetId > 0

  return (
    <div className="fixed inset-0 z-40" onClick={onClose}>
      <div
        className="absolute right-4 top-14 w-80 rounded-2xl border border-stone-200 bg-white p-4 shadow-xl dark:border-zinc-800 dark:bg-zinc-900"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="mb-3 flex items-center justify-between">
          <span className="text-sm font-semibold">视图选项</span>
          <span className="rounded bg-stone-100 px-2 py-0.5 text-xs text-stone-600 dark:bg-zinc-800 dark:text-zinc-300">
            {deviceKey === 'mobile' ? '移动端配置' : '桌面端配置'}
          </span>
        </div>

        {canCustomFeed && (
          <div className="mb-3 rounded-xl bg-stone-100/80 p-2 dark:bg-zinc-800/80">
            <div className="grid grid-cols-2 gap-1 text-xs">
              <button
                type="button"
                onClick={() => {
                  if (isCustomFeed) onResetToGlobal()
                }}
                className={`rounded-lg py-1.5 font-medium ${
                  !isCustomFeed ? 'bg-white shadow-sm dark:bg-zinc-700' : 'text-stone-500 hover:text-stone-800'
                }`}
              >
                全局视图
              </button>
              <button
                type="button"
                onClick={() => onChange(config, true)}
                className={`rounded-lg py-1.5 font-medium ${
                  isCustomFeed ? 'bg-white text-teal-600 shadow-sm dark:bg-zinc-700 dark:text-teal-400' : 'text-stone-500 hover:text-stone-800'
                }`}
              >
                自定义此源
              </button>
            </div>
            <p className="mt-1.5 text-[11px] text-stone-500 dark:text-zinc-400">
              使用自定义视图时，仅适用于「{scope.label}」。移动和桌面配置独立保存。
            </p>
          </div>
        )}

        <div className="mb-3">
          <div className="mb-1.5 text-xs font-medium text-stone-500">布局样式</div>
          <div className="grid grid-cols-4 gap-1">
            {LAYOUTS.map((l) => (
              <button
                key={l.value}
                type="button"
                onClick={() => onChange({ ...config, layout: l.value }, isCustomFeed)}
                className={`rounded-lg border py-1.5 text-xs font-medium ${
                  config.layout === l.value
                    ? 'border-teal-600 bg-teal-50 text-teal-700 dark:border-teal-500 dark:bg-teal-950/50 dark:text-teal-300'
                    : 'border-stone-200 hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800'
                }`}
              >
                {l.label}
              </button>
            ))}
          </div>
        </div>

        <div className="space-y-2.5 text-sm">
          <label className="flex cursor-pointer items-center justify-between">
            <span>从旧到新排序</span>
            <input
              type="checkbox"
              checked={config.sort_asc}
              onChange={(e) => onChange({ ...config, sort_asc: e.target.checked }, isCustomFeed)}
            />
          </label>
          <label className="flex cursor-pointer items-center justify-between">
            <span>滚动标记为已读</span>
            <input
              type="checkbox"
              checked={config.mark_read_on_scroll}
              onChange={(e) => onChange({ ...config, mark_read_on_scroll: e.target.checked }, isCustomFeed)}
            />
          </label>
          <label className="flex cursor-pointer items-center justify-between">
            <span>显示缩略图</span>
            <input
              type="checkbox"
              checked={config.show_thumbnail}
              onChange={(e) => onChange({ ...config, show_thumbnail: e.target.checked }, isCustomFeed)}
            />
          </label>
          <label className="flex cursor-pointer items-center justify-between">
            <span>在新页面打开源网页</span>
            <input
              type="checkbox"
              checked={config.open_in_new_tab}
              onChange={(e) => onChange({ ...config, open_in_new_tab: e.target.checked }, isCustomFeed)}
            />
          </label>
          <div className="flex items-center justify-between">
            <span>摘要行数 ({config.summary_lines})</span>
            <input
              type="range"
              min={0}
              max={5}
              value={config.summary_lines}
              onChange={(e) => onChange({ ...config, summary_lines: Number(e.target.value) }, isCustomFeed)}
              className="w-28 accent-teal-600"
            />
          </div>
        </div>
      </div>
    </div>
  )
}
