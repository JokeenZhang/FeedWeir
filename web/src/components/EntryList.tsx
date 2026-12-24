import {
  Archive,
  ArchiveRestore,
  Bookmark,
  Check,
  CheckCheck,
  CheckCircle2,
  CheckSquare,
  ChevronLeft,
  ChevronRight,
  Circle,
  ExternalLink,
  Filter,
  Headphones,
  Home,
  Loader2,
  MoreVertical,
  PanelLeftOpen,
  Pin,
  RefreshCw,
  Search,
  Settings2,
  Share2,
  ShieldCheck,
  SlidersHorizontal,
  Sparkles,
  Tag as TagIcon,
  Trash2,
  X,
} from 'lucide-react'
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { isMacDesktopApp, openExternalURL } from '../platform/bridge'
import type { Entry, Feed, FeedDefaultView, ReadMode, RefreshBarState, ScopeState, Tag, ViewConfig } from '../types'
import { RefreshProgressLine, RefreshStatusBadge } from './RefreshProgressBar'
import { renderHighlightedText } from '../utils/searchHighlight'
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
  searchScope?: 'current' | 'all'
  searchMode?: 'keyword' | 'semantic'
  vectorAvailable?: boolean
  focusSearchSeq?: number
  onSearchChange: (q: string) => void
  onSearchScopeChange?: (next: 'current' | 'all') => void
  onSearchModeChange?: (mode: 'keyword' | 'semantic') => void
  viewConfig: ViewConfig
  isCustomFeed: boolean
  deviceKey: 'desktop' | 'mobile'
  sidebarCollapsed: boolean
  macInset?: boolean
  onExpandSidebar: () => void
  onMobileBack: () => void
  onSelectEntry: (entry: Entry) => void
  onToggleRead: (entry: Entry) => void
  onToggleReadLater?: (entry: Entry) => void
  onToggleArchiveEntry?: (entry: Entry) => void
  onToggleEntryTag?: (entry: Entry, tagId: number, attached: boolean) => void | Promise<void>
  onJumpToFeed?: (feedId: number, feedTitle: string) => void
  onMarkAboveRead: () => void
  onMarkAllRead: () => void
  onBatchMarkRead: (entryIds: number[]) => Promise<void>
  onBatchAttachTag: (entryIds: number[], tagId: number) => Promise<void>
  onRefresh: () => void
  refreshBar?: RefreshBarState | null
  onUpdateViewConfig: (next: ViewConfig, customForFeed: boolean) => void
  onResetFeedOverride: () => void
  isStartPage: boolean
  onSetStartPage: () => void
  onLoadMore: () => void
  onScrollMarkRead: (entryId: number) => Promise<boolean> | boolean | void
  activeFeed?: Feed | null
  feedArchivedOnly?: boolean
  onFeedArchivedOnlyChange?: (archivedOnly: boolean) => void
  globalDefaultReadMode?: ReadMode
  onQuickUpdateFeedDefaultView?: (feed: Feed, defaultView: FeedDefaultView) => void
  onEditFeed?: (feed: Feed) => void
  onShareFeed?: (feed: Feed) => void
  onOpenArchiveRules?: (feed: Feed) => void
  onTogglePinFeed?: (feed: Feed) => void
  onToggleArchiveFeed?: (feed: Feed) => void
  onUnsubscribeFeed?: (feed: Feed) => void
}

const DEFAULT_ROW_HEIGHT = 104
const VIRTUAL_OVERSCAN = 6

function findIndexForOffset(offsets: number[], target: number): number {
  let lo = 0
  let hi = offsets.length - 1
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1
    if (offsets[mid] <= target) {
      lo = mid
    } else {
      hi = mid - 1
    }
  }
  return lo
}

function clampMenuPos(rawX: number, rawY: number, menuW: number, menuH: number): { x: number; y: number } {
  const maxX = typeof window !== 'undefined' ? Math.max(8, window.innerWidth - menuW - 8) : rawX
  const maxY = typeof window !== 'undefined' ? Math.max(8, window.innerHeight - menuH - 8) : rawY
  return {
    x: Math.max(8, Math.min(rawX, maxX)),
    y: Math.max(8, Math.min(rawY, maxY)),
  }
}

function useLongPressContextMenu() {
  const timerRef = useRef<number | null>(null)
  const startRef = useRef<{ x: number; y: number }>({ x: 0, y: 0 })
  const firedRef = useRef(false)

  const clear = useCallback(() => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current)
      timerRef.current = null
    }
  }, [])

  useEffect(() => clear, [clear])

  return useCallback(
    (onTrigger: (x: number, y: number) => void) => ({
      onPointerDown: (e: React.PointerEvent<HTMLElement>) => {
        if (e.pointerType === 'mouse') return
        const target = e.target as HTMLElement | null
        if (target?.closest('button, a, input')) return
        clear()
        firedRef.current = false
        const cx = e.clientX
        const cy = e.clientY
        startRef.current = { x: cx, y: cy }
        timerRef.current = window.setTimeout(() => {
          timerRef.current = null
          firedRef.current = true
          onTrigger(cx, cy)
        }, 450)
      },
      onPointerMove: (e: React.PointerEvent<HTMLElement>) => {
        if (timerRef.current === null) return
        if (Math.hypot(e.clientX - startRef.current.x, e.clientY - startRef.current.y) > 8) {
          clear()
        }
      },
      onPointerUp: clear,
      onPointerCancel: clear,
      onClickCapture: (e: React.MouseEvent<HTMLElement>) => {
        if (firedRef.current) {
          firedRef.current = false
          e.preventDefault()
          e.stopPropagation()
        }
      },
    }),
    [clear],
  )
}

export const EntryList = memo(function EntryList({
  scope,
  entries,
  allTags,
  total,
  loading,
  selectedEntryId,
  searchQuery,
  searchScope = 'current',
  searchMode = 'keyword',
  vectorAvailable = false,
  focusSearchSeq = 0,
  onSearchChange,
  onSearchScopeChange,
  onSearchModeChange,
  viewConfig,
  isCustomFeed,
  deviceKey,
  sidebarCollapsed,
  macInset,
  onExpandSidebar,
  onMobileBack,
  onSelectEntry,
  onToggleRead,
  onToggleReadLater,
  onToggleArchiveEntry,
  onToggleEntryTag,
  onJumpToFeed,
  onMarkAboveRead,
  onMarkAllRead,
  onBatchMarkRead,
  onBatchAttachTag,
  onRefresh,
  refreshBar,
  onUpdateViewConfig,
  onResetFeedOverride,
  isStartPage,
  onSetStartPage,
  onLoadMore,
  onScrollMarkRead,
  activeFeed,
  feedArchivedOnly = false,
  onFeedArchivedOnlyChange,
  globalDefaultReadMode = 'feed',
  onQuickUpdateFeedDefaultView,
  onEditFeed,
  onShareFeed,
  onOpenArchiveRules,
  onTogglePinFeed,
  onToggleArchiveFeed,
  onUnsubscribeFeed,
}: Props) {
  const [menuOpen, setMenuOpen] = useState(false)
  const [viewOpen, setViewOpen] = useState(false)
  const handleCloseViewOptions = useCallback(() => setViewOpen(false), [])
  const [searchOpen, setSearchOpen] = useState(false)
  const [batchMode, setBatchMode] = useState(false)
  const [batchSelected, setBatchSelected] = useState<number[]>([])
  const [batchTagId, setBatchTagId] = useState<string>('')
  const [batchSubmitting, setBatchSubmitting] = useState(false)
  const programmaticScrollRef = useRef(false)
  const programmaticScrollUntilRef = useRef(0)
  const programmaticScrollRaf1Ref = useRef<number | null>(null)
  const programmaticScrollRaf2Ref = useRef<number | null>(null)
  const runProgrammaticScroll = useCallback((fn: () => void) => {
    if (programmaticScrollRaf1Ref.current !== null) {
      window.cancelAnimationFrame(programmaticScrollRaf1Ref.current)
      programmaticScrollRaf1Ref.current = null
    }
    if (programmaticScrollRaf2Ref.current !== null) {
      window.cancelAnimationFrame(programmaticScrollRaf2Ref.current)
      programmaticScrollRaf2Ref.current = null
    }
    programmaticScrollRef.current = true
    programmaticScrollUntilRef.current = performance.now() + 80
    fn()
    // Wait two frames plus a short time guard so delayed scroll events never trigger scroll-mark-read.
    programmaticScrollRaf1Ref.current = window.requestAnimationFrame(() => {
      programmaticScrollRaf1Ref.current = null
      programmaticScrollRaf2Ref.current = window.requestAnimationFrame(() => {
        programmaticScrollRaf2Ref.current = null
        programmaticScrollRef.current = false
      })
    })
  }, [])
  useEffect(() => {
    return () => {
      if (programmaticScrollRaf1Ref.current !== null) {
        window.cancelAnimationFrame(programmaticScrollRaf1Ref.current)
      }
      if (programmaticScrollRaf2Ref.current !== null) {
        window.cancelAnimationFrame(programmaticScrollRaf2Ref.current)
      }
    }
  }, [])
  const [contextMenu, setContextMenu] = useState<{ entryId: number; x: number; y: number } | null>(null)
  const [tagSubmenuOpen, setTagSubmenuOpen] = useState(false)
  const viewTriggerRef = useRef<HTMLButtonElement | null>(null)
  const moreMenuWrapRef = useRef<HTMLDivElement | null>(null)
  const contextMenuRef = useRef<HTMLDivElement | null>(null)
  const tagSubmenuRef = useRef<HTMLDivElement | null>(null)
  const searchInputRef = useRef<HTMLInputElement | null>(null)
  const listContainerRef = useRef<HTMLDivElement | null>(null)

  useEffect(() => {
    if (focusSearchSeq <= 0) return
    setSearchOpen(true)
    const raf = window.requestAnimationFrame(() => {
      searchInputRef.current?.focus()
      searchInputRef.current?.select()
    })
    return () => window.cancelAnimationFrame(raf)
  }, [focusSearchSeq])

  useEffect(() => {
    if (!menuOpen && !contextMenu) return
    const closeMenus = () => {
      setMenuOpen(false)
      setContextMenu(null)
      setTagSubmenuOpen(false)
    }
    const onOutsidePointerOrContext = (e: Event) => {
      const target = e.target as Node | null
      if (!target) return
      if (menuOpen && moreMenuWrapRef.current?.contains(target)) return
      if (contextMenu && (contextMenuRef.current?.contains(target) || tagSubmenuRef.current?.contains(target))) {
        return
      }
      closeMenus()
    }
    const onWindowBlur = () => {
      closeMenus()
    }
    window.addEventListener('pointerdown', onOutsidePointerOrContext, true)
    window.addEventListener('contextmenu', onOutsidePointerOrContext, true)
    window.addEventListener('blur', onWindowBlur)
    return () => {
      window.removeEventListener('pointerdown', onOutsidePointerOrContext, true)
      window.removeEventListener('contextmenu', onOutsidePointerOrContext, true)
      window.removeEventListener('blur', onWindowBlur)
    }
  }, [menuOpen, contextMenu])

  useEffect(() => {
    if (!menuOpen && !contextMenu && (!batchMode || viewOpen)) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing && e.keyCode !== 229) {
        if (contextMenu) {
          e.stopPropagation()
          setContextMenu(null)
          setTagSubmenuOpen(false)
        } else if (menuOpen) {
          e.stopPropagation()
          setMenuOpen(false)
        } else if (batchMode && !viewOpen) {
          e.stopPropagation()
          setBatchMode(false)
          setBatchSelected([])
        }
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [menuOpen, contextMenu, batchMode, viewOpen])
  const seenAboveRef = useRef<Set<number>>(new Set())
  const entriesRef = useRef(entries)
  entriesRef.current = entries

  const [scrollTop, setScrollTop] = useState(0)
  const [viewportHeight, setViewportHeight] = useState(640)
  const [containerWidth, setContainerWidth] = useState(0)
  const scrollRafRef = useRef<number | null>(null)
  const prevSelectedIdRef = useRef<number | null>(null)

  const layoutSig = `${viewConfig.summary_lines}|${viewConfig.show_thumbnail}|${batchMode}|${containerWidth}|${scope.scope}|${scope.targetId}`
  const rowHeightsRef = useRef<Map<number, number>>(new Map())
  const [heightVersion, setHeightVersion] = useState(0)
  const heightBumpRafRef = useRef<number | null>(null)
  const rowObserverRef = useRef<ResizeObserver | null>(null)
  const rowNodesRef = useRef<Map<number, HTMLElement>>(new Map())

  useEffect(() => {
    rowHeightsRef.current.clear()
    rowNodesRef.current.forEach((el, entryId) => {
      const h = el.offsetHeight
      if (h > 0) {
        rowHeightsRef.current.set(entryId, h)
      }
    })
    setHeightVersion((v) => v + 1)
  }, [layoutSig])

  const scheduleHeightBump = useCallback(() => {
    if (heightBumpRafRef.current !== null) return
    heightBumpRafRef.current = window.requestAnimationFrame(() => {
      heightBumpRafRef.current = null
      setHeightVersion((v) => v + 1)
    })
  }, [])

  useEffect(() => {
    const ro = new ResizeObserver((items) => {
      let changed = false
      for (const item of items) {
        const el = item.target as HTMLElement
        const id = Number(el.dataset.entryId)
        if (!id) continue
        const h = Math.round(item.borderBoxSize?.[0]?.blockSize ?? el.getBoundingClientRect().height)
        if (h > 0 && rowHeightsRef.current.get(id) !== h) {
          rowHeightsRef.current.set(id, h)
          changed = true
        }
      }
      if (changed) {
        scheduleHeightBump()
      }
    })
    rowObserverRef.current = ro
    rowNodesRef.current.forEach((el) => ro.observe(el))
    return () => {
      ro.disconnect()
      rowObserverRef.current = null
      if (heightBumpRafRef.current !== null) {
        window.cancelAnimationFrame(heightBumpRafRef.current)
        heightBumpRafRef.current = null
      }
    }
  }, [scheduleHeightBump])

  const bindRowRef = useCallback(
    (entryId: number, el: HTMLDivElement | null) => {
      const prev = rowNodesRef.current.get(entryId)
      if (prev && prev !== el) {
        rowObserverRef.current?.unobserve(prev)
        rowNodesRef.current.delete(entryId)
      }
      if (el) {
        if (prev === el) return
        rowNodesRef.current.set(entryId, el)
        rowObserverRef.current?.observe(el)
        const h = el.offsetHeight
        if (h > 0 && rowHeightsRef.current.get(entryId) !== h) {
          rowHeightsRef.current.set(entryId, h)
          scheduleHeightBump()
        }
      }
    },
    [scheduleHeightBump],
  )

  useEffect(() => {
    const root = listContainerRef.current
    if (!root) return
    const syncSize = () => {
      if (root.clientHeight > 0) {
        setViewportHeight(root.clientHeight)
      }
      const nextW = Math.round(root.clientWidth)
      if (nextW > 0) {
        setContainerWidth((prev) => (Math.abs(prev - nextW) >= 4 ? nextW : prev))
      }
    }
    syncSize()
    const ro = new ResizeObserver(syncSize)
    ro.observe(root)
    return () => ro.disconnect()
  }, [])

  const { offsets, totalHeight } = useMemo(() => {
    const offs = new Array<number>(entries.length)
    let acc = 0
    for (let i = 0; i < entries.length; i += 1) {
      offs[i] = acc
      acc += rowHeightsRef.current.get(entries[i].id) ?? DEFAULT_ROW_HEIGHT
    }
    return { offsets: offs, totalHeight: acc }
  }, [entries, heightVersion])

  const offsetsRef = useRef(offsets)
  offsetsRef.current = offsets

  useEffect(() => {
    setBatchMode(false)
    setBatchSelected([])
  }, [scope.scope, scope.targetId])

  useEffect(() => {
    setBatchSelected((prev) => {
      if (prev.length === 0) return prev
      const valid = new Set(entries.map((e) => e.id))
      const filtered = prev.filter((id) => valid.has(id))
      return filtered.length === prev.length ? prev : filtered
    })
  }, [entries])

  useEffect(() => {
    seenAboveRef.current.clear()
    setScrollTop(0)
    if (listContainerRef.current) {
      const root = listContainerRef.current
      runProgrammaticScroll(() => {
        root.scrollTop = 0
      })
    }
  }, [scope.scope, scope.targetId, viewConfig.sort_asc, viewConfig.only_unread, searchQuery, searchScope, searchMode, feedArchivedOnly, runProgrammaticScroll])

  const markReadOnScrollRef = useRef(viewConfig.mark_read_on_scroll)
  markReadOnScrollRef.current = viewConfig.mark_read_on_scroll
  const onScrollMarkReadRef = useRef(onScrollMarkRead)
  onScrollMarkReadRef.current = onScrollMarkRead

  const checkScrollMarkRead = useCallback((curScrollTop: number) => {
    if (!markReadOnScrollRef.current || curScrollTop <= 0) return
    const curEntries = entriesRef.current
    const curOffsets = offsetsRef.current
    if (curEntries.length === 0 || curOffsets.length !== curEntries.length) return
    const cutoffIdx = findIndexForOffset(curOffsets, curScrollTop)
    for (let i = 0; i <= cutoffIdx; i += 1) {
      const e = curEntries[i]
      const rowH = rowHeightsRef.current.get(e.id) ?? DEFAULT_ROW_HEIGHT
      if (curOffsets[i] + rowH <= curScrollTop + 2) {
        if (!seenAboveRef.current.has(e.id) && !e.is_read) {
          seenAboveRef.current.add(e.id)
          void Promise.resolve(onScrollMarkReadRef.current(e.id)).then((ok) => {
            if (ok === false) {
              seenAboveRef.current.delete(e.id)
            }
          })
        }
      }
    }
  }, [])

  const handleListScroll = useCallback(() => {
    setContextMenu((cur) => (cur ? null : cur))
    setTagSubmenuOpen(false)
    if (scrollRafRef.current !== null) return
    scrollRafRef.current = window.requestAnimationFrame(() => {
      scrollRafRef.current = null
      const root = listContainerRef.current
      if (!root) return
      const st = root.scrollTop
      setScrollTop(st)
      if (!programmaticScrollRef.current && performance.now() >= programmaticScrollUntilRef.current) {
        checkScrollMarkRead(st)
      }
    })
  }, [checkScrollMarkRead])

  useEffect(() => {
    return () => {
      if (scrollRafRef.current !== null) {
        window.cancelAnimationFrame(scrollRafRef.current)
      }
    }
  }, [])

  // Keep keyboard-selected row visible inside virtualized list (only on selection change)
  useLayoutEffect(() => {
    if (prevSelectedIdRef.current === selectedEntryId) return
    prevSelectedIdRef.current = selectedEntryId
    if (!selectedEntryId || !listContainerRef.current) return
    const curEntries = entriesRef.current
    const curOffsets = offsetsRef.current
    const idx = curEntries.findIndex((e) => e.id === selectedEntryId)
    if (idx < 0 || idx >= curOffsets.length) return
    const root = listContainerRef.current
    const top = curOffsets[idx] ?? 0
    const rowH = rowHeightsRef.current.get(selectedEntryId) ?? DEFAULT_ROW_HEIGHT
    const bottom = top + rowH
    const curTop = root.scrollTop
    const curBottom = curTop + root.clientHeight
    if (top < curTop) {
      runProgrammaticScroll(() => {
        root.scrollTop = top
        setScrollTop(top)
      })
    } else if (bottom > curBottom && root.clientHeight > 0) {
      const nextTop = Math.max(0, bottom - root.clientHeight)
      runProgrammaticScroll(() => {
        root.scrollTop = nextTop
        setScrollTop(nextTop)
      })
    }
  }, [selectedEntryId, runProgrammaticScroll])

  const batchSelectedSet = useMemo(() => new Set(batchSelected), [batchSelected])

  const { startIdx, endIdx, offsetY } = useMemo(() => {
    if (entries.length === 0) {
      return { startIdx: 0, endIdx: -1, offsetY: 0 }
    }
    const firstVisible = findIndexForOffset(offsets, Math.max(0, scrollTop))
    const lastVisible = findIndexForOffset(offsets, Math.max(0, scrollTop + viewportHeight))
    const start = Math.max(0, firstVisible - VIRTUAL_OVERSCAN)
    const end = Math.min(entries.length - 1, lastVisible + VIRTUAL_OVERSCAN)
    return { startIdx: start, endIdx: end, offsetY: offsets[start] ?? 0 }
  }, [entries.length, offsets, scrollTop, viewportHeight])

  const visibleSlice = useMemo(
    () => (endIdx >= startIdx ? entries.slice(startIdx, endIdx + 1) : []),
    [entries, startIdx, endIdx],
  )

  const toggleBatchId = useCallback((id: number) => {
    setBatchSelected((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]))
  }, [])

  const handleRowClick = useCallback(
    (entry: Entry) => {
      if (batchMode) {
        toggleBatchId(entry.id)
        return
      }
      const safeUrl = safeExternalURL(entry.url)
      if (viewConfig.open_in_new_tab && safeUrl) {
        openExternalURL(safeUrl)
      }
      onSelectEntry(entry)
    },
    [batchMode, toggleBatchId, viewConfig.open_in_new_tab, onSelectEntry],
  )

  const handleBatchApplyTag = async () => {
    const tid = Number(batchTagId)
    if (!tid || batchSelected.length === 0 || batchSubmitting) return
    setBatchSubmitting(true)
    try {
      await onBatchAttachTag(batchSelected, tid)
      setBatchSelected([])
      setBatchMode(false)
    } catch {
      // preserve selection so user can retry
    } finally {
      setBatchSubmitting(false)
    }
  }

  const handleBatchRead = async () => {
    if (batchSelected.length === 0 || batchSubmitting) return
    setBatchSubmitting(true)
    try {
      await onBatchMarkRead(batchSelected)
      setBatchSelected([])
      setBatchMode(false)
    } catch {
      // preserve selection so user can retry
    } finally {
      setBatchSubmitting(false)
    }
  }

  const handleOpenEntryContextMenu = useCallback((entry: Entry, x: number, y: number) => {
    const pos = clampMenuPos(x, y, 224, 255)
    setMenuOpen(false)
    setViewOpen(false)
    setTagSubmenuOpen(false)
    setContextMenu({ entryId: entry.id, x: pos.x, y: pos.y })
  }, [])

  const contextMenuEntry = useMemo(
    () => (contextMenu ? entries.find((e) => e.id === contextMenu.entryId) ?? null : null),
    [contextMenu, entries],
  )
  const contextEntryUrl = contextMenuEntry ? safeExternalURL(contextMenuEntry.url) : ''
  const tagSubmenuPos = useMemo(() => {
    if (!contextMenu) return { x: 0, y: 0 }
    const winW = typeof window !== 'undefined' ? window.innerWidth : 1200
    const subW = 196
    const subH = Math.min(260, Math.max(88, allTags.length * 36 + 16))
    const openLeft = contextMenu.x + 224 + 6 + subW > winW - 8
    const rawX = openLeft ? contextMenu.x - subW - 6 : contextMenu.x + 224 + 6
    const rawYOffset = onToggleArchiveEntry ? 148 : 112
    return clampMenuPos(rawX, contextMenu.y + rawYOffset, subW, subH)
  }, [contextMenu, allTags.length, onToggleArchiveEntry])

  const isSemanticActive = Boolean(vectorAvailable && searchMode === 'semantic' && searchQuery.trim() !== '')
  const activeHighlightQuery = isSemanticActive ? '' : searchQuery.trim()
  const useGlobalListSearch = searchQuery.trim() !== '' && searchScope === 'all'
  const isFeedArchivedView = Boolean(scope.scope === 'feed' && feedArchivedOnly && !useGlobalListSearch)
  const effectiveOnlyUnread = Boolean(
    viewConfig.only_unread &&
      !isFeedArchivedView &&
      !useGlobalListSearch &&
      scope.scope !== 'read_later' &&
      scope.scope !== 'tag',
  )
  const remainingToLoad = isSemanticActive
    ? 0
    : effectiveOnlyUnread
      ? Math.max(0, total - entries.filter((e) => !e.is_read).length)
      : Math.max(0, total - entries.length)
  const hasSelectedInList = Boolean(selectedEntryId && entries.some((e) => e.id === selectedEntryId))
  const hasActiveViewFilter = Boolean(
    isCustomFeed ||
      effectiveOnlyUnread ||
      viewConfig.sort_asc ||
      viewConfig.mark_read_on_scroll ||
      viewConfig.open_in_new_tab,
  )
  const macDesktop = isMacDesktopApp()
  const showMacInset = macInset ?? (macDesktop && sidebarCollapsed)

  return (
    <section
      className="relative flex h-full w-full flex-col border-r border-stone-200 bg-white dark:border-zinc-800 dark:bg-zinc-950 md:w-[var(--fw-list-w,384px)] md:shrink-0"
    >
      {/* Top Toolbar */}
      <div
        data-tauri-drag-region={macDesktop ? '' : undefined}
        className={`relative flex h-12 shrink-0 items-center justify-between gap-2 border-b border-stone-200 px-3 dark:border-zinc-800 ${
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
          <h1 className="pointer-events-none truncate text-sm font-semibold">{scope.label}</h1>
          <span className="pointer-events-none shrink-0 text-xs text-stone-400">{total}</span>
          <RefreshStatusBadge refreshBar={refreshBar} />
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
            onClick={() => {
              if (searchOpen || searchQuery) {
                onSearchChange('')
                setSearchOpen(false)
              } else {
                setSearchOpen(true)
              }
            }}
            title={searchOpen || searchQuery ? '清空并收起搜索' : '全文检索'}
            className={`rounded-lg p-1.5 hover:bg-stone-100 dark:hover:bg-zinc-800 ${
              searchOpen || searchQuery ? 'bg-teal-50 text-teal-600 dark:bg-teal-950/50 dark:text-teal-300' : 'text-stone-500'
            }`}
          >
            <Search className="h-4 w-4" />
          </button>
          <button
            type="button"
            disabled={!hasSelectedInList}
            onClick={onMarkAboveRead}
            title={hasSelectedInList ? '标记以上为已读 (M)' : '请先选中一篇文章，再标记以上为已读 (M)'}
            className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 disabled:opacity-35 disabled:pointer-events-none dark:hover:bg-zinc-800"
          >
            <CheckCheck className="h-4 w-4" />
          </button>
          <div className="relative">
            <button
              ref={viewTriggerRef}
              type="button"
              onClick={() => {
                setMenuOpen(false)
                setViewOpen((v) => !v)
              }}
              title="列表显示选项"
              className={`rounded-lg p-1.5 hover:bg-stone-100 dark:hover:bg-zinc-800 ${
                viewOpen || hasActiveViewFilter ? 'text-teal-600' : 'text-stone-500'
              }`}
            >
              <SlidersHorizontal className="h-4 w-4" />
            </button>
            <ViewOptionsPopover
              open={viewOpen}
              triggerRef={viewTriggerRef}
              scope={scope}
              config={viewConfig}
              isCustomFeed={isCustomFeed}
              deviceKey={deviceKey}
              activeFeed={activeFeed}
              globalDefaultReadMode={globalDefaultReadMode}
              onClose={handleCloseViewOptions}
              onChange={onUpdateViewConfig}
              onResetToGlobal={onResetFeedOverride}
              onQuickUpdateFeedDefaultView={onQuickUpdateFeedDefaultView}
            />
          </div>
          <div ref={moreMenuWrapRef} className="relative">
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
              <div
                onContextMenu={(e) => e.preventDefault()}
                className="absolute right-0 top-9 z-40 w-48 rounded-xl border border-stone-200 bg-white py-1.5 text-sm shadow-xl dark:border-zinc-800 dark:bg-zinc-900"
              >
                  {activeFeed && (
                    <>
                      {onEditFeed && (
                        <button
                          type="button"
                          onClick={() => {
                            setMenuOpen(false)
                            onEditFeed(activeFeed)
                          }}
                          className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                        >
                          <Settings2 className="h-3.5 w-3.5 text-teal-600" />
                          编辑订阅源设置
                        </button>
                      )}
                      {onShareFeed && (
                        <button
                          type="button"
                          onClick={() => {
                            setMenuOpen(false)
                            onShareFeed(activeFeed)
                          }}
                          className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                        >
                          <Share2 className="h-3.5 w-3.5 text-teal-600" />
                          分享 / 定位此源
                        </button>
                      )}
                      {onOpenArchiveRules && (
                        <button
                          type="button"
                          onClick={() => {
                            setMenuOpen(false)
                            onOpenArchiveRules(activeFeed)
                          }}
                          className="flex w-full items-center justify-between gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                        >
                          <span className="flex items-center gap-2">
                            <Filter className="h-3.5 w-3.5 text-teal-600" />
                            指定文章归档规则
                          </span>
                          {(activeFeed.archive_rules_count ?? 0) > 0 && (
                            <span className="rounded-full bg-teal-50 px-1.5 py-0.5 text-[10px] font-semibold tabular-nums text-teal-700 dark:bg-teal-950/60 dark:text-teal-300">
                              {activeFeed.archive_rules_count}
                            </span>
                          )}
                        </button>
                      )}
                      {onTogglePinFeed && !activeFeed.is_archived && (
                        <button
                          type="button"
                          onClick={() => {
                            setMenuOpen(false)
                            onTogglePinFeed(activeFeed)
                          }}
                          className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                        >
                          <Pin className={`h-3.5 w-3.5 ${activeFeed.is_pinned ? 'text-teal-600' : ''}`} />
                          {activeFeed.is_pinned ? '取消特别关注' : '加入特别关注（置顶）'}
                        </button>
                      )}
                      {onToggleArchiveFeed && (
                        <button
                          type="button"
                          onClick={() => {
                            setMenuOpen(false)
                            onToggleArchiveFeed(activeFeed)
                          }}
                          className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                        >
                          {activeFeed.is_archived ? (
                            <>
                              <ArchiveRestore className="h-3.5 w-3.5 text-teal-600" />
                              移出归档（恢复订阅）
                            </>
                          ) : (
                            <>
                              <Archive className="h-3.5 w-3.5 text-stone-500" />
                              归档此订阅源
                            </>
                          )}
                        </button>
                      )}
                      {onUnsubscribeFeed && (
                        <button
                          type="button"
                          onClick={() => {
                            setMenuOpen(false)
                            onUnsubscribeFeed(activeFeed)
                          }}
                          className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-950/30"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                          退订此订阅源
                        </button>
                      )}
                      <div className="my-1 border-t border-stone-100 dark:border-zinc-800" />
                    </>
                  )}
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
                  {!isFeedArchivedView && (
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
                  )}
                  {scope.scope !== 'archived' && (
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
                  )}
              </div>
            )}
          </div>
        </div>
        <RefreshProgressLine refreshBar={refreshBar} />
      </div>

      {/* Per-feed Active / Archived entries tab bar */}
      {scope.scope === 'feed' &&
        activeFeed &&
        onFeedArchivedOnlyChange &&
        ((activeFeed.archived_entry_count ?? 0) > 0 || feedArchivedOnly) && (
          <div className="flex items-center justify-between gap-2 border-b border-stone-200/80 bg-stone-50/70 px-3 py-1.5 text-xs dark:border-zinc-800 dark:bg-zinc-900/60">
            <div role="tablist" aria-label="订阅文章归档切换" className="inline-flex items-center gap-1 rounded-lg bg-stone-200/60 p-0.5 dark:bg-zinc-800">
              <button
                type="button"
                role="tab"
                aria-selected={!feedArchivedOnly}
                onClick={() => onFeedArchivedOnlyChange(false)}
                className={`rounded-md px-2.5 py-0.5 font-medium transition ${
                  !feedArchivedOnly
                    ? 'bg-white text-teal-700 shadow-xs dark:bg-zinc-900 dark:text-teal-300'
                    : 'text-stone-600 hover:text-stone-900 dark:text-zinc-400 dark:hover:text-zinc-200'
                }`}
              >
                活跃文章
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={feedArchivedOnly}
                onClick={() => onFeedArchivedOnlyChange(true)}
                className={`inline-flex items-center gap-1 rounded-md px-2.5 py-0.5 font-medium transition ${
                  feedArchivedOnly
                    ? 'bg-white text-teal-700 shadow-xs dark:bg-zinc-900 dark:text-teal-300'
                    : 'text-stone-600 hover:text-stone-900 dark:text-zinc-400 dark:hover:text-zinc-200'
                }`}
              >
                <Archive className="h-3 w-3" />
                <span>已归档</span>
                {(activeFeed.archived_entry_count ?? 0) > 0 && (
                  <span className="tabular-nums opacity-80">({activeFeed.archived_entry_count})</span>
                )}
              </button>
            </div>
            {onOpenArchiveRules && (
              <button
                type="button"
                onClick={() => onOpenArchiveRules(activeFeed)}
                className="inline-flex shrink-0 items-center gap-1 rounded-md px-2 py-0.5 text-[11px] font-medium text-stone-500 hover:bg-stone-200/60 hover:text-teal-700 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-teal-300"
              >
                <Filter className="h-3 w-3" />
                <span>规则{(activeFeed.archive_rules_count ?? 0) > 0 ? ` (${activeFeed.archive_rules_count})` : ''}</span>
              </button>
            )}
          </div>
        )}

      {/* Active view filter chips */}
      {hasActiveViewFilter && (
        <div className="flex flex-wrap items-center gap-1.5 border-b border-stone-200/80 bg-stone-50/80 px-3 py-1.5 text-[11px] dark:border-zinc-800 dark:bg-zinc-900/60">
          {isCustomFeed && (
            <button
              type="button"
              onClick={onResetFeedOverride}
              title="点击恢复跟随全局列表视图配置"
              className="inline-flex items-center gap-1 rounded-full border border-teal-300/80 bg-teal-50 px-2 py-0.5 font-medium text-teal-700 hover:bg-teal-100 dark:border-teal-800 dark:bg-teal-950/50 dark:text-teal-300"
            >
              <span>自定义此源</span>
              <X className="h-3 w-3" />
            </button>
          )}
          {effectiveOnlyUnread && (
            <button
              type="button"
              onClick={() => onUpdateViewConfig({ ...viewConfig, only_unread: false }, isCustomFeed)}
              title="点击显示全部文章 (B)"
              className="inline-flex items-center gap-1 rounded-full border border-stone-300 bg-white px-2 py-0.5 font-medium text-stone-700 hover:bg-stone-100 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 dark:hover:bg-zinc-700"
            >
              <span>仅未读</span>
              <X className="h-3 w-3" />
            </button>
          )}
          {viewConfig.sort_asc && (
            <button
              type="button"
              onClick={() => onUpdateViewConfig({ ...viewConfig, sort_asc: false }, isCustomFeed)}
              title="点击恢复从新到旧排序"
              className="inline-flex items-center gap-1 rounded-full border border-stone-300 bg-white px-2 py-0.5 font-medium text-stone-700 hover:bg-stone-100 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 dark:hover:bg-zinc-700"
            >
              <span>从旧到新</span>
              <X className="h-3 w-3" />
            </button>
          )}
          {viewConfig.mark_read_on_scroll && (
            <button
              type="button"
              onClick={() => onUpdateViewConfig({ ...viewConfig, mark_read_on_scroll: false }, isCustomFeed)}
              title="点击关闭滚动自动标记已读"
              className="inline-flex items-center gap-1 rounded-full border border-stone-300 bg-white px-2 py-0.5 font-medium text-stone-700 hover:bg-stone-100 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 dark:hover:bg-zinc-700"
            >
              <span>滚动标已读</span>
              <X className="h-3 w-3" />
            </button>
          )}
          {viewConfig.open_in_new_tab && (
            <button
              type="button"
              onClick={() => onUpdateViewConfig({ ...viewConfig, open_in_new_tab: false }, isCustomFeed)}
              title="点击关闭自动新标签打开源网页"
              className="inline-flex items-center gap-1 rounded-full border border-stone-300 bg-white px-2 py-0.5 font-medium text-stone-700 hover:bg-stone-100 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 dark:hover:bg-zinc-700"
            >
              <span>外部新页打开</span>
              <X className="h-3 w-3" />
            </button>
          )}
        </div>
      )}

      {/* Search bar */}
      {(searchOpen || searchQuery) && (
        <div className="flex items-center gap-2 border-b border-stone-200 bg-stone-50 px-3 py-2 dark:border-zinc-800 dark:bg-zinc-900">
          {vectorAvailable && searchMode === 'semantic' ? (
            <Sparkles className="h-3.5 w-3.5 shrink-0 text-teal-600 dark:text-teal-400" />
          ) : (
            <Search className="h-3.5 w-3.5 shrink-0 text-stone-400 dark:text-zinc-400" />
          )}
          <input
            ref={searchInputRef}
            type="text"
            value={searchQuery}
            onChange={(e) => onSearchChange(e.target.value)}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing || e.keyCode === 229) return
              if (e.key === 'Escape') {
                e.preventDefault()
                e.stopPropagation()
                onSearchChange('')
                setSearchOpen(false)
              } else if (e.key === 'Enter' || e.key === 'ArrowDown') {
                e.preventDefault()
                e.currentTarget.blur()
                if (entries.length > 0 && !selectedEntryId) {
                  onSelectEntry(entries[0])
                }
              }
            }}
            placeholder={
              vectorAvailable && searchMode === 'semantic'
                ? '语义搜索：输入自然语言问题或主题…'
                : searchScope === 'all'
                  ? '全库搜索全部文章（含归档）…'
                  : '全文搜索标题、摘要与已存正文…'
            }
            autoFocus
            className="min-w-0 flex-1 bg-transparent text-sm outline-none"
          />
          {onSearchScopeChange && !(vectorAvailable && searchMode === 'semantic') && (
            <div
              role="group"
              aria-label="搜索范围切换"
              className="inline-flex shrink-0 items-center rounded-lg border border-stone-200 bg-stone-100/80 p-0.5 text-[11px] dark:border-zinc-700 dark:bg-zinc-800"
            >
              <button
                type="button"
                aria-pressed={searchScope === 'current'}
                onClick={() => onSearchScopeChange('current')}
                title={scope.scope === 'all' ? '仅搜索活跃订阅源文章' : `仅搜索「${scope.label}」范围内文章`}
                className={`rounded-md px-1.5 py-0.5 font-medium transition ${
                  searchScope === 'current'
                    ? 'bg-white text-teal-700 shadow-xs dark:bg-zinc-900 dark:text-teal-300'
                    : 'text-stone-500 hover:text-stone-800 dark:text-zinc-400 dark:hover:text-zinc-200'
                }`}
              >
                {scope.scope === 'all' ? '活跃' : '当前'}
              </button>
              <button
                type="button"
                aria-pressed={searchScope === 'all'}
                onClick={() => onSearchScopeChange('all')}
                title="检索全部订阅源文章（含归档）"
                className={`rounded-md px-1.5 py-0.5 font-medium transition ${
                  searchScope === 'all'
                    ? 'bg-white text-teal-700 shadow-xs dark:bg-zinc-900 dark:text-teal-300'
                    : 'text-stone-500 hover:text-stone-800 dark:text-zinc-400 dark:hover:text-zinc-200'
                }`}
              >
                全部
              </button>
            </div>
          )}
          {vectorAvailable && onSearchModeChange && (
            <div
              role="group"
              aria-label="搜索模式切换"
              className="inline-flex shrink-0 items-center rounded-lg border border-stone-200 bg-stone-100/80 p-0.5 text-[11px] dark:border-zinc-700 dark:bg-zinc-800"
            >
              <button
                type="button"
                aria-pressed={searchMode === 'keyword'}
                onClick={() => onSearchModeChange('keyword')}
                className={`rounded-md px-1.5 py-0.5 font-medium transition ${
                  searchMode === 'keyword'
                    ? 'bg-white text-teal-700 shadow-xs dark:bg-zinc-900 dark:text-teal-300'
                    : 'text-stone-500 hover:text-stone-800 dark:text-zinc-400 dark:hover:text-zinc-200'
                }`}
              >
                关键词
              </button>
              <button
                type="button"
                aria-pressed={searchMode === 'semantic'}
                onClick={() => onSearchModeChange('semantic')}
                className={`inline-flex items-center gap-0.5 rounded-md px-1.5 py-0.5 font-medium transition ${
                  searchMode === 'semantic'
                    ? 'bg-white text-teal-700 shadow-xs dark:bg-zinc-900 dark:text-teal-300'
                    : 'text-stone-500 hover:text-stone-800 dark:text-zinc-400 dark:hover:text-zinc-200'
                }`}
              >
                <Sparkles className="h-2.5 w-2.5" />
                语义
              </button>
            </div>
          )}
          <button
            type="button"
            onClick={() => {
              onSearchChange('')
              setSearchOpen(false)
            }}
            title="清空并收起搜索"
            aria-label="清空并收起搜索"
            className="shrink-0 text-stone-400 hover:text-stone-600 dark:text-zinc-400 dark:hover:text-zinc-200"
          >
            <X className="h-3.5 w-3.5" />
          </button>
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
              {batchSelected.length === entries.length && entries.length > 0
                ? `取消全选 (${entries.length})`
                : `全选已加载 (${entries.length})`}
            </button>
            <span className="text-stone-500">已选 {batchSelected.length} 篇</span>
          </div>
          <div className="flex items-center gap-1.5">
            <select
              value={batchTagId}
              onChange={(e) => setBatchTagId(e.target.value)}
              className="rounded border border-stone-300 bg-white px-1.5 py-1 text-xs dark:border-zinc-700 dark:bg-zinc-800"
            >
              <option value="">选择标签</option>
              {allTags.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
            </select>
            <button
              type="button"
              disabled={batchSubmitting || batchSelected.length === 0 || !batchTagId}
              onClick={() => void handleBatchApplyTag()}
              className="inline-flex items-center gap-1 rounded bg-teal-600 px-2 py-1 font-medium text-white disabled:opacity-40"
            >
              {batchSubmitting ? <Loader2 className="h-3 w-3 animate-spin" /> : <TagIcon className="h-3 w-3" />}
              批量打标
            </button>
            <button
              type="button"
              disabled={batchSubmitting || batchSelected.length === 0}
              onClick={() => void handleBatchRead()}
              className="rounded border border-stone-300 bg-white px-2 py-1 font-medium disabled:opacity-40 dark:border-zinc-700 dark:bg-zinc-800"
            >
              标已读
            </button>
          </div>
        </div>
      )}

      {/* Entries (Magazine layout, virtualized) */}
      <div ref={listContainerRef} onScroll={handleListScroll} className="relative flex-1 overflow-y-auto">
        {loading && entries.length > 0 && (
          <div className="pointer-events-none sticky top-0 z-10 h-0.5 w-full overflow-hidden bg-teal-500/20">
            <div className="h-full w-1/3 animate-pulse bg-teal-600" />
          </div>
        )}
        {loading && entries.length === 0 ? (
          <div className="flex h-40 items-center justify-center text-stone-400">
            <Loader2 className="h-5 w-5 animate-spin" />
          </div>
        ) : entries.length === 0 ? (
          <div className="flex h-52 flex-col items-center justify-center px-6 text-center text-sm text-stone-400">
            {searchQuery.trim() ? (
              <>
                <p>
                  {searchScope === 'all'
                    ? `在全部文章（含归档）中没有匹配「${searchQuery.trim()}」的文章`
                    : `在当前范围没有匹配「${searchQuery.trim()}」的文章`}
                </p>
                <div className="mt-3 flex flex-wrap items-center justify-center gap-2">
                  {searchScope !== 'all' && onSearchScopeChange && !(vectorAvailable && searchMode === 'semantic') && (
                    <button
                      type="button"
                      onClick={() => onSearchScopeChange('all')}
                      className="rounded-lg bg-teal-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-teal-700"
                    >
                      在全部文章（含归档）中搜索
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={() => {
                      onSearchChange('')
                      setSearchOpen(false)
                    }}
                    className="rounded-lg border border-stone-200 px-3 py-1.5 text-xs font-medium text-stone-600 hover:bg-stone-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
                  >
                    清空搜索
                  </button>
                </div>
              </>
            ) : feedArchivedOnly && onFeedArchivedOnlyChange ? (
              <>
                <p>该订阅源暂无已归档文章</p>
                <button
                  type="button"
                  onClick={() => onFeedArchivedOnlyChange(false)}
                  className="mt-3 rounded-lg border border-stone-200 px-3 py-1.5 text-xs font-medium text-stone-600 hover:bg-stone-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
                >
                  返回活跃文章
                </button>
              </>
            ) : effectiveOnlyUnread ? (
              <>
                <p>当前范围已全部读完</p>
                <button
                  type="button"
                  onClick={() => onUpdateViewConfig({ ...viewConfig, only_unread: false }, isCustomFeed)}
                  className="mt-3 rounded-lg border border-stone-200 px-3 py-1.5 text-xs font-medium text-stone-600 hover:bg-stone-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
                >
                  显示全部文章
                </button>
              </>
            ) : scope.scope === 'archived' ? (
              <>
                <p>暂无归档订阅的文章</p>
                <p className="mt-1 text-xs">右键任意订阅源选择「归档此订阅源」即可移入此处</p>
              </>
            ) : (
              <>
                <p>当前列表暂无文章</p>
                <p className="mt-1 text-xs">试试点击右上角刷新或添加新订阅源</p>
              </>
            )}
          </div>
        ) : (
          <div style={{ height: `${totalHeight}px`, position: 'relative' }}>
            <div
              className="divide-y divide-stone-100 dark:divide-zinc-800/80"
              style={{ transform: `translateY(${offsetY}px)`, willChange: 'transform' }}
            >
              {visibleSlice.map((entry) => (
                <EntryRow
                  key={entry.id}
                  entry={entry}
                  selected={entry.id === selectedEntryId}
                  isChecked={batchSelectedSet.has(entry.id)}
                  batchMode={batchMode}
                  showThumbnail={viewConfig.show_thumbnail}
                  summaryLines={viewConfig.summary_lines}
                  highlightQuery={activeHighlightQuery}
                  canJumpToFeed={Boolean(onJumpToFeed && entry.feed_id > 0 && !(scope.scope === 'feed' && scope.targetId === entry.feed_id))}
                  onBindRef={bindRowRef}
                  onRowClick={handleRowClick}
                  onToggleBatch={toggleBatchId}
                  onToggleRead={onToggleRead}
                  onOpenMenu={handleOpenEntryContextMenu}
                  onJumpToFeed={onJumpToFeed}
                />
              ))}
            </div>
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

      {contextMenu && contextMenuEntry && (
        <>
          <div
            ref={contextMenuRef}
            onContextMenu={(e) => e.preventDefault()}
            style={{ left: `${contextMenu.x}px`, top: `${contextMenu.y}px` }}
            className="fixed z-50 w-56 rounded-xl border border-stone-200 bg-white py-1.5 text-sm shadow-2xl dark:border-zinc-800 dark:bg-zinc-900"
          >
            <button
              type="button"
              disabled={!contextEntryUrl}
              onMouseEnter={() => setTagSubmenuOpen(false)}
              onClick={() => {
                if (contextEntryUrl) openExternalURL(contextEntryUrl)
                setContextMenu(null)
              }}
              className="flex w-full items-center justify-between gap-2 px-3 py-2 text-left hover:bg-stone-100 disabled:pointer-events-none disabled:opacity-40 dark:hover:bg-zinc-800"
            >
              <span className="pl-5">在新页面打开源网页</span>
              <ExternalLink className="h-4 w-4 shrink-0 text-stone-500 dark:text-zinc-400" />
            </button>

            <div className="my-1 border-t border-stone-100 dark:border-zinc-800" />

            <button
              type="button"
              onMouseEnter={() => setTagSubmenuOpen(false)}
              onClick={() => {
                onToggleRead(contextMenuEntry)
                setContextMenu(null)
              }}
              className="flex w-full items-center justify-between gap-2 px-3 py-2 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
            >
              <span className="pl-5">{contextMenuEntry.is_read ? '标记为未读' : '标记为已读'}</span>
              {contextMenuEntry.is_read ? (
                <CheckCircle2 className="h-4 w-4 shrink-0 text-teal-600 dark:text-teal-400" />
              ) : (
                <Circle className="h-4 w-4 shrink-0 text-stone-500 dark:text-zinc-400" />
              )}
            </button>

            {onToggleReadLater && (
              <button
                type="button"
                onMouseEnter={() => setTagSubmenuOpen(false)}
                onClick={() => {
                  onToggleReadLater(contextMenuEntry)
                  setContextMenu(null)
                }}
                className="flex w-full items-center justify-between gap-2 px-3 py-2 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
              >
                <span className="flex items-center gap-2">
                  <span
                    className={`inline-flex h-3.5 w-3.5 items-center justify-center rounded border ${
                      contextMenuEntry.is_read_later
                        ? 'border-teal-600 bg-teal-600 text-white'
                        : 'border-stone-400 dark:border-zinc-500'
                    }`}
                  >
                    {contextMenuEntry.is_read_later && <Check className="h-2.5 w-2.5" />}
                  </span>
                  <span>稍后阅读</span>
                </span>
                <Bookmark className="h-4 w-4 shrink-0 text-stone-500 dark:text-zinc-400" />
              </button>
            )}

            {onToggleArchiveEntry && (
              <button
                type="button"
                onMouseEnter={() => setTagSubmenuOpen(false)}
                onClick={() => {
                  onToggleArchiveEntry(contextMenuEntry)
                  setContextMenu(null)
                }}
                className="flex w-full items-center justify-between gap-2 px-3 py-2 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
              >
                <span className="pl-5">
                  {contextMenuEntry.is_archived ? '移出归档（恢复活跃）' : '归档此文章（低噪折叠）'}
                </span>
                {contextMenuEntry.is_archived ? (
                  <ArchiveRestore className="h-4 w-4 shrink-0 text-teal-600 dark:text-teal-400" />
                ) : (
                  <Archive className="h-4 w-4 shrink-0 text-stone-500 dark:text-zinc-400" />
                )}
              </button>
            )}

            {onToggleEntryTag && (
              <button
                type="button"
                onMouseEnter={() => setTagSubmenuOpen(true)}
                onClick={() => setTagSubmenuOpen((v) => !v)}
                className={`flex w-full items-center justify-between gap-2 px-3 py-2 text-left hover:bg-stone-100 dark:hover:bg-zinc-800 ${
                  tagSubmenuOpen ? 'bg-stone-100 dark:bg-zinc-800' : ''
                }`}
              >
                <span className="flex items-center gap-2">
                  <ChevronRight className="h-3.5 w-3.5 text-stone-500 dark:text-zinc-400" />
                  <span>标签</span>
                </span>
                <TagIcon className="h-4 w-4 shrink-0 text-stone-500 dark:text-zinc-400" />
              </button>
            )}
          </div>

          {onToggleEntryTag && tagSubmenuOpen && (
            <div
              ref={tagSubmenuRef}
              onContextMenu={(e) => e.preventDefault()}
              style={{
                left: `${tagSubmenuPos.x - 6}px`,
                top: `${tagSubmenuPos.y}px`,
              }}
              className="fixed z-50 pl-1.5"
            >
              <div className="max-h-64 w-48 overflow-y-auto rounded-xl border border-stone-200 bg-white py-1.5 text-xs shadow-2xl dark:border-zinc-800 dark:bg-zinc-900">
                {allTags.length === 0 ? (
                  <div className="px-3 py-2 text-stone-400">暂无标签，请在侧边栏新建</div>
                ) : (
                  allTags.map((tag) => {
                    const attached = Boolean(contextMenuEntry.tags?.some((t) => t.id === tag.id))
                    return (
                      <button
                        key={tag.id}
                        type="button"
                        onClick={() => {
                          void onToggleEntryTag(contextMenuEntry, tag.id, attached)
                        }}
                        className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                      >
                        <span
                          className={`inline-flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded border ${
                            attached
                              ? 'border-teal-600 bg-teal-600 text-white'
                              : 'border-stone-400 dark:border-zinc-500'
                          }`}
                        >
                          {attached && <Check className="h-2.5 w-2.5" />}
                        </span>
                        <span className="truncate"># {tag.name}</span>
                      </button>
                    )
                  })
                )}
              </div>
            </div>
          )}
        </>
      )}
    </section>
  )
})

const EntryRow = memo(function EntryRow({
  entry,
  selected,
  isChecked,
  batchMode,
  showThumbnail,
  summaryLines,
  highlightQuery,
  canJumpToFeed,
  onBindRef,
  onRowClick,
  onToggleBatch,
  onToggleRead,
  onOpenMenu,
  onJumpToFeed,
}: {
  entry: Entry
  selected: boolean
  isChecked: boolean
  batchMode: boolean
  showThumbnail: boolean
  summaryLines: number
  highlightQuery: string
  canJumpToFeed: boolean
  onBindRef: (entryId: number, el: HTMLDivElement | null) => void
  onRowClick: (entry: Entry) => void
  onToggleBatch: (id: number) => void
  onToggleRead: (entry: Entry) => void
  onOpenMenu: (entry: Entry, x: number, y: number) => void
  onJumpToFeed?: (feedId: number, feedTitle: string) => void
}) {
  const thumb = showThumbnail && entry.thumbnail_url ? proxyImageURL(entry.thumbnail_url, entry.url, true) : ''
  const hasAudio =
    entry.enclosure_url &&
    (entry.enclosure_type.startsWith('audio/') || /\.(mp3|m4a|aac|ogg|opus|wav)(\?|$)/i.test(entry.enclosure_url))
  const rowRef = useCallback((el: HTMLDivElement | null) => onBindRef(entry.id, el), [onBindRef, entry.id])
  const bindLongPress = useLongPressContextMenu()
  const isReadDimmed = entry.is_read && !(selected && !batchMode)

  return (
    <div
      ref={rowRef}
      data-entry-id={entry.id}
      onClick={() => onRowClick(entry)}
      onContextMenu={(e) => {
        e.preventDefault()
        onOpenMenu(entry, e.clientX, e.clientY)
      }}
      {...bindLongPress((x, y) => onOpenMenu(entry, x, y))}
      className={`group cursor-pointer select-none px-3.5 py-3 transition-colors ${
        selected && !batchMode
          ? 'fw-entry-selected'
          : isChecked
            ? 'bg-teal-50/70 dark:bg-teal-950/30'
            : 'hover:bg-stone-50 dark:hover:bg-zinc-900/60'
      }`}
    >
      <div className="flex items-start justify-between gap-2.5">
        {batchMode && (
          <input
            type="checkbox"
            checked={isChecked}
            onChange={() => onToggleBatch(entry.id)}
            onClick={(e) => e.stopPropagation()}
            className="mt-1 shrink-0"
          />
        )}
        <div className="min-w-0 flex-1">
          <div className="mb-1 flex items-center gap-1.5 text-[11px] text-stone-500 dark:text-zinc-400">
            <div className={`flex min-w-0 items-center gap-1.5 ${isReadDimmed ? 'opacity-65' : ''}`}>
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
              {canJumpToFeed && onJumpToFeed ? (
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
            {(entry.is_archived || entry.is_read_later || entry.is_media_pinned || typeof entry.score === 'number') && (
              <span className="ml-auto inline-flex shrink-0 items-center gap-1">
                {entry.is_archived && (
                  <span
                    title="已按规则或手动归档折叠"
                    aria-label="已归档折叠"
                    className="inline-flex shrink-0 items-center gap-0.5 rounded-full bg-stone-100 px-1.5 py-0.5 text-[10px] font-medium text-stone-600 dark:bg-zinc-800 dark:text-zinc-300"
                  >
                    <Archive className="h-2.5 w-2.5" />
                    <span>已归档</span>
                  </span>
                )}
                {entry.is_read_later && (
                  <span
                    title="已加入稍后阅读（永久保留）"
                    aria-label="已加入稍后阅读"
                    className="inline-flex shrink-0 items-center gap-0.5 rounded-full bg-amber-50 px-1.5 py-0.5 text-[10px] font-medium text-amber-800 dark:bg-amber-950/50 dark:text-amber-300"
                  >
                    <Bookmark className="h-2.5 w-2.5 fill-amber-500 text-amber-500" />
                    <span>稍后读</span>
                  </span>
                )}
                {entry.is_media_pinned && (
                  <span
                    title="已永久离线归档（免自动清理）"
                    aria-label="已永久离线归档"
                    className="inline-flex shrink-0 items-center gap-0.5 rounded-full bg-emerald-50 px-1.5 py-0.5 text-[10px] font-medium text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-400"
                  >
                    <ShieldCheck className="h-2.5 w-2.5" />
                    <span>离线珍藏</span>
                  </span>
                )}
                {typeof entry.score === 'number' && (
                  <span
                    title="语义相似度"
                    className="shrink-0 rounded-full bg-teal-50 px-1.5 py-0.5 text-[10px] font-medium tabular-nums text-teal-700 dark:bg-teal-950/50 dark:text-teal-300"
                  >
                    {Math.round(entry.score * 100)}%
                  </span>
                )}
              </span>
            )}
          </div>

          <h3
            className={`line-clamp-2 text-[14px] font-medium leading-snug text-stone-900 dark:text-zinc-100 ${
              isReadDimmed ? 'opacity-65' : ''
            }`}
          >
            {renderHighlightedText(entry.title, highlightQuery)}
          </h3>

          {(entry.match_snippet || (summaryLines > 0 && entry.summary)) && (
            <p
              className={`mt-1 text-xs leading-relaxed text-stone-500 dark:text-zinc-400 ${
                isReadDimmed ? 'opacity-65' : ''
              }`}
              style={{
                display: '-webkit-box',
                WebkitLineClamp: Math.max(entry.match_snippet ? 2 : 0, summaryLines),
                WebkitBoxOrient: 'vertical',
                overflow: 'hidden',
              }}
            >
              {renderHighlightedText(entry.match_snippet || entry.summary, highlightQuery)}
            </p>
          )}
          {entry.tags && entry.tags.length > 0 && (
            <div className="mt-1.5 flex flex-wrap items-center gap-1">
              {entry.tags.slice(0, 2).map((tag) => (
                <span
                  key={tag.id}
                  className="inline-flex max-w-[110px] items-center gap-1 truncate rounded bg-stone-100 px-1.5 py-0.5 text-[10px] text-stone-600 dark:bg-zinc-800 dark:text-zinc-300"
                >
                  <span className="h-1.5 w-1.5 shrink-0 rounded-full" style={{ backgroundColor: tag.color }} />
                  <span className="truncate">{tag.name}</span>
                </span>
              ))}
              {entry.tags.length > 2 && (
                <span className="text-[10px] text-stone-400">+{entry.tags.length - 2}</span>
              )}
            </div>
          )}
        </div>

        {thumb && (
          <img
            src={thumb}
            alt=""
            loading="lazy"
            decoding="async"
            className={`h-16 w-20 shrink-0 rounded-lg object-cover ${isReadDimmed ? 'opacity-75' : ''}`}
            onError={(e) => {
              e.currentTarget.style.display = 'none'
            }}
          />
        )}
      </div>
    </div>
  )
})
