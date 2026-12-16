import { useEffect } from 'react'
import type { ScopeState, ViewConfig } from '../types'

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
    <>
      <div className="fixed inset-0 z-30" onClick={onClose} />
      <div
        className="absolute right-0 top-9 z-40 w-72 rounded-2xl border border-stone-200 bg-white p-4 shadow-xl dark:border-zinc-800 dark:bg-zinc-900"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="mb-3 flex items-center justify-between">
          <span className="text-sm font-semibold">视图选项 · 杂志视图</span>
          <span className="rounded bg-stone-100 px-2 py-0.5 text-[11px] text-stone-600 dark:bg-zinc-800 dark:text-zinc-300">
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
                onClick={() => onChange({ ...config, layout: 'magazine' }, true)}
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

        <div className="space-y-2.5 text-sm">
          <label className="flex cursor-pointer items-center justify-between">
            <span>只显示未读 (B)</span>
            <input
              type="checkbox"
              checked={config.only_unread}
              onChange={(e) => onChange({ ...config, layout: 'magazine', only_unread: e.target.checked }, isCustomFeed)}
            />
          </label>
          <label className="flex cursor-pointer items-center justify-between">
            <span>从旧到新排序</span>
            <input
              type="checkbox"
              checked={config.sort_asc}
              onChange={(e) => onChange({ ...config, layout: 'magazine', sort_asc: e.target.checked }, isCustomFeed)}
            />
          </label>
          <label className="flex cursor-pointer items-center justify-between">
            <span>滚动标记为已读</span>
            <input
              type="checkbox"
              checked={config.mark_read_on_scroll}
              onChange={(e) => onChange({ ...config, layout: 'magazine', mark_read_on_scroll: e.target.checked }, isCustomFeed)}
            />
          </label>
          <label className="flex cursor-pointer items-center justify-between">
            <span>显示缩略图</span>
            <input
              type="checkbox"
              checked={config.show_thumbnail}
              onChange={(e) => onChange({ ...config, layout: 'magazine', show_thumbnail: e.target.checked }, isCustomFeed)}
            />
          </label>
          <label className="flex cursor-pointer items-center justify-between">
            <span>在新页面打开源网页</span>
            <input
              type="checkbox"
              checked={config.open_in_new_tab}
              onChange={(e) => onChange({ ...config, layout: 'magazine', open_in_new_tab: e.target.checked }, isCustomFeed)}
            />
          </label>
          <div className="flex items-center justify-between">
            <span>摘要行数 ({config.summary_lines})</span>
            <input
              type="range"
              min={0}
              max={5}
              value={config.summary_lines}
              onChange={(e) => onChange({ ...config, layout: 'magazine', summary_lines: Number(e.target.value) }, isCustomFeed)}
              className="w-28 accent-teal-600"
            />
          </div>
        </div>
      </div>
    </>
  )
}
