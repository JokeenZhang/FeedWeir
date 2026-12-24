import {
  Activity,
  AlertCircle,
  Archive,
  ArchiveRestore,
  Bookmark,
  CheckCheck,
  ChevronDown,
  ChevronRight,
  ChevronsUpDown,
  Clock,
  Download,
  Filter,
  Folder as FolderIcon,
  FolderPlus,
  Globe,
  Highlighter,
  Inbox,
  Keyboard,
  LogOut,
  MessageSquarePlus,
  MoreHorizontal,
  Palette,
  PanelLeftClose,
  Pencil,
  Pin,
  Plus,
  RefreshCw,
  Rss,
  Search,
  Server,
  Settings2,
  Share2,
  ShieldCheck,
  Sun,
  Tag as TagIcon,
  Trash2,
  Upload,
  WifiOff,
  Wrench,
  X,
} from 'lucide-react'
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { downloadAuthenticatedFile, isDesktopApp, isMacDesktopApp } from '../platform/bridge'
import type { Feed, FeedDefaultView, FeedMarginNotesMode, Folder, ReadMode, RefreshBarState, ScopeState, Tag, User } from '../types'
import { RefreshProgressLine, RefreshStatusBadge } from './RefreshProgressBar'
import {
  FEED_DEFAULT_VIEW_LABELS,
  FEED_MARGIN_NOTES_LABELS,
  isIMEComposing,
  proxyImageURL,
  READ_MODE_LABELS,
} from '../utils/viewConfig'

interface Props {
  user: User
  collapsed: boolean
  onToggleCollapse: () => void
  scope: ScopeState
  onSelectScope: (s: ScopeState) => void
  folders: Folder[]
  feeds: Feed[]
  tags: Tag[]
  totalUnread: number
  pinnedUnread?: number
  readLaterCount: number
  annotationsCount: number
  showFeedIcons: boolean
  showFailedFeedBadge?: boolean
  onToggleFailedFeedBadge?: (show: boolean) => void
  themeSummaryLabel: string
  onOpenThemeSettings: () => void
  onOpenSettings: (section?: 'safety' | 'theme' | 'reader' | 'fetcher' | 'users' | 'account') => void
  onOpenFeedHealth?: () => void
  onOpenIngestRules?: () => void
  onOpenGlobalSearch?: () => void
  onOpenShortcuts: () => void
  onOpenFeedback: () => void
  onOpenAddFeed: (tab?: 'feed' | 'clip' | 'opml') => void
  onOpenLocateLink?: () => void
  onShareFeed?: (feed: Feed) => void
  onCreateFolder: () => void
  onRenameFolder: (folder: Folder) => void
  onDeleteFolder: (folder: Folder) => void
  onCreateTag: () => void
  onRenameTag: (tag: Tag) => void
  onDeleteTag: (id: number) => void
  onEditFeed: (feed: Feed) => void
  onOpenArchiveRules?: (feed: Feed) => void
  onUnsubscribeFeed: (feed: Feed) => void
  onTogglePinFeed: (feed: Feed) => void
  onToggleArchiveFeed?: (feed: Feed) => void
  onMoveFeed?: (
    feed: Feed,
    target:
      | { kind: 'folder'; folderId: number }
      | { kind: 'unfoldered' }
      | { kind: 'pin' }
      | { kind: 'archive' },
  ) => void
  onRefreshFeed?: (feed: Feed) => void
  onMarkScopeRead?: (scope: ScopeState) => void
  onQuickUpdateFeedDefaultView?: (feed: Feed, defaultView: FeedDefaultView) => void
  onQuickUpdateFeedMarginNotes?: (feed: Feed, mode: FeedMarginNotesMode) => void
  syncedCollapsedFolderIds?: string
  onCollapsedFoldersChange?: (collapsedIds: number[]) => void
  globalDefaultReadMode?: ReadMode
  onRefreshAll: () => void
  refreshBar?: RefreshBarState | null
  focusFeedRequest?: { seq: number; feedId: number } | null
  onLogout: () => void
  desktopMode?: boolean
  macInset?: boolean
  connectionLabel?: string
  onSwitchServer?: () => void
  onNotifyError?: (err: unknown) => void
  onNotifyInfo?: (msg: string) => void
}

const EXPANDED_FOLDERS_KEY = 'feedweir.expanded_folders'
const ONLY_UNREAD_FEEDS_KEY = 'feedweir.only_unread_feeds'
const PINNED_SECTION_EXPANDED_KEY = 'feedweir.pinned_section_expanded'
const ARCHIVED_FOLDER_EXPANDED_KEY = 'feedweir.archived_folder_expanded'

function loadBoolPref(key: string, defaultVal: boolean): boolean {
  try {
    const raw = window.localStorage.getItem(key)
    if (raw === 'true') return true
    if (raw === 'false') return false
  } catch {
    // ignore storage failures
  }
  return defaultVal
}

function loadExpandedFolders(): Record<number, boolean> {
  try {
    const raw = window.localStorage.getItem(EXPANDED_FOLDERS_KEY)
    if (raw) {
      const parsed = JSON.parse(raw) as Record<string, unknown>
      const out: Record<number, boolean> = {}
      for (const [k, v] of Object.entries(parsed)) {
        const id = Number(k)
        if (id > 0 && typeof v === 'boolean') out[id] = v
      }
      return out
    }
  } catch {
    // ignore storage failures
  }
  return {}
}

function loadOnlyUnreadFeeds(): boolean {
  try {
    return window.localStorage.getItem(ONLY_UNREAD_FEEDS_KEY) === 'true'
  } catch {
    return false
  }
}

type ContextMenuState =
  | { kind: 'feed'; feed: Feed; x: number; y: number }
  | { kind: 'folder'; folder: Folder; x: number; y: number }
  | { kind: 'tag'; tag: Tag; x: number; y: number }
  | { kind: 'virtual'; scope: 'pinned' | 'archived'; label: string; x: number; y: number }
  | null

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

  const bind = useCallback(
    (onTrigger: (x: number, y: number) => void) => ({
      onPointerDown: (e: React.PointerEvent<HTMLElement>) => {
        if (e.pointerType === 'mouse') return
        const target = e.target as HTMLElement | null
        if (target?.closest('[data-menu-trigger="1"], a, input')) return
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

  return bind
}

export const Sidebar = memo(function Sidebar({
  user,
  collapsed,
  onToggleCollapse,
  scope,
  onSelectScope,
  folders,
  feeds,
  tags,
  totalUnread,
  pinnedUnread = 0,
  readLaterCount,
  annotationsCount,
  showFeedIcons,
  showFailedFeedBadge = true,
  onToggleFailedFeedBadge,
  themeSummaryLabel,
  onOpenThemeSettings,
  onOpenSettings,
  onOpenFeedHealth,
  onOpenIngestRules,
  onOpenGlobalSearch,
  onOpenShortcuts,
  onOpenFeedback,
  onOpenAddFeed,
  onOpenLocateLink,
  onShareFeed,
  onCreateFolder,
  onRenameFolder,
  onDeleteFolder,
  onCreateTag,
  onRenameTag,
  onDeleteTag,
  onEditFeed,
  onOpenArchiveRules,
  onUnsubscribeFeed,
  onTogglePinFeed,
  onToggleArchiveFeed,
  onMoveFeed,
  onRefreshFeed,
  onMarkScopeRead,
  onQuickUpdateFeedDefaultView,
  onQuickUpdateFeedMarginNotes,
  syncedCollapsedFolderIds,
  onCollapsedFoldersChange,
  globalDefaultReadMode = 'feed',
  onRefreshAll,
  refreshBar,
  focusFeedRequest = null,
  onLogout,
  desktopMode,
  macInset,
  connectionLabel,
  onSwitchServer,
  onNotifyError,
  onNotifyInfo,
}: Props) {
  const [settingsMenuOpen, setSettingsMenuOpen] = useState(false)
  const [feedMenuOpen, setFeedMenuOpen] = useState(false)
  const [addMenuOpen, setAddMenuOpen] = useState(false)
  const [manageMenuOpen, setManageMenuOpen] = useState(false)
  const [draggingFeedId, setDraggingFeedId] = useState<number | null>(null)
  const [dropTargetKey, setDropTargetKey] = useState<string | null>(null)
  const [contextMenu, setContextMenu] = useState<ContextMenuState>(null)
  const feedMenuRef = useRef<HTMLDivElement | null>(null)
  const feedMenuTriggerRef = useRef<HTMLButtonElement | null>(null)
  const addMenuWrapRef = useRef<HTMLDivElement | null>(null)
  const manageMenuWrapRef = useRef<HTMLDivElement | null>(null)
  const settingsMenuWrapRef = useRef<HTMLDivElement | null>(null)
  const contextMenuRef = useRef<HTMLDivElement | null>(null)
  const [expandedFolders, setExpandedFolders] = useState<Record<number, boolean>>(() => loadExpandedFolders())
  const [pinnedExpanded, setPinnedExpanded] = useState(() => loadBoolPref(PINNED_SECTION_EXPANDED_KEY, true))
  const [archivedExpanded, setArchivedExpanded] = useState(() => loadBoolPref(ARCHIVED_FOLDER_EXPANDED_KEY, false))
  const [onlyUnreadFeeds, setOnlyUnreadFeeds] = useState(() => loadOnlyUnreadFeeds())
  const [feedFilterOpen, setFeedFilterOpen] = useState(false)
  const [feedFilterQuery, setFeedFilterQuery] = useState('')
  const feedsRef = useRef(feeds)
  feedsRef.current = feeds
  const expandedFoldersRef = useRef(expandedFolders)
  expandedFoldersRef.current = expandedFolders
  const lastAppliedSyncedCollapsedRef = useRef<string | undefined>(undefined)
  const lastReportedCollapsedRef = useRef<string | null>(null)
  const lastFocusedFeedIdRef = useRef<number>(0)
  const lastFocusSeqRef = useRef<number>(0)
  const pendingLocateRef = useRef<{ feedId: number; pulse: boolean } | null>(null)
  const treeScrollRef = useRef<HTMLDivElement | null>(null)
  const pulseTimerRef = useRef<number | null>(null)
  const pulseReplayRafRef = useRef<number | null>(null)
  const [pulsingFeedId, setPulsingFeedId] = useState<number | null>(null)
  const bindLongPress = useLongPressContextMenu()

  useEffect(() => {
    if (syncedCollapsedFolderIds === undefined) return
    if (syncedCollapsedFolderIds === lastAppliedSyncedCollapsedRef.current) {
      return
    }
    if (syncedCollapsedFolderIds === lastReportedCollapsedRef.current) {
      lastAppliedSyncedCollapsedRef.current = syncedCollapsedFolderIds
      return
    }
    try {
      const parsed = JSON.parse(syncedCollapsedFolderIds || '[]') as unknown
      if (!Array.isArray(parsed)) return
      lastAppliedSyncedCollapsedRef.current = syncedCollapsedFolderIds
      const next: Record<number, boolean> = {}
      for (const rawId of parsed) {
        const id = Number(rawId)
        if (Number.isInteger(id) && id > 0) {
          next[id] = false
        }
      }
      setExpandedFolders(next)
    } catch {
      // ignore invalid remote JSON
    }
  }, [syncedCollapsedFolderIds])

  useEffect(() => {
    try {
      window.localStorage.setItem(EXPANDED_FOLDERS_KEY, JSON.stringify(expandedFolders))
    } catch {
      // ignore storage failures
    }
  }, [expandedFolders])

  useEffect(() => {
    try {
      window.localStorage.setItem(ONLY_UNREAD_FEEDS_KEY, String(onlyUnreadFeeds))
    } catch {
      // ignore storage failures
    }
  }, [onlyUnreadFeeds])

  useEffect(() => {
    try {
      window.localStorage.setItem(PINNED_SECTION_EXPANDED_KEY, String(pinnedExpanded))
    } catch {
      // ignore storage failures
    }
  }, [pinnedExpanded])

  useEffect(() => {
    try {
      window.localStorage.setItem(ARCHIVED_FOLDER_EXPANDED_KEY, String(archivedExpanded))
    } catch {
      // ignore storage failures
    }
  }, [archivedExpanded])

  useEffect(() => {
    if (!feedMenuOpen && !settingsMenuOpen && !addMenuOpen && !manageMenuOpen && !contextMenu) return
    const closeAll = () => {
      setFeedMenuOpen(false)
      setSettingsMenuOpen(false)
      setAddMenuOpen(false)
      setManageMenuOpen(false)
      setContextMenu(null)
    }
    const isInsideActiveMenu = (target: Node | null) => {
      if (!target) return false
      if (feedMenuOpen && (feedMenuRef.current?.contains(target) || feedMenuTriggerRef.current?.contains(target))) {
        return true
      }
      if (addMenuOpen && addMenuWrapRef.current?.contains(target)) {
        return true
      }
      if (manageMenuOpen && manageMenuWrapRef.current?.contains(target)) {
        return true
      }
      if (settingsMenuOpen && settingsMenuWrapRef.current?.contains(target)) {
        return true
      }
      if (contextMenu && (contextMenuRef.current?.contains(target) || (target instanceof Element && Boolean(target.closest('[data-context-menu-trigger="1"]'))))) {
        return true
      }
      return false
    }
    const onOutsidePointerOrContext = (e: Event) => {
      if (isInsideActiveMenu(e.target as Node | null)) return
      closeAll()
    }
    const onWindowBlur = () => {
      closeAll()
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !isIMEComposing(e)) {
        e.stopPropagation()
        closeAll()
      }
    }
    window.addEventListener('pointerdown', onOutsidePointerOrContext, true)
    window.addEventListener('contextmenu', onOutsidePointerOrContext, true)
    window.addEventListener('blur', onWindowBlur)
    window.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('pointerdown', onOutsidePointerOrContext, true)
      window.removeEventListener('contextmenu', onOutsidePointerOrContext, true)
      window.removeEventListener('blur', onWindowBlur)
      window.removeEventListener('keydown', onKey)
    }
  }, [feedMenuOpen, settingsMenuOpen, addMenuOpen, manageMenuOpen, contextMenu])

  useEffect(() => {
    return () => {
      if (pulseTimerRef.current !== null) {
        window.clearTimeout(pulseTimerRef.current)
      }
      if (pulseReplayRafRef.current !== null) {
        window.cancelAnimationFrame(pulseReplayRafRef.current)
      }
    }
  }, [])

  useEffect(() => {
    const hasUnconsumedRequest = Boolean(
      focusFeedRequest &&
        focusFeedRequest.seq > 0 &&
        focusFeedRequest.seq !== lastFocusSeqRef.current,
    )
    if (scope.scope !== 'feed' || scope.targetId <= 0) {
      if (!hasUnconsumedRequest) {
        lastFocusedFeedIdRef.current = 0
        pendingLocateRef.current = null
      }
      return
    }
    const targetFeed = feedsRef.current.find((f) => f.id === scope.targetId)
    if (!targetFeed) return

    const matchedRequest = Boolean(
      hasUnconsumedRequest && focusFeedRequest && focusFeedRequest.feedId === scope.targetId,
    )
    if (hasUnconsumedRequest && !matchedRequest) {
      return
    }
    if (matchedRequest && focusFeedRequest) {
      lastFocusSeqRef.current = focusFeedRequest.seq
    } else if (lastFocusedFeedIdRef.current === scope.targetId) {
      return
    }

    lastFocusedFeedIdRef.current = scope.targetId
    pendingLocateRef.current = matchedRequest
      ? { feedId: scope.targetId, pulse: true }
      : { feedId: scope.targetId, pulse: false }

    if (
      matchedRequest &&
      feedFilterQuery.trim() &&
      !targetFeed.title.toLowerCase().includes(feedFilterQuery.trim().toLowerCase())
    ) {
      setFeedFilterQuery('')
      setFeedFilterOpen(false)
    }
    if (targetFeed.is_archived) {
      setArchivedExpanded(true)
    } else if (targetFeed.folder_id) {
      setExpandedFolders((prev) =>
        prev[targetFeed.folder_id!] === false ? { ...prev, [targetFeed.folder_id!]: true } : prev,
      )
    }
  }, [scope.scope, scope.targetId, focusFeedRequest, feeds.length, feedFilterQuery])

  useEffect(() => {
    if (collapsed || scope.scope !== 'feed' || scope.targetId <= 0) return
    const pending = pendingLocateRef.current
    if (!pending || pending.feedId !== scope.targetId) return
    const { feedId: targetId, pulse } = pending
    const raf = window.requestAnimationFrame(() => {
      const container = treeScrollRef.current
      const el = (container ?? document).querySelector(`[data-sidebar-feed-id="${targetId}"]`) as HTMLElement | null
      if (!el) return
      pendingLocateRef.current = null
      let alreadyVisible = false
      if (container) {
        const elRect = el.getBoundingClientRect()
        const cRect = container.getBoundingClientRect()
        alreadyVisible = elRect.top >= cRect.top + 4 && elRect.bottom <= cRect.bottom - 4
      }
      if (!alreadyVisible) {
        el.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
      }
      if (!pulse) return
      if (pulseTimerRef.current !== null) {
        window.clearTimeout(pulseTimerRef.current)
      }
      if (pulseReplayRafRef.current !== null) {
        window.cancelAnimationFrame(pulseReplayRafRef.current)
      }
      // Reset before re-applying so repeated clicks on the same feed replay the flash animation.
      setPulsingFeedId(null)
      pulseReplayRafRef.current = window.requestAnimationFrame(() => {
        pulseReplayRafRef.current = null
        setPulsingFeedId(targetId)
        pulseTimerRef.current = window.setTimeout(() => {
          pulseTimerRef.current = null
          setPulsingFeedId((cur) => (cur === targetId ? null : cur))
        }, 1300)
      })
    })
    return () => window.cancelAnimationFrame(raf)
  }, [scope.scope, scope.targetId, focusFeedRequest, expandedFolders, archivedExpanded, feeds.length, collapsed, feedFilterQuery])

  const handleSelectFeed = useCallback(
    (feed: Feed) => {
      lastFocusedFeedIdRef.current = feed.id
      pendingLocateRef.current = null
      onSelectScope({ scope: 'feed', targetId: feed.id, label: feed.title })
    },
    [onSelectScope],
  )

  const openFeedContextMenu = useCallback((feed: Feed, rawX: number, rawY: number, toggleIfSame = false) => {
    setFeedMenuOpen(false)
    setSettingsMenuOpen(false)
    const { x, y } = clampMenuPos(rawX, rawY, 224, 448)
    setContextMenu((cur) => (toggleIfSame && cur?.kind === 'feed' && cur.feed.id === feed.id ? null : { kind: 'feed', feed, x, y }))
  }, [])

  const openFolderContextMenu = useCallback((folder: Folder, rawX: number, rawY: number, toggleIfSame = false) => {
    setFeedMenuOpen(false)
    setSettingsMenuOpen(false)
    const { x, y } = clampMenuPos(rawX, rawY, 176, 96)
    setContextMenu((cur) => (toggleIfSame && cur?.kind === 'folder' && cur.folder.id === folder.id ? null : { kind: 'folder', folder, x, y }))
  }, [])

  const openTagContextMenu = useCallback((tag: Tag, rawX: number, rawY: number, toggleIfSame = false) => {
    setFeedMenuOpen(false)
    setSettingsMenuOpen(false)
    const { x, y } = clampMenuPos(rawX, rawY, 176, 96)
    setContextMenu((cur) => (toggleIfSame && cur?.kind === 'tag' && cur.tag.id === tag.id ? null : { kind: 'tag', tag, x, y }))
  }, [])

  const openVirtualContextMenu = useCallback((vScope: 'pinned' | 'archived', label: string, rawX: number, rawY: number) => {
    setFeedMenuOpen(false)
    setSettingsMenuOpen(false)
    const { x, y } = clampMenuPos(rawX, rawY, 176, 56)
    setContextMenu({ kind: 'virtual', scope: vScope, label, x, y })
  }, [])

  const normalizedFeedQuery = feedFilterQuery.trim().toLowerCase()

  const activeSelectedFeedId = scope.scope === 'feed' && scope.targetId > 0 ? scope.targetId : 0

  const { activeFeeds, pinnedFeeds, visiblePinnedFeeds, archivedFeeds, visibleArchivedFeeds, folderFeedsMap, folderUnreadMap, unfolderedFeeds } = useMemo(() => {
    const active: Feed[] = []
    const pinned: Feed[] = []
    const archived: Feed[] = []
    for (const f of feeds) {
      if (f.is_archived) {
        archived.push(f)
      } else {
        active.push(f)
        if (f.is_pinned) {
          pinned.push(f)
        }
      }
    }
    const visibleActive = active.filter((f) => {
      if (normalizedFeedQuery) {
        return f.title.toLowerCase().includes(normalizedFeedQuery)
      }
      if (onlyUnreadFeeds && f.unread_count <= 0 && f.id !== activeSelectedFeedId) return false
      return true
    })
    const visiblePinned = normalizedFeedQuery
      ? pinned.filter((f) => f.title.toLowerCase().includes(normalizedFeedQuery))
      : pinned
    const visibleArch = normalizedFeedQuery
      ? archived.filter((f) => f.title.toLowerCase().includes(normalizedFeedQuery))
      : archived
    const byFolder = new Map<number, Feed[]>()
    const unreadByFolder = new Map<number, number>()
    const unfoldered: Feed[] = []
    for (const f of active) {
      if (f.folder_id) {
        unreadByFolder.set(f.folder_id, (unreadByFolder.get(f.folder_id) ?? 0) + f.unread_count)
      }
    }
    for (const f of visibleActive) {
      if (f.folder_id) {
        let list = byFolder.get(f.folder_id)
        if (!list) {
          list = []
          byFolder.set(f.folder_id, list)
        }
        list.push(f)
      } else {
        unfoldered.push(f)
      }
    }
    return {
      activeFeeds: active,
      pinnedFeeds: pinned,
      visiblePinnedFeeds: visiblePinned,
      archivedFeeds: archived,
      visibleArchivedFeeds: visibleArch,
      folderFeedsMap: byFolder,
      folderUnreadMap: unreadByFolder,
      unfolderedFeeds: unfoldered,
    }
  }, [feeds, onlyUnreadFeeds, normalizedFeedQuery, activeSelectedFeedId])

  const failedFeedCount = useMemo(
    () => activeFeeds.filter((f) => f.error_count > 0 || Boolean(f.last_error)).length,
    [activeFeeds],
  )

  const allFoldersExpanded = useMemo(
    () => folders.length > 0 && folders.every((f) => (expandedFolders[f.id] ?? true) === true),
    [folders, expandedFolders],
  )

  const extractCollapsedIds = useCallback((map: Record<number, boolean>): number[] => {
    return Object.entries(map)
      .filter(([, expanded]) => expanded === false)
      .map(([id]) => Number(id))
      .filter((id) => Number.isInteger(id) && id > 0)
      .sort((a, b) => a - b)
  }, [])

  const handleToggleAllFolders = useCallback(() => {
    const nextVal = !allFoldersExpanded
    const next: Record<number, boolean> = {}
    for (const f of folders) {
      next[f.id] = nextVal
    }
    const collapsedIds = extractCollapsedIds(next)
    lastReportedCollapsedRef.current = JSON.stringify(collapsedIds)
    setExpandedFolders(next)
    onCollapsedFoldersChange?.(collapsedIds)
  }, [allFoldersExpanded, folders, extractCollapsedIds, onCollapsedFoldersChange])

  const draggingFeed = useMemo(
    () => (draggingFeedId !== null ? feeds.find((f) => f.id === draggingFeedId) ?? null : null),
    [draggingFeedId, feeds],
  )

  const handleFeedDragStart = useCallback((feed: Feed, e: React.DragEvent<HTMLElement>) => {
    setDraggingFeedId(feed.id)
    setDropTargetKey(null)
    e.dataTransfer.effectAllowed = 'move'
    e.dataTransfer.setData('text/x-feedweir-feed-id', String(feed.id))
  }, [])

  const handleFeedDragEnd = useCallback(() => {
    setDraggingFeedId(null)
    setDropTargetKey(null)
  }, [])

  const handleDropToTarget = useCallback(
    (
      e: React.DragEvent<HTMLElement>,
      target:
        | { kind: 'folder'; folderId: number }
        | { kind: 'unfoldered' }
        | { kind: 'pin' }
        | { kind: 'archive' },
    ) => {
      e.preventDefault()
      const rawId = e.dataTransfer.getData('text/x-feedweir-feed-id')
      const feedId = Number(rawId) || draggingFeedId || 0
      setDraggingFeedId(null)
      setDropTargetKey(null)
      if (!feedId || !onMoveFeed) return
      const targetFeed = feedsRef.current.find((f) => f.id === feedId)
      if (!targetFeed) return
      if (target.kind === 'folder' && !targetFeed.is_archived && targetFeed.folder_id === target.folderId) return
      if (target.kind === 'unfoldered' && !targetFeed.is_archived && !targetFeed.folder_id) return
      if (target.kind === 'pin' && targetFeed.is_pinned && !targetFeed.is_archived) return
      if (target.kind === 'archive' && targetFeed.is_archived) return
      onMoveFeed(targetFeed, target)
    },
    [draggingFeedId, onMoveFeed],
  )

  if (collapsed) {
    return null
  }

  const toggleFolder = (id: number) => {
    const cur = expandedFoldersRef.current
    const next = { ...cur, [id]: !(cur[id] ?? true) }
    const collapsedIds = extractCollapsedIds(next)
    lastReportedCollapsedRef.current = JSON.stringify(collapsedIds)
    setExpandedFolders(next)
    onCollapsedFoldersChange?.(collapsedIds)
  }

  const isSelected = (s: ScopeState['scope'], id = 0) => scope.scope === s && scope.targetId === id
  const macDesktop = isMacDesktopApp()
  const isMacPlatform = macDesktop || (typeof navigator !== 'undefined' && /Mac|iPhone|iPad/i.test(navigator.platform || navigator.userAgent))
  const showMacInset = macInset ?? macDesktop

  return (
    <aside
      className="flex h-full w-full flex-col border-r border-stone-200 bg-stone-100/70 dark:border-zinc-800 dark:bg-zinc-900/70 md:w-[var(--fw-sidebar-w,256px)] md:shrink-0"
    >
      {/* Header */}
      <div
        data-tauri-drag-region={macDesktop ? '' : undefined}
        className={`relative flex h-12 shrink-0 items-center justify-between px-3 ${showMacInset ? 'pl-[76px]' : ''}`}
      >
        <div
          data-tauri-drag-region={macDesktop ? '' : undefined}
          className="flex min-w-0 items-center gap-2"
        >
          <img src="/icon.svg" alt="讯堰" className="h-6 w-6 shrink-0 rounded-md pointer-events-none" />
          <span className="truncate font-semibold tracking-tight text-stone-900 dark:text-zinc-100 pointer-events-none">讯堰</span>
          {!macDesktop && !refreshBar && (
            <span className="rounded bg-teal-100 px-1.5 py-0.5 text-[10px] font-medium text-teal-800 dark:bg-teal-950 dark:text-teal-300">
              FeedWeir
            </span>
          )}
        </div>
        <div className="flex items-center gap-1">
          <RefreshStatusBadge refreshBar={refreshBar} surface="muted" />
          <div ref={addMenuWrapRef} className="relative flex items-center">
            <button
              type="button"
              onClick={() => {
                setAddMenuOpen(false)
                onOpenAddFeed('feed')
              }}
              title="添加订阅源 (A)"
              aria-label="添加订阅源"
              className="rounded-l-lg p-1.5 text-stone-500 hover:bg-stone-200/70 hover:text-stone-800 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-100"
            >
              <Plus className="h-4 w-4" />
            </button>
            <button
              type="button"
              onClick={() => {
                setFeedMenuOpen(false)
                setManageMenuOpen(false)
                setSettingsMenuOpen(false)
                setContextMenu(null)
                setAddMenuOpen((v) => !v)
              }}
              title="更多添加方式（剪藏 / OPML / 定位）"
              aria-label="更多添加方式"
              aria-expanded={addMenuOpen}
              className={`rounded-r-lg px-0.5 py-1.5 text-stone-500 hover:bg-stone-200/70 hover:text-stone-800 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-100 ${
                addMenuOpen ? 'bg-stone-200/80 text-stone-800 dark:bg-zinc-800 dark:text-zinc-100' : ''
              }`}
            >
              <ChevronDown className="h-3.5 w-3.5" />
            </button>
            {addMenuOpen && (
              <div
                onContextMenu={(e) => e.preventDefault()}
                className="absolute right-0 top-9 z-40 w-44 rounded-xl border border-stone-200 bg-white py-1.5 text-xs text-stone-800 shadow-xl dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-200"
              >
                <button
                  type="button"
                  onClick={() => {
                    setAddMenuOpen(false)
                    onOpenAddFeed('feed')
                  }}
                  className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                >
                  <Plus className="h-3.5 w-3.5 text-teal-600 dark:text-teal-400" />
                  添加订阅源 (A)
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setAddMenuOpen(false)
                    onOpenAddFeed('clip')
                  }}
                  className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                >
                  <Globe className="h-3.5 w-3.5 text-teal-600 dark:text-teal-400" />
                  剪藏单篇网页
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setAddMenuOpen(false)
                    onOpenAddFeed('opml')
                  }}
                  className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                >
                  <Upload className="h-3.5 w-3.5" />
                  导入 OPML
                </button>
                {onOpenLocateLink && (
                  <button
                    type="button"
                    onClick={() => {
                      setAddMenuOpen(false)
                      onOpenLocateLink()
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <Search className="h-3.5 w-3.5 text-teal-600 dark:text-teal-400" />
                    通过链接定位
                  </button>
                )}
              </div>
            )}
          </div>
          <button
            type="button"
            onClick={onToggleCollapse}
            title="隐藏侧边栏 (S)"
            className="hidden rounded-lg p-1.5 text-stone-500 hover:bg-stone-200/70 md:inline-flex dark:text-zinc-400 dark:hover:bg-zinc-800"
          >
            <PanelLeftClose className="h-4 w-4" />
          </button>
        </div>
        <RefreshProgressLine refreshBar={refreshBar} />
      </div>

      {/* Scrollable tree */}
      <div
        ref={treeScrollRef}
        onScroll={() => {
          if (contextMenu) setContextMenu(null)
        }}
        className="flex-1 overflow-y-auto px-2 pb-4 text-sm"
      >
        <div className="space-y-0.5">
          {onOpenGlobalSearch && (
            <button
              type="button"
              onClick={onOpenGlobalSearch}
              title="搜索全部文章与笔记 (Cmd/Ctrl+K)"
              className="mb-2 flex w-full items-center justify-between gap-2 rounded-lg border border-stone-200/80 bg-white/80 px-2.5 py-1.5 text-left text-xs text-stone-500 transition hover:border-teal-500/70 hover:text-stone-700 dark:border-zinc-700 dark:bg-zinc-800/70 dark:text-zinc-400 dark:hover:text-zinc-200"
            >
              <span className="inline-flex min-w-0 items-center gap-2">
                <Search className="h-3.5 w-3.5 shrink-0" />
                <span className="truncate">搜索全部文章</span>
              </span>
              <kbd className="shrink-0 rounded border border-stone-200 bg-stone-100/80 px-1 py-0.5 font-mono text-[10px] text-stone-500 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-400">
                {isMacPlatform ? '⌘K' : 'Ctrl+K'}
              </kbd>
            </button>
          )}
          <button
            type="button"
            onClick={() => onSelectScope({ scope: 'today', targetId: 0, label: '今日' })}
            className={`flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 text-left transition ${
              isSelected('today')
                ? 'bg-teal-600/12 font-medium text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
                : 'hover:bg-stone-200/60 dark:hover:bg-zinc-800/70'
            }`}
          >
            <span className="inline-flex items-center gap-2">
              <Sun className="h-4 w-4" />
              今日
            </span>
          </button>

          <button
            type="button"
            onClick={() => onSelectScope({ scope: 'all', targetId: 0, label: '全部订阅源' })}
            className={`flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 text-left transition ${
              isSelected('all')
                ? 'bg-teal-600/12 font-medium text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
                : 'hover:bg-stone-200/60 dark:hover:bg-zinc-800/70'
            }`}
          >
            <span className="inline-flex items-center gap-2">
              <Inbox className="h-4 w-4" />
              全部
            </span>
            {totalUnread > 0 && (
              <span className="shrink-0 text-xs tabular-nums text-stone-500 dark:text-zinc-400">{totalUnread}</span>
            )}
          </button>

          {(pinnedFeeds.length > 0 || (draggingFeed && !draggingFeed.is_pinned && Boolean(onMoveFeed))) &&
            (!normalizedFeedQuery || visiblePinnedFeeds.length > 0) && (
            <div>
              <div
                onDragOver={(e) => {
                  if (!onMoveFeed || !draggingFeedId) return
                  e.preventDefault()
                  e.dataTransfer.dropEffect = 'move'
                  if (dropTargetKey !== 'pinned') setDropTargetKey('pinned')
                }}
                onDragLeave={() => {
                  if (dropTargetKey === 'pinned') setDropTargetKey(null)
                }}
                onDrop={(e) => handleDropToTarget(e, { kind: 'pin' })}
                onContextMenu={(e) => {
                  e.preventDefault()
                  openVirtualContextMenu('pinned', '特别关注', e.clientX, e.clientY)
                }}
                {...bindLongPress((x, y) => openVirtualContextMenu('pinned', '特别关注', x, y))}
                className={`group flex select-none items-center justify-between gap-1 rounded-lg py-1.5 pl-1.5 pr-2.5 transition ${
                  dropTargetKey === 'pinned'
                    ? 'border border-dashed border-teal-500 bg-teal-50/80 dark:bg-teal-950/40'
                    : isSelected('pinned')
                      ? 'bg-teal-600/12 font-medium text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
                      : 'hover:bg-stone-200/60 dark:hover:bg-zinc-800/70'
                }`}
              >
                <button
                  type="button"
                  onClick={() => setPinnedExpanded((v) => !v)}
                  title={pinnedExpanded ? '收起特别关注列表' : '展开特别关注列表'}
                  aria-label={pinnedExpanded ? '收起特别关注列表' : '展开特别关注列表'}
                  className="rounded p-0.5 text-stone-400 hover:text-stone-700 dark:hover:text-zinc-200"
                >
                  {(normalizedFeedQuery ? true : pinnedExpanded) ? (
                    <ChevronDown className="h-3.5 w-3.5" />
                  ) : (
                    <ChevronRight className="h-3.5 w-3.5" />
                  )}
                </button>
                <button
                  type="button"
                  onClick={() => onSelectScope({ scope: 'pinned', targetId: 0, label: '特别关注' })}
                  className="flex min-w-0 flex-1 items-center gap-2 text-left"
                >
                  <Pin className="h-3.5 w-3.5 shrink-0 text-teal-600 dark:text-teal-400" />
                  <span className="truncate">特别关注</span>
                </button>
                {pinnedUnread > 0 && (
                  <span className="shrink-0 text-xs tabular-nums text-stone-500 dark:text-zinc-400">{pinnedUnread}</span>
                )}
              </div>
              {(normalizedFeedQuery ? true : pinnedExpanded) && (
                <div className="ml-4 mt-0.5 space-y-0.5 border-l border-stone-200/80 pl-1 dark:border-zinc-800">
                  {visiblePinnedFeeds.map((feed) => (
                    <FeedRow
                      key={`pinned-${feed.id}`}
                      feed={feed}
                      selected={isSelected('feed', feed.id)}
                      pulsing={false}
                      isShortcut
                      showIcon={showFeedIcons}
                      onSelect={handleSelectFeed}
                      onOpenMenu={openFeedContextMenu}
                      onInspectError={onEditFeed}
                    />
                  ))}
                </div>
              )}
            </div>
          )}

          <button
            type="button"
            onClick={() => onSelectScope({ scope: 'read_later', targetId: 0, label: '稍后阅读' })}
            className={`flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 text-left transition ${
              isSelected('read_later')
                ? 'bg-teal-600/12 font-medium text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
                : 'hover:bg-stone-200/60 dark:hover:bg-zinc-800/70'
            }`}
          >
            <span className="inline-flex items-center gap-2">
              <Bookmark className="h-4 w-4" />
              稍后阅读
            </span>
            {readLaterCount > 0 && (
              <span className="shrink-0 text-xs tabular-nums text-stone-500 dark:text-zinc-400">{readLaterCount}</span>
            )}
          </button>

          <button
            type="button"
            onClick={() => onSelectScope({ scope: 'annotations', targetId: 0, label: '划线与笔记' })}
            className={`flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 text-left transition ${
              isSelected('annotations')
                ? 'bg-teal-600/12 font-medium text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
                : 'hover:bg-stone-200/60 dark:hover:bg-zinc-800/70'
            }`}
          >
            <span className="inline-flex items-center gap-2">
              <Highlighter className="h-4 w-4" />
              划线与笔记
            </span>
            {annotationsCount > 0 && (
              <span className="shrink-0 text-xs tabular-nums text-stone-500 dark:text-zinc-400">{annotationsCount}</span>
            )}
          </button>

          <button
            type="button"
            onClick={() => onSelectScope({ scope: 'history', targetId: 0, label: '最近阅读' })}
            className={`flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 text-left transition ${
              isSelected('history')
                ? 'bg-teal-600/12 font-medium text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
                : 'hover:bg-stone-200/60 dark:hover:bg-zinc-800/70'
            }`}
          >
            <span className="inline-flex items-center gap-2">
              <Clock className="h-4 w-4" />
              最近阅读
            </span>
          </button>
        </div>

        {/* Tags */}
        <div className="mt-4">
          <div className="mb-1 flex items-center justify-between px-2.5 text-xs font-semibold text-stone-500 dark:text-zinc-400">
            <span>标签</span>
            <button
              type="button"
              onClick={onCreateTag}
              title="新建标签"
              className="rounded p-0.5 hover:bg-stone-200 dark:hover:bg-zinc-800"
            >
              <Plus className="h-3.5 w-3.5" />
            </button>
          </div>
          {tags.map((t) => (
            <div
              key={t.id}
              onContextMenu={(e) => {
                e.preventDefault()
                openTagContextMenu(t, e.clientX, e.clientY)
              }}
              {...bindLongPress((x, y) => openTagContextMenu(t, x, y))}
              className={`group flex select-none items-center justify-between gap-1.5 rounded-lg px-2.5 py-1.5 transition ${
                isSelected('tag', t.id)
                  ? 'bg-teal-600/12 font-medium text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
                  : 'hover:bg-stone-200/60 dark:hover:bg-zinc-800/70'
              }`}
            >
              <button
                type="button"
                onClick={() => onSelectScope({ scope: 'tag', targetId: t.id, label: t.name })}
                className="flex min-w-0 flex-1 items-center gap-2 text-left"
              >
                <TagIcon className="h-3.5 w-3.5 shrink-0" style={{ color: t.color }} />
                <span className="truncate">{t.name}</span>
              </button>
              <div className="relative flex min-w-5 shrink-0 items-center justify-end">
                {t.count > 0 && (
                  <span className="text-xs tabular-nums text-stone-500 transition-opacity [@media(hover:hover)]:group-hover:opacity-0 dark:text-zinc-400">
                    {t.count}
                  </span>
                )}
                <button
                  type="button"
                  data-menu-trigger="1"
                  data-context-menu-trigger="1"
                  onClick={(e) => {
                    e.stopPropagation()
                    const rect = e.currentTarget.getBoundingClientRect()
                    openTagContextMenu(t, rect.right - 160, rect.bottom + 4, true)
                  }}
                  title="标签操作"
                  aria-label={`标签 ${t.name} 操作菜单`}
                  className="inline-flex shrink-0 rounded p-0.5 text-stone-400 opacity-75 transition hover:bg-stone-200/80 hover:text-stone-700 [@media(hover:hover)]:absolute [@media(hover:hover)]:right-0 [@media(hover:hover)]:opacity-0 [@media(hover:hover)]:group-hover:opacity-100 [@media(hover:hover)]:focus-visible:opacity-100 dark:hover:bg-zinc-700 dark:hover:text-zinc-200"
                >
                  <MoreHorizontal className="h-3.5 w-3.5" />
                </button>
              </div>
            </div>
          ))}
        </div>

        {/* Subscriptions */}
        <div className="mt-4">
          <div className="relative mb-1 flex items-center justify-between gap-1 px-2.5 text-xs font-semibold text-stone-500 dark:text-zinc-400">
            <span className="inline-flex min-w-0 items-center gap-1.5">
              <span className="truncate whitespace-nowrap">订阅源 ({activeFeeds.length})</span>
              {showFailedFeedBadge && failedFeedCount > 0 && (
                <span className="inline-flex shrink-0 items-center overflow-hidden rounded-full bg-amber-100 text-[10px] font-semibold text-amber-800 dark:bg-amber-900/50 dark:text-amber-300">
                  <button
                    type="button"
                    onClick={() => onOpenSettings('safety')}
                    title={`${failedFeedCount} 个订阅源抓取异常，点击前往网络恢复`}
                    className={`inline-flex items-center gap-0.5 py-0.5 pl-1.5 hover:bg-amber-200 dark:hover:bg-amber-900/80 ${
                      onToggleFailedFeedBadge ? 'pr-1' : 'pr-1.5'
                    }`}
                  >
                    <AlertCircle className="h-2.5 w-2.5" />
                    {failedFeedCount} 异常
                  </button>
                  {onToggleFailedFeedBadge && (
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation()
                        onToggleFailedFeedBadge(false)
                      }}
                      title="隐藏异常订阅提示（可在右侧菜单或设置中重新开启）"
                      aria-label="隐藏异常订阅提示"
                      className="inline-flex items-center px-1 py-0.5 text-amber-700/80 hover:bg-amber-200 hover:text-amber-900 dark:text-amber-300/80 dark:hover:bg-amber-900/80"
                    >
                      <X className="h-2.5 w-2.5" />
                    </button>
                  )}
                </span>
              )}
            </span>
            <div className="flex shrink-0 items-center gap-1">
              <button
                type="button"
                onClick={() => {
                  if (feedFilterOpen || feedFilterQuery) {
                    setFeedFilterQuery('')
                    setFeedFilterOpen(false)
                  } else {
                    setFeedFilterOpen(true)
                  }
                }}
                title={feedFilterOpen || feedFilterQuery ? '收起订阅源筛选' : '按名称筛选订阅源'}
                className={`rounded p-0.5 hover:bg-stone-200 dark:hover:bg-zinc-800 ${
                  feedFilterOpen || feedFilterQuery ? 'bg-teal-600/12 text-teal-700 dark:bg-teal-500/15 dark:text-teal-300' : ''
                }`}
              >
                <Search className="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                onClick={() => onOpenAddFeed('feed')}
                title="添加订阅 (A)"
                className="rounded p-0.5 hover:bg-stone-200 dark:hover:bg-zinc-800"
              >
                <Plus className="h-3.5 w-3.5" />
              </button>
              <button
                ref={feedMenuTriggerRef}
                type="button"
                onClick={() => {
                  setSettingsMenuOpen(false)
                  setContextMenu(null)
                  setFeedMenuOpen((v) => !v)
                }}
                title="订阅源管理菜单"
                className={`rounded p-0.5 hover:bg-stone-200 dark:hover:bg-zinc-800 ${
                  onlyUnreadFeeds ? 'bg-teal-600/12 text-teal-700 dark:bg-teal-500/15 dark:text-teal-300' : ''
                }`}
              >
                <MoreHorizontal className="h-3.5 w-3.5" />
              </button>
            </div>

            {feedMenuOpen && (
              <div
                ref={feedMenuRef}
                onContextMenu={(e) => e.preventDefault()}
                className="absolute right-0 top-6 z-40 w-44 rounded-xl border border-stone-200 bg-white py-1.5 font-normal text-stone-800 shadow-xl dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-200"
              >
                  <button
                    type="button"
                    onClick={() => {
                      setFeedMenuOpen(false)
                      onCreateFolder()
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-xs hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <FolderPlus className="h-3.5 w-3.5" />
                    新建文件夹
                  </button>
                  {folders.length > 0 && (
                    <button
                      type="button"
                      onClick={() => {
                        setFeedMenuOpen(false)
                        handleToggleAllFolders()
                      }}
                      className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-xs hover:bg-stone-100 dark:hover:bg-zinc-800"
                    >
                      {allFoldersExpanded ? (
                        <ChevronRight className="h-3.5 w-3.5" />
                      ) : (
                        <ChevronDown className="h-3.5 w-3.5" />
                      )}
                      {allFoldersExpanded ? '全部折叠文件夹' : '全部展开文件夹'}
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={() => {
                      setFeedMenuOpen(false)
                      onRefreshAll()
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-xs hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <RefreshCw className="h-3.5 w-3.5" />
                    立即全部刷新
                  </button>
                  <a
                    href="/api/opml/export"
                    download="feedweir-subscriptions.opml"
                    onClick={(e) => {
                      setFeedMenuOpen(false)
                      if (isDesktopApp()) {
                        e.preventDefault()
                        onNotifyInfo?.('正在导出 OPML…')
                        void downloadAuthenticatedFile('/api/opml/export', 'feedweir-subscriptions.opml')
                          .then((saved) => {
                            if (saved) onNotifyInfo?.('已保存 feedweir-subscriptions.opml')
                          })
                          .catch((err) => onNotifyError?.(err))
                      }
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-xs hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <Download className="h-3.5 w-3.5" />
                    导出 OPML
                  </a>
                  <div className="my-1 border-t border-stone-100 dark:border-zinc-800" />
                  <label className="flex cursor-pointer items-center justify-between px-3 py-1.5 text-xs hover:bg-stone-100 dark:hover:bg-zinc-800">
                    <span>仅显示未读源</span>
                    <input
                      type="checkbox"
                      checked={onlyUnreadFeeds}
                      onChange={(e) => setOnlyUnreadFeeds(e.target.checked)}
                    />
                  </label>
                  {onToggleFailedFeedBadge && (
                    <label className="flex cursor-pointer items-center justify-between px-3 py-1.5 text-xs hover:bg-stone-100 dark:hover:bg-zinc-800">
                      <span>显示异常订阅提示</span>
                      <input
                        type="checkbox"
                        checked={showFailedFeedBadge}
                        onChange={(e) => onToggleFailedFeedBadge(e.target.checked)}
                      />
                    </label>
                  )}
              </div>
            )}
          </div>

          {(feedFilterOpen || feedFilterQuery) && (
            <div className="mx-1.5 mb-1.5 flex items-center gap-1.5 rounded-lg border border-stone-200 bg-white px-2 py-1 text-xs dark:border-zinc-700 dark:bg-zinc-800/80">
              <Search className="h-3 w-3 shrink-0 text-stone-400" />
              <input
                type="text"
                value={feedFilterQuery}
                onChange={(e) => setFeedFilterQuery(e.target.value)}
                onKeyDown={(e) => {
                  if (isIMEComposing(e)) return
                  if (e.key === 'Escape') {
                    e.preventDefault()
                    e.stopPropagation()
                    setFeedFilterQuery('')
                    setFeedFilterOpen(false)
                  }
                }}
                placeholder="筛选订阅源…"
                autoFocus
                className="min-w-0 flex-1 bg-transparent text-xs outline-none"
              />
              {feedFilterQuery && (
                <button
                  type="button"
                  onClick={() => setFeedFilterQuery('')}
                  aria-label="清空订阅源筛选"
                  className="text-stone-400 hover:text-stone-600 dark:hover:text-zinc-200"
                >
                  <X className="h-3 w-3" />
                </button>
              )}
            </div>
          )}

          {onlyUnreadFeeds && (
            <div className="mx-1.5 mb-1.5 flex items-center justify-between rounded-lg bg-teal-50/80 px-2.5 py-1 text-[11px] text-teal-800 dark:bg-teal-950/40 dark:text-teal-300">
              <span>仅显示未读源</span>
              <button
                type="button"
                onClick={() => setOnlyUnreadFeeds(false)}
                className="font-medium hover:underline"
              >
                显示全部
              </button>
            </div>
          )}

          {/* Folders */}
          {folders.map((folder) => {
            const children = folderFeedsMap.get(folder.id) ?? []
            const folderUnread = folderUnreadMap.get(folder.id) ?? 0
            const hasActiveSelectedFeed = activeSelectedFeedId > 0 && children.some((f) => f.id === activeSelectedFeedId)
            if (onlyUnreadFeeds && folderUnread === 0 && !hasActiveSelectedFeed) return null
            if (normalizedFeedQuery && children.length === 0) return null
            const expanded = normalizedFeedQuery ? true : (expandedFolders[folder.id] ?? true)
            return (
              <div key={folder.id} className="mb-0.5">
                <div
                  onDragOver={(e) => {
                    if (!onMoveFeed || !draggingFeedId) return
                    e.preventDefault()
                    e.dataTransfer.dropEffect = 'move'
                    const key = `folder:${folder.id}`
                    if (dropTargetKey !== key) setDropTargetKey(key)
                  }}
                  onDragLeave={() => {
                    if (dropTargetKey === `folder:${folder.id}`) setDropTargetKey(null)
                  }}
                  onDrop={(e) => handleDropToTarget(e, { kind: 'folder', folderId: folder.id })}
                  onContextMenu={(e) => {
                    e.preventDefault()
                    openFolderContextMenu(folder, e.clientX, e.clientY)
                  }}
                  {...bindLongPress((x, y) => openFolderContextMenu(folder, x, y))}
                  className={`group flex select-none items-center justify-between gap-1.5 rounded-lg py-1.5 pl-2 pr-2.5 transition ${
                    dropTargetKey === `folder:${folder.id}`
                      ? 'border border-dashed border-teal-500 bg-teal-50/80 dark:bg-teal-950/40'
                      : isSelected('folder', folder.id)
                        ? 'bg-teal-600/12 font-medium text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
                        : 'hover:bg-stone-200/60 dark:hover:bg-zinc-800/70'
                  }`}
                >
                  <button
                    type="button"
                    onClick={() => toggleFolder(folder.id)}
                    className="mr-1 rounded p-0.5 text-stone-400 hover:text-stone-700 dark:hover:text-zinc-200"
                  >
                    {expanded ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
                  </button>
                  <button
                    type="button"
                    onClick={() => onSelectScope({ scope: 'folder', targetId: folder.id, label: folder.name })}
                    className="flex min-w-0 flex-1 items-center gap-1.5 text-left"
                  >
                    <FolderIcon className="h-3.5 w-3.5 shrink-0 text-stone-500" />
                    <span className="truncate font-medium">{folder.name}</span>
                  </button>
                  <div className="relative flex min-w-5 shrink-0 items-center justify-end">
                    {folderUnread > 0 && (
                      <span className="text-xs tabular-nums text-stone-500 transition-opacity [@media(hover:hover)]:group-hover:opacity-0 dark:text-zinc-400">
                        {folderUnread}
                      </span>
                    )}
                    <button
                      type="button"
                      data-menu-trigger="1"
                      data-context-menu-trigger="1"
                      onClick={(e) => {
                        e.stopPropagation()
                        const rect = e.currentTarget.getBoundingClientRect()
                        openFolderContextMenu(folder, rect.right - 160, rect.bottom + 4, true)
                      }}
                      title="文件夹操作"
                      aria-label={`文件夹 ${folder.name} 操作菜单`}
                      className="inline-flex shrink-0 rounded p-0.5 text-stone-400 opacity-75 transition hover:bg-stone-200/80 hover:text-stone-700 [@media(hover:hover)]:absolute [@media(hover:hover)]:right-0 [@media(hover:hover)]:opacity-0 [@media(hover:hover)]:group-hover:opacity-100 [@media(hover:hover)]:focus-visible:opacity-100 dark:hover:bg-zinc-700 dark:hover:text-zinc-200"
                    >
                      <MoreHorizontal className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
                {expanded && (
                  <div className="ml-4 space-y-0.5 border-l border-stone-200/80 pl-1 dark:border-zinc-800">
                    {children.map((feed) => (
                      <FeedRow
                        key={feed.id}
                        feed={feed}
                        selected={isSelected('feed', feed.id)}
                        pulsing={pulsingFeedId === feed.id}
                        showIcon={showFeedIcons}
                        draggableEnabled={Boolean(onMoveFeed)}
                        onDragStartFeed={handleFeedDragStart}
                        onDragEndFeed={handleFeedDragEnd}
                        onSelect={handleSelectFeed}
                        onOpenMenu={openFeedContextMenu}
                        onInspectError={onEditFeed}
                      />
                    ))}
                  </div>
                )}
              </div>
            )
          })}

          {/* Fixed virtual Archived Feeds folder (placed right after normal folders, before unfoldered feeds; always visible unless filtered out by feed search) */}
          {(!normalizedFeedQuery || visibleArchivedFeeds.length > 0) && (
            <div className="mb-0.5">
              <div
                onDragOver={(e) => {
                  if (!onMoveFeed || !draggingFeedId) return
                  e.preventDefault()
                  e.dataTransfer.dropEffect = 'move'
                  if (dropTargetKey !== 'archived') setDropTargetKey('archived')
                }}
                onDragLeave={() => {
                  if (dropTargetKey === 'archived') setDropTargetKey(null)
                }}
                onDrop={(e) => handleDropToTarget(e, { kind: 'archive' })}
                onContextMenu={(e) => {
                  e.preventDefault()
                  openVirtualContextMenu('archived', '低噪订阅', e.clientX, e.clientY)
                }}
                {...bindLongPress((x, y) => openVirtualContextMenu('archived', '低噪订阅', x, y))}
                className={`group flex select-none items-center justify-between gap-1.5 rounded-lg py-1.5 pl-2 pr-2.5 transition ${
                  dropTargetKey === 'archived'
                    ? 'border border-dashed border-teal-500 bg-teal-50/80 dark:bg-teal-950/40'
                    : isSelected('archived')
                      ? 'bg-teal-600/12 font-medium text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
                      : 'text-stone-600 hover:bg-stone-200/60 dark:text-zinc-400 dark:hover:bg-zinc-800/70'
                }`}
              >
                <button
                  type="button"
                  onClick={() => setArchivedExpanded((v) => !v)}
                  title={archivedExpanded ? '收起低噪订阅' : '展开低噪订阅'}
                  aria-label={archivedExpanded ? '收起低噪订阅' : '展开低噪订阅'}
                  className="mr-1 rounded p-0.5 text-stone-400 hover:text-stone-700 dark:hover:text-zinc-200"
                >
                  {(normalizedFeedQuery ? true : archivedExpanded) ? (
                    <ChevronDown className="h-3.5 w-3.5" />
                  ) : (
                    <ChevronRight className="h-3.5 w-3.5" />
                  )}
                </button>
                <button
                  type="button"
                  onClick={() => onSelectScope({ scope: 'archived', targetId: 0, label: '低噪订阅' })}
                  className="flex min-w-0 flex-1 items-center gap-1.5 text-left"
                >
                  <Archive className="h-3.5 w-3.5 shrink-0 text-stone-400 dark:text-zinc-400" />
                  <span className="truncate font-medium">低噪订阅</span>
                </button>
                {archivedFeeds.length > 0 && (
                  <span className="shrink-0 rounded-full bg-stone-200/70 px-1.5 py-0.5 text-[10px] tabular-nums text-stone-500 dark:bg-zinc-800 dark:text-zinc-400">
                    {archivedFeeds.length}
                  </span>
                )}
              </div>
              {(normalizedFeedQuery ? true : archivedExpanded) && (
                <div className="ml-4 mt-0.5 space-y-0.5 border-l border-stone-200/80 pl-1 dark:border-zinc-800">
                  {visibleArchivedFeeds.length === 0 ? (
                    <div className="px-2 py-1.5 text-[11px] text-stone-400 dark:text-zinc-500">
                      暂无低噪订阅源
                    </div>
                  ) : (
                    visibleArchivedFeeds.map((feed) => (
                      <FeedRow
                        key={feed.id}
                        feed={feed}
                        selected={isSelected('feed', feed.id)}
                        pulsing={pulsingFeedId === feed.id}
                        showIcon={showFeedIcons}
                        draggableEnabled={Boolean(onMoveFeed)}
                        onDragStartFeed={handleFeedDragStart}
                        onDragEndFeed={handleFeedDragEnd}
                        onSelect={handleSelectFeed}
                        onOpenMenu={openFeedContextMenu}
                        onInspectError={onEditFeed}
                      />
                    ))
                  )}
                </div>
              )}
            </div>
          )}

          {/* Unfoldered feeds (+ drop target to move feed out of folder or muted zone) */}
          <div
            onDragOver={(e) => {
              if (!onMoveFeed || !draggingFeedId) return
              e.preventDefault()
              e.dataTransfer.dropEffect = 'move'
              if (dropTargetKey !== 'unfoldered') setDropTargetKey('unfoldered')
            }}
            onDragLeave={() => {
              if (dropTargetKey === 'unfoldered') setDropTargetKey(null)
            }}
            onDrop={(e) => handleDropToTarget(e, { kind: 'unfoldered' })}
            className={`space-y-0.5 rounded-lg transition ${
              dropTargetKey === 'unfoldered' ? 'border border-dashed border-teal-500 bg-teal-50/70 p-1 dark:bg-teal-950/35' : ''
            }`}
          >
            {draggingFeed && (draggingFeed.folder_id !== null || draggingFeed.is_archived) && onMoveFeed && (
              <div className="px-2.5 py-1.5 text-center text-[11px] text-teal-700 dark:text-teal-300">
                拖至此处移出文件夹 / 恢复未分类
              </div>
            )}
            {unfolderedFeeds.map((feed) => (
              <FeedRow
                key={feed.id}
                feed={feed}
                selected={isSelected('feed', feed.id)}
                pulsing={pulsingFeedId === feed.id}
                showIcon={showFeedIcons}
                draggableEnabled={Boolean(onMoveFeed)}
                onDragStartFeed={handleFeedDragStart}
                onDragEndFeed={handleFeedDragEnd}
                onSelect={handleSelectFeed}
                onOpenMenu={openFeedContextMenu}
                onInspectError={onEditFeed}
              />
            ))}
          </div>

          {((normalizedFeedQuery &&
            (activeFeeds.length > 0 || archivedFeeds.length > 0) &&
            folderFeedsMap.size === 0 &&
            unfolderedFeeds.length === 0 &&
            visibleArchivedFeeds.length === 0) ||
            (!normalizedFeedQuery &&
              onlyUnreadFeeds &&
              activeFeeds.length > 0 &&
              folderFeedsMap.size === 0 &&
              unfolderedFeeds.length === 0)) && (
            <div className="mx-1.5 mt-2 rounded-xl border border-dashed border-stone-200 px-3 py-4 text-center text-xs text-stone-500 dark:border-zinc-800 dark:text-zinc-400">
              <p>{normalizedFeedQuery ? `没有匹配「${feedFilterQuery.trim()}」的订阅源` : '暂无未读订阅源'}</p>
              <div className="mt-2 flex flex-wrap justify-center gap-2">
                {normalizedFeedQuery && (
                  <button
                    type="button"
                    onClick={() => {
                      setFeedFilterQuery('')
                      setFeedFilterOpen(false)
                    }}
                    className="font-medium text-teal-700 hover:underline dark:text-teal-400"
                  >
                    清空筛选
                  </button>
                )}
                {!normalizedFeedQuery && onlyUnreadFeeds && (
                  <button
                    type="button"
                    onClick={() => setOnlyUnreadFeeds(false)}
                    className="font-medium text-teal-700 hover:underline dark:text-teal-400"
                  >
                    显示全部订阅源
                  </button>
                )}
              </div>
            </div>
          )}
        </div>
      </div>

      {/* Standalone Feed Management Entry */}
      {(onOpenIngestRules || onOpenFeedHealth) && (
        <div ref={manageMenuWrapRef} className="relative shrink-0 border-t border-stone-200/80 px-2 pt-2 dark:border-zinc-800/80">
          {manageMenuOpen && (
            <div
              onContextMenu={(e) => e.preventDefault()}
              className="absolute bottom-full left-2 right-2 z-40 mb-1.5 rounded-xl border border-stone-200 bg-white py-1.5 text-xs text-stone-800 shadow-xl dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-200"
            >
              {onOpenIngestRules && (
                <button
                  type="button"
                  onClick={() => {
                    setManageMenuOpen(false)
                    onOpenIngestRules()
                  }}
                  className="flex w-full items-center gap-2 px-3 py-2 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                >
                  <Filter className="h-3.5 w-3.5 text-teal-600 dark:text-teal-400" />
                  入库规则引擎
                </button>
              )}
              {onOpenFeedHealth && (
                <button
                  type="button"
                  onClick={() => {
                    setManageMenuOpen(false)
                    onOpenFeedHealth()
                  }}
                  className="flex w-full items-center gap-2 px-3 py-2 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                >
                  <Activity className="h-3.5 w-3.5 text-teal-600 dark:text-teal-400" />
                  订阅源健康度体检
                </button>
              )}
              <button
                type="button"
                onClick={() => {
                  setManageMenuOpen(false)
                  onOpenSettings('safety')
                }}
                className="flex w-full items-center justify-between gap-2 px-3 py-2 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
              >
                <span className="flex items-center gap-2">
                  <WifiOff className="h-3.5 w-3.5 text-teal-600 dark:text-teal-400" />
                  网络恢复与补图
                </span>
                {failedFeedCount > 0 && (
                  <span className="rounded-full bg-amber-100 px-1.5 py-0.5 text-[10px] font-semibold text-amber-800 dark:bg-amber-900/50 dark:text-amber-300">
                    {failedFeedCount}
                  </span>
                )}
              </button>
            </div>
          )}
          <button
            type="button"
            onClick={() => {
              setFeedMenuOpen(false)
              setAddMenuOpen(false)
              setSettingsMenuOpen(false)
              setContextMenu(null)
              setManageMenuOpen((v) => !v)
            }}
            aria-expanded={manageMenuOpen}
            className={`flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 text-left text-xs transition ${
              manageMenuOpen
                ? 'bg-stone-200/80 font-medium text-stone-900 dark:bg-zinc-800 dark:text-zinc-100'
                : 'text-stone-600 hover:bg-stone-200/70 dark:text-zinc-300 dark:hover:bg-zinc-800'
            }`}
          >
            <span className="inline-flex items-center gap-2">
              <Wrench className="h-3.5 w-3.5 text-teal-600 dark:text-teal-400" />
              <span>订阅管理</span>
            </span>
            {failedFeedCount > 0 && (
              <span className="rounded-full bg-amber-100 px-1.5 py-0.5 text-[10px] font-semibold text-amber-800 dark:bg-amber-900/50 dark:text-amber-300">
                {failedFeedCount}
              </span>
            )}
          </button>
        </div>
      )}

      {/* Bottom Unified Settings & Account Menu */}
      <div ref={settingsMenuWrapRef} className="relative shrink-0 border-t border-stone-200 p-2 dark:border-zinc-800">
        {settingsMenuOpen && (
          <div
            onContextMenu={(e) => e.preventDefault()}
            className="absolute bottom-full left-2 right-2 z-40 mb-1.5 rounded-xl border border-stone-200 bg-white py-1.5 shadow-xl dark:border-zinc-800 dark:bg-zinc-900"
          >
              <button
                type="button"
                onClick={() => {
                  setSettingsMenuOpen(false)
                  onOpenSettings()
                }}
                className="flex w-full items-center gap-2.5 px-3 py-2 text-left text-sm hover:bg-stone-100 dark:hover:bg-zinc-800"
              >
                <ShieldCheck className="h-4 w-4 text-teal-600" />
                {user.role === 'admin' ? '设置与数据安全中心' : '个人设置与数据导出'}
              </button>
              <button
                type="button"
                onClick={() => {
                  setSettingsMenuOpen(false)
                  onOpenThemeSettings()
                }}
                className="flex w-full items-center justify-between px-3 py-2 text-left text-sm hover:bg-stone-100 dark:hover:bg-zinc-800"
              >
                <span className="inline-flex items-center gap-2.5">
                  <Palette className="h-4 w-4 text-teal-600" />
                  外观主题
                </span>
                <span className="max-w-[96px] truncate text-xs text-stone-500">{themeSummaryLabel}</span>
              </button>
              <button
                type="button"
                onClick={() => {
                  setSettingsMenuOpen(false)
                  onOpenShortcuts()
                }}
                className="flex w-full items-center gap-2.5 px-3 py-2 text-left text-sm hover:bg-stone-100 dark:hover:bg-zinc-800"
              >
                <Keyboard className="h-4 w-4" />
                键盘快捷键
              </button>
              <button
                type="button"
                onClick={() => {
                  setSettingsMenuOpen(false)
                  onOpenFeedback()
                }}
                className="flex w-full items-center gap-2.5 px-3 py-2 text-left text-sm hover:bg-stone-100 dark:hover:bg-zinc-800"
              >
                <MessageSquarePlus className="h-4 w-4 text-teal-600" />
                反馈与建议
              </button>
              {desktopMode && onSwitchServer && (
                <button
                  type="button"
                  onClick={() => {
                    setSettingsMenuOpen(false)
                    onSwitchServer()
                  }}
                  className="flex w-full items-center gap-2.5 px-3 py-2 text-left text-sm hover:bg-stone-100 dark:hover:bg-zinc-800"
                >
                  <Server className="h-4 w-4 text-teal-600" />
                  切换服务器
                </button>
              )}
              <div className="my-1 border-t border-stone-100 dark:border-zinc-800" />
              <button
                type="button"
                onClick={() => {
                  setSettingsMenuOpen(false)
                  onLogout()
                }}
                className="flex w-full items-center gap-2.5 px-3 py-2 text-left text-sm text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-950/30"
              >
                <LogOut className="h-4 w-4" />
                退出登录
              </button>
          </div>
        )}

        <button
          type="button"
          onClick={() => {
            setFeedMenuOpen(false)
            setContextMenu(null)
            setSettingsMenuOpen((v) => !v)
          }}
          aria-expanded={settingsMenuOpen}
          title="设置、反馈与账号菜单"
          className={`flex w-full items-center justify-between rounded-lg px-2.5 py-2 text-left transition ${
            settingsMenuOpen
              ? 'bg-stone-200/80 text-stone-900 dark:bg-zinc-800 dark:text-zinc-100'
              : 'text-stone-600 hover:bg-stone-200/70 dark:text-zinc-300 dark:hover:bg-zinc-800'
          }`}
        >
          <div className="min-w-0 flex-1">
            <div className="flex min-w-0 items-center gap-2">
              <span className="truncate text-xs font-medium text-stone-800 dark:text-zinc-200">{user.username}</span>
              <span
                className={`shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium ${
                  user.role === 'admin'
                    ? 'bg-teal-100 text-teal-800 dark:bg-teal-950 dark:text-teal-300'
                    : 'bg-stone-200 text-stone-700 dark:bg-zinc-800 dark:text-zinc-300'
                }`}
              >
                {user.role === 'admin' ? '管理员' : '普通用户'}
              </span>
            </div>
            {desktopMode && connectionLabel && (
              <div className="mt-0.5 truncate text-[10px] text-stone-500 dark:text-zinc-400">
                {connectionLabel}
              </div>
            )}
          </div>
          <ChevronsUpDown className="h-4 w-4 shrink-0 text-stone-500 dark:text-zinc-400" />
        </button>
      </div>

      {/* Unified Context Menu for Feed / Folder / Tag */}
      {contextMenu && (
        <div
          ref={contextMenuRef}
          onContextMenu={(e) => e.preventDefault()}
          style={{ left: `${contextMenu.x}px`, top: `${contextMenu.y}px` }}
          className="fixed z-50 max-h-[calc(100vh-16px)] w-56 overflow-y-auto rounded-xl border border-stone-200 bg-white py-1.5 text-xs text-stone-800 shadow-2xl dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-200"
        >
            {contextMenu.kind === 'feed' && (
              <>
                <div className="truncate border-b border-stone-100 px-3 py-1.5 text-[11px] font-semibold text-stone-500 dark:border-zinc-800 dark:text-zinc-400">
                  {contextMenu.feed.title}
                </div>
                {onQuickUpdateFeedDefaultView && (
                  <div className="border-b border-stone-100 px-3 py-2 dark:border-zinc-800">
                    <div className="mb-1.5 flex items-center justify-between text-[11px] text-stone-500 dark:text-zinc-400">
                      <span>默认阅读模式</span>
                      {(contextMenu.feed.default_view || 'global') === 'global' && (
                        <span className="text-[10px]">全局: {READ_MODE_LABELS[globalDefaultReadMode]}</span>
                      )}
                    </div>
                    <div className="grid grid-cols-2 gap-1">
                      {(['global', 'feed', 'fulltext', 'embed'] as const).map((mode) => {
                        const active = (contextMenu.feed.default_view || 'global') === mode
                        return (
                          <button
                            key={mode}
                            type="button"
                            onClick={() => {
                              const targetFeed = contextMenu.feed
                              setContextMenu(null)
                              onQuickUpdateFeedDefaultView(targetFeed, mode)
                            }}
                            className={`rounded-lg border px-1.5 py-1 text-[11px] font-medium transition ${
                              active
                                ? 'border-teal-600 bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                                : 'border-stone-200 text-stone-600 hover:bg-stone-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800'
                            }`}
                          >
                            {FEED_DEFAULT_VIEW_LABELS[mode]}
                          </button>
                        )
                      })}
                    </div>
                  </div>
                )}
                {onQuickUpdateFeedMarginNotes && (
                  <div className="border-b border-stone-100 px-3 py-2 dark:border-zinc-800">
                    <div className="mb-1.5 text-[11px] text-stone-500 dark:text-zinc-400">文章边注</div>
                    <div className="grid grid-cols-3 gap-1">
                      {(['global', 'on', 'off'] as const).map((mode) => {
                        const active = (contextMenu.feed.margin_notes_mode || 'global') === mode
                        return (
                          <button
                            key={mode}
                            type="button"
                            onClick={() => {
                              const targetFeed = contextMenu.feed
                              setContextMenu(null)
                              onQuickUpdateFeedMarginNotes(targetFeed, mode)
                            }}
                            className={`rounded-lg border px-1.5 py-1 text-[11px] font-medium transition ${
                              active
                                ? 'border-teal-600 bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                                : 'border-stone-200 text-stone-600 hover:bg-stone-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800'
                            }`}
                          >
                            {FEED_MARGIN_NOTES_LABELS[mode]}
                          </button>
                        )
                      })}
                    </div>
                  </div>
                )}
                <button
                  type="button"
                  onClick={() => {
                    const targetFeed = contextMenu.feed
                    setContextMenu(null)
                    onEditFeed(targetFeed)
                  }}
                  className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                >
                  <Settings2 className="h-3.5 w-3.5 text-teal-600" />
                  编辑订阅源设置
                </button>
                {onShareFeed && (
                  <button
                    type="button"
                    onClick={() => {
                      const targetFeed = contextMenu.feed
                      setContextMenu(null)
                      onShareFeed(targetFeed)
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
                      const targetFeed = contextMenu.feed
                      setContextMenu(null)
                      onOpenArchiveRules(targetFeed)
                    }}
                    className="flex w-full items-center justify-between gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <span className="flex items-center gap-2">
                      <Filter className="h-3.5 w-3.5 text-teal-600" />
                      低噪折叠规则
                    </span>
                    {(contextMenu.feed.archive_rules_count ?? 0) > 0 && (
                      <span className="rounded-full bg-teal-50 px-1.5 py-0.5 text-[10px] font-semibold tabular-nums text-teal-700 dark:bg-teal-950/60 dark:text-teal-300">
                        {contextMenu.feed.archive_rules_count}
                      </span>
                    )}
                  </button>
                )}
                {onRefreshFeed && (
                  <button
                    type="button"
                    onClick={() => {
                      const targetFeed = contextMenu.feed
                      setContextMenu(null)
                      onRefreshFeed(targetFeed)
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <RefreshCw className="h-3.5 w-3.5" />
                    立即刷新此源
                  </button>
                )}
                {onMarkScopeRead && (
                  <button
                    type="button"
                    onClick={() => {
                      const targetFeed = contextMenu.feed
                      setContextMenu(null)
                      onMarkScopeRead({ scope: 'feed', targetId: targetFeed.id, label: targetFeed.title })
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <CheckCheck className="h-3.5 w-3.5" />
                    全部标记为已读
                  </button>
                )}
                {!contextMenu.feed.is_archived && (
                  <button
                    type="button"
                    onClick={() => {
                      const targetFeed = contextMenu.feed
                      setContextMenu(null)
                      onTogglePinFeed(targetFeed)
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <Pin className={`h-3.5 w-3.5 ${contextMenu.feed.is_pinned ? 'text-teal-600' : ''}`} />
                    {contextMenu.feed.is_pinned ? '取消特别关注' : '加入特别关注（置顶）'}
                  </button>
                )}
                {onToggleArchiveFeed && (
                  <button
                    type="button"
                    onClick={() => {
                      const targetFeed = contextMenu.feed
                      setContextMenu(null)
                      onToggleArchiveFeed(targetFeed)
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    {contextMenu.feed.is_archived ? (
                      <>
                        <ArchiveRestore className="h-3.5 w-3.5 text-teal-600" />
                        移出低噪区（恢复订阅）
                      </>
                    ) : (
                      <>
                        <Archive className="h-3.5 w-3.5 text-stone-500" />
                        移入低噪区（静音）
                      </>
                    )}
                  </button>
                )}
                <div className="my-1 border-t border-stone-100 dark:border-zinc-800" />
                <button
                  type="button"
                  onClick={() => {
                    const targetFeed = contextMenu.feed
                    setContextMenu(null)
                    onUnsubscribeFeed(targetFeed)
                  }}
                  className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-950/30"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                  退订此订阅源
                </button>
              </>
            )}

            {contextMenu.kind === 'folder' && (
              <>
                {onMarkScopeRead && (
                  <button
                    type="button"
                    onClick={() => {
                      const targetFolder = contextMenu.folder
                      setContextMenu(null)
                      onMarkScopeRead({ scope: 'folder', targetId: targetFolder.id, label: targetFolder.name })
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <CheckCheck className="h-3.5 w-3.5" />
                    全部标记为已读
                  </button>
                )}
                <button
                  type="button"
                  onClick={() => {
                    const targetFolder = contextMenu.folder
                    setContextMenu(null)
                    onRenameFolder(targetFolder)
                  }}
                  className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                >
                  <Pencil className="h-3.5 w-3.5 text-teal-600" />
                  重命名文件夹
                </button>
                <button
                  type="button"
                  onClick={() => {
                    const targetFolder = contextMenu.folder
                    setContextMenu(null)
                    onDeleteFolder(targetFolder)
                  }}
                  className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-950/30"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                  删除文件夹
                </button>
              </>
            )}

            {contextMenu.kind === 'tag' && (
              <>
                <button
                  type="button"
                  onClick={() => {
                    const targetTag = contextMenu.tag
                    setContextMenu(null)
                    onRenameTag(targetTag)
                  }}
                  className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                >
                  <Pencil className="h-3.5 w-3.5 text-teal-600" />
                  编辑标签
                </button>
                <button
                  type="button"
                  onClick={() => {
                    const targetTagId = contextMenu.tag.id
                    setContextMenu(null)
                    onDeleteTag(targetTagId)
                  }}
                  className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-950/30"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                  删除标签
                </button>
              </>
            )}
            {contextMenu.kind === 'virtual' && onMarkScopeRead && (
              <button
                type="button"
                onClick={() => {
                  const targetScope = contextMenu.scope
                  const targetLabel = contextMenu.label
                  setContextMenu(null)
                  onMarkScopeRead({ scope: targetScope, targetId: 0, label: targetLabel })
                }}
                className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
              >
                <CheckCheck className="h-3.5 w-3.5" />
                全部标记为已读
              </button>
            )}
        </div>
      )}
    </aside>
  )
})

const FeedRow = memo(function FeedRow({
  feed,
  selected,
  pulsing,
  isShortcut = false,
  showIcon,
  draggableEnabled = false,
  onDragStartFeed,
  onDragEndFeed,
  onSelect,
  onOpenMenu,
  onInspectError,
}: {
  feed: Feed
  selected: boolean
  pulsing?: boolean
  isShortcut?: boolean
  showIcon: boolean
  draggableEnabled?: boolean
  onDragStartFeed?: (feed: Feed, e: React.DragEvent<HTMLElement>) => void
  onDragEndFeed?: () => void
  onSelect: (feed: Feed) => void
  onOpenMenu: (feed: Feed, x: number, y: number, toggleIfSame?: boolean) => void
  onInspectError: (feed: Feed) => void
}) {
  const bindLongPress = useLongPressContextMenu()
  const canDrag = Boolean(draggableEnabled && !isShortcut)
  return (
    <div
      data-sidebar-feed-id={isShortcut ? undefined : feed.id}
      data-sidebar-pinned-feed-id={isShortcut ? feed.id : undefined}
      draggable={canDrag}
      onDragStart={canDrag && onDragStartFeed ? (e) => onDragStartFeed(feed, e) : undefined}
      onDragEnd={canDrag ? onDragEndFeed : undefined}
      onContextMenu={(e) => {
        e.preventDefault()
        onOpenMenu(feed, e.clientX, e.clientY)
      }}
      {...bindLongPress((x, y) => onOpenMenu(feed, x, y))}
      className={`group flex select-none items-center justify-between gap-1.5 rounded-lg py-1.5 pl-2 pr-2.5 transition ${
        pulsing
          ? 'fw-feed-flash font-medium text-teal-800 dark:text-teal-200'
          : selected
            ? 'bg-teal-600/12 font-medium text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
            : 'hover:bg-stone-200/60 dark:hover:bg-zinc-800/70'
      }`}
    >
      <div className="flex min-w-0 flex-1 items-center gap-1">
        <button type="button" onClick={() => onSelect(feed)} className="flex min-w-0 flex-1 items-center gap-2 text-left">
          {showIcon &&
            (feed.icon_url ? (
              <img
                src={proxyImageURL(feed.icon_url, feed.site_url)}
                alt=""
                loading="lazy"
                decoding="async"
                className="h-4 w-4 shrink-0 rounded-sm object-cover"
                onError={(e) => {
                  e.currentTarget.style.display = 'none'
                }}
              />
            ) : (
              <Rss className="h-3.5 w-3.5 shrink-0 text-stone-400" />
            ))}
          <span className="truncate">{feed.title}</span>
          {feed.is_pinned && !isShortcut && (
            <Pin className="h-3 w-3 shrink-0 text-teal-600 dark:text-teal-400" />
          )}
        </button>
        {(feed.error_count > 0 || Boolean(feed.last_error)) && (
          <button
            type="button"
            data-menu-trigger="1"
            onClick={(e) => {
              e.stopPropagation()
              onInspectError(feed)
            }}
            title={`抓取失败: ${feed.last_error}（点击查看详情）`}
            aria-label={`查看「${feed.title}」抓取错误`}
            className="shrink-0 rounded p-0.5 text-amber-500 hover:bg-amber-50 dark:hover:bg-amber-950/40"
          >
            <AlertCircle className="h-3.5 w-3.5" />
          </button>
        )}
      </div>
      <div className="relative flex min-w-5 shrink-0 items-center justify-end">
        {feed.unread_count > 0 && (
          <span className="text-xs tabular-nums text-stone-500 transition-opacity [@media(hover:hover)]:group-hover:opacity-0 dark:text-zinc-400">
            {feed.unread_count}
          </span>
        )}
        <button
          type="button"
          data-menu-trigger="1"
          data-context-menu-trigger="1"
          onClick={(e) => {
            e.stopPropagation()
            const rect = e.currentTarget.getBoundingClientRect()
            onOpenMenu(feed, rect.right - 210, rect.bottom + 4, true)
          }}
          title="订阅源操作与默认阅读模式"
          aria-label={`${feed.title} 操作菜单`}
          className="inline-flex shrink-0 rounded p-0.5 text-stone-400 opacity-75 transition hover:bg-stone-200/80 hover:text-stone-700 [@media(hover:hover)]:absolute [@media(hover:hover)]:right-0 [@media(hover:hover)]:opacity-0 [@media(hover:hover)]:group-hover:opacity-100 [@media(hover:hover)]:focus-visible:opacity-100 dark:hover:bg-zinc-700 dark:hover:text-zinc-200"
        >
          <MoreHorizontal className="h-3.5 w-3.5" />
        </button>
      </div>
    </div>
  )
})
