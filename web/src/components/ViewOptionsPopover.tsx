import { useEffect, useRef, useState } from 'react'
import type { ScopeState, ViewConfig } from '../types'
import { type ActiveViewLayout, normalizeViewLayout, shouldApplyOnlyUnread } from '../utils/viewConfig'

interface Props {
  open: boolean
  triggerRef?: React.RefObject<HTMLElement | null>
  scope: ScopeState
  feedArchivedOnly?: boolean
  config: ViewConfig
  isCustomFeed: boolean
  deviceKey: 'desktop' | 'mobile'
  onClose: () => void
  onChange: (next: ViewConfig, customForFeed: boolean) => void
  onResetToGlobal: () => void
}

const LAYOUT_OPTIONS: ReadonlyArray<{ id: ActiveViewLayout; label: string }> = [
  { id: 'list', label: '紧凑标题' },
  { id: 'magazine', label: '杂志' },
  { id: 'grid', label: '卡片网格' },
]

export function ViewOptionsPopover({
  open,
  triggerRef,
  scope,
  feedArchivedOnly = false,
  config,
  isCustomFeed,
  deviceKey,
  onClose,
  onChange,
  onResetToGlobal,
}: Props) {
  const [draftSummaryLines, setDraftSummaryLines] = useState(config.summary_lines)
  const popoverRef = useRef<HTMLDivElement | null>(null)
  const sliderTimerRef = useRef<number | null>(null)
  const latestRef = useRef({ config, isCustomFeed, onChange })
  latestRef.current = { config, isCustomFeed, onChange }

  useEffect(() => {
    setDraftSummaryLines(config.summary_lines)
  }, [config.summary_lines])

  useEffect(() => {
    return () => {
      if (sliderTimerRef.current !== null) {
        window.clearTimeout(sliderTimerRef.current)
      }
    }
  }, [])

  useEffect(() => {
    if (!open) return
    const onOutsidePointerOrContext = (e: Event) => {
      const target = e.target as Node | null
      if (!target) return
      if (popoverRef.current?.contains(target) || triggerRef?.current?.contains(target)) return
      onClose()
    }
    const onWindowBlur = () => {
      onClose()
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing && e.keyCode !== 229) {
        e.stopPropagation()
        e.stopImmediatePropagation()
        onClose()
      }
    }
    window.addEventListener('pointerdown', onOutsidePointerOrContext, true)
    window.addEventListener('contextmenu', onOutsidePointerOrContext, true)
    window.addEventListener('blur', onWindowBlur)
    window.addEventListener('keydown', onKey, true)
    return () => {
      window.removeEventListener('pointerdown', onOutsidePointerOrContext, true)
      window.removeEventListener('contextmenu', onOutsidePointerOrContext, true)
      window.removeEventListener('blur', onWindowBlur)
      window.removeEventListener('keydown', onKey, true)
    }
  }, [open, onClose, triggerRef])

  if (!open) return null
  const canCustomFeed = scope.scope === 'feed' && scope.targetId > 0
  const activeLayout = normalizeViewLayout(config.layout)
  const onlyUnreadApplicable = shouldApplyOnlyUnread(scope.scope, feedArchivedOnly, false)

  return (
    <div
      ref={popoverRef}
      onContextMenu={(e) => e.preventDefault()}
      className="absolute right-0 top-9 z-40 w-72 max-w-[calc(100vw-24px)] rounded-2xl border border-stone-200 bg-white p-4 shadow-xl dark:border-zinc-800 dark:bg-zinc-900"
      onClick={(e) => e.stopPropagation()}
    >
      <div className="mb-3 flex items-center justify-between">
        <span className="text-sm font-semibold">列表显示选项</span>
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
              onClick={() => onChange({ ...config }, true)}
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
        <div className="mb-1.5 text-xs font-medium text-stone-500 dark:text-zinc-400">视图模式</div>
        <div className="grid grid-cols-3 gap-1 rounded-xl bg-stone-100/80 p-1 text-xs dark:bg-zinc-800/80">
          {LAYOUT_OPTIONS.map((opt) => {
            const active = activeLayout === opt.id
            return (
              <button
                key={opt.id}
                type="button"
                aria-pressed={active}
                onClick={() => onChange({ ...config, layout: opt.id }, isCustomFeed)}
                className={`rounded-lg py-1.5 font-medium transition ${
                  active
                    ? 'bg-white text-teal-700 shadow-sm dark:bg-zinc-900 dark:text-teal-300'
                    : 'text-stone-600 hover:text-stone-900 dark:text-zinc-300 dark:hover:text-zinc-100'
                }`}
              >
                {opt.label}
              </button>
            )
          })}
        </div>
      </div>

      <div className="space-y-2.5 text-sm">
        <div>
          <label
            className={`flex items-center justify-between ${
              onlyUnreadApplicable ? 'cursor-pointer' : 'cursor-not-allowed opacity-60'
            }`}
            title={!onlyUnreadApplicable ? '当前视图默认展示全部文章' : undefined}
          >
            <span>只显示未读 (B)</span>
            <input
              type="checkbox"
              disabled={!onlyUnreadApplicable}
              checked={onlyUnreadApplicable && config.only_unread}
              onChange={(e) => onChange({ ...config, only_unread: e.target.checked }, isCustomFeed)}
            />
          </label>
          {!onlyUnreadApplicable && (
            <p className="mt-0.5 text-[11px] text-stone-400 dark:text-zinc-500">当前视图默认展示全部文章</p>
          )}
        </div>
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
        {activeLayout !== 'list' && (
          <label className="flex cursor-pointer items-center justify-between">
            <span>显示缩略图</span>
            <input
              type="checkbox"
              checked={config.show_thumbnail}
              onChange={(e) => onChange({ ...config, show_thumbnail: e.target.checked }, isCustomFeed)}
            />
          </label>
        )}
        <label className="flex cursor-pointer items-center justify-between">
          <span>在新页面打开源网页</span>
          <input
            type="checkbox"
            checked={config.open_in_new_tab}
            onChange={(e) => onChange({ ...config, open_in_new_tab: e.target.checked }, isCustomFeed)}
          />
        </label>
        {activeLayout === 'magazine' && (
          <div className="flex items-center justify-between">
            <span>摘要行数 ({draftSummaryLines})</span>
            <input
              type="range"
              aria-label="摘要行数"
              min={0}
              max={5}
              value={draftSummaryLines}
              onChange={(e) => {
                const nextLines = Number(e.target.value)
                setDraftSummaryLines(nextLines)
                if (sliderTimerRef.current !== null) {
                  window.clearTimeout(sliderTimerRef.current)
                }
                sliderTimerRef.current = window.setTimeout(() => {
                  sliderTimerRef.current = null
                  const { config: curCfg, isCustomFeed: curCustom, onChange: curChange } = latestRef.current
                  curChange({ ...curCfg, summary_lines: nextLines }, curCustom)
                }, 150)
              }}
              className="w-28 accent-teal-600"
            />
          </div>
        )}
      </div>
    </div>
  )
}
