import { Archive, Bookmark, Circle, Command, CornerDownLeft, Folder as FolderIcon, Highlighter, Loader2, Rss, Search, ShieldCheck, Sparkles, Tag as TagIcon, X } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../api/client'
import type { Entry, EntryAnnotationItem, Feed, Folder, Tag } from '../types'
import { clientLog } from '../utils/logger'
import { renderHighlightedText } from '../utils/searchHighlight'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'
import { formatRelativeTime } from '../utils/viewConfig'

type GlobalSearchTab = 'all' | 'active' | 'read_later' | 'annotations' | 'commands'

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
  | { kind: 'feed'; id: number; label: string; subtitle: string; key: string }
  | { kind: 'tag'; id: number; label: string; subtitle: string; key: string }

interface Props {
  open: boolean
  initialQuery?: string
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

const TAB_OPTIONS: ReadonlyArray<{ id: GlobalSearchTab; label: string }> = [
  { id: 'all', label: '全部文章（含折叠与低噪）' },
  { id: 'active', label: '仅活跃订阅' },
  { id: 'read_later', label: '稍后阅读' },
  { id: 'annotations', label: '划线与笔记' },
  { id: 'commands', label: '快捷命令 (>)' },
]

const PAGE_SIZE = 30

export function GlobalSearchModal({
  open,
  initialQuery = '',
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

  const [query, setQuery] = useState(initialQuery)
  const [debouncedQuery, setDebouncedQuery] = useState(initialQuery.trim())
  const [tab, setTab] = useState<GlobalSearchTab>('all')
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
    setQuery(initialQuery)
    setDebouncedQuery(initialQuery.trim())
    setActiveIndex(0)
    setError('')
    const raf = window.requestAnimationFrame(() => {
      inputRef.current?.focus()
      inputRef.current?.select()
    })
    return () => window.cancelAnimationFrame(raf)
  }, [open, initialQuery])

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

  const quickJumps = useMemo<QuickJumpItem[]>(() => {
    if (isCommandMode || tab === 'annotations') return []
    const needle = query.trim().toLowerCase()
    if (!needle) return []
    const out: QuickJumpItem[] = []
    if (onJumpToFolder) {
      for (const f of folders) {
        if (out.length >= 5) break
        if (f.name.toLowerCase().includes(needle)) {
          out.push({ kind: 'folder', id: f.id, label: f.name, subtitle: '文件夹', key: `folder-${f.id}` })
        }
      }
    }
    if (onJumpToFeed) {
      for (const feed of feeds) {
        if (out.length >= 5) break
        const hay = `${feed.title} ${feed.site_url || ''}`.toLowerCase()
        if (hay.includes(needle)) {
          out.push({
            kind: 'feed',
            id: feed.id,
            label: feed.title,
            subtitle: archivedFeedIds.has(feed.id) ? '低噪订阅源' : '订阅源',
            key: `feed-${feed.id}`,
          })
        }
      }
    }
    if (onJumpToTag) {
      for (const t of tags) {
        if (out.length >= 5) break
        if (t.name.toLowerCase().includes(needle)) {
          out.push({ kind: 'tag', id: t.id, label: t.name, subtitle: '标签', key: `tag-${t.id}` })
        }
      }
    }
    return out
  }, [isCommandMode, tab, query, folders, feeds, tags, archivedFeedIds, onJumpToFolder, onJumpToFeed, onJumpToTag])

  const useSemantic = Boolean(!isCommandMode && vectorAvailable && mode === 'semantic' && tab !== 'annotations')

  const executeSearch = useCallback(
    async (offset: number, append: boolean) => {
      const q = debouncedQuery.trim()
      if (isCommandMode || !q) {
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
          if (tab === 'active') {
            rows = rows.filter((item) => !archivedFeedIds.has(item.feed_id) && !item.is_archived)
          } else if (tab === 'read_later') {
            rows = rows.filter((item) => item.is_read_later)
          }
          setAnnotations([])
          setEntries(rows)
          setTotal(rows.length)
          return
        }

        const res = await api.listEntries({
          scope: tab === 'read_later' ? 'read_later' : 'all',
          include_archived: tab === 'all',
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
        const msg = (err as Error)?.message || '全局搜索失败，请重试'
        clientLog.warn('search', `global search failed: ${msg}`)
        setError(msg)
      } finally {
        if (seq === reqSeqRef.current) {
          setLoading(false)
          setLoadingMore(false)
        }
      }
    },
    [isCommandMode, debouncedQuery, tab, useSemantic, archivedFeedIds],
  )

  useEffect(() => {
    if (!open) return
    void executeSearch(0, false)
  }, [open, executeSearch])

  useEffect(() => {
    if (isCommandMode) {
      setActiveIndex(0)
    }
  }, [isCommandMode, commandFilter])

  const resultCount = isCommandMode
    ? filteredCommands.length
    : tab === 'annotations'
      ? annotations.length
      : quickJumps.length + entries.length
  const remainingCount = isCommandMode || useSemantic ? 0 : Math.max(0, total - (tab === 'annotations' ? annotations.length : entries.length))

  const openResultAt = useCallback(
    (idx: number) => {
      if (isCommandMode) {
        const cmd = filteredCommands[idx]
        if (!cmd) return
        onClose()
        cmd.run()
        return
      }
      if (tab === 'annotations') {
        const item = annotations[idx]
        if (!item) return
        onClose()
        onSelectAnnotation(item)
        return
      }
      if (idx < quickJumps.length) {
        const jump = quickJumps[idx]
        onClose()
        if (jump.kind === 'folder') {
          onJumpToFolder?.(jump.id, jump.label)
        } else if (jump.kind === 'feed') {
          onJumpToFeed?.(jump.id, jump.label)
        } else {
          const found = tags.find((t) => t.id === jump.id)
          if (found) onJumpToTag?.(found)
        }
        return
      }
      const item = entries[idx - quickJumps.length]
      if (!item) return
      onClose()
      onSelectEntry(item, useSemantic ? '' : debouncedQuery.trim())
    },
    [
      isCommandMode,
      filteredCommands,
      tab,
      annotations,
      quickJumps,
      entries,
      tags,
      useSemantic,
      debouncedQuery,
      onClose,
      onSelectAnnotation,
      onSelectEntry,
      onJumpToFolder,
      onJumpToFeed,
      onJumpToTag,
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
      aria-label="命令面板与全局搜索"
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
                : tab === 'annotations'
                  ? '全局搜索所有划线原文与笔记内容…'
                  : useSemantic
                    ? '语义搜索全部文章：输入自然语言问题或主题…'
                    : '搜索文章、订阅源或批注；输入 > 执行快捷命令…'
            }
            className="min-w-0 flex-1 bg-transparent text-sm text-stone-900 outline-none placeholder:text-stone-400 dark:text-zinc-100 dark:placeholder:text-zinc-500"
          />
          {!isCommandMode && loading && <Loader2 className="h-4 w-4 shrink-0 animate-spin text-teal-600 dark:text-teal-400" />}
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
            title="关闭全局搜索 (Esc)"
            aria-label="关闭全局搜索"
            className="rounded-lg border border-stone-200 px-1.5 py-0.5 font-mono text-[11px] text-stone-500 hover:bg-stone-100 dark:border-zinc-700 dark:text-zinc-400 dark:hover:bg-zinc-800"
          >
            Esc
          </button>
        </div>

        {/* Scope Pills & Semantic Mode Toggle */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-stone-100 bg-stone-50/70 px-4 py-2 dark:border-zinc-800/80 dark:bg-zinc-900/80">
          <div role="tablist" aria-label="全局搜索范围" className="flex flex-wrap items-center gap-1">
            {TAB_OPTIONS.map((opt) => {
              const active = tab === opt.id
              return (
                <button
                  key={opt.id}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => setTab(opt.id)}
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

          {!isCommandMode && vectorAvailable && tab !== 'annotations' && (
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
                输入关键词搜索全库文章与批注，或输入 &gt; 执行快捷命令
              </p>
              <p className="mt-1.5 text-xs">
                自动匹配订阅源 / 文件夹 / 标签直达，随时可切换到「划线与笔记」
              </p>
              {commands.length > 0 && (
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
              正在全库检索…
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
                  扩大到「全部文章（含折叠与低噪）」搜索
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
              {quickJumps.length > 0 && (
                <div className="border-b border-stone-100 bg-stone-50/50 pb-1 dark:border-zinc-800/80 dark:bg-zinc-900/50">
                  <div className="px-4 pb-1 pt-2 text-[10px] font-semibold uppercase tracking-wider text-stone-400 dark:text-zinc-500">
                    直达订阅源 / 文件夹 / 标签
                  </div>
                  {quickJumps.map((jump, jIdx) => {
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
                    const idx = quickJumps.length + entryIdx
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
