import {
  CheckCheck,
  CheckSquare,
  ChevronLeft,
  Circle,
  Headphones,
  Home,
  Loader2,
  MoreVertical,
  PanelLeftOpen,
  RefreshCw,
  Search,
  SlidersHorizontal,
  Tag as TagIcon,
  X,
} from 'lucide-react'
import { memo, useEffect, useMemo, useRef, useState } from 'react'
import { isMacDesktopApp, openExternalURL } from '../platform/bridge'
import type { Entry, ScopeState, Tag, ViewConfig } from '../types'
import { formatRelativeTime, proxyImageURL, safeExternalURL } from '../utils/viewConfig'
import { ViewOptionsPopover } from './ViewOptionsPopover'

interface Props {
  scope: ScopeState
  entries: Entry[]
  allTags: Tag[]
  total: number
  loading: boolean
  selectedEntryId: number | null
  searchQuery: string
  onSearchChange: (q: string) => void
  viewConfig: ViewConfig
  isCustomFeed: boolean
  deviceKey: 'desktop' | 'mobile'
  sidebarCollapsed: boolean
  width?: number
  onExpandSidebar: () => void
  onMobileBack: () => void
  onSelectEntry: (entry: Entry) => void
  onToggleRead: (entry: Entry) => void
  onJumpToFeed?: (feedId: number, feedTitle: string) => void
  onMarkAboveRead: () => void
  onMarkAllRead: () => void
  onBatchMarkRead: (entryIds: number[]) => Promise<void>
  onBatchAttachTag: (entryIds: number[], tagId: number) => Promise<void>
  onRefresh: () => void
  onUpdateViewConfig: (next: ViewConfig, customForFeed: boolean) => void
  onResetFeedOverride: () => void
  isStartPage: boolean
  onSetStartPage: () => void
  onLoadMore: () => void
  onScrollMarkRead: (entryId: number) => Promise<boolean> | boolean | void
}

export const EntryList = memo(function EntryList({
  scope,
  entries,
  allTags,
  total,
  loading,
  selectedEntryId,
  searchQuery,
  onSearchChange,
  viewConfig,
  isCustomFeed,
  deviceKey,
  sidebarCollapsed,
  width,
  onExpandSidebar,
  onMobileBack,
  onSelectEntry,
  onToggleRead,
  onJumpToFeed,
  onMarkAboveRead,
  onMarkAllRead,
  onBatchMarkRead,
  onBatchAttachTag,
  onRefresh,
  onUpdateViewConfig,
  onResetFeedOverride,
  isStartPage,
  onSetStartPage,
  onLoadMore,
  onScrollMarkRead,
}: Props) {
  const [menuOpen, setMenuOpen] = useState(false)
  const [viewOpen, setViewOpen] = useState(false)
  const [searchOpen, setSearchOpen] = useState(false)
  const [batchMode, setBatchMode] = useState(false)
  const [batchSelected, setBatchSelected] = useState<number[]>([])
  const [batchTagId, setBatchTagId] = useState<string>('')
  const listContainerRef = useRef<HTMLDivElement | null>(null)
  const seenAboveRef = useRef<Set<number>>(new Set())
  const entriesRef = useRef(entries)
  entriesRef.current = entries

  const entryListKey = useMemo(() => entries.map((e) => e.id).join(','), [entries])

  useEffect(() => {
    setBatchSelected([])
  }, [scope.scope, scope.targetId])

  useEffect(() => {
    seenAboveRef.current.clear()
    if (listContainerRef.current) {
      listContainerRef.current.scrollTop = 0
    }
  }, [scope.scope, scope.targetId, viewConfig.sort_asc])

  useEffect(() => {
    if (!viewConfig.mark_read_on_scroll) return
    const root = listContainerRef.current
    if (!root) return

    const observer = new IntersectionObserver(
      (records) => {
        for (const rec of records) {
          const id = Number((rec.target as HTMLElement).dataset.entryId)
          if (!id) continue
          if (
            !rec.isIntersecting &&
            rec.boundingClientRect.top < root.getBoundingClientRect().top &&
            !seenAboveRef.current.has(id)
          ) {
            seenAboveRef.current.add(id)
            const entry = entriesRef.current.find((e) => e.id === id)
            if (entry && !entry.is_read) {
              void Promise.resolve(onScrollMarkRead(id)).then((ok) => {
                if (ok === false) {
                  seenAboveRef.current.delete(id)
                }
              })
            }
          }
        }
      },
      { root, threshold: 0 },
    )

    const items = root.querySelectorAll('[data-entry-id]')
    items.forEach((el) => observer.observe(el))
    return () => observer.disconnect()
  }, [entryListKey, viewConfig.mark_read_on_scroll, onScrollMarkRead])

  const toggleBatchId = (id: number) => {
    setBatchSelected((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]))
  }

  const handleBatchApplyTag = async () => {
    const tid = Number(batchTagId)
    if (!tid || batchSelected.length === 0) return
    await onBatchAttachTag(batchSelected, tid)
    setBatchSelected([])
    setBatchMode(false)
  }

  const handleBatchRead = async () => {
    if (batchSelected.length === 0) return
    await onBatchMarkRead(batchSelected)
    setBatchSelected([])
    setBatchMode(false)
  }

  const remainingToLoad = viewConfig.only_unread
    ? Math.max(0, total - entries.filter((e) => !e.is_read).length)
    : Math.max(0, total - entries.length)
  const macDesktop = isMacDesktopApp()

  return (
    <section
      style={width ? { ['--fw-list-w' as string]: `${width}px` } : undefined}
      className="relative flex h-full w-full flex-col border-r border-stone-200 bg-white dark:border-zinc-800 dark:bg-zinc-950 md:w-[var(--fw-list-w,384px)] md:shrink-0"
    >
      {/* Top Toolbar */}
      <div
        data-tauri-drag-region={macDesktop ? '' : undefined}
        className={`flex h-12 shrink-0 items-center justify-between gap-2 border-b border-stone-200 px-3 dark:border-zinc-800 ${
          macDesktop && sidebarCollapsed ? 'md:pl-[76px]' : ''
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
              title="展开侧边栏 (U)"
            >
              <PanelLeftOpen className="h-4 w-4" />
            </button>
          )}
          <h1 className="truncate text-sm font-semibold">{scope.label}</h1>
          <span className="shrink-0 text-xs text-stone-400">{total}</span>
        </div>

        <div className="flex shrink-0 items-center gap-0.5">
          <button
            type="button"
            onClick={() => {
              setBatchMode((v) => !v)
              setBatchSelected([])
            }}
            title="批量选择 / 打标签"
            className={`rounded-lg p-1.5 hover:bg-stone-100 dark:hover:bg-zinc-800 ${
              batchMode ? 'bg-teal-50 text-teal-600 dark:bg-teal-950/50' : 'text-stone-500'
            }`}
          >
            <CheckSquare className="h-4 w-4" />
          </button>
          <button
            type="button"
            onClick={() => setSearchOpen((v) => !v)}
            title="全文检索"
            className={`rounded-lg p-1.5 hover:bg-stone-100 dark:hover:bg-zinc-800 ${
              searchOpen || searchQuery ? 'text-teal-600' : 'text-stone-500'
            }`}
          >
            <Search className="h-4 w-4" />
          </button>
          <button
            type="button"
            onClick={onMarkAboveRead}
            title="标记以上为已读 (M)"
            className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 dark:hover:bg-zinc-800"
          >
            <CheckCheck className="h-4 w-4" />
          </button>
          <div className="relative">
            <button
              type="button"
              onClick={() => {
                setMenuOpen(false)
                setViewOpen((v) => !v)
              }}
              title="视图选项"
              className={`rounded-lg p-1.5 hover:bg-stone-100 dark:hover:bg-zinc-800 ${
                viewOpen || isCustomFeed ? 'text-teal-600' : 'text-stone-500'
              }`}
            >
              <SlidersHorizontal className="h-4 w-4" />
            </button>
            <ViewOptionsPopover
              open={viewOpen}
              scope={scope}
              config={viewConfig}
              isCustomFeed={isCustomFeed}
              deviceKey={deviceKey}
              onClose={() => setViewOpen(false)}
              onChange={onUpdateViewConfig}
              onResetToGlobal={onResetFeedOverride}
            />
          </div>
          <div className="relative">
            <button
              type="button"
              onClick={() => {
                setViewOpen(false)
                setMenuOpen((v) => !v)
              }}
              title="更多操作"
              className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 dark:hover:bg-zinc-800"
            >
              <MoreVertical className="h-4 w-4" />
            </button>

            {menuOpen && (
              <>
                <div className="fixed inset-0 z-30" onClick={() => setMenuOpen(false)} />
                <div className="absolute right-0 top-9 z-40 w-44 rounded-xl border border-stone-200 bg-white py-1.5 text-sm shadow-xl dark:border-zinc-800 dark:bg-zinc-900">
                  <button
                    type="button"
                    onClick={() => {
                      setMenuOpen(false)
                      onRefresh()
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <RefreshCw className="h-3.5 w-3.5" />
                    刷新 (R)
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      setMenuOpen(false)
                      onMarkAllRead()
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <CheckCheck className="h-3.5 w-3.5" />
                    全部标记为已读
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      setMenuOpen(false)
                      onSetStartPage()
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <Home className="h-3.5 w-3.5" />
                    {isStartPage ? '当前为起始页 ✓' : '设为起始页'}
                  </button>
                </div>
              </>
            )}
          </div>
        </div>
      </div>

      {/* Search bar */}
      {(searchOpen || searchQuery) && (
        <div className="flex items-center gap-2 border-b border-stone-200 bg-stone-50 px-3 py-2 dark:border-zinc-800 dark:bg-zinc-900">
          <Search className="h-3.5 w-3.5 text-stone-400" />
          <input
            type="text"
            value={searchQuery}
            onChange={(e) => onSearchChange(e.target.value)}
            placeholder="全文搜索标题、摘要与已存正文…"
            autoFocus
            className="flex-1 bg-transparent text-sm outline-none"
          />
          {searchQuery && (
            <button
              type="button"
              onClick={() => onSearchChange('')}
              className="text-stone-400 hover:text-stone-600"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          )}
        </div>
      )}

      {/* Batch action bar */}
      {batchMode && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-teal-200 bg-teal-50/80 px-3 py-2 text-xs dark:border-teal-900 dark:bg-teal-950/40">
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() =>
                setBatchSelected(batchSelected.length === entries.length ? [] : entries.map((e) => e.id))
              }
              className="font-medium text-teal-700 hover:underline dark:text-teal-300"
            >
              {batchSelected.length === entries.length && entries.length > 0 ? '取消全选' : '全选当前'}
            </button>
            <span className="text-stone-500">已选 {batchSelected.length} 篇</span>
          </div>
          <div className="flex items-center gap-1.5">
            <select
              value={batchTagId}
              onChange={(e) => setBatchTagId(e.target.value)}
              className="rounded border border-stone-300 bg-white px-1.5 py-1 text-xs dark:border-zinc-700 dark:bg-zinc-800"
            >
              <option value="">选择标签…</option>
              {allTags.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
            </select>
            <button
              type="button"
              disabled={batchSelected.length === 0 || !batchTagId}
              onClick={() => void handleBatchApplyTag()}
              className="inline-flex items-center gap-1 rounded bg-teal-600 px-2 py-1 font-medium text-white disabled:opacity-40"
            >
              <TagIcon className="h-3 w-3" />
              批量打标
            </button>
            <button
              type="button"
              disabled={batchSelected.length === 0}
              onClick={() => void handleBatchRead()}
              className="rounded border border-stone-300 bg-white px-2 py-1 font-medium disabled:opacity-40 dark:border-zinc-700 dark:bg-zinc-800"
            >
              标已读
            </button>
          </div>
        </div>
      )}

      {/* Entries (Magazine layout only) */}
      <div ref={listContainerRef} className="flex-1 overflow-y-auto">
        {loading && entries.length === 0 ? (
          <div className="flex h-40 items-center justify-center text-stone-400">
            <Loader2 className="h-5 w-5 animate-spin" />
          </div>
        ) : entries.length === 0 ? (
          <div className="flex h-48 flex-col items-center justify-center px-6 text-center text-sm text-stone-400">
            <p>当前列表暂无文章</p>
            <p className="mt-1 text-xs">试试点击右上角刷新或添加新订阅源</p>
          </div>
        ) : (
          <div className="divide-y divide-stone-100 dark:divide-zinc-800/80">
            {entries.map((entry) => {
              const selected = entry.id === selectedEntryId
              const isChecked = batchSelected.includes(entry.id)
              const thumb = entry.thumbnail_url ? proxyImageURL(entry.thumbnail_url, entry.url) : ''
              const hasAudio =
                entry.enclosure_url &&
                (entry.enclosure_type.startsWith('audio/') || /\.(mp3|m4a|aac|ogg|opus|wav)(\?|$)/i.test(entry.enclosure_url))

              return (
                <div
                  key={entry.id}
                  data-entry-id={entry.id}
                  onClick={() => {
                    if (batchMode) {
                      toggleBatchId(entry.id)
                      return
                    }
                    const safeUrl = safeExternalURL(entry.url)
                    if (viewConfig.open_in_new_tab && safeUrl) {
                      openExternalURL(safeUrl)
                    }
                    onSelectEntry(entry)
                  }}
                  className={`feedweir-entry-item group cursor-pointer px-3.5 py-3 transition ${
                    selected && !batchMode
                      ? 'bg-teal-50/90 dark:bg-teal-950/35'
                      : isChecked
                        ? 'bg-teal-50/70 dark:bg-teal-950/30'
                        : 'hover:bg-stone-50 dark:hover:bg-zinc-900/60'
                  } ${entry.is_read ? 'opacity-65' : ''}`}
                >
                  <div className="flex items-start justify-between gap-2.5">
                    {batchMode && (
                      <input
                        type="checkbox"
                        checked={isChecked}
                        onChange={() => toggleBatchId(entry.id)}
                        onClick={(e) => e.stopPropagation()}
                        className="mt-1 shrink-0"
                      />
                    )}
                    <div className="min-w-0 flex-1">
                      <div className="mb-1 flex items-center gap-1.5 text-[11px] text-stone-500 dark:text-zinc-400">
                        {!batchMode ? (
                          <button
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation()
                              onToggleRead(entry)
                            }}
                            title={entry.is_read ? '标记为未读 (,)' : '标记为已读 (,)'}
                            aria-label={entry.is_read ? '标记为未读' : '标记为已读'}
                            className={`inline-flex h-4 w-4 shrink-0 items-center justify-center rounded-full transition-opacity ${
                              entry.is_read
                                ? 'text-stone-400 opacity-0 hover:bg-stone-200/70 group-hover:opacity-100 focus:opacity-100 dark:hover:bg-zinc-800'
                                : 'text-teal-600 opacity-100 hover:bg-teal-100/70 dark:text-teal-400 dark:hover:bg-teal-950/60'
                            }`}
                          >
                            <Circle className={`h-2.5 w-2.5 ${entry.is_read ? '' : 'fill-current'}`} />
                          </button>
                        ) : (
                          !entry.is_read && (
                            <span className="inline-flex h-4 w-4 shrink-0 items-center justify-center">
                              <Circle className="h-2.5 w-2.5 fill-teal-500 text-teal-500" />
                            </span>
                          )
                        )}
                        {onJumpToFeed && entry.feed_id > 0 && !(scope.scope === 'feed' && scope.targetId === entry.feed_id) ? (
                          <button
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation()
                              onJumpToFeed(entry.feed_id, entry.feed_title)
                            }}
                            title={`跳转到订阅源：${entry.feed_title}`}
                            className="truncate font-medium hover:text-teal-700 hover:underline dark:hover:text-teal-400"
                          >
                            {entry.feed_title}
                          </button>
                        ) : (
                          <span className="truncate font-medium">{entry.feed_title}</span>
                        )}
                        <span>·</span>
                        <span className="shrink-0">{formatRelativeTime(entry.published_at)}</span>
                        {hasAudio && <Headphones className="h-3 w-3 shrink-0 text-teal-600" />}
                      </div>

                      <h3 className="line-clamp-2 text-[14px] font-medium leading-snug text-stone-900 dark:text-zinc-100">
                        {entry.title}
                      </h3>

                      {viewConfig.summary_lines > 0 && entry.summary && (
                        <p
                          className="mt-1 text-xs leading-relaxed text-stone-500 dark:text-zinc-400"
                          style={{
                            display: '-webkit-box',
                            WebkitLineClamp: viewConfig.summary_lines,
                            WebkitBoxOrient: 'vertical',
                            overflow: 'hidden',
                          }}
                        >
                          {entry.summary}
                        </p>
                      )}
                    </div>

                    {viewConfig.show_thumbnail && thumb && (
                      <img
                        src={thumb}
                        alt=""
                        loading="lazy"
                        decoding="async"
                        className="h-16 w-20 shrink-0 rounded-lg object-cover"
                        onError={(e) => {
                          e.currentTarget.style.display = 'none'
                        }}
                      />
                    )}
                  </div>
                </div>
              )
            })}
          </div>
        )}

        {remainingToLoad > 0 && (
          <div className="p-3 text-center">
            <button
              type="button"
              onClick={onLoadMore}
              disabled={loading}
              className="w-full rounded-lg border border-stone-200 py-2 text-xs font-medium text-stone-600 hover:bg-stone-50 dark:border-zinc-800 dark:text-zinc-300 dark:hover:bg-zinc-900"
            >
              {loading ? '加载中…' : `显示更多 (剩余 ${remainingToLoad})`}
            </button>
          </div>
        )}
      </div>
    </section>
  )
})
