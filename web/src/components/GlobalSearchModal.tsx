import { Archive, Bookmark, Circle, Command, CornerDownLeft, Folder as FolderIcon, Highlighter, Loader2, Rss, Search, ShieldCheck, Sparkles, Tag as TagIcon, X } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../api/client'
import type { Entry, EntryAnnotationItem, Feed, Folder, ScopeState, Tag } from '../types'
import { clientLog } from '../utils/logger'
import { renderHighlightedText } from '../utils/searchHighlight'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'
import { formatRelativeTime } from '../utils/viewConfig'

export type GlobalSearchTab = 'current' | 'all' | 'feeds' | 'read_later' | 'annotations' | 'commands'

export interface CommandPaletteItem {
  id: string
  label: string
  subtitle?: string
  keywords?: string
  shortcut?: string
  group: string
  run: () => void
}

type QuickJumpItem =
  | { kind: 'folder'; id: number; label: string; subtitle: string; key: string }
  | { kind: 'feed'; id: number; label: string; subtitle: string; unread?: number; key: string }
  | { kind: 'tag'; id: number; label: string; subtitle: string; key: string }

interface Props {
  open: boolean
  initialTab?: GlobalSearchTab
  initialQuery?: string
  currentScope?: ScopeState
  feedArchivedOnly?: boolean
  vectorAvailable?: boolean
  archivedFeedIds: ReadonlySet<number>
  feeds?: Feed[]
  folders?: Folder[]
  tags?: Tag[]
  commands?: CommandPaletteItem[]
  onClose: () => void
  onSelectEntry: (entry: Entry, highlightQuery: string) => void
  onSelectAnnotation: (item: EntryAnnotationItem) => void
  onJumpToFeed?: (feedId: number, feedTitle: string) => void
  onJumpToFolder?: (folderId: number, folderName: string) => void
  onJumpToTag?: (tag: Tag) => void
}

const PAGE_SIZE = 30

function hasDedicatedCurrentScope(scope?: ScopeState): boolean {
  if (!scope) return false
  return (
    scope.scope === 'feed' ||
    scope.scope === 'folder' ||
    scope.scope === 'tag' ||
    scope.scope === 'today' ||
    scope.scope === 'pinned' ||
    scope.scope === 'archived' ||
    scope.scope === 'history'
  )
}

function getLocalMidnightISO(): string {
  const start = new Date()
  start.setHours(0, 0, 0, 0)
  return start.toISOString()
}

export function GlobalSearchModal({
  open,
  initialTab = 'all',
  initialQuery = '',
  currentScope,
  feedArchivedOnly = false,
  vectorAvailable = false,
  archivedFeedIds,
  feeds = [],
  folders = [],
  tags = [],
  commands = [],
  onClose,
  onSelectEntry,
  onSelectAnnotation,
  onJumpToFeed,
  onJumpToFolder,
  onJumpToTag,
}: Props) {
  const cardRef = useRef<HTMLDivElement | null>(null)
  const inputRef = useRef<HTMLInputElement | null>(null)
  const listRef = useRef<HTMLDivElement | null>(null)
  useModalFocusTrap(cardRef, open)

  const canUseCurrent = hasDedicatedCurrentScope(currentScope)
  const resolveTab = useCallback(
    (raw: GlobalSearchTab): GlobalSearchTab => (raw === 'current' && !canUseCurrent ? 'all' : raw),
    [canUseCurrent],
  )

  const tabOptions = useMemo<ReadonlyArray<{ id: GlobalSearchTab; label: string }>>(() => {
    const list: Array<{ id: GlobalSearchTab; label: string }> = []
    if (canUseCurrent && currentScope) {
      const label = currentScope.label.length > 10 ? `${currentScope.label.slice(0, 10)}…` : currentScope.label
      list.push({ id: 'current', label: `当前：${label}` })
    }
    list.push(
      { id: 'all', label: '全部文章' },
      { id: 'feeds', label: '订阅源' },
      { id: 'read_later', label: '稍后阅读' },
      { id: 'annotations', label: '划线与笔记' },
      { id: 'commands', label: '快捷命令' },
    )
    return list
  }, [canUseCurrent, currentScope])

  const [query, setQuery] = useState(initialQuery)
  const [debouncedQuery, setDebouncedQuery] = useState(initialQuery.trim())
  const [tab, setTab] = useState<GlobalSearchTab>(() => resolveTab(initialTab))
  const [mode, setMode] = useState<'keyword' | 'semantic'>('keyword')
  const [entries, setEntries] = useState<Entry[]>([])
  const [annotations, setAnnotations] = useState<EntryAnnotationItem[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)
  const [loadingMore, setLoadingMore] = useState(false)
  const [error, setError] = useState('')
  const [activeIndex, setActiveIndex] = useState(0)
  const reqSeqRef = useRef(0)

  useEffect(() => {
    if (!open) return
    setTab(resolveTab(initialTab))
    setQuery(initialQuery)
    setDebouncedQuery(initialQuery.trim())
    setActiveIndex(0)
    setError('')
    const raf = window.requestAnimationFrame(() => {
      inputRef.current?.focus()
      inputRef.current?.select()
    })
    return () => window.cancelAnimationFrame(raf)
  }, [open, initialTab, initialQuery, resolveTab])

  useEffect(() => {
    if (!vectorAvailable && mode === 'semantic') {
      setMode('keyword')
    }
  }, [vectorAvailable, mode])

  useEffect(() => {
    if (!open) return
    const timer = window.setTimeout(() => {
      setDebouncedQuery(query.trim())
    }, 220)
    return () => window.clearTimeout(timer)
  }, [open, query])

  const isCommandMode = tab === 'commands' || query.trimStart().startsWith('>')
  const isFeedsTab = !isCommandMode && tab === 'feeds'
  const commandFilter = useMemo(
    () => query.trimStart().replace(/^>+/, '').trim().toLowerCase(),
    [query],
  )
  const filteredCommands = useMemo(() => {
    if (!commandFilter) return commands
    return commands.filter((cmd) => {
      const hay = `${cmd.label} ${cmd.subtitle ?? ''} ${cmd.group} ${cmd.keywords ?? ''}`.toLowerCase()
      return hay.includes(commandFilter)
    })
  }, [commands, commandFilter])

  // Full list in `feeds` tab; compact top jump matches in `all` tab when query is non-empty.
  const directoryItems = useMemo<QuickJumpItem[]>(() => {
    if (isCommandMode || tab === 'annotations' || tab === 'read_later' || tab === 'current') return []
    const needle = query.trim().toLowerCase()
    if (!isFeedsTab && !needle) return []
    const maxItems = isFeedsTab ? 500 : 5
    const out: QuickJumpItem[] = []
    if (onJumpToFolder) {
      for (const f of folders) {
        if (out.length >= maxItems) break
        if (!needle || f.name.toLowerCase().includes(needle)) {
          out.push({ kind: 'folder', id: f.id, label: f.name, subtitle: '文件夹', key: `folder-${f.id}` })
        }
      }
    }
    if (onJumpToFeed) {
      for (const feed of feeds) {
        if (out.length >= maxItems) break
        const hay = `${feed.title} ${feed.site_url || ''}`.toLowerCase()
        if (!needle || hay.includes(needle)) {
          out.push({
            kind: 'feed',
            id: feed.id,
            label: feed.title,
            subtitle: archivedFeedIds.has(feed.id) ? '低噪源' : '订阅源',
            unread: feed.unread_count,
            key: `feed-${feed.id}`,
          })
        }
      }
    }
    if (onJumpToTag) {
      for (const t of tags) {
        if (out.length >= maxItems) break
        if (!needle || t.name.toLowerCase().includes(needle)) {
          out.push({ kind: 'tag', id: t.id, label: t.name, subtitle: '标签', key: `tag-${t.id}` })
        }
      }
    }
    return out
  }, [isCommandMode, isFeedsTab, tab, query, folders, feeds, tags, archivedFeedIds, onJumpToFolder, onJumpToFeed, onJumpToTag])

  const semanticSupported = Boolean(
    !isCommandMode &&
      !isFeedsTab &&
      vectorAvailable &&
      tab !== 'annotations' &&
      !(tab === 'current' && currentScope?.scope === 'history'),
  )
  const useSemantic = Boolean(semanticSupported && mode === 'semantic')

  const executeSearch = useCallback(
    async (offset: number, append: boolean) => {
      const q = debouncedQuery.trim()
      if (isCommandMode || isFeedsTab || !q) {
        reqSeqRef.current += 1
        setEntries([])
        setAnnotations([])
        setTotal(0)
        setError('')
        setLoading(false)
        setLoadingMore(false)
        return
      }
      const seq = ++reqSeqRef.current
      if (append) {
        setLoadingMore(true)
      } else {
        setLoading(true)
        setActiveIndex(0)
      }
      setError('')

      try {
        if (tab === 'annotations') {
          const res = await api.listUserAnnotations({ q, limit: PAGE_SIZE, offset })
          if (seq !== reqSeqRef.current) return
          const rows = res.annotations || []
          setEntries([])
          setAnnotations((prev) => {
            if (!append) return rows
            const seen = new Set(prev.map((a) => a.id))
            return [...prev, ...rows.filter((a) => !seen.has(a.id))]
          })
          setTotal(res.total)
          return
        }

        if (useSemantic) {
          if (append) return
          const res = await api.semanticSearchEntries(q, PAGE_SIZE)
          if (seq !== reqSeqRef.current) return
          let rows: Entry[] = res.entries || []
          if (tab === 'read_later') {
            rows = rows.filter((item) => item.is_read_later)
          } else if (tab === 'current' && currentScope) {
            const feedMap = new Map(feeds.map((f) => [f.id, f]))
            const midnightMs = new Date(getLocalMidnightISO()).getTime()
            rows = rows.filter((item) => {
              const f = feedMap.get(item.feed_id)
              if (currentScope.scope === 'feed') {
                return item.feed_id === currentScope.targetId && (feedArchivedOnly ? Boolean(item.is_archived) : !item.is_archived)
              }
              if (currentScope.scope === 'folder') {
                return Boolean(f && f.folder_id === currentScope.targetId && !f.is_archived && !item.is_archived)
              }
              if (currentScope.scope === 'tag') {
                return Boolean(item.tags?.some((t) => t.id === currentScope.targetId))
              }
              if (currentScope.scope === 'pinned') {
                return Boolean(f?.is_pinned && !f.is_archived && !item.is_archived)
              }
              if (currentScope.scope === 'archived') {
                return Boolean(f?.is_archived && !item.is_archived)
              }
              if (currentScope.scope === 'today') {
                const ts = Date.parse(item.published_at || item.created_at || '')
                return !item.is_archived && !f?.is_archived && Number.isFinite(ts) && ts >= midnightMs
              }
              return true
            })
          }
          setAnnotations([])
          setEntries(rows)
          setTotal(rows.length)
          return
        }

        let scopeParam = 'all'
        let targetId: number | undefined
        let includeArchived = tab === 'all'
        let archivedOnly: boolean | undefined
        let since: string | undefined

        if (tab === 'read_later') {
          scopeParam = 'read_later'
          includeArchived = false
        } else if (tab === 'current' && currentScope) {
          scopeParam = currentScope.scope
          if (currentScope.scope === 'feed' || currentScope.scope === 'folder' || currentScope.scope === 'tag') {
            targetId = currentScope.targetId
          }
          if (currentScope.scope === 'feed') {
            includeArchived = Boolean(feedArchivedOnly)
            archivedOnly = Boolean(feedArchivedOnly) || undefined
          } else if (currentScope.scope === 'today') {
            since = getLocalMidnightISO()
            includeArchived = false
          } else {
            includeArchived = false
          }
        }

        const res = await api.listEntries({
          scope: scopeParam,
          target_id: targetId,
          include_archived: includeArchived,
          archived_only: archivedOnly,
          since,
          omit_content: true,
          q,
          limit: PAGE_SIZE,
          offset,
        })
        if (seq !== reqSeqRef.current) return
        const rows = res.entries || []
        setAnnotations([])
        setEntries((prev) => {
          if (!append) return rows
          const seen = new Set(prev.map((e) => e.id))
          return [...prev, ...rows.filter((e) => !seen.has(e.id))]
        })
        setTotal(res.total)
      } catch (err) {
        if (seq !== reqSeqRef.current) return
        const msg = (err as Error)?.message || '搜索失败，请重试'
        clientLog.warn('search', `unified search failed: ${msg}`)
        setError(msg)
      } finally {
        if (seq === reqSeqRef.current) {
          setLoading(false)
          setLoadingMore(false)
        }
      }
    },
    [isCommandMode, isFeedsTab, debouncedQuery, tab, useSemantic, currentScope, feedArchivedOnly, feeds],
  )

  useEffect(() => {
    if (!open) return
    void executeSearch(0, false)
  }, [open, executeSearch])

  useEffect(() => {
    if (isCommandMode || isFeedsTab) {
      setActiveIndex(0)
    }
  }, [isCommandMode, isFeedsTab, commandFilter, query])

  const resultCount = isCommandMode
    ? filteredCommands.length
    : isFeedsTab
      ? directoryItems.length
      : tab === 'annotations'
        ? annotations.length
        : directoryItems.length + entries.length
  const remainingCount =
    isCommandMode || isFeedsTab || useSemantic
      ? 0
      : Math.max(0, total - (tab === 'annotations' ? annotations.length : entries.length))

  const openDirectoryItem = useCallback(
    (jump: QuickJumpItem) => {
      onClose()
      if (jump.kind === 'folder') {
        onJumpToFolder?.(jump.id, jump.label)
      } else if (jump.kind === 'feed') {
        onJumpToFeed?.(jump.id, jump.label)
      } else {
        const found = tags.find((t) => t.id === jump.id)
        if (found) onJumpToTag?.(found)
      }
    },
    [onClose, onJumpToFolder, onJumpToFeed, onJumpToTag, tags],
  )

  const openResultAt = useCallback(
    (idx: number) => {
      if (isCommandMode) {
        const cmd = filteredCommands[idx]
        if (!cmd) return
        onClose()
        cmd.run()
        return
      }
      if (isFeedsTab) {
        const jump = directoryItems[idx]
        if (!jump) return
        openDirectoryItem(jump)
        return
      }
      if (tab === 'annotations') {
        const item = annotations[idx]
        if (!item) return
        onClose()
        onSelectAnnotation(item)
        return
      }
      if (idx < directoryItems.length) {
        openDirectoryItem(directoryItems[idx])
        return
      }
      const item = entries[idx - directoryItems.length]
      if (!item) return
      onClose()
      onSelectEntry(item, useSemantic ? '' : debouncedQuery.trim())
    },
    [
      isCommandMode,
      isFeedsTab,
      filteredCommands,
      directoryItems,
      tab,
      annotations,
      entries,
      useSemantic,
      debouncedQuery,
      onClose,
      openDirectoryItem,
      onSelectAnnotation,
      onSelectEntry,
    ],
  )

  useEffect(() => {
    if (!open) return
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.isComposing || e.keyCode === 229) return
      if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        e.stopPropagation()
        e.stopImmediatePropagation()
        onClose()
        return
      }
      if (e.key === 'Escape') {
        e.preventDefault()
        e.stopPropagation()
        e.stopImmediatePropagation()
        onClose()
        return
      }
      if (resultCount === 0) return
      if (e.key === 'ArrowDown') {
        e.preventDefault()
        setActiveIndex((cur) => (cur + 1) % resultCount)
      } else if (e.key === 'ArrowUp') {
        e.preventDefault()
        setActiveIndex((cur) => (cur - 1 + resultCount) % resultCount)
      } else if (e.key === 'Enter' && !e.shiftKey && !e.metaKey && !e.ctrlKey && !e.altKey) {
        const target = e.target as HTMLElement | null
        if (target && target.tagName === 'BUTTON') return
        e.preventDefault()
        openResultAt(Math.min(activeIndex, resultCount - 1))
      }
    }
    window.addEventListener('keydown', onKeyDown, true)
    return () => window.removeEventListener('keydown', onKeyDown, true)
  }, [open, resultCount, activeIndex, onClose, openResultAt])

  useEffect(() => {
    if (!open || !listRef.current || resultCount === 0) return
    const activeEl = listRef.current.querySelector<HTMLElement>(`[data-gs-idx="${activeIndex}"]`)
    activeEl?.scrollIntoView({ block: 'nearest' })
  }, [open, activeIndex, resultCount])

  const highlightQuery = useMemo(() => (useSemantic ? '' : debouncedQuery), [useSemantic, debouncedQuery])

  if (!open) return null

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="统一搜索"
      className="fixed inset-0 z-50 flex items-start justify-center bg-black/50 p-3 pt-[8vh] backdrop-blur-[1px] sm:p-4 sm:pt-[10vh]"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose()
      }}
    >
      <div
        ref={cardRef}
        className="flex max-h-[78vh] w-full max-w-2xl flex-col overflow-hidden rounded-2xl border border-stone-200 bg-white shadow-2xl dark:border-zinc-800 dark:bg-zinc-900"
      >
        {/* Search Input Header */}
        <div className="flex items-center gap-2.5 border-b border-stone-200 px-4 py-3 dark:border-zinc-800">
          {isCommandMode ? (
            <Command className="h-4 w-4 shrink-0 text-teal-600 dark:text-teal-400" />
          ) : useSemantic ? (
            <Sparkles className="h-4 w-4 shrink-0 text-teal-600 dark:text-teal-400" />
          ) : (
            <Search className="h-4 w-4 shrink-0 text-stone-400 dark:text-zinc-400" />
          )}
          <input
            ref={inputRef}
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={
              isCommandMode
                ? '输入命令名称搜索动作（例如：主题、已读、刷新、规则）…'
                : isFeedsTab
                  ? '输入关键词筛选订阅源、文件夹或标签…'
                  : tab === 'annotations'
                    ? '搜索所有划线原文与笔记内容…'
                    : tab === 'current' && currentScope
                      ? `在「${currentScope.label}」中搜索文章标题、摘要与正文…`
                      : useSemantic
                        ? '语义搜索全部文章：输入自然语言问题或主题…'
                        : '搜索文章、订阅源或批注；输入 > 执行快捷命令…'
            }
            className="min-w-0 flex-1 bg-transparent text-sm text-stone-900 outline-none placeholder:text-stone-400 dark:text-zinc-100 dark:placeholder:text-zinc-500"
          />
          {!isCommandMode && !isFeedsTab && loading && <Loader2 className="h-4 w-4 shrink-0 animate-spin text-teal-600 dark:text-teal-400" />}
          {query && (
            <button
              type="button"
              onClick={() => {
                setQuery('')
                setDebouncedQuery('')
                inputRef.current?.focus()
              }}
              title="清空搜索词"
              aria-label="清空搜索词"
              className="rounded-lg p-1 text-stone-400 hover:bg-stone-100 hover:text-stone-600 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
            >
              <X className="h-4 w-4" />
            </button>
          )}
          <button
            type="button"
            onClick={onClose}
            title="关闭搜索 (Esc)"
            aria-label="关闭搜索"
            className="rounded-lg border border-stone-200 px-1.5 py-0.5 font-mono text-[11px] text-stone-500 hover:bg-stone-100 dark:border-zinc-700 dark:text-zinc-400 dark:hover:bg-zinc-800"
          >
            Esc
          </button>
        </div>

        {/* JetBrains-style Scope Tabs & Semantic Mode Toggle */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-stone-100 bg-stone-50/70 px-4 py-2 dark:border-zinc-800/80 dark:bg-zinc-900/80">
          <div role="tablist" aria-label="搜索范围" className="flex flex-wrap items-center gap-1">
            {tabOptions.map((opt) => {
              const active = !query.trimStart().startsWith('>') ? tab === opt.id : opt.id === 'commands'
              return (
                <button
                  key={opt.id}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => {
                    if (opt.id !== 'commands' && query.trimStart().startsWith('>')) {
                      setQuery(query.trimStart().replace(/^>+/, '').trimStart())
                    }
                    setTab(opt.id)
                    setActiveIndex(0)
                    inputRef.current?.focus()
                  }}
                  className={`rounded-lg px-2.5 py-1 text-xs font-medium transition ${
                    active
                      ? 'bg-teal-600/12 text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
                      : 'text-stone-600 hover:bg-stone-200/60 dark:text-zinc-400 dark:hover:bg-zinc-800'
                  }`}
                >
                  {opt.label}
                </button>
              )
            })}
          </div>

          {semanticSupported && (
            <div
              role="group"
              aria-label="搜索模式"
              className="inline-flex shrink-0 items-center rounded-lg border border-stone-200 bg-stone-100/80 p-0.5 text-[11px] dark:border-zinc-700 dark:bg-zinc-800"
            >
              <button
                type="button"
                aria-pressed={mode === 'keyword'}
                onClick={() => setMode('keyword')}
                className={`rounded-md px-2 py-0.5 font-medium transition ${
                  mode === 'keyword'
                    ? 'bg-white text-teal-700 shadow-xs dark:bg-zinc-900 dark:text-teal-300'
                    : 'text-stone-500 hover:text-stone-800 dark:text-zinc-400 dark:hover:text-zinc-200'
                }`}
              >
                关键词
              </button>
              <button
                type="button"
                aria-pressed={mode === 'semantic'}
                onClick={() => setMode('semantic')}
                className={`inline-flex items-center gap-0.5 rounded-md px-2 py-0.5 font-medium transition ${
                  mode === 'semantic'
                    ? 'bg-white text-teal-700 shadow-xs dark:bg-zinc-900 dark:text-teal-300'
                    : 'text-stone-500 hover:text-stone-800 dark:text-zinc-400 dark:hover:text-zinc-200'
                }`}
              >
                <Sparkles className="h-2.5 w-2.5" />
                语义
              </button>
            </div>
          )}
        </div>

        {/* Results Body */}
        <div ref={listRef} className="min-h-[220px] flex-1 overflow-y-auto">
          {isCommandMode ? (
            filteredCommands.length === 0 ? (
              <div className="flex flex-col items-center justify-center px-6 py-14 text-center text-sm text-stone-400 dark:text-zinc-500">
                <Command className="mb-2 h-7 w-7 opacity-40" />
                <p>未找到匹配的快捷命令</p>
              </div>
            ) : (
              <div className="divide-y divide-stone-100 dark:divide-zinc-800/80">
                {filteredCommands.map((cmd, idx) => {
                  const isActive = idx === activeIndex
                  return (
                    <button
                      key={cmd.id}
                      type="button"
                      data-gs-idx={idx}
                      onMouseEnter={() => setActiveIndex(idx)}
                      onClick={() => openResultAt(idx)}
                      className={`flex w-full items-center justify-between gap-3 px-4 py-2.5 text-left transition-colors ${
                        isActive ? 'fw-entry-selected' : 'hover:bg-stone-50 dark:hover:bg-zinc-800/60'
                      }`}
                    >
                      <div className="flex min-w-0 items-center gap-2.5">
                        <span className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-md bg-stone-100 text-stone-500 dark:bg-zinc-800 dark:text-zinc-400">
                          <Command className="h-3.5 w-3.5" />
                        </span>
                        <div className="min-w-0">
                          <div className="truncate text-sm font-medium text-stone-900 dark:text-zinc-100">
                            {cmd.label}
                          </div>
                          {cmd.subtitle && (
                            <div className="truncate text-[11px] text-stone-500 dark:text-zinc-400">{cmd.subtitle}</div>
                          )}
                        </div>
                      </div>
                      <div className="flex shrink-0 items-center gap-2">
                        <span className="rounded bg-stone-100 px-1.5 py-0.5 text-[10px] text-stone-500 dark:bg-zinc-800 dark:text-zinc-400">
                          {cmd.group}
                        </span>
                        {cmd.shortcut && (
                          <kbd className="rounded border border-stone-200 bg-white px-1.5 py-0.5 font-mono text-[10px] text-stone-600 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-300">
                            {cmd.shortcut}
                          </kbd>
                        )}
                      </div>
                    </button>
                  )
                })}
              </div>
            )
          ) : isFeedsTab ? (
            directoryItems.length === 0 ? (
              <div className="flex flex-col items-center justify-center px-6 py-14 text-center text-sm text-stone-400 dark:text-zinc-500">
                <Rss className="mb-2 h-7 w-7 opacity-40" />
                <p>未找到匹配的订阅源、文件夹或标签</p>
              </div>
            ) : (
              <div className="divide-y divide-stone-100 dark:divide-zinc-800/80">
                {directoryItems.map((jump, jIdx) => {
                  const isActive = jIdx === activeIndex
                  return (
                    <button
                      key={jump.key}
                      type="button"
                      data-gs-idx={jIdx}
                      onMouseEnter={() => setActiveIndex(jIdx)}
                      onClick={() => openResultAt(jIdx)}
                      className={`flex w-full items-center justify-between gap-2 px-4 py-2.5 text-left text-xs transition-colors ${
                        isActive ? 'fw-entry-selected' : 'hover:bg-stone-50 dark:hover:bg-zinc-800/60'
                      }`}
                    >
                      <span className="flex min-w-0 items-center gap-2.5">
                        {jump.kind === 'folder' ? (
                          <FolderIcon className="h-4 w-4 shrink-0 text-amber-500" />
                        ) : jump.kind === 'tag' ? (
                          <TagIcon className="h-4 w-4 shrink-0 text-teal-600 dark:text-teal-400" />
                        ) : (
                          <Rss className="h-4 w-4 shrink-0 text-teal-600 dark:text-teal-400" />
                        )}
                        <span className="truncate text-sm font-medium text-stone-900 dark:text-zinc-100">
                          {query.trim() ? renderHighlightedText(jump.label, query.trim()) : jump.label}
                        </span>
                      </span>
                      <span className="flex shrink-0 items-center gap-2 text-[11px] text-stone-400 dark:text-zinc-500">
                        {jump.kind === 'feed' && typeof jump.unread === 'number' && jump.unread > 0 && (
                          <span className="rounded-full bg-stone-100 px-1.5 py-0.5 tabular-nums text-stone-600 dark:bg-zinc-800 dark:text-zinc-300">
                            {jump.unread}
                          </span>
                        )}
                        <span>{jump.subtitle}</span>
                      </span>
                    </button>
                  )
                })}
              </div>
            )
          ) : error ? (
            <div className="flex flex-col items-center justify-center gap-2 px-6 py-12 text-center text-xs text-red-600 dark:text-red-400">
              <p>{error}</p>
              <button
                type="button"
                onClick={() => void executeSearch(0, false)}
                className="rounded-lg border border-red-200 bg-red-50 px-3 py-1 font-medium text-red-700 hover:bg-red-100 dark:border-red-900/60 dark:bg-red-950/30 dark:text-red-300"
              >
                重试搜索
              </button>
            </div>
          ) : !debouncedQuery ? (
            <div className="flex flex-col items-center justify-center px-6 py-12 text-center text-stone-400 dark:text-zinc-500">
              <Search className="mb-2.5 h-8 w-8 opacity-40" />
              <p className="text-sm font-medium text-stone-600 dark:text-zinc-300">
                {tab === 'current' && currentScope
                  ? `在「${currentScope.label}」中搜索文章，或切换上方标签扩大范围`
                  : tab === 'read_later'
                    ? '在「稍后阅读」中搜索文章'
                    : tab === 'annotations'
                      ? '搜索所有划线原文与笔记内容'
                      : '输入关键词搜索文章、订阅源与批注，或输入 > 执行快捷命令'}
              </p>
              {tab === 'all' && commands.length > 0 && (
                <div className="mt-5 flex max-w-lg flex-wrap items-center justify-center gap-1.5">
                  {commands.slice(0, 6).map((cmd) => (
                    <button
                      key={cmd.id}
                      type="button"
                      onClick={() => {
                        onClose()
                        cmd.run()
                      }}
                      className="inline-flex items-center gap-1 rounded-lg border border-stone-200 bg-stone-50 px-2.5 py-1 text-xs font-medium text-stone-700 transition hover:border-teal-300 hover:bg-teal-50 hover:text-teal-800 dark:border-zinc-700 dark:bg-zinc-800/80 dark:text-zinc-200 dark:hover:border-teal-700 dark:hover:bg-teal-950/50 dark:hover:text-teal-300"
                    >
                      <Command className="h-3 w-3 opacity-60" />
                      {cmd.label}
                    </button>
                  ))}
                </div>
              )}
            </div>
          ) : loading && resultCount === 0 ? (
            <div className="flex items-center justify-center gap-2 py-14 text-xs text-stone-400 dark:text-zinc-500">
              <Loader2 className="h-4 w-4 animate-spin" />
              正在检索…
            </div>
          ) : resultCount === 0 ? (
            <div className="flex flex-col items-center justify-center px-6 py-14 text-center text-sm text-stone-400 dark:text-zinc-500">
              <p>未找到与「{debouncedQuery}」匹配的{tab === 'annotations' ? '划线或笔记' : '文章'}</p>
              {tab !== 'all' && (
                <button
                  type="button"
                  onClick={() => setTab('all')}
                  className="mt-3 rounded-lg border border-stone-200 px-3 py-1.5 text-xs font-medium text-teal-700 hover:bg-teal-50 dark:border-zinc-700 dark:text-teal-300 dark:hover:bg-teal-950/40"
                >
                  切换到「全部文章」搜索
                </button>
              )}
            </div>
          ) : tab === 'annotations' ? (
            <div className="divide-y divide-stone-100 dark:divide-zinc-800/80">
              {annotations.map((ann, idx) => {
                const isActive = idx === activeIndex
                const noteText =
                  ann.comments && ann.comments.length > 0
                    ? ann.comments.map((c) => c.content).join(' / ')
                    : ann.note
                return (
                  <button
                    key={ann.id}
                    type="button"
                    data-gs-idx={idx}
                    onMouseEnter={() => setActiveIndex(idx)}
                    onClick={() => openResultAt(idx)}
                    className={`block w-full px-4 py-3 text-left transition-colors ${
                      isActive ? 'fw-entry-selected' : 'hover:bg-stone-50 dark:hover:bg-zinc-800/60'
                    }`}
                  >
                    <div className="mb-1 flex items-center gap-1.5 text-[11px] text-stone-500 dark:text-zinc-400">
                      <Highlighter className="h-3 w-3 shrink-0 text-amber-500" />
                      <span className="truncate font-medium">{ann.entry_title}</span>
                      <span>·</span>
                      <span className="truncate">{ann.feed_title}</span>
                      <span className="ml-auto shrink-0">{formatRelativeTime(ann.updated_at)}</span>
                    </div>
                    <p className="line-clamp-2 border-l-2 border-amber-400 pl-2 text-xs text-stone-800 dark:text-zinc-200">
                      {renderHighlightedText(ann.quote_text, highlightQuery)}
                    </p>
                    {noteText && (
                      <p className="mt-1 line-clamp-2 text-xs text-stone-500 dark:text-zinc-400">
                        {renderHighlightedText(noteText, highlightQuery)}
                      </p>
                    )}
                  </button>
                )
              })}
            </div>
          ) : (
            <div>
              {directoryItems.length > 0 && (
                <div className="border-b border-stone-100 bg-stone-50/50 pb-1 dark:border-zinc-800/80 dark:bg-zinc-900/50">
                  <div className="px-4 pb-1 pt-2 text-[10px] font-semibold uppercase tracking-wider text-stone-400 dark:text-zinc-500">
                    直达订阅源 / 文件夹 / 标签
                  </div>
                  {directoryItems.map((jump, jIdx) => {
                    const isActive = jIdx === activeIndex
                    return (
                      <button
                        key={jump.key}
                        type="button"
                        data-gs-idx={jIdx}
                        onMouseEnter={() => setActiveIndex(jIdx)}
                        onClick={() => openResultAt(jIdx)}
                        className={`flex w-full items-center justify-between gap-2 px-4 py-1.5 text-left text-xs transition-colors ${
                          isActive ? 'fw-entry-selected' : 'hover:bg-stone-100/70 dark:hover:bg-zinc-800/60'
                        }`}
                      >
                        <span className="flex min-w-0 items-center gap-2">
                          {jump.kind === 'folder' ? (
                            <FolderIcon className="h-3.5 w-3.5 shrink-0 text-amber-500" />
                          ) : jump.kind === 'tag' ? (
                            <TagIcon className="h-3.5 w-3.5 shrink-0 text-teal-600 dark:text-teal-400" />
                          ) : (
                            <Rss className="h-3.5 w-3.5 shrink-0 text-teal-600 dark:text-teal-400" />
                          )}
                          <span className="truncate font-medium text-stone-800 dark:text-zinc-100">
                            {jump.label}
                          </span>
                        </span>
                        <span className="shrink-0 text-[10px] text-stone-400 dark:text-zinc-500">
                          {jump.subtitle}
                        </span>
                      </button>
                    )
                  })}
                </div>
              )}
              {entries.length > 0 && (
                <div className="divide-y divide-stone-100 dark:divide-zinc-800/80">
                  {entries.map((entry, entryIdx) => {
                    const idx = directoryItems.length + entryIdx
                    const isActive = idx === activeIndex
                    const fromArchivedFeed = archivedFeedIds.has(entry.feed_id)
                    return (
                      <button
                        key={entry.id}
                        type="button"
                        data-gs-idx={idx}
                        onMouseEnter={() => setActiveIndex(idx)}
                        onClick={() => openResultAt(idx)}
                        className={`block w-full px-4 py-3 text-left transition-colors ${
                          isActive ? 'fw-entry-selected' : 'hover:bg-stone-50 dark:hover:bg-zinc-800/60'
                        }`}
                      >
                        <div className="mb-1 flex items-center gap-1.5 text-[11px] text-stone-500 dark:text-zinc-400">
                          {!entry.is_read && (
                            <Circle className="h-2.5 w-2.5 shrink-0 fill-teal-600 text-teal-600 dark:fill-teal-400 dark:text-teal-400" />
                          )}
                          <span className="truncate font-medium">{entry.feed_title || '已退订订阅源'}</span>
                          <span>·</span>
                          <span className="shrink-0">{formatRelativeTime(entry.published_at)}</span>
                          <span className="ml-auto inline-flex shrink-0 items-center gap-1">
                            {fromArchivedFeed && (
                              <span className="rounded-full bg-stone-100 px-1.5 py-0.5 text-[10px] font-medium text-stone-600 dark:bg-zinc-800 dark:text-zinc-400">
                                低噪源
                              </span>
                            )}
                            {entry.is_archived && (
                              <span
                                title="已按规则或手动低噪折叠"
                                className="inline-flex items-center gap-0.5 rounded-full bg-stone-100 px-1.5 py-0.5 text-[10px] font-medium text-stone-600 dark:bg-zinc-800 dark:text-zinc-300"
                              >
                                <Archive className="h-2.5 w-2.5" />
                                已折叠
                              </span>
                            )}
                            {entry.is_read_later && (
                              <span className="inline-flex items-center gap-0.5 rounded-full bg-amber-50 px-1.5 py-0.5 text-[10px] font-medium text-amber-800 dark:bg-amber-950/50 dark:text-amber-300">
                                <Bookmark className="h-2.5 w-2.5 fill-amber-500 text-amber-500" />
                                稍后读
                              </span>
                            )}
                            {entry.is_media_pinned && (
                              <span
                                title="已设为永久珍藏（免自动清理 · 本地存图）"
                                className="inline-flex items-center gap-0.5 rounded-full bg-emerald-50 px-1.5 py-0.5 text-[10px] font-medium text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-400"
                              >
                                <ShieldCheck className="h-2.5 w-2.5" />
                                永久珍藏
                              </span>
                            )}
                            {typeof entry.score === 'number' && (
                              <span className="rounded-full bg-teal-50 px-1.5 py-0.5 text-[10px] font-medium tabular-nums text-teal-700 dark:bg-teal-950/50 dark:text-teal-300">
                                {Math.round(entry.score * 100)}%
                              </span>
                            )}
                          </span>
                        </div>
                        <div className="line-clamp-2 text-sm font-medium leading-snug text-stone-900 dark:text-zinc-100">
                          {renderHighlightedText(entry.title || '（无标题）', highlightQuery)}
                        </div>
                        {(entry.match_snippet || entry.summary) && (
                          <p className="mt-1 line-clamp-2 text-xs leading-relaxed text-stone-500 dark:text-zinc-400">
                            {renderHighlightedText(entry.match_snippet || entry.summary, highlightQuery)}
                          </p>
                        )}
                      </button>
                    )
                  })}
                </div>
              )}
            </div>
          )}

          {remainingCount > 0 && !error && (
            <div className="border-t border-stone-100 p-3 text-center dark:border-zinc-800">
              <button
                type="button"
                disabled={loadingMore}
                onClick={() => void executeSearch(tab === 'annotations' ? annotations.length : entries.length, true)}
                className="w-full rounded-lg border border-stone-200 py-1.5 text-xs font-medium text-stone-600 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
              >
                {loadingMore ? '加载中…' : `显示更多结果（剩余 ${remainingCount}）`}
              </button>
            </div>
          )}
        </div>

        {/* Footer Hints */}
        <div className="flex items-center justify-between gap-2 border-t border-stone-200 bg-stone-50/70 px-4 py-2 text-[11px] text-stone-500 dark:border-zinc-800 dark:bg-zinc-900/90 dark:text-zinc-400">
          <div className="flex items-center gap-3">
            <span className="inline-flex items-center gap-1">
              <kbd className="rounded border border-stone-200 bg-white px-1 py-0.5 font-mono text-[10px] dark:border-zinc-700 dark:bg-zinc-800">↑↓</kbd>
              选择
            </span>
            <span className="inline-flex items-center gap-1">
              <kbd className="inline-flex items-center rounded border border-stone-200 bg-white px-1 py-0.5 font-mono text-[10px] dark:border-zinc-700 dark:bg-zinc-800">
                <CornerDownLeft className="h-2.5 w-2.5" />
              </kbd>
              打开
            </span>
            <span className="inline-flex items-center gap-1">
              <kbd className="rounded border border-stone-200 bg-white px-1 py-0.5 font-mono text-[10px] dark:border-zinc-700 dark:bg-zinc-800">Esc</kbd>
              关闭
            </span>
          </div>
          {isCommandMode ? (
            <span className="tabular-nums">{filteredCommands.length} 条命令</span>
          ) : isFeedsTab ? (
            <span className="tabular-nums">{directoryItems.length} 项</span>
          ) : (
            debouncedQuery && !loading && !error && (
              <span className="tabular-nums">共 {total} 条匹配</span>
            )
          )}
        </div>
      </div>
    </div>
  )
}
