import {
  ChevronLeft,
  Download,
  Highlighter,
  Loader2,
  PanelLeftOpen,
  Search,
  Trash2,
} from 'lucide-react'
import { memo, useRef, useState } from 'react'
import { isMacDesktopApp } from '../platform/bridge'
import type { EntryAnnotationItem } from '../types'
import { ANNOTATION_COLORS } from '../utils/annotations'
import { formatRelativeTime } from '../utils/viewConfig'
import { MentionText } from './MentionText'

interface Props {
  annotations: EntryAnnotationItem[]
  total: number
  loading: boolean
  searchQuery: string
  focusSearchSeq?: number
  sidebarCollapsed: boolean
  macInset?: boolean
  width?: number
  selectedEntryId: number | null
  selectedAnnotationId?: number | null
  onOpenSearch?: () => void
  onSearchChange: (q: string) => void
  onExpandSidebar: () => void
  onMobileBack: () => void
  onSelectAnnotation: (item: EntryAnnotationItem) => void
  onOpenLinkedEntry?: (entryId: number) => void
  onJumpToFeed?: (feedId: number, feedTitle: string) => void
  onDeleteAnnotation: (id: number) => Promise<void> | void
  onLoadMore: () => void
  exporting?: boolean
  exportUnsupportedReason?: string
  onExportAllMarkdown?: () => void
}

export const AnnotationsList = memo(function AnnotationsList({
  annotations,
  total,
  loading,
  searchQuery,
  sidebarCollapsed,
  macInset,
  width,
  selectedEntryId,
  selectedAnnotationId = null,
  onOpenSearch,
  onExpandSidebar,
  onMobileBack,
  onSelectAnnotation,
  onOpenLinkedEntry,
  onJumpToFeed,
  onDeleteAnnotation,
  onLoadMore,
  exporting = false,
  exportUnsupportedReason = '',
  onExportAllMarkdown,
}: Props) {
  const exportDisabled = Boolean(exporting || exportUnsupportedReason || total === 0)
  const exportTitle = exportUnsupportedReason
    ? exportUnsupportedReason
    : total === 0
      ? '暂无划线或笔记可导出'
      : '导出全部划线与笔记（.md）'
  const [deletingIds, setDeletingIds] = useState<Record<number, boolean>>({})
  const deletingIdsRef = useRef<Set<number>>(new Set())
  const macDesktop = isMacDesktopApp()
  const showMacInset = macInset ?? (macDesktop && sidebarCollapsed)
  const remaining = Math.max(0, total - annotations.length)

  const handleDelete = async (e: React.MouseEvent, id: number) => {
    e.stopPropagation()
    if (deletingIdsRef.current.has(id)) return
    deletingIdsRef.current.add(id)
    setDeletingIds((prev) => ({ ...prev, [id]: true }))
    try {
      await onDeleteAnnotation(id)
    } finally {
      deletingIdsRef.current.delete(id)
      setDeletingIds((prev) => {
        const next = { ...prev }
        delete next[id]
        return next
      })
    }
  }

  return (
    <section
      style={width ? { ['--fw-list-w' as string]: `${width}px` } : undefined}
      className="relative flex h-full w-full flex-col border-r border-stone-200 bg-white dark:border-zinc-800 dark:bg-zinc-950 md:w-[var(--fw-list-w,384px)] md:shrink-0"
    >
      {/* Top Toolbar */}
      <div
        data-tauri-drag-region={macDesktop ? '' : undefined}
        className={`flex h-12 shrink-0 items-center justify-between gap-2 border-b border-stone-200 px-3 dark:border-zinc-800 ${
          showMacInset ? 'pl-[76px]' : ''
        }`}
      >
        <div
          data-tauri-drag-region={macDesktop ? '' : undefined}
          className="flex min-w-0 items-center gap-1.5"
        >
          <button
            type="button"
            onClick={onMobileBack}
            className="rounded-lg p-1 text-stone-500 hover:bg-stone-100 md:hidden dark:hover:bg-zinc-800"
            title="返回订阅栏"
          >
            <ChevronLeft className="h-5 w-5" />
          </button>
          {sidebarCollapsed && (
            <button
              type="button"
              onClick={onExpandSidebar}
              className="hidden rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 md:inline-flex dark:hover:bg-zinc-800"
              title="展开侧边栏 (S)"
            >
              <PanelLeftOpen className="h-4 w-4" />
            </button>
          )}
          <Highlighter className="pointer-events-none h-4 w-4 shrink-0 text-amber-500" />
          <h1 className="pointer-events-none truncate text-sm font-semibold">划线与笔记</h1>
          <span className="pointer-events-none shrink-0 text-xs text-stone-400">{total}</span>
        </div>
        <div className="flex shrink-0 items-center gap-0.5">
          {onExportAllMarkdown && (
            <button
              type="button"
              disabled={exportDisabled}
              onClick={onExportAllMarkdown}
              title={exportTitle}
              aria-label="导出全部划线与笔记（.md）"
              className="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg text-stone-500 hover:bg-stone-100 disabled:cursor-not-allowed disabled:opacity-50 dark:text-zinc-400 dark:hover:bg-zinc-800"
            >
              {exporting ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}
            </button>
          )}
          {onOpenSearch && (
            <button
              type="button"
              onClick={onOpenSearch}
              title="在当前范围搜索 (/)"
              aria-label="在当前范围搜索"
              className="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg text-stone-500 hover:bg-stone-100 dark:text-zinc-400 dark:hover:bg-zinc-800"
            >
              <Search className="h-4 w-4" />
            </button>
          )}
        </div>
      </div>

      {exportUnsupportedReason && (
        <div className="shrink-0 border-b border-stone-200/80 bg-stone-50 px-3 py-1.5 text-[11px] text-stone-600 dark:border-zinc-800 dark:bg-zinc-900/70 dark:text-zinc-300">
          {exportUnsupportedReason}
        </div>
      )}

      {/* List */}
      <div className="flex-1 overflow-y-auto">
        {loading && annotations.length === 0 ? (
          <div className="flex h-40 items-center justify-center text-stone-400">
            <Loader2 className="h-5 w-5 animate-spin" />
          </div>
        ) : annotations.length === 0 ? (
          <div className="flex h-52 flex-col items-center justify-center px-6 text-center text-sm text-stone-400">
            <Highlighter className="mb-2 h-8 w-8 opacity-40" />
            <p>{searchQuery ? '没有匹配的划线或笔记' : '暂无划线或笔记'}</p>
            <p className="mt-1 text-xs">在文章正文中选中任意文字即可划线或写想法，独立归集于此</p>
          </div>
        ) : (
          <div className="divide-y divide-stone-100 dark:divide-zinc-800/80">
            {annotations.map((item) => {
              const dotClass = ANNOTATION_COLORS.find((c) => c.id === item.color)?.dotClass ?? 'bg-amber-400'
              const isSelected = selectedAnnotationId
                ? selectedAnnotationId === item.id
                : selectedEntryId === item.entry_id
              return (
                <div
                  key={item.id}
                  onClick={() => onSelectAnnotation(item)}
                  className={`cursor-pointer px-3.5 py-3 transition ${
                    isSelected
                      ? 'fw-entry-selected'
                      : 'hover:bg-stone-50 dark:hover:bg-zinc-900/60'
                  }`}
                >
                  <div className="mb-1.5 flex items-center justify-between gap-2 text-[11px] text-stone-500 dark:text-zinc-400">
                    <span className="inline-flex min-w-0 items-center gap-1.5">
                      <span className={`h-2 w-2 shrink-0 rounded-full ${dotClass}`} />
                      {onJumpToFeed && item.feed_id > 0 ? (
                        <button
                          type="button"
                          onClick={(e) => {
                            e.stopPropagation()
                            onJumpToFeed(item.feed_id, item.feed_title)
                          }}
                          title={`在左侧定位订阅源：${item.feed_title}`}
                          className="truncate font-medium text-teal-700 hover:underline dark:text-teal-400"
                        >
                          {item.feed_title}
                        </button>
                      ) : (
                        <span className="truncate font-medium text-teal-700 dark:text-teal-400">{item.feed_title}</span>
                      )}
                      <span>·</span>
                      <span className="shrink-0">{formatRelativeTime(item.updated_at)}</span>
                      <span className="rounded bg-stone-100 px-1 py-0.5 text-[10px] dark:bg-zinc-800">
                        {item.view_mode === 'fulltext' ? '提取全文' : 'RSS原文'}
                      </span>
                    </span>
                    <button
                      type="button"
                      disabled={Boolean(deletingIds[item.id])}
                      onClick={(e) => void handleDelete(e, item.id)}
                      title="删除这条划线/笔记"
                      className="rounded p-1 text-stone-400 hover:bg-red-50 hover:text-red-600 disabled:opacity-40 dark:hover:bg-red-950/40"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>

                  <blockquote className="line-clamp-3 border-l-2 border-amber-400 pl-2.5 text-xs leading-relaxed text-stone-800 dark:text-zinc-200">
                    {item.quote_text}
                  </blockquote>

                  {item.comments && item.comments.length > 0 ? (
                    <div className="mt-1.5 space-y-1">
                      {item.comments.map((c) => (
                        <div
                          key={c.id}
                          className="rounded-lg bg-stone-100/80 px-2.5 py-1.5 text-xs leading-relaxed text-stone-700 dark:bg-zinc-800/80 dark:text-zinc-300"
                        >
                          <div className="whitespace-pre-wrap">
                            <MentionText text={c.content} onOpenEntry={onOpenLinkedEntry} />
                          </div>
                          {item.comments && item.comments.length > 1 && (
                            <div className="mt-0.5 text-[10px] text-stone-400 dark:text-zinc-500">
                              {formatRelativeTime(c.created_at)}
                            </div>
                          )}
                        </div>
                      ))}
                    </div>
                  ) : item.note ? (
                    <div className="mt-1.5 rounded-lg bg-stone-100/80 px-2.5 py-1.5 text-xs leading-relaxed text-stone-700 dark:bg-zinc-800/80 dark:text-zinc-300">
                      <MentionText text={item.note} onOpenEntry={onOpenLinkedEntry} />
                    </div>
                  ) : null}

                  <div className="mt-1.5 truncate text-[11px] font-medium text-stone-500 dark:text-zinc-400">
                    文章：{item.entry_title}
                  </div>
                </div>
              )
            })}
          </div>
        )}

        {remaining > 0 && (
          <div className="p-3 text-center">
            <button
              type="button"
              onClick={onLoadMore}
              disabled={loading}
              className="w-full rounded-lg border border-stone-200 py-2 text-xs font-medium text-stone-600 hover:bg-stone-50 dark:border-zinc-800 dark:text-zinc-300 dark:hover:bg-zinc-900"
            >
              {loading ? '加载中…' : `显示更多 (剩余 ${remaining})`}
            </button>
          </div>
        )}
      </div>
    </section>
  )
})
