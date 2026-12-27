import { Loader2, RefreshCw, Server, Smartphone, X } from 'lucide-react'
import { lazy, startTransition, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api, setTokenUpdatedHandler, setUnauthorizedHandler } from './api/client'
import { ActionDialog, type ActionDialogConfig } from './components/ActionDialog'
import { ArticleReader } from './components/ArticleReader'
import { GlobalPodcastBar } from './components/AudioPlayer'
import { EntryList } from './components/EntryList'
import type { CommandPaletteItem, GlobalSearchTab } from './components/GlobalSearchModal'
import { OnboardingGuide } from './components/OnboardingGuide'
import { Sidebar } from './components/Sidebar'
import { AuthPage } from './pages/AuthPage'
import type { SettingsSection } from './pages/SettingsPage'

const AddFeedModal = lazy(() => import('./components/AddFeedModal').then((m) => ({ default: m.AddFeedModal })))
const AnnotationsList = lazy(() => import('./components/AnnotationsList').then((m) => ({ default: m.AnnotationsList })))
const FeedbackModal = lazy(() => import('./components/FeedbackModal').then((m) => ({ default: m.FeedbackModal })))
const FeedArchiveRulesModal = lazy(() =>
  import('./components/FeedArchiveRulesModal').then((m) => ({ default: m.FeedArchiveRulesModal })),
)
const FeedHealthModal = lazy(() =>
  import('./components/FeedHealthModal').then((m) => ({ default: m.FeedHealthModal })),
)
const IngestRulesModal = lazy(() =>
  import('./components/IngestRulesModal').then((m) => ({ default: m.IngestRulesModal })),
)
const FeedEditModal = lazy(() => import('./components/FeedEditModal').then((m) => ({ default: m.FeedEditModal })))
const GlobalSearchModal = lazy(() => import('./components/GlobalSearchModal').then((m) => ({ default: m.GlobalSearchModal })))
const ShortcutsModal = lazy(() => import('./components/ShortcutsModal').then((m) => ({ default: m.ShortcutsModal })))
const ShareHandoffModal = lazy(() =>
  import('./components/ShareHandoffModal').then((m) => ({ default: m.ShareHandoffModal })),
)
const LocateFallbackModal = lazy(() =>
  import('./components/LocateFallbackModal').then((m) => ({ default: m.LocateFallbackModal })),
)
const UnsubscribeModal = lazy(() => import('./components/UnsubscribeModal').then((m) => ({ default: m.UnsubscribeModal })))
const SettingsPage = lazy(() => import('./pages/SettingsPage').then((m) => ({ default: m.SettingsPage })))
import type { LocateFallbackState } from './components/LocateFallbackModal'
import type { ShareHandoffModalState } from './components/ShareHandoffModal'
import {
  type DesktopConfig,
  type ServerProfile,
  isDesktopApp,
  isDesktopFullscreen,
  isMacDesktopApp,
  loadDesktopConfig,
  normalizeServerURL,
  openExternalURL,
  probeServer,
  saveDesktopConfig,
  setDesktopTransportFailoverHandler,
  setDownloadUnauthorizedHandler,
  syncActiveConnection,
  syncNativeTheme,
  takePendingDesktopDeepLink,
  saveTextFile,
  updateUnreadBadge,
} from './platform/bridge'
import { copyTextFromAsync, extractFilenameFromContentDisposition } from './utils/clipboard'
import { applyThemeToDocument, resolveThemeState } from './themes/presets'
import type {
  Entry,
  EntryAnnotationItem,
  Feed,
  FeedDefaultView,
  FeedMarginNotesMode,
  Folder,
  PodcastTrack,
  ReadMode,
  RefreshBarState,
  RefreshStatus,
  ScopeState,
  SettingsMap,
  Tag,
  User,
  ViewConfig,
} from './types'
import {
  type ExtendedWorkspaceState,
  type ParsedLocator,
  getLocalDeviceIdentity,
  parseLocatorURL,
} from './utils/handoff'
import { clientLog } from './utils/logger'
import { clearOfflineUserCaches } from './utils/pwa'
import { buildAppURL, parseAppURL } from './utils/urlSync'
import {
  FEED_DEFAULT_VIEW_LABELS,
  FEED_MARGIN_NOTES_LABELS,
  isIMEComposing,
  normalizeReadMode,
  parseJSONSafe,
  parseStartPage,
  resolveArticleReadMode,
  resolveViewConfig,
  safeExternalURL,
  serializeStartPage,
  shouldApplyOnlyUnread,
} from './utils/viewConfig'

type Pane = 'sidebar' | 'list' | 'article'

const ENTRY_DETAIL_CACHE_LIMIT = 10
const ENTRY_DETAIL_CACHE_MAX_CHARS = 2_000_000
const AUX_SET_CACHE_LIMIT = 200
const SCROLL_MARK_FLUSH_MS = 400
const PANE_WIDTHS_STORAGE_KEY = 'feedweir.pane_widths'
const DEFAULT_SIDEBAR_WIDTH = 256
const DEFAULT_LIST_WIDTH = 384

const HANDOFF_DISMISSED_TS_KEY = 'feedweir.handoff_dismissed_ts'

function loadDismissedHandoffTs(): number {
  try {
    const raw = window.localStorage.getItem(HANDOFF_DISMISSED_TS_KEY)
    const n = Number(raw || 0)
    return Number.isFinite(n) && n > 0 ? n : 0
  } catch {
    return 0
  }
}

function saveDismissedHandoffTs(ts: number): void {
  try {
    window.localStorage.setItem(HANDOFF_DISMISSED_TS_KEY, String(ts))
  } catch {
    // ignore storage failures
  }
}

function sanitizeWorkspaceTitle(raw: string | undefined): string {
  if (!raw) return ''
  let out = ''
  for (let i = 0; i < raw.length; i += 1) {
    const code = raw.charCodeAt(i)
    out += code < 0x20 || code === 0x7f ? ' ' : raw[i]
  }
  return out.replace(/\s+/g, ' ').trim().slice(0, 200)
}

function parseWorkspaceState(raw: string | undefined): ExtendedWorkspaceState | null {
  if (!raw || !raw.trim()) return null
  const parsed = parseJSONSafe<Record<string, unknown> | null>(raw, null)
  if (!parsed || typeof parsed !== 'object') return null
  const scope = parsed.scope
  if (
    scope !== 'all' &&
    scope !== 'today' &&
    scope !== 'history' &&
    scope !== 'pinned' &&
    scope !== 'archived' &&
    scope !== 'read_later' &&
    scope !== 'feed' &&
    scope !== 'folder' &&
    scope !== 'tag' &&
    scope !== 'annotations'
  ) {
    return null
  }
  const targetId = Number(parsed.target_id || 0)
  const entryId = Number(parsed.entry_id || 0)
  const updatedAt = Number(parsed.updated_at || 0)
  const rawRatio = parsed.scroll_ratio
  const scrollRatio =
    typeof rawRatio === 'number' && Number.isFinite(rawRatio) && rawRatio >= 0 && rawRatio <= 1
      ? rawRatio
      : undefined
  const rawMode = parsed.read_mode
  const readMode =
    rawMode === 'feed' || rawMode === 'fulltext' || rawMode === 'embed' ? rawMode : undefined
  const deviceId = typeof parsed.device_id === 'string' && parsed.device_id.trim() ? parsed.device_id.trim() : undefined
  const deviceLabel =
    typeof parsed.device_label === 'string' && parsed.device_label.trim() ? parsed.device_label.trim() : undefined
  const entryTitle =
    typeof parsed.entry_title === 'string' && parsed.entry_title.trim() ? parsed.entry_title.trim() : undefined
  return {
    scope,
    target_id: Number.isInteger(targetId) && targetId > 0 ? targetId : 0,
    entry_id: Number.isInteger(entryId) && entryId > 0 ? entryId : 0,
    updated_at: Number.isFinite(updatedAt) ? updatedAt : 0,
    scroll_ratio: scrollRatio,
    read_mode: readMode,
    device_id: deviceId,
    device_label: deviceLabel,
    entry_title: entryTitle,
  }
}

function shallowEqualSettings(a: SettingsMap, b: SettingsMap): boolean {
  if (a === b) return true
  const keysA = Object.keys(a)
  const keysB = Object.keys(b)
  if (keysA.length !== keysB.length) return false
  for (const k of keysA) {
    if (a[k] !== b[k]) return false
  }
  return true
}

function entryContentSize(e: Entry): number {
  return (e.content_html?.length ?? 0) + (e.fulltext_html?.length ?? 0)
}

function addBoundedSetItem(set: Set<number>, id: number, limit = AUX_SET_CACHE_LIMIT): void {
  if (set.has(id)) {
    set.delete(id)
  }
  set.add(id)
  while (set.size > limit) {
    const oldest = set.values().next().value
    if (oldest === undefined) break
    set.delete(oldest)
  }
}

function entryMatchesCurrentScope(
  entry: Entry,
  scope: ScopeState,
  feeds: Feed[],
  opts: { feedArchivedOnly: boolean; onlyUnread: boolean; isSemanticSearchActive: boolean },
): boolean {
  if (scope.scope === 'annotations' || opts.isSemanticSearchActive) {
    return false
  }
  const feed = feeds.find((f) => f.id === entry.feed_id)
  if (scope.scope === 'all') {
    if (entry.is_archived || feed?.is_archived) return false
    return !opts.onlyUnread || !entry.is_read
  }
  if (scope.scope === 'today') {
    if (entry.is_archived || feed?.is_archived) return false
    const startOfDay = new Date()
    startOfDay.setHours(0, 0, 0, 0)
    const ts = Date.parse(entry.published_at || entry.created_at || '')
    if (!Number.isFinite(ts) || ts < startOfDay.getTime()) return false
    return !opts.onlyUnread || !entry.is_read
  }
  if (scope.scope === 'pinned') {
    if (entry.is_archived || !feed?.is_pinned || feed.is_archived) return false
    return !opts.onlyUnread || !entry.is_read
  }
  if (scope.scope === 'archived') {
    if (entry.is_archived || !feed?.is_archived) return false
    return !opts.onlyUnread || !entry.is_read
  }
  if (scope.scope === 'read_later') {
    return Boolean(entry.is_read_later)
  }
  if (scope.scope === 'feed') {
    if (entry.feed_id !== scope.targetId) return false
    if (opts.feedArchivedOnly) {
      return Boolean(entry.is_archived)
    }
    if (entry.is_archived) return false
    return !opts.onlyUnread || !entry.is_read
  }
  if (scope.scope === 'folder') {
    if (entry.is_archived || !feed || feed.folder_id !== scope.targetId || feed.is_archived) return false
    return !opts.onlyUnread || !entry.is_read
  }
  if (scope.scope === 'tag') {
    return Boolean(entry.tags?.some((t) => t.id === scope.targetId))
  }
  return false
}

const SIDEBAR_COLLAPSED_KEY = 'feedweir.sidebar_collapsed'

function loadSavedSidebarCollapsed(): boolean {
  try {
    return window.localStorage.getItem(SIDEBAR_COLLAPSED_KEY) === 'true'
  } catch {
    return false
  }
}

function loadSavedPaneWidths(): { sidebarWidth: number; listWidth: number } {
  try {
    const raw = window.localStorage.getItem(PANE_WIDTHS_STORAGE_KEY)
    if (raw) {
      const parsed = JSON.parse(raw) as Partial<{ sidebarWidth: unknown; listWidth: unknown }>
      const sw = typeof parsed.sidebarWidth === 'number' ? parsed.sidebarWidth : Number.NaN
      const lw = typeof parsed.listWidth === 'number' ? parsed.listWidth : Number.NaN
      return {
        sidebarWidth: Number.isFinite(sw) ? Math.max(180, Math.min(420, Math.round(sw))) : DEFAULT_SIDEBAR_WIDTH,
        listWidth: Number.isFinite(lw) ? Math.max(280, Math.min(620, Math.round(lw))) : DEFAULT_LIST_WIDTH,
      }
    }
  } catch {
    // ignore storage failures
  }
  return { sidebarWidth: DEFAULT_SIDEBAR_WIDTH, listWidth: DEFAULT_LIST_WIDTH }
}

function maxISOTimestamp(candidates: Array<string | undefined>): string {
  let bestMs = -Infinity
  let bestISO = ''
  for (const raw of candidates) {
    if (!raw) continue
    const ms = Date.parse(raw)
    if (Number.isFinite(ms) && ms > bestMs) {
      bestMs = ms
      bestISO = new Date(ms).toISOString()
    }
  }
  return bestISO || new Date().toISOString()
}

function stripEntryContent(e: Entry): Entry {
  if (!e.content_html && !e.fulltext_html) return e
  return { ...e, content_html: '', fulltext_html: '' }
}

function mergeEntryStateWithDetail(detail: Entry, latest: Entry): Entry {
  return {
    ...detail,
    feed_id: latest.feed_id,
    feed_title: latest.feed_title || detail.feed_title,
    is_read: latest.is_read,
    is_read_later: latest.is_read_later,
    has_fulltext: Boolean(detail.has_fulltext && detail.fulltext_html.trim()),
    is_media_archived: latest.is_media_archived,
    is_media_pinned: latest.is_media_pinned,
    is_archived: latest.is_archived,
    archived_at: latest.archived_at,
    tags: latest.tags,
  }
}

export default function App() {
  const [authReady, setAuthReady] = useState(false)
  const [authError, setAuthError] = useState('')
  const [hasUser, setHasUser] = useState(false)
  const [user, setUser] = useState<User | null>(null)

  const [pageMode, setPageMode] = useState<'reader' | 'settings'>('reader')
  const [settingsInitialSection, setSettingsInitialSection] = useState<SettingsSection>('safety')
  const [windowWidth, setWindowWidth] = useState(() => window.innerWidth)
  const [isMobile, setIsMobile] = useState(() => window.innerWidth < 768)
  const [macFullscreen, setMacFullscreen] = useState(false)
  const [prefersDark, setPrefersDark] = useState(() =>
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia('(prefers-color-scheme: dark)').matches
      : false,
  )
  const [activePane, setActivePane] = useState<Pane>('list')

  const [settings, setSettings] = useState<SettingsMap>({})
  const [metadataReady, setMetadataReady] = useState(false)
  const [folders, setFolders] = useState<Folder[]>([])
  const [feeds, setFeeds] = useState<Feed[]>([])
  const [tags, setTags] = useState<Tag[]>([])
  const [totalUnread, setTotalUnread] = useState(0)
  const [pinnedUnread, setPinnedUnread] = useState(0)
  const [readLaterCount, setReadLaterCount] = useState(0)
  const [annotationsCount, setAnnotationsCount] = useState(0)
  const annotationsCountRef = useRef(annotationsCount)
  annotationsCountRef.current = annotationsCount
  const [focusFeedRequest, setFocusFeedRequest] = useState<{ seq: number; feedId: number } | null>(null)
  const pendingAutoOpenFeedIdRef = useRef<number | null>(null)
  const selectAndOpenEntryRef = useRef<((entry: Entry) => Promise<void>) | null>(null)

  const [scope, setScope] = useState<ScopeState>({ scope: 'all', targetId: 0, label: '全部订阅源' })
  const [feedArchivedOnly, setFeedArchivedOnly] = useState(false)
  const feedArchivedOnlyRef = useRef(feedArchivedOnly)
  feedArchivedOnlyRef.current = feedArchivedOnly
  const pendingArchivedFeedIdRef = useRef<number | null>(null)
  const [searchQuery, setSearchQuery] = useState('')
  const [searchScope, setSearchScope] = useState<'current' | 'all'>('current')
  const [searchMode, setSearchMode] = useState<'keyword' | 'semantic'>('keyword')
  const [debouncedQuery, setDebouncedQuery] = useState('')
  const [globalSearch, setGlobalSearch] = useState<{ open: boolean; tab: GlobalSearchTab }>({
    open: false,
    tab: 'all',
  })
  const [readerSearchHighlight, setReaderSearchHighlight] = useState<{ entryId: number; query: string } | null>(null)
  const [shareHandoffModal, setShareHandoffModal] = useState<ShareHandoffModalState>(null)
  const [locateFallback, setLocateFallback] = useState<LocateFallbackState | null>(null)
  const [locateFallbackBusy, setLocateFallbackBusy] = useState<'refresh' | 'subscribe' | 'clip' | null>(null)
  const [pendingHandoffTarget, setPendingHandoffTarget] = useState<{
    entryId: number
    ratio?: number
    quote?: string
    seq: number
  } | null>(null)
  const handoffSeqRef = useRef(0)
  const deviceIdentityRef = useRef(getLocalDeviceIdentity())
  const lastReadingProgressRef = useRef<{ entryId: number; ratio: number; mode: ReadMode }>({
    entryId: 0,
    ratio: 0,
    mode: 'feed',
  })
  const dismissedHandoffTsRef = useRef<number>(loadDismissedHandoffTs())
  const [handoffBanner, setHandoffBanner] = useState<{
    entryId: number
    entryTitle: string
    deviceLabel: string
    scrollRatio: number
    readMode?: ReadMode
    updatedAt: number
  } | null>(null)
  const pendingDeepLinkRef = useRef<string | null>(null)
  const [entries, setEntries] = useState<Entry[]>([])
  const [totalEntries, setTotalEntries] = useState(0)
  const [loadingEntries, setLoadingEntries] = useState(false)
  const [selectedEntry, setSelectedEntry] = useState<Entry | null>(null)
  const [readMode, setReadMode] = useState<ReadMode>('feed')

  const [userAnnotations, setUserAnnotations] = useState<EntryAnnotationItem[]>([])
  const [userAnnotationsTotal, setUserAnnotationsTotal] = useState(0)
  const [loadingUserAnnotations, setLoadingUserAnnotations] = useState(false)
  const [annotationsQuery, setAnnotationsQuery] = useState('')
  const [debouncedAnnotationsQuery, setDebouncedAnnotationsQuery] = useState('')
  const [focusAnnotation, setFocusAnnotation] = useState<{ id: number; viewMode: 'feed' | 'fulltext'; seq: number } | null>(null)
  const [selectedAnnotationId, setSelectedAnnotationId] = useState<number | null>(null)
  const focusAnnotationSeqRef = useRef(0)
  const annotationsReqSeqRef = useRef(0)
  const userAnnotationsRef = useRef<EntryAnnotationItem[]>(userAnnotations)
  userAnnotationsRef.current = userAnnotations
  const [annotationSyncVersion, setAnnotationSyncVersion] = useState(0)

  const [{ sidebarWidth, listWidth }, setPaneWidths] = useState(() => loadSavedPaneWidths())
  const paneWidthsRef = useRef({ sidebarWidth, listWidth })
  paneWidthsRef.current = { sidebarWidth, listWidth }
  const [resizingPane, setResizingPane] = useState<'sidebar' | 'list' | null>(null)
  const shellRef = useRef<HTMLDivElement | null>(null)
  const resizeDragRef = useRef<{ pane: 'sidebar' | 'list'; startX: number; startWidth: number } | null>(null)
  const resizeRafRef = useRef<number | null>(null)

  const [sidebarCollapsed, setSidebarCollapsed] = useState(() => loadSavedSidebarCollapsed())
  const sidebarCollapsedRef = useRef(sidebarCollapsed)
  sidebarCollapsedRef.current = sidebarCollapsed
  const [fullscreen, setFullscreen] = useState(false)
  const [shortcutsOpen, setShortcutsOpen] = useState(false)
  const [feedbackOpen, setFeedbackOpen] = useState(false)
  const [addFeedOpen, setAddFeedOpen] = useState(false)
  const [addFeedInitialTab, setAddFeedInitialTab] = useState<'feed' | 'clip' | 'opml'>('feed')
  const [editingFeed, setEditingFeed] = useState<Feed | null>(null)
  const [archiveRulesFeed, setArchiveRulesFeed] = useState<Feed | null>(null)
  const [feedHealthOpen, setFeedHealthOpen] = useState(false)
  const [ingestRulesOpen, setIngestRulesOpen] = useState(false)
  const [unsubscribingFeed, setUnsubscribingFeed] = useState<Feed | null>(null)
  const [readerOverlayOpen, setReaderOverlayOpen] = useState(false)
  const [actionDialog, setActionDialog] = useState<ActionDialogConfig | null>(null)
  const [ttsToggleSeq, setTtsToggleSeq] = useState(0)
  const [readerPageScrollReq, setReaderPageScrollReq] = useState<{ seq: number; dir: 1 | -1 } | null>(null)
  const [loadingFulltext, setLoadingFulltext] = useState(false)
  const [fulltextError, setFulltextError] = useState<{ entryId: number; message: string } | null>(null)
  const [loadingEntryDetail, setLoadingEntryDetail] = useState(false)
  const [archivingMedia, setArchivingMedia] = useState(false)
  const [syncingSiYuan, setSyncingSiYuan] = useState(false)
  const [markdownExporting, setMarkdownExporting] = useState(false)
  const markdownExportingRef = useRef(false)
  const [exportingAnnotations, setExportingAnnotations] = useState(false)
  const exportingAnnotationsRef = useRef(false)
  const [siyuanConfigured, setSiYuanConfigured] = useState(false)
  const [activePodcast, setActivePodcast] = useState<PodcastTrack | null>(null)
  const [activePodcastPlaying, setActivePodcastPlaying] = useState(false)
  const [podcastPlayTrigger, setPodcastPlayTrigger] = useState(0)
  const [toast, setToast] = useState<{ kind: 'error' | 'info'; message: string } | null>(null)
  const toastTimerRef = useRef<number | null>(null)
  const [undoToast, setUndoToast] = useState<{
    token: number
    message: string
    entryIds: number[]
    expectedCount: number
    undoing: boolean
    error?: string
  } | null>(null)
  const undoToastRef = useRef(undoToast)
  undoToastRef.current = undoToast
  const undoToastTimerRef = useRef<number | null>(null)
  const undoToastStartedAtRef = useRef(0)
  const undoToastRemainingRef = useRef(8000)
  const undoToastPausedRef = useRef(false)
  const undoToastTokenRef = useRef(0)
  const syncRetryTimerRef = useRef<number | null>(null)
  const [serverCapabilities, setServerCapabilities] = useState<{
    mark_read_published_before: boolean
    mark_unread: boolean
    markdown_export: boolean
    cross_feed_dedup: boolean
  }>({
    mark_read_published_before: false,
    mark_unread: false,
    markdown_export: false,
    cross_feed_dedup: false,
  })
  const serverCapabilitiesRef = useRef(serverCapabilities)
  serverCapabilitiesRef.current = serverCapabilities
  const [markReadInFlight, setMarkReadInFlight] = useState(false)
  const markReadInFlightRef = useRef(false)
  const readMutationGenRef = useRef(0)
  const flushScrollMarkQueueRef = useRef<() => Promise<void>>(async () => {})
  const podcastBarWrapRef = useRef<HTMLDivElement | null>(null)
  const [podcastBarHeight, setPodcastBarHeight] = useState(0)

  const desktopMode = isDesktopApp()
  const [desktopConfig, setDesktopConfig] = useState<DesktopConfig>({ activeProfileId: '', profiles: [] })
  const [connectedUrl, setConnectedUrl] = useState('')
  const [connectionMeta, setConnectionMeta] = useState<{
    source: 'local' | 'remote'
    latencyMs: number
    profileName: string
  } | null>(null)
  const [switchingServer, setSwitchingServer] = useState(false)
  const [probingServer, setProbingServer] = useState(false)
  const [desktopAuthNotice, setDesktopAuthNotice] = useState('')
  const desktopConfigRef = useRef<DesktopConfig>(desktopConfig)
  desktopConfigRef.current = desktopConfig
  const desktopConnectSeqRef = useRef(0)
  const switchSnapshotRef = useRef<{
    activeProfileId: string
    connectedUrl: string
    connectionMeta: {
      source: 'local' | 'remote'
      latencyMs: number
      profileName: string
    } | null
    token: string
  } | null>(null)
  const unauthorizedHandlingRef = useRef(false)

  const updateDesktopConfig = useCallback(
    async (updater: (cur: DesktopConfig) => DesktopConfig, persist = true): Promise<DesktopConfig> => {
      const nextCfg = updater(desktopConfigRef.current)
      desktopConfigRef.current = nextCfg
      setDesktopConfig(nextCfg)
      if (persist) {
        await saveDesktopConfig(nextCfg)
      }
      return nextCfg
    },
    [],
  )

  const entryReqSeqRef = useRef(0)
  const urlHydratedRef = useRef(false)
  const skipHistoryPushRef = useRef(false)
  const routeReqSeqRef = useRef(0)
  const userRef = useRef<User | null>(null)
  userRef.current = user
  const scopeRef = useRef<ScopeState>(scope)
  scopeRef.current = scope
  const feedsRef = useRef<Feed[]>(feeds)
  feedsRef.current = feeds
  const settingsRef = useRef<SettingsMap>(settings)
  settingsRef.current = settings
  const entriesRef = useRef<Entry[]>(entries)
  entriesRef.current = entries
  const selectedEntryRef = useRef<Entry | null>(null)
  selectedEntryRef.current = selectedEntry
  const selectedEntryIdRef = useRef<number | null>(null)
  selectedEntryIdRef.current = selectedEntry?.id ?? null
  const readModeRef = useRef<ReadMode>('feed')
  readModeRef.current = readMode
  const sessionEpochRef = useRef(0)
  const syncSeqRef = useRef(0)
  const syncInitializedRef = useRef(false)
  const syncInFlightRef = useRef(false)
  const settingsMutationSeqRef = useRef(0)
  const settingsInFlightRef = useRef(0)
  const loadMetaSeqRef = useRef(0)
  const fulltextReqSeqRef = useRef(0)
  const entryDetailReqSeqRef = useRef(0)
  const manualReadModeSeqRef = useRef(0)
  const manualToggleCountRef = useRef(0)
  const autoFetchFailedIdsRef = useRef<Set<number>>(new Set())
  const prefetchedIdsRef = useRef<Set<number>>(new Set())
  const openedEntryIdsRef = useRef<Set<number>>(new Set())
  const fulltextPromiseMapRef = useRef<Map<number, Promise<Entry>>>(new Map())
  const entryDetailCacheRef = useRef<Map<number, Entry>>(new Map())
  const entryDetailCacheCharsRef = useRef(0)
  const entryDetailPromiseMapRef = useRef<Map<number, Promise<Entry>>>(new Map())
  const scrollMarkQueueRef = useRef<Set<number>>(new Set())
  const scrollMarkTimerRef = useRef<number | null>(null)
  const scrollMarkPendingResolversRef = useRef<Array<{ id: number; resolve: (ok: boolean) => void }>>([])
  const lastNativeThemeRef = useRef<string>('')
  const syncEpochRef = useRef(0)
  const collapsedFoldersTimerRef = useRef<number | null>(null)
  const workspaceSaveTimerRef = useRef<number | null>(null)
  const lastSavedWorkspaceKeyRef = useRef('')
  const [refreshStatus, setRefreshStatus] = useState<RefreshStatus | null>(null)
  const refreshStatusRef = useRef<RefreshStatus | null>(null)
  refreshStatusRef.current = refreshStatus
  const [refreshSummary, setRefreshSummary] = useState<{ text: string; target: 'sidebar' | 'list' } | null>(null)
  const [singleRefreshTarget, setSingleRefreshTarget] = useState<'sidebar' | 'list' | null>(null)
  const refreshPollTimerRef = useRef<number | null>(null)
  const refreshSummaryTimerRef = useRef<number | null>(null)
  const refreshLastSyncCompletedRef = useRef(0)
  const refreshLastSyncNewEntriesRef = useRef(0)
  const refreshPollSeqRef = useRef(0)
  const refreshBootCheckedRef = useRef(false)

  const clearRefreshProgressTimers = useCallback(() => {
    refreshPollSeqRef.current += 1
    if (refreshPollTimerRef.current !== null) {
      window.clearTimeout(refreshPollTimerRef.current)
      refreshPollTimerRef.current = null
    }
    if (refreshSummaryTimerRef.current !== null) {
      window.clearTimeout(refreshSummaryTimerRef.current)
      refreshSummaryTimerRef.current = null
    }
  }, [])

  const showRefreshSummary = useCallback((text: string, target: 'sidebar' | 'list' = 'sidebar') => {
    if (refreshSummaryTimerRef.current !== null) {
      window.clearTimeout(refreshSummaryTimerRef.current)
    }
    setRefreshSummary({ text, target })
    refreshSummaryTimerRef.current = window.setTimeout(() => {
      refreshSummaryTimerRef.current = null
      setRefreshSummary(null)
    }, 3500)
  }, [])

  const clearWorkspaceSyncTimers = useCallback(() => {
    if (collapsedFoldersTimerRef.current !== null) {
      window.clearTimeout(collapsedFoldersTimerRef.current)
      collapsedFoldersTimerRef.current = null
    }
    if (workspaceSaveTimerRef.current !== null) {
      window.clearTimeout(workspaceSaveTimerRef.current)
      workspaceSaveTimerRef.current = null
    }
  }, [])

  const clearScrollMarkQueue = useCallback(() => {
    if (scrollMarkTimerRef.current !== null) {
      window.clearTimeout(scrollMarkTimerRef.current)
      scrollMarkTimerRef.current = null
    }
    scrollMarkQueueRef.current.clear()
    for (const item of scrollMarkPendingResolversRef.current) {
      item.resolve(true)
    }
    scrollMarkPendingResolversRef.current = []
  }, [])

  const clearEntryDetailCache = useCallback(() => {
    entryDetailCacheRef.current.clear()
    entryDetailCacheCharsRef.current = 0
  }, [])

  const deleteEntryDetailCacheItem = useCallback((id: number) => {
    const old = entryDetailCacheRef.current.get(id)
    if (!old) return
    entryDetailCacheCharsRef.current = Math.max(0, entryDetailCacheCharsRef.current - entryContentSize(old))
    entryDetailCacheRef.current.delete(id)
  }, [])

  const clearToastTimer = useCallback(() => {
    if (toastTimerRef.current !== null) {
      window.clearTimeout(toastTimerRef.current)
      toastTimerRef.current = null
    }
  }, [])

  const clearUndoToastTimer = useCallback(() => {
    if (undoToastTimerRef.current !== null) {
      window.clearTimeout(undoToastTimerRef.current)
      undoToastTimerRef.current = null
    }
  }, [])

  const dismissUndoToast = useCallback(() => {
    clearUndoToastTimer()
    undoToastPausedRef.current = false
    undoToastRemainingRef.current = 8000
    setUndoToast(null)
  }, [clearUndoToastTimer])

  const scheduleUndoToastTimer = useCallback(
    (token: number, durationMs: number) => {
      clearUndoToastTimer()
      undoToastStartedAtRef.current = Date.now()
      undoToastRemainingRef.current = durationMs
      undoToastTimerRef.current = window.setTimeout(() => {
        undoToastTimerRef.current = null
        undoToastPausedRef.current = false
        setUndoToast((cur) => (cur && cur.token === token && !cur.undoing ? null : cur))
      }, durationMs)
    },
    [clearUndoToastTimer],
  )

  const openUndoToast = useCallback(
    (entryIds: number[], message: string) => {
      const token = ++undoToastTokenRef.current
      undoToastPausedRef.current = false
      setUndoToast({
        token,
        message,
        entryIds,
        expectedCount: entryIds.length,
        undoing: false,
      })
      scheduleUndoToastTimer(token, 8000)
    },
    [scheduleUndoToastTimer],
  )

  const pauseUndoToast = useCallback(() => {
    if (undoToastPausedRef.current || undoToastTimerRef.current === null) return
    const elapsed = Date.now() - undoToastStartedAtRef.current
    undoToastRemainingRef.current = Math.max(0, undoToastRemainingRef.current - elapsed)
    undoToastPausedRef.current = true
    clearUndoToastTimer()
  }, [clearUndoToastTimer])

  const clearSyncRetryTimer = useCallback(() => {
    if (syncRetryTimerRef.current !== null) {
      window.clearTimeout(syncRetryTimerRef.current)
      syncRetryTimerRef.current = null
    }
  }, [])

  const resumeUndoToast = useCallback(() => {
    if (!undoToastPausedRef.current) return
    undoToastPausedRef.current = false
    const token = undoToastTokenRef.current
    const rem = undoToastRemainingRef.current
    if (rem <= 0) {
      setUndoToast((cur) => (cur && cur.token === token && !cur.undoing ? null : cur))
      return
    }
    const cur = undoToastRef.current
    if (cur && cur.token === token && !cur.undoing) {
      scheduleUndoToastTimer(token, rem)
    }
  }, [scheduleUndoToastTimer])

  useEffect(() => {
    if (!activePodcast || pageMode !== 'reader') {
      setPodcastBarHeight(0)
      return
    }
    const el = podcastBarWrapRef.current
    if (!el) return
    const measure = () => {
      setPodcastBarHeight(Math.round(el.getBoundingClientRect().height))
    }
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [activePodcast, pageMode])

  const showToast = useCallback(
    (kind: 'error' | 'info', message: string, durationMs: number) => {
      clearToastTimer()
      setToast({ kind, message })
      toastTimerRef.current = window.setTimeout(() => {
        toastTimerRef.current = null
        setToast((cur) => (cur && cur.kind === kind && cur.message === message ? null : cur))
      }, durationMs)
    },
    [clearToastTimer],
  )

  const notifyError = useCallback(
    (err: unknown) => {
      const msg = err instanceof Error ? err.message : String(err)
      showToast('error', msg, 5500)
    },
    [showToast],
  )

  const notifyInfo = useCallback(
    (msg: string) => {
      showToast('info', msg, 3500)
    },
    [showToast],
  )

  const resetSessionState = useCallback(
    (clearURL = false, clearOfflineCache = false) => {
      sessionEpochRef.current += 1
      syncSeqRef.current = 0
      syncInitializedRef.current = false
      syncInFlightRef.current = false
      settingsMutationSeqRef.current += 1
      loadMetaSeqRef.current += 1
      entryReqSeqRef.current += 1
      routeReqSeqRef.current += 1
      fulltextReqSeqRef.current += 1
      entryDetailReqSeqRef.current += 1
      pendingAutoOpenFeedIdRef.current = null
      manualReadModeSeqRef.current = entryDetailReqSeqRef.current
      manualToggleCountRef.current += 1
      urlHydratedRef.current = false
      skipHistoryPushRef.current = false
      clearScrollMarkQueue()
      clearWorkspaceSyncTimers()
      clearRefreshProgressTimers()
      if (clearOfflineCache) {
        void clearOfflineUserCaches()
      }
      setRefreshStatus(null)
      refreshStatusRef.current = null
      setRefreshSummary(null)
      setSingleRefreshTarget(null)
      refreshLastSyncCompletedRef.current = 0
      refreshLastSyncNewEntriesRef.current = 0
      refreshBootCheckedRef.current = false
      lastSavedWorkspaceKeyRef.current = ''
      clearToastTimer()
      setToast(null)
      dismissUndoToast()
      clearSyncRetryTimer()
      listLoadedAtRef.current = undefined
      setServerCapabilities({
        mark_read_published_before: false,
        mark_unread: false,
        markdown_export: false,
        cross_feed_dedup: false,
      })
      markdownExportingRef.current = false
      setMarkdownExporting(false)
      exportingAnnotationsRef.current = false
      setExportingAnnotations(false)
      markReadInFlightRef.current = false
      setMarkReadInFlight(false)
      readMutationGenRef.current += 1
      setMetadataReady(false)
      setPageMode('reader')
      setSettingsInitialSection('safety')
      setActivePane('list')
      setSettings({})
      setFolders([])
      setFeeds([])
      setTags([])
      setTotalUnread(0)
      setPinnedUnread(0)
      setReadLaterCount(0)
      setAnnotationsCount(0)
      setScope({ scope: 'all', targetId: 0, label: '全部订阅源' })
      pendingArchivedFeedIdRef.current = null
      setFeedArchivedOnly(false)
      setSearchQuery('')
      setSearchScope('current')
      setDebouncedQuery('')
      setGlobalSearch({ open: false, tab: 'all' })
      setReaderSearchHighlight(null)
      setShareHandoffModal(null)
      setLocateFallback(null)
      setLocateFallbackBusy(null)
      setPendingHandoffTarget(null)
      setHandoffBanner(null)
      lastReadingProgressRef.current = { entryId: 0, ratio: 0, mode: 'feed' }
      setEntries([])
      setTotalEntries(0)
      setLoadingEntries(false)
      setUserAnnotations([])
      setUserAnnotationsTotal(0)
      setLoadingUserAnnotations(false)
      setAnnotationsQuery('')
      setDebouncedAnnotationsQuery('')
      setFocusAnnotation(null)
      annotationsReqSeqRef.current += 1
      focusAnnotationSeqRef.current += 1
      setFocusAnnotation(null)
      setAnnotationSyncVersion(0)
      setSelectedEntry(null)
      setReadMode('feed')
      autoFetchFailedIdsRef.current.clear()
      prefetchedIdsRef.current.clear()
      openedEntryIdsRef.current.clear()
      fulltextPromiseMapRef.current.clear()
      clearEntryDetailCache()
      entryDetailPromiseMapRef.current.clear()
      setActivePodcast(null)
      setPodcastPlayTrigger(0)
      setFullscreen(false)
      setShortcutsOpen(false)
      setFeedbackOpen(false)
      setAddFeedOpen(false)
      setAddFeedInitialTab('feed')
      setEditingFeed(null)
      setArchiveRulesFeed(null)
      setFeedHealthOpen(false)
      setIngestRulesOpen(false)
      setUnsubscribingFeed(null)
      setReaderOverlayOpen(false)
      setActionDialog(null)
      setTtsToggleSeq(0)
      setLoadingFulltext(false)
      setLoadingEntryDetail(false)
      setArchivingMedia(false)
      setSyncingSiYuan(false)
      setSiYuanConfigured(false)
      if (clearURL && (window.location.pathname !== '/' || window.location.search !== '' || window.location.hash !== '')) {
        window.history.replaceState(null, '', '/')
      }
      updateUnreadBadge(0)
    },
    [clearEntryDetailCache, clearRefreshProgressTimers, clearScrollMarkQueue, clearSyncRetryTimer, clearToastTimer, clearWorkspaceSyncTimers, dismissUndoToast],
  )

  useEffect(() => {
    return () => {
      clearScrollMarkQueue()
      clearWorkspaceSyncTimers()
      clearRefreshProgressTimers()
      clearToastTimer()
      clearUndoToastTimer()
      clearSyncRetryTimer()
    }
  }, [clearRefreshProgressTimers, clearScrollMarkQueue, clearSyncRetryTimer, clearToastTimer, clearUndoToastTimer, clearWorkspaceSyncTimers])

  useEffect(() => {
    if (user) {
      updateUnreadBadge(totalUnread)
    }
  }, [user, totalUnread])

  // Sync desktop token updates back into persisted ServerProfile
  useEffect(() => {
    if (!desktopMode) return
    setTokenUpdatedHandler((nextToken) => {
      void updateDesktopConfig((cur) => {
        if (!cur.activeProfileId) return cur
        return {
          ...cur,
          profiles: cur.profiles.map((p) =>
            p.id === cur.activeProfileId ? { ...p, token: nextToken } : p,
          ),
        }
      })
    })
    return () => setTokenUpdatedHandler(null)
  }, [desktopMode, updateDesktopConfig])

  // Register global 401 handler (deduplicated across concurrent failed requests)
  useEffect(() => {
    const handleUnauthorized = () => {
      if (unauthorizedHandlingRef.current) return
      unauthorizedHandlingRef.current = true
      resetSessionState(true, true)
      setUser(null)
      setHasUser(true)
      setSwitchingServer(false)
      setDesktopAuthNotice('登录会话已过期或服务端拒绝认证，请重新登录')
      if (desktopMode) {
        void updateDesktopConfig((cur) => ({
          ...cur,
          profiles: cur.profiles.map((p) =>
            p.id === cur.activeProfileId ? { ...p, token: '' } : p,
          ),
        }))
        void syncActiveConnection(connectedUrl, '')
      }
      window.setTimeout(() => {
        unauthorizedHandlingRef.current = false
      }, 300)
    }
    setUnauthorizedHandler(handleUnauthorized)
    setDownloadUnauthorizedHandler(handleUnauthorized)
    return () => {
      setUnauthorizedHandler(null)
      setDownloadUnauthorizedHandler(null)
    }
  }, [resetSessionState, desktopMode, connectedUrl, updateDesktopConfig])

  // Runtime LAN <-> Remote failover when active transport fails
  useEffect(() => {
    if (!desktopMode) return
    setDesktopTransportFailoverHandler(async () => {
      const cfg = desktopConfigRef.current
      const active = cfg.profiles.find((p) => p.id === cfg.activeProfileId)
      if (!active || !active.localUrl || !active.remoteUrl || !active.token) return false
      const epoch = sessionEpochRef.current
      const connectSeq = desktopConnectSeqRef.current
      const activeId = active.id
      const origLocal = active.localUrl
      const origRemote = active.remoteUrl
      const origActiveUrl = active.activeUrl
      try {
        const probed = await probeServer(origLocal, origRemote)
        if (!probed.url || probed.url === origActiveUrl) return false
        const latestCfg = desktopConfigRef.current
        const latest = latestCfg.profiles.find((p) => p.id === activeId)
        if (
          sessionEpochRef.current !== epoch ||
          desktopConnectSeqRef.current !== connectSeq ||
          latestCfg.activeProfileId !== activeId ||
          !latest ||
          latest.localUrl !== origLocal ||
          latest.remoteUrl !== origRemote ||
          !latest.token
        ) {
          return false
        }
        await syncActiveConnection(probed.url, latest.token)
        setConnectedUrl(probed.url)
        setConnectionMeta({
          source: probed.source,
          latencyMs: probed.latencyMs,
          profileName: latest.name || probed.url,
        })
        await updateDesktopConfig((cur) => ({
          ...cur,
          profiles: cur.profiles.map((p) => (p.id === activeId ? { ...p, activeUrl: probed.url } : p)),
        }))
        notifyInfo(`网络变化，已自动切换至${probed.source === 'local' ? '内网' : '外网'}线路 (${probed.latencyMs}ms)`)
        return true
      } catch {
        return false
      }
    })
    return () => setDesktopTransportFailoverHandler(null)
  }, [desktopMode, updateDesktopConfig, notifyInfo])

  useEffect(() => {
    if (authReady && !user) {
      resetSessionState(true)
    }
  }, [authReady, user, resetSessionState])

  // Reset in-list search scope and archived-only tab whenever user switches scope or clears query.
  useEffect(() => {
    setSearchScope('current')
    if (scope.scope === 'feed' && pendingArchivedFeedIdRef.current === scope.targetId) {
      pendingArchivedFeedIdRef.current = null
      setFeedArchivedOnly(true)
    } else {
      pendingArchivedFeedIdRef.current = null
      setFeedArchivedOnly(false)
    }
  }, [scope.scope, scope.targetId])

  useEffect(() => {
    if (!searchQuery.trim()) {
      setSearchScope('current')
    }
  }, [searchQuery])

  const archivedFeedIds = useMemo(() => {
    const set = new Set<number>()
    for (const f of feeds) {
      if (f.is_archived) set.add(f.id)
    }
    return set
  }, [feeds])

  const handleClearReaderSearchHighlight = useCallback(() => {
    setReaderSearchHighlight(null)
  }, [])

  const handleOpenGlobalSearch = useCallback(() => {
    setGlobalSearch({ open: true, tab: 'all' })
  }, [])

  const handleOpenFeedSearch = useCallback(() => {
    setGlobalSearch({ open: true, tab: 'feeds' })
  }, [])

  const handleOpenCurrentSearch = useCallback(() => {
    const s = scopeRef.current.scope
    const tab: GlobalSearchTab =
      s === 'annotations' ? 'annotations' : s === 'read_later' ? 'read_later' : s === 'all' ? 'all' : 'current'
    setGlobalSearch({ open: true, tab })
  }, [])

  // Debounce search query
  useEffect(() => {
    const t = setTimeout(() => setDebouncedQuery(searchQuery.trim()), 250)
    return () => clearTimeout(t)
  }, [searchQuery])

  useEffect(() => {
    const t = setTimeout(() => setDebouncedAnnotationsQuery(annotationsQuery.trim()), 250)
    return () => clearTimeout(t)
  }, [annotationsQuery])

  const resetPaneWidth = useCallback((pane: 'sidebar' | 'list') => {
    const next =
      pane === 'sidebar'
        ? { ...paneWidthsRef.current, sidebarWidth: DEFAULT_SIDEBAR_WIDTH }
        : { ...paneWidthsRef.current, listWidth: DEFAULT_LIST_WIDTH }
    paneWidthsRef.current = next
    shellRef.current?.style.setProperty(
      pane === 'sidebar' ? '--fw-sidebar-w' : '--fw-list-w',
      `${pane === 'sidebar' ? DEFAULT_SIDEBAR_WIDTH : DEFAULT_LIST_WIDTH}px`,
    )
    setPaneWidths(next)
    try {
      window.localStorage.setItem(PANE_WIDTHS_STORAGE_KEY, JSON.stringify(next))
    } catch {
      // ignore storage failures
    }
  }, [])

  // Three-pane desktop divider drag resize (rAF CSS-var update, commit state only on drop)
  useEffect(() => {
    if (!resizingPane) return
    document.body.style.userSelect = 'none'
    document.body.style.cursor = 'col-resize'
    const onMouseMove = (e: MouseEvent) => {
      const drag = resizeDragRef.current
      if (!drag) return
      const delta = e.clientX - drag.startX
      if (drag.pane === 'sidebar') {
        const availMax = Math.max(180, window.innerWidth - paneWidthsRef.current.listWidth - 280)
        const nextWidth = Math.max(180, Math.min(420, availMax, Math.round(drag.startWidth + delta)))
        paneWidthsRef.current = { ...paneWidthsRef.current, sidebarWidth: nextWidth }
      } else {
        const sidebarUsed = sidebarCollapsedRef.current ? 0 : paneWidthsRef.current.sidebarWidth
        const availMax = Math.max(280, window.innerWidth - sidebarUsed - 280)
        const nextWidth = Math.max(280, Math.min(620, availMax, Math.round(drag.startWidth + delta)))
        paneWidthsRef.current = { ...paneWidthsRef.current, listWidth: nextWidth }
      }
      if (resizeRafRef.current === null) {
        resizeRafRef.current = window.requestAnimationFrame(() => {
          resizeRafRef.current = null
          const el = shellRef.current
          if (el) {
            el.style.setProperty('--fw-sidebar-w', `${paneWidthsRef.current.sidebarWidth}px`)
            el.style.setProperty('--fw-list-w', `${paneWidthsRef.current.listWidth}px`)
          }
        })
      }
    }
    const stopDrag = () => {
      if (resizeRafRef.current !== null) {
        window.cancelAnimationFrame(resizeRafRef.current)
        resizeRafRef.current = null
      }
      const el = shellRef.current
      if (el) {
        el.style.setProperty('--fw-sidebar-w', `${paneWidthsRef.current.sidebarWidth}px`)
        el.style.setProperty('--fw-list-w', `${paneWidthsRef.current.listWidth}px`)
      }
      resizeDragRef.current = null
      setResizingPane(null)
      setPaneWidths({ ...paneWidthsRef.current })
      document.body.style.userSelect = ''
      document.body.style.cursor = ''
      try {
        window.localStorage.setItem(PANE_WIDTHS_STORAGE_KEY, JSON.stringify(paneWidthsRef.current))
      } catch {
        // ignore storage failures
      }
    }
    window.addEventListener('mousemove', onMouseMove)
    window.addEventListener('mouseup', stopDrag)
    window.addEventListener('blur', stopDrag)
    return () => {
      if (resizeRafRef.current !== null) {
        window.cancelAnimationFrame(resizeRafRef.current)
        resizeRafRef.current = null
      }
      window.removeEventListener('mousemove', onMouseMove)
      window.removeEventListener('mouseup', stopDrag)
      window.removeEventListener('blur', stopDrag)
      document.body.style.userSelect = ''
      document.body.style.cursor = ''
    }
  }, [resizingPane])

  // Persist sidebar collapsed state
  useEffect(() => {
    try {
      window.localStorage.setItem(SIDEBAR_COLLAPSED_KEY, String(sidebarCollapsed))
    } catch {
      // ignore storage failures
    }
  }, [sidebarCollapsed])

  // Track responsive mobile vs desktop width and macOS native fullscreen state
  useEffect(() => {
    const syncNativeFullscreen = () => {
      if (isMacDesktopApp()) {
        void isDesktopFullscreen().then(setMacFullscreen)
      }
    }
    syncNativeFullscreen()
    const onResize = () => {
      setWindowWidth(window.innerWidth)
      setIsMobile(window.innerWidth < 768)
      syncNativeFullscreen()
    }
    window.addEventListener('resize', onResize)
    return () => window.removeEventListener('resize', onResize)
  }, [])

  // Prevent blank-screen deadlock when mobile viewport leaves article pane in fullscreen
  useEffect(() => {
    if (isMobile && fullscreen && activePane !== 'article') {
      setFullscreen(false)
    }
  }, [isMobile, fullscreen, activePane])

  // Theme application (32 light/dark presets + auto switch + e-ink mode)
  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return
    const mq = window.matchMedia('(prefers-color-scheme: dark)')
    const onChange = () => setPrefersDark(mq.matches)
    onChange()
    mq.addEventListener('change', onChange)
    return () => mq.removeEventListener('change', onChange)
  }, [])

  const themeState = useMemo(() => resolveThemeState(settings, prefersDark), [settings, prefersDark])

  useEffect(() => {
    applyThemeToDocument(themeState)
    if (lastNativeThemeRef.current !== themeState.nativeTheme) {
      lastNativeThemeRef.current = themeState.nativeTheme
      syncNativeTheme(themeState.nativeTheme)
    }
  }, [themeState])

  const authenticateProbedProfile = useCallback(
    async (seq: number, probedUrl: string, profileId: string, token: string) => {
      setConnectedUrl(probedUrl)
      await syncActiveConnection(probedUrl, token)
      if (seq !== desktopConnectSeqRef.current) return

      const res = await api.authStatus()
      if (seq !== desktopConnectSeqRef.current) return
      setHasUser(res.has_user)
      setAuthError('')
      if (res.authenticated && res.user) {
        setDesktopAuthNotice('')
        setSwitchingServer(false)
        setUser(res.user)
      } else {
        setUser(null)
        if (token) {
          setDesktopAuthNotice('上次保存的登录凭证已过期，请重新登录')
          await updateDesktopConfig((cur) => ({
            ...cur,
            profiles: cur.profiles.map((p) => (p.id === profileId ? { ...p, token: '' } : p)),
          }))
          if (seq !== desktopConnectSeqRef.current) return
          await syncActiveConnection(probedUrl, '')
        } else {
          setDesktopAuthNotice('')
        }
      }
    },
    [updateDesktopConfig],
  )

  const connectDesktopProfile = useCallback(
    async (cfg: DesktopConfig, profileId: string) => {
      const seq = ++desktopConnectSeqRef.current
      const profile = cfg.profiles.find((p) => p.id === profileId)
      setAuthError('')
      setDesktopAuthNotice('')
      if (!profile || (!profile.localUrl && !profile.remoteUrl && !profile.activeUrl)) {
        setConnectedUrl('')
        await syncActiveConnection('', '')
        if (seq === desktopConnectSeqRef.current) {
          setUser(null)
          setAuthReady(true)
        }
        return
      }
      setAuthReady(false)
      setProbingServer(true)
      try {
        const probed = await probeServer(profile.localUrl, profile.remoteUrl || profile.activeUrl)
        if (seq !== desktopConnectSeqRef.current) return
        setConnectionMeta({
          source: probed.source,
          latencyMs: probed.latencyMs,
          profileName: profile.name || probed.url,
        })
        await updateDesktopConfig((cur) => ({
          ...cur,
          activeProfileId: profile.id,
          profiles: cur.profiles.map((p) => (p.id === profile.id ? { ...p, activeUrl: probed.url } : p)),
        }))
        if (seq !== desktopConnectSeqRef.current) return
        await authenticateProbedProfile(seq, probed.url, profile.id, profile.token)
      } catch (err) {
        if (seq === desktopConnectSeqRef.current) {
          setConnectedUrl('')
          setUser(null)
          setAuthError((err as Error).message || '无法连接到 FeedWeir 服务端')
        }
      } finally {
        if (seq === desktopConnectSeqRef.current) {
          setProbingServer(false)
          setAuthReady(true)
        }
      }
    },
    [authenticateProbedProfile, updateDesktopConfig],
  )

  const checkAuthStatus = useCallback(() => {
    setAuthError('')
    setAuthReady(false)
    if (desktopMode) {
      const seq = desktopConnectSeqRef.current
      void loadDesktopConfig()
        .then((cfg) => {
          if (seq !== desktopConnectSeqRef.current) return
          desktopConfigRef.current = cfg
          setDesktopConfig(cfg)
          void connectDesktopProfile(cfg, cfg.activeProfileId)
        })
        .catch((err) => {
          setAuthError((err as Error).message || '读取桌面配置失败')
          setAuthReady(true)
        })
      return
    }
    api
      .authStatus()
      .then((res) => {
        setHasUser(res.has_user)
        if (res.authenticated && res.user) {
          setUser(res.user)
        } else {
          void clearOfflineUserCaches()
          setUser(null)
        }
      })
      .catch((err) => {
        setAuthError((err as Error).message || '无法连接到 FeedWeir 服务端')
      })
      .finally(() => setAuthReady(true))
  }, [desktopMode, connectDesktopProfile])

  useEffect(() => {
    checkAuthStatus()
  }, [checkAuthStatus])

  const handleCommitSettings = useCallback(async (patch: SettingsMap): Promise<SettingsMap> => {
    const epoch = sessionEpochRef.current
    const mutSeq = ++settingsMutationSeqRef.current
    settingsInFlightRef.current += 1
    try {
      const res = await api.updateSettings(patch)
      if (sessionEpochRef.current === epoch && mutSeq === settingsMutationSeqRef.current) {
        setSettings((prev) => (shallowEqualSettings(prev, res.settings) ? prev : res.settings))
      }
      return res.settings
    } finally {
      settingsInFlightRef.current = Math.max(0, settingsInFlightRef.current - 1)
    }
  }, [])

  const loadMetadata = useCallback(async () => {
    const epoch = sessionEpochRef.current
    const loadSeq = ++loadMetaSeqRef.current
    const mutSeqAtStart = settingsMutationSeqRef.current
    const inFlightAtStart = settingsInFlightRef.current
    try {
      const bootRes = await api.syncBootstrap()
      if (sessionEpochRef.current !== epoch || loadSeq !== loadMetaSeqRef.current) return
      if (bootRes.sync_seq > syncSeqRef.current) {
        syncSeqRef.current = bootRes.sync_seq
      }
      syncEpochRef.current += 1
      syncInitializedRef.current = true
      setFolders(bootRes.folders)
      setFeeds(bootRes.feeds)
      setTotalUnread(bootRes.total_unread)
      setPinnedUnread(bootRes.pinned_unread ?? 0)
      setReadLaterCount(bootRes.read_later_count)
      if (typeof bootRes.annotations_count === 'number') {
        setAnnotationsCount(bootRes.annotations_count)
      }
      setServerCapabilities({
        mark_read_published_before: Boolean(bootRes.capabilities?.mark_read_published_before),
        mark_unread: Boolean(bootRes.capabilities?.mark_unread),
        markdown_export: Boolean(bootRes.capabilities?.markdown_export),
        cross_feed_dedup: Boolean(bootRes.capabilities?.cross_feed_dedup),
      })
      setTags(bootRes.tags)
      if (
        inFlightAtStart === 0 &&
        settingsInFlightRef.current === 0 &&
        settingsMutationSeqRef.current === mutSeqAtStart
      ) {
        setSettings((prev) => (shallowEqualSettings(prev, bootRes.settings) ? prev : bootRes.settings))
      }
    } catch (err) {
      if (sessionEpochRef.current === epoch) {
        notifyError(err)
      }
    } finally {
      if (sessionEpochRef.current === epoch && userRef.current) {
        setMetadataReady(true)
      }
    }
  }, [notifyError])

  useEffect(() => {
    if (user) {
      void loadMetadata()
    }
  }, [user, loadMetadata])

  const { config: viewConfig, isCustomFeed, deviceKey } = useMemo(
    () => resolveViewConfig(settings, scope, isMobile),
    [settings, scope, isMobile],
  )
  const onlyUnreadRef = useRef(viewConfig.only_unread)
  onlyUnreadRef.current = viewConfig.only_unread
  const sortAscRef = useRef(viewConfig.sort_asc)
  sortAscRef.current = viewConfig.sort_asc
  const debouncedQueryRef = useRef(debouncedQuery)
  debouncedQueryRef.current = debouncedQuery
  const searchScopeRef = useRef(searchScope)
  searchScopeRef.current = searchScope
  const totalEntriesRef = useRef(totalEntries)
  totalEntriesRef.current = totalEntries
  const listLoadedAtRef = useRef<string | undefined>(undefined)

  const vectorAvailable = settings.vector_available === 'true'
  const isSemanticSearchActiveRef = useRef(false)
  isSemanticSearchActiveRef.current = Boolean(vectorAvailable && searchMode === 'semantic' && debouncedQuery.trim() !== '')

  useEffect(() => {
    if (!vectorAvailable && searchMode === 'semantic') {
      setSearchMode('keyword')
    }
  }, [vectorAvailable, searchMode])

  const loadEntries = useCallback(
    async (offset = 0, append = false, opts?: { silent?: boolean }) => {
      if (!user || scope.scope === 'annotations') return
      const silent = Boolean(opts?.silent)
      const seq = ++entryReqSeqRef.current
      if (!silent) {
        setLoadingEntries(true)
      }
      try {
        const useSemantic = vectorAvailable && searchMode === 'semantic' && debouncedQuery.trim() !== ''
        if (useSemantic) {
          if (append) {
            if (!silent) setLoadingEntries(false)
            return
          }
          const semRes = await api.semanticSearchEntries(debouncedQuery.trim(), 30)
          if (seq !== entryReqSeqRef.current) return
          const nextRows = semRes.entries.map(stripEntryContent)
          entriesRef.current = nextRows
          setEntries(nextRows)
          setTotalEntries(semRes.total)
          return
        }
        const useGlobalListSearch = debouncedQuery.trim() !== '' && searchScope === 'all'
        const isFeedArchivedView = !useGlobalListSearch && scope.scope === 'feed' && feedArchivedOnly
        const effectiveOnlyUnread =
          viewConfig.only_unread && shouldApplyOnlyUnread(scope.scope, feedArchivedOnly, useGlobalListSearch)
        const effectiveScope = useGlobalListSearch ? 'all' : scope.scope
        let sinceISO: string | undefined
        if (effectiveScope === 'today') {
          const startOfDay = new Date()
          startOfDay.setHours(0, 0, 0, 0)
          sinceISO = startOfDay.toISOString()
        }
        const res = await api.listEntries({
          scope: effectiveScope,
          target_id: useGlobalListSearch ? undefined : scope.targetId,
          include_archived: useGlobalListSearch ? true : undefined,
          archived_only: isFeedArchivedView ? true : undefined,
          only_unread: effectiveOnlyUnread,
          sort_asc: viewConfig.sort_asc,
          omit_content: true,
          since: sinceISO,
          q: debouncedQuery || undefined,
          limit: 50,
          offset,
        })
        if (seq !== entryReqSeqRef.current) return
        if (!append) {
          // Include server entry timestamps so a lagging browser clock cannot exclude freshly loaded rows from mark-all-read.
          listLoadedAtRef.current = maxISOTimestamp([
            new Date().toISOString(),
            ...res.entries.map((e) => e.created_at),
          ])
        }
        const nextRows = res.entries.map(stripEntryContent)
        setEntries((prev) => {
          if (!append) {
            entriesRef.current = nextRows
            return nextRows
          }
          const seen = new Set(prev.map((p) => p.id))
          const merged = [...prev, ...nextRows.filter((n) => !seen.has(n.id))]
          entriesRef.current = merged
          return merged
        })
        setTotalEntries(res.total)
        if (
          !append &&
          pendingAutoOpenFeedIdRef.current !== null &&
          scope.scope === 'feed' &&
          scope.targetId === pendingAutoOpenFeedIdRef.current
        ) {
          pendingAutoOpenFeedIdRef.current = null
          if (nextRows.length > 0 && !selectedEntryIdRef.current) {
            void Promise.resolve(selectAndOpenEntryRef.current?.(nextRows[0])).finally(() => {
              void loadMetadata()
            })
          } else {
            void loadMetadata()
          }
        }
      } catch (err) {
        if (seq === entryReqSeqRef.current) {
          if (pendingAutoOpenFeedIdRef.current !== null && scope.scope === 'feed' && scope.targetId === pendingAutoOpenFeedIdRef.current) {
            pendingAutoOpenFeedIdRef.current = null
            void loadMetadata()
          }
          notifyError(err)
        }
      } finally {
        if (seq === entryReqSeqRef.current) setLoadingEntries(false)
      }
    },
    [user, scope.scope, scope.targetId, feedArchivedOnly, viewConfig.only_unread, viewConfig.sort_asc, debouncedQuery, searchScope, vectorAvailable, searchMode, notifyError, loadMetadata],
  )

  const loadUserAnnotations = useCallback(
    async (offset = 0, append = false) => {
      if (!user || scope.scope !== 'annotations') return
      const seq = ++annotationsReqSeqRef.current
      setLoadingUserAnnotations(true)
      try {
        const res = await api.listUserAnnotations({
          q: debouncedAnnotationsQuery || undefined,
          limit: 50,
          offset,
        })
        if (seq !== annotationsReqSeqRef.current) return
        setUserAnnotations((prev) => {
          if (!append) return res.annotations
          const seen = new Set(prev.map((p) => p.id))
          return [...prev, ...res.annotations.filter((n) => !seen.has(n.id))]
        })
        setUserAnnotationsTotal(res.total)
        if (!debouncedAnnotationsQuery) {
          setAnnotationsCount(res.total)
        }
      } catch (err) {
        if (seq === annotationsReqSeqRef.current) notifyError(err)
      } finally {
        if (seq === annotationsReqSeqRef.current) setLoadingUserAnnotations(false)
      }
    },
    [user, scope.scope, debouncedAnnotationsQuery, notifyError],
  )

  useEffect(() => {
    if (!user) return
    if (scope.scope === 'annotations') {
      void loadUserAnnotations(0, false)
    } else {
      void loadEntries(0, false)
    }
  }, [user, scope.scope, loadEntries, loadUserAnnotations])

  const pollSyncChanges = useCallback(async (forceRefreshMetadata = false) => {
    if (!userRef.current || syncInFlightRef.current || !syncInitializedRef.current) return
    const epoch = sessionEpochRef.current
    syncInFlightRef.current = true
    let shouldStartRefreshPoll = false
    try {
      const readGenAtStart = readMutationGenRef.current
      for (let page = 0; page < 5; page += 1) {
        const startSeq = syncSeqRef.current
        const mutSeqAtStart = settingsMutationSeqRef.current
        const inFlightAtStart = settingsInFlightRef.current
        const res = await api.syncChanges(startSeq, 100, false)
        if (!userRef.current || sessionEpochRef.current !== epoch) return
        if (readMutationGenRef.current !== readGenAtStart) {
          // Do not advance syncSeqRef so other devices' deltas in [startSeq+1, res.next_seq] are replayed on retry.
          clearSyncRetryTimer()
          syncRetryTimerRef.current = window.setTimeout(() => {
            syncRetryTimerRef.current = null
            if (userRef.current && sessionEpochRef.current === epoch) {
              void pollSyncChanges(true)
            }
          }, 250)
          return
        }

        if (res.reset_required) {
          syncSeqRef.current = res.latest_seq
          void loadMetadata()
          void loadEntries(0, false, { silent: true })
          setAnnotationSyncVersion((v) => v + 1)
          if (scopeRef.current.scope === 'annotations') {
            void loadUserAnnotations(0, false)
          }
          return
        }

        if (res.next_seq > syncSeqRef.current) {
          syncSeqRef.current = res.next_seq
        }

        if (
          res.settings &&
          inFlightAtStart === 0 &&
          settingsInFlightRef.current === 0 &&
          settingsMutationSeqRef.current === mutSeqAtStart
        ) {
          const nextSettings = res.settings
          setSettings((prev) => (shallowEqualSettings(prev, nextSettings) ? prev : nextSettings))
          maybeOfferRemoteHandoff(nextSettings.last_workspace_state)
        }

        const hasAnnotationDeltas =
          (res.annotations?.length ?? 0) > 0 || (res.deleted_annotation_ids?.length ?? 0) > 0
        const countChanged =
          typeof res.annotations_count === 'number' && res.annotations_count !== annotationsCountRef.current
        const hasDeltas =
          res.entries.length > 0 || res.deleted_entry_ids.length > 0 || hasAnnotationDeltas || res.latest_seq > startSeq
        if (hasDeltas || forceRefreshMetadata) {
          if (hasDeltas) {
            syncEpochRef.current += 1
          }
          setFolders(res.folders)
          setFeeds(res.feeds)
          setTags(res.tags)
          setTotalUnread(res.total_unread)
          setPinnedUnread(res.pinned_unread ?? 0)
          setReadLaterCount(res.read_later_count)
          if (typeof res.annotations_count === 'number') {
            setAnnotationsCount(res.annotations_count)
          }
          if (hasDeltas && scopeRef.current.scope === 'annotations') {
            void loadUserAnnotations(0, false)
          }
        }
        const curSelectedId = selectedEntryIdRef.current
        const curAnnotationChanged =
          countChanged ||
          Boolean(res.deleted_annotation_ids?.length) ||
          Boolean(curSelectedId && res.annotations?.some((a) => a.entry_id === curSelectedId)) ||
          Boolean(!res.annotations && curSelectedId && res.entries.some((d) => d.id === curSelectedId))
        if (curAnnotationChanged) {
          setAnnotationSyncVersion((v) => v + 1)
        }

        if (res.entries.length > 0 || res.deleted_entry_ids.length > 0) {
          const deltaMap = new Map<number, Entry>()
          for (const d of res.entries) {
            deltaMap.set(d.id, d)
          }
          const deletedSet = new Set<number>(res.deleted_entry_ids)

          deletedSet.forEach((id) => deleteEntryDetailCacheItem(id))
          deltaMap.forEach((delta, id) => {
            const cached = entryDetailCacheRef.current.get(id)
            if (cached) {
              if ((delta.has_fulltext && !cached.fulltext_html) || (delta.is_media_archived && !cached.is_media_archived)) {
                deleteEntryDetailCacheItem(id)
              } else {
                entryDetailCacheRef.current.set(id, mergeEntryStateWithDetail(cached, delta))
              }
            }
          })

          const existingIds = new Set(entriesRef.current.map((e) => e.id))
          const effectiveFeeds = hasDeltas || forceRefreshMetadata ? res.feeds : feedsRef.current
          const isGlobalSearchActive = Boolean(debouncedQueryRef.current.trim() !== '' && searchScopeRef.current === 'all')
          const effectiveOnlyUnreadNow =
            onlyUnreadRef.current && shouldApplyOnlyUnread(scopeRef.current.scope, feedArchivedOnlyRef.current, isGlobalSearchActive)
          const relevantNewEntries = res.entries.filter(
            (d) =>
              !existingIds.has(d.id) &&
              entryMatchesCurrentScope(d, scopeRef.current, effectiveFeeds, {
                feedArchivedOnly: feedArchivedOnlyRef.current,
                onlyUnread: effectiveOnlyUnreadNow,
                isSemanticSearchActive: isSemanticSearchActiveRef.current,
              }),
          )

          let anyReadStateChanged = false
          let nextList = entriesRef.current
            .filter((e) => !deletedSet.has(e.id))
            .map((e) => {
              const delta = deltaMap.get(e.id)
              if (!delta) return e
              if (delta.is_read !== e.is_read) {
                anyReadStateChanged = true
              }
              return {
                ...stripEntryContent({
                  ...e,
                  feed_id: delta.feed_id,
                  feed_title: delta.feed_title || e.feed_title,
                  title: delta.title || e.title,
                  summary: delta.summary ?? e.summary,
                  is_read: delta.is_read,
                  is_read_later: delta.is_read_later,
                  has_fulltext: delta.has_fulltext,
                  is_media_archived: delta.is_media_archived,
                  is_media_pinned: delta.is_media_pinned,
                  is_archived: delta.is_archived,
                  archived_at: delta.archived_at,
                  tags: delta.tags,
                }),
                score: e.score,
                match_snippet: e.match_snippet,
              }
            })

          const canAttemptInlineMerge =
            relevantNewEntries.length > 0 &&
            debouncedQueryRef.current.trim() === '' &&
            !isSemanticSearchActiveRef.current
          if (canAttemptInlineMerge) {
            const asc = sortAscRef.current
            // Count only unread rows in only_unread mode so dimmed-read entries don't flip isFullyLoaded prematurely.
            const loadedCount = effectiveOnlyUnreadNow
              ? nextList.filter((e) => !e.is_read).length
              : nextList.length
            const isFullyLoaded = loadedCount >= totalEntriesRef.current
            const tail = nextList.length > 0 ? nextList[nextList.length - 1] : null
            const tailTime = tail ? Date.parse(tail.published_at || '') || 0 : 0
            const inWindowNew = isFullyLoaded || !tail
              ? relevantNewEntries
              : relevantNewEntries.filter((d) => {
                  const dt = Date.parse(d.published_at || '') || 0
                  if (dt !== tailTime) return asc ? dt < tailTime : dt > tailTime
                  return asc ? d.id < tail.id : d.id > tail.id
                })
            if (inWindowNew.length > 0) {
              const merged = [...nextList, ...inWindowNew.map(stripEntryContent)]
              merged.sort((a, b) => {
                const ta = Date.parse(a.published_at || '') || 0
                const tb = Date.parse(b.published_at || '') || 0
                if (ta !== tb) return asc ? ta - tb : tb - ta
                return asc ? a.id - b.id : b.id - a.id
              })
              nextList = merged
              // Advance mark-all-read watermark to cover synced-in visible articles.
              listLoadedAtRef.current = maxISOTimestamp([
                listLoadedAtRef.current,
                new Date().toISOString(),
                ...inWindowNew.map((d) => d.created_at),
              ])
            }
            // Account for all matching new entries in totalEntries so remaining count stays accurate.
            setTotalEntries((c) => c + relevantNewEntries.length)
          }
          if (anyReadStateChanged) {
            listLoadedAtRef.current = maxISOTimestamp([listLoadedAtRef.current, new Date().toISOString()])
          }
          entriesRef.current = nextList
          setEntries(nextList)

          const curSelected = selectedEntryRef.current
          if (curSelected) {
            if (deletedSet.has(curSelected.id)) {
              setSelectedEntry(null)
            } else {
              const delta = deltaMap.get(curSelected.id)
              if (delta) {
                const needsDetailRefresh =
                  (delta.has_fulltext && !curSelected.fulltext_html) ||
                  (delta.is_media_archived && !curSelected.is_media_archived)
                setSelectedEntry((prev) => (prev && prev.id === delta.id ? mergeEntryStateWithDetail(prev, delta) : prev))
                if (needsDetailRefresh) {
                  void fetchEntryDetailDeduped(delta.id)
                    .then((fresh) => {
                      if (sessionEpochRef.current === epoch && selectedEntryIdRef.current === fresh.id) {
                        setSelectedEntry(fresh)
                      }
                    })
                    .catch(() => {})
                }
              }
            }
          }

          // Never silently reload page 1 while reading a dimmed-read article in only_unread mode (that evicts the active row).
          const readingDimmedInUnread = Boolean(effectiveOnlyUnreadNow && curSelected?.is_read)
          if (
            relevantNewEntries.length > 0 &&
            !canAttemptInlineMerge &&
            !readingDimmedInUnread &&
            entriesRef.current.length <= 50
          ) {
            void loadEntries(0, false, { silent: true })
          }
        }

        if (res.refresh_running) {
          shouldStartRefreshPoll = true
        }

        if (!res.has_more) {
          break
        }
      }
      if (shouldStartRefreshPoll && refreshPollTimerRef.current === null && !refreshStatusRef.current?.running) {
        startRefreshPollingRef.current()
      }
    } catch {
      // ignore transient background poll errors
    } finally {
      syncInFlightRef.current = false
    }
  }, [loadMetadata, loadEntries, loadUserAnnotations])

  useEffect(() => {
    if (!user) return
    const onVisibilityChange = () => {
      if (document.visibilityState === 'visible') {
        void pollSyncChanges()
      }
    }
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') {
        void pollSyncChanges()
      }
    }, 45000)
    document.addEventListener('visibilitychange', onVisibilityChange)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', onVisibilityChange)
    }
  }, [user, pollSyncChanges])

  const startRefreshStatusPolling = useCallback(() => {
    const epoch = sessionEpochRef.current
    const pollSeq = ++refreshPollSeqRef.current
    if (refreshPollTimerRef.current !== null) {
      window.clearTimeout(refreshPollTimerRef.current)
      refreshPollTimerRef.current = null
    }
    refreshLastSyncCompletedRef.current = 0
    refreshLastSyncNewEntriesRef.current = 0
    let consecutiveErrors = 0
    const tick = async () => {
      if (!userRef.current || sessionEpochRef.current !== epoch || pollSeq !== refreshPollSeqRef.current) return
      try {
        const st = await api.getRefreshStatus()
        if (!userRef.current || sessionEpochRef.current !== epoch || pollSeq !== refreshPollSeqRef.current) return
        consecutiveErrors = 0
        setRefreshStatus(st)
        if (st.running) {
          const hasNewSinceLastSync = st.new_entries > refreshLastSyncNewEntriesRef.current
          if (hasNewSinceLastSync || st.completed - refreshLastSyncCompletedRef.current >= 4) {
            refreshLastSyncCompletedRef.current = st.completed
            refreshLastSyncNewEntriesRef.current = st.new_entries
            void pollSyncChanges(false)
          }
          refreshPollTimerRef.current = window.setTimeout(() => {
            void tick()
          }, 1000)
          return
        }
        refreshPollTimerRef.current = null
        if (st.new_entries > 0) {
          await Promise.all([loadEntries(0, false, { silent: true }), loadMetadata()])
        } else {
          await loadMetadata()
        }
        if (!userRef.current || sessionEpochRef.current !== epoch || pollSeq !== refreshPollSeqRef.current) return
        const baseText = st.new_entries > 0 ? `已更新 ${st.new_entries} 篇` : '已是最新'
        const failPart = st.failed > 0 ? ` · ${st.failed} 源失败` : ''
        showRefreshSummary(`${baseText}${failPart}`)
      } catch {
        if (!userRef.current || sessionEpochRef.current !== epoch || pollSeq !== refreshPollSeqRef.current) return
        consecutiveErrors += 1
        if (consecutiveErrors < 2) {
          refreshPollTimerRef.current = window.setTimeout(() => {
            void tick()
          }, 2000)
          return
        }
        refreshPollTimerRef.current = null
        setRefreshStatus((cur) => (cur?.running ? { ...cur, running: false } : cur))
      }
    }
    void tick()
  }, [loadEntries, loadMetadata, pollSyncChanges, showRefreshSummary])

  const startRefreshPollingRef = useRef(startRefreshStatusPolling)
  startRefreshPollingRef.current = startRefreshStatusPolling

  useEffect(() => {
    if (!user || !metadataReady || refreshBootCheckedRef.current) return
    refreshBootCheckedRef.current = true
    const epoch = sessionEpochRef.current
    void api
      .getRefreshStatus()
      .then((st) => {
        if (sessionEpochRef.current === epoch && st.running) {
          setRefreshStatus(st)
          startRefreshPollingRef.current()
        }
      })
      .catch(() => {})
  }, [user, metadataReady])

  const putEntryDetailCache = useCallback((entry: Entry) => {
    const cache = entryDetailCacheRef.current
    deleteEntryDetailCacheItem(entry.id)
    const nextSize = entryContentSize(entry)
    cache.set(entry.id, entry)
    entryDetailCacheCharsRef.current += nextSize
    while (
      cache.size > 1 &&
      (cache.size > ENTRY_DETAIL_CACHE_LIMIT || entryDetailCacheCharsRef.current > ENTRY_DETAIL_CACHE_MAX_CHARS)
    ) {
      const oldestKey = cache.keys().next().value
      if (oldestKey === undefined) break
      deleteEntryDetailCacheItem(oldestKey)
    }
  }, [deleteEntryDetailCacheItem])

  const fetchEntryDetailDeduped = useCallback(
    (entryId: number): Promise<Entry> => {
      const existing = entryDetailPromiseMapRef.current.get(entryId)
      if (existing) return existing
      const epoch = sessionEpochRef.current
      const p = api
        .getEntry(entryId)
        .then((detail) => {
          if (sessionEpochRef.current === epoch && userRef.current) {
            putEntryDetailCache(detail)
          }
          return detail
        })
        .finally(() => {
          if (sessionEpochRef.current === epoch) {
            entryDetailPromiseMapRef.current.delete(entryId)
          }
        })
      entryDetailPromiseMapRef.current.set(entryId, p)
      return p
    },
    [putEntryDetailCache],
  )

  const fetchFulltextDeduped = useCallback(
    (entryId: number, force = false): Promise<Entry> => {
      if (!force) {
        const existing = fulltextPromiseMapRef.current.get(entryId)
        if (existing) return existing
      }
      const epoch = sessionEpochRef.current
      const p = api
        .fetchFulltext(entryId, force)
        .then((updated) => {
          if (sessionEpochRef.current === epoch && userRef.current) {
            putEntryDetailCache(updated)
          }
          return updated
        })
        .finally(() => {
          if (sessionEpochRef.current === epoch && fulltextPromiseMapRef.current.get(entryId) === p) {
            fulltextPromiseMapRef.current.delete(entryId)
          }
        })
      fulltextPromiseMapRef.current.set(entryId, p)
      return p
    },
    [putEntryDetailCache],
  )

  const triggerFulltextFetch = useCallback(
    async (entry: Entry, isAuto = false, force = false) => {
      const epoch = sessionEpochRef.current
      const reqSeq = ++fulltextReqSeqRef.current
      const manualToggleAtStart = manualToggleCountRef.current
      if (!isAuto) {
        autoFetchFailedIdsRef.current.delete(entry.id)
      }
      setLoadingFulltext(true)
      setFulltextError((cur) => (cur?.entryId === entry.id ? null : cur))
      try {
        const updated = await fetchFulltextDeduped(entry.id, force)
        if (!userRef.current || sessionEpochRef.current !== epoch) return
        setFulltextError((cur) => (cur?.entryId === entry.id ? null : cur))
        putEntryDetailCache(updated)
        const stripped = stripEntryContent(updated)
        entriesRef.current = entriesRef.current.map((e) => (e.id === entry.id ? { ...stripped, score: e.score, match_snippet: e.match_snippet } : e))
        setEntries((prev) => prev.map((e) => (e.id === entry.id ? { ...stripped, score: e.score, match_snippet: e.match_snippet } : e)))
        if (selectedEntryIdRef.current === entry.id && reqSeq === fulltextReqSeqRef.current) {
          entryDetailReqSeqRef.current += 1
          setLoadingEntryDetail(false)
          setSelectedEntry(updated)
          if ((!isAuto && manualToggleCountRef.current === manualToggleAtStart) || readModeRef.current === 'fulltext') {
            setReadMode('fulltext')
          }
        }
      } catch (err) {
        if (sessionEpochRef.current !== epoch) return
        if (isAuto) {
          addBoundedSetItem(autoFetchFailedIdsRef.current, entry.id)
          if (selectedEntryIdRef.current === entry.id && reqSeq === fulltextReqSeqRef.current) {
            setReadMode((cur) => (cur === 'fulltext' ? 'feed' : cur))
            if (!selectedEntryRef.current?.content_html) {
              const detailSeq = ++entryDetailReqSeqRef.current
              setLoadingEntryDetail(true)
              void fetchEntryDetailDeduped(entry.id)
                .then((detail) => {
                  if (
                    !userRef.current ||
                    sessionEpochRef.current !== epoch ||
                    detailSeq !== entryDetailReqSeqRef.current ||
                    selectedEntryIdRef.current !== entry.id
                  ) {
                    return
                  }
                  const latestRow = entriesRef.current.find((e) => e.id === entry.id) ?? entry
                  const merged = mergeEntryStateWithDetail(detail, latestRow)
                  putEntryDetailCache(merged)
                  setSelectedEntry(merged)
                  setLoadingEntryDetail(false)
                })
                .catch(() => {
                  if (sessionEpochRef.current === epoch && detailSeq === entryDetailReqSeqRef.current) {
                    setLoadingEntryDetail(false)
                  }
                })
            }
          }
        }
        if (selectedEntryIdRef.current === entry.id && reqSeq === fulltextReqSeqRef.current) {
          setFulltextError({
            entryId: entry.id,
            message: err instanceof Error ? err.message : String(err) || '提取全文失败',
          })
        }
        notifyError(err)
      } finally {
        if (sessionEpochRef.current === epoch && reqSeq === fulltextReqSeqRef.current) {
          setLoadingFulltext(false)
        }
      }
    },
    [fetchFulltextDeduped, putEntryDetailCache, notifyError],
  )

  const handleFetchFulltext = useCallback(
    async (entry: Entry, force = false) => {
      await triggerFulltextFetch(entry, false, force)
    },
    [triggerFulltextFetch],
  )

  const handleChangeReadMode = useCallback((mode: ReadMode) => {
    manualToggleCountRef.current += 1
    manualReadModeSeqRef.current = entryDetailReqSeqRef.current
    setReadMode(mode)
  }, [])

  const openLinkedEntrySeqRef = useRef(0)

  const openEntryWithDefaultMode = useCallback(
    (entry: Entry) => {
      openLinkedEntrySeqRef.current += 1
      fulltextReqSeqRef.current += 1
      const detailSeq = ++entryDetailReqSeqRef.current
      setLoadingFulltext(false)

      const cachedDetail = entryDetailCacheRef.current.get(entry.id)
      const cacheStale = Boolean(
        cachedDetail &&
          ((entry.has_fulltext && !cachedDetail.has_fulltext) ||
            (entry.is_media_archived && !cachedDetail.is_media_archived)),
      )
      const hasContent = Boolean(entry.content_html || entry.fulltext_html)
      const readyEntry = hasContent
        ? entry
        : cachedDetail && !cacheStale
          ? mergeEntryStateWithDetail(cachedDetail, entry)
          : null

      if (readyEntry) {
        putEntryDetailCache(readyEntry)
        setLoadingEntryDetail(false)
        const resolved = resolveArticleReadMode(readyEntry, feedsRef.current, settingsRef.current)
        setReadMode(resolved.mode)
        setSelectedEntry(readyEntry)
        setActivePane('article')
        if (resolved.autoFetchFulltext && !autoFetchFailedIdsRef.current.has(readyEntry.id)) {
          void triggerFulltextFetch(readyEntry, true)
        } else if (resolved.autoFetchFulltext && autoFetchFailedIdsRef.current.has(readyEntry.id)) {
          setReadMode('feed')
        }
        return
      }

      const resolvedInitial = resolveArticleReadMode(entry, feedsRef.current, settingsRef.current)
      const shouldDirectFulltext =
        resolvedInitial.autoFetchFulltext && !entry.has_fulltext && !autoFetchFailedIdsRef.current.has(entry.id)
      setReadMode(resolvedInitial.mode)
      setSelectedEntry(entry)
      setActivePane('article')
      if (shouldDirectFulltext) {
        setLoadingEntryDetail(false)
        void triggerFulltextFetch(entry, true)
        return
      }
      setLoadingEntryDetail(true)

      const epoch = sessionEpochRef.current
      void fetchEntryDetailDeduped(entry.id)
        .then((detail) => {
          if (
            !userRef.current ||
            sessionEpochRef.current !== epoch ||
            detailSeq !== entryDetailReqSeqRef.current ||
            selectedEntryIdRef.current !== entry.id
          ) {
            return
          }
          const latestRow = entriesRef.current.find((e) => e.id === entry.id) ?? entry
          const merged = mergeEntryStateWithDetail(detail, latestRow)
          putEntryDetailCache(merged)
          setSelectedEntry(merged)
          setLoadingEntryDetail(false)
          if (manualReadModeSeqRef.current !== detailSeq) {
            const resolved = resolveArticleReadMode(merged, feedsRef.current, settingsRef.current)
            setReadMode(resolved.mode)
            if (resolved.autoFetchFulltext && !autoFetchFailedIdsRef.current.has(merged.id)) {
              void triggerFulltextFetch(merged, true)
            } else if (resolved.autoFetchFulltext && autoFetchFailedIdsRef.current.has(merged.id)) {
              setReadMode('feed')
            }
          }
        })
        .catch((err) => {
          if (sessionEpochRef.current === epoch && detailSeq === entryDetailReqSeqRef.current) {
            setLoadingEntryDetail(false)
            notifyError(err)
          }
        })
    },
    [fetchEntryDetailDeduped, putEntryDetailCache, triggerFulltextFetch, notifyError],
  )

  const maybeOfferRemoteHandoff = useCallback((rawWS: string | undefined) => {
    const ws = parseWorkspaceState(rawWS)
    if (!ws || ws.entry_id <= 0 || !ws.device_id) return
    if (ws.device_id === deviceIdentityRef.current.deviceId) return
    if (ws.updated_at <= 0 || ws.updated_at <= dismissedHandoffTsRef.current) return
    const curRatio =
      lastReadingProgressRef.current.entryId === ws.entry_id ? lastReadingProgressRef.current.ratio : 0
    const remoteRatio = ws.scroll_ratio ?? 0
    if (selectedEntryIdRef.current === ws.entry_id && Math.abs(remoteRatio - curRatio) < 0.08) {
      return
    }
    setHandoffBanner({
      entryId: ws.entry_id,
      entryTitle: ws.entry_title || '未命名文章',
      deviceLabel: ws.device_label || '其他设备',
      scrollRatio: remoteRatio,
      readMode: ws.read_mode,
      updatedAt: ws.updated_at,
    })
  }, [])

  const resolveLocator = useCallback(
    async (locator: ParsedLocator, opts?: { fromInitialURL?: boolean }) => {
      const epoch = sessionEpochRef.current
      try {
        const res = await api.locate({
          type: locator.code ? undefined : locator.type,
          code: locator.code,
          entry_id: locator.entryPublicId || locator.entryId,
          feed_id: locator.feedPublicId || locator.feedId,
          u: locator.articleUrl,
          f: locator.feedUrl,
        })
        if (sessionEpochRef.current !== epoch) return
        const effectivePos = typeof locator.pos === 'number' && locator.pos > 0 ? locator.pos : res.pos
        const effectiveQuote = locator.quote || res.quote || undefined
        const effectiveTitle = locator.title || res.title || undefined
        if (res.status === 'matched_entry' && res.entry) {
          const matched = res.entry
          setLocateFallback(null)
          setPageMode('reader')
          if (res.feed) {
            setFeeds((prev) => (prev.some((f) => f.id === res.feed!.id) ? prev : [...prev, res.feed!]))
          }
          if (effectiveQuote) {
            setReaderSearchHighlight({ entryId: matched.id, query: effectiveQuote })
          } else {
            setReaderSearchHighlight(null)
          }
          const ratio =
            typeof effectivePos === 'number' && effectivePos > 0 ? Math.min(1, effectivePos / 100) : undefined
          if (ratio !== undefined || effectiveQuote) {
            handoffSeqRef.current += 1
            setPendingHandoffTarget({
              entryId: matched.id,
              ratio,
              quote: effectiveQuote,
              seq: handoffSeqRef.current,
            })
          }
          openEntryWithDefaultMode(matched)
          if (opts?.fromInitialURL) {
            skipHistoryPushRef.current = true
          }
          notifyInfo(
            res.match_by === 'canonical_url'
              ? '已按规范链接在你的订阅库中定位到这篇文章'
              : '已定位到文章',
          )
          return
        }
        if (res.status === 'matched_feed' && res.feed) {
          setLocateFallback(null)
          setPageMode('reader')
          const targetFeed = res.feed
          setFeeds((prev) => (prev.some((f) => f.id === targetFeed.id) ? prev : [...prev, targetFeed]))
          setFocusFeedRequest((prev) => ({ seq: (prev?.seq ?? 0) + 1, feedId: targetFeed.id }))
          setScope({ scope: 'feed', targetId: targetFeed.id, label: targetFeed.title })
          setSelectedEntry(null)
          setActivePane('list')
          notifyInfo(`已定位到订阅源「${targetFeed.title}」`)
          return
        }
        setLocateFallback({
          locator: { ...locator, title: effectiveTitle, pos: effectivePos, quote: effectiveQuote },
          result: res,
        })
      } catch (err) {
        if (sessionEpochRef.current === epoch) {
          notifyError(err)
        }
      }
    },
    [openEntryWithDefaultMode, notifyInfo, notifyError],
  )

  const resolveLocatorRef = useRef(resolveLocator)
  resolveLocatorRef.current = resolveLocator

  const handleAcceptHandoffBanner = useCallback(async () => {
    const prompt = handoffBanner
    if (!prompt) return
    dismissedHandoffTsRef.current = prompt.updatedAt
    saveDismissedHandoffTs(prompt.updatedAt)
    setHandoffBanner(null)
    setReaderSearchHighlight(null)
    try {
      const existing = entriesRef.current.find((e) => e.id === prompt.entryId)
      const target = existing ?? (await fetchEntryDetailDeduped(prompt.entryId))
      setPageMode('reader')
      const safeTargetReadMode: ReadMode | undefined =
        prompt.readMode === 'fulltext'
          ? (target.has_fulltext ? 'fulltext' : undefined)
          : prompt.readMode === 'embed'
            ? (safeExternalURL(target.url) ? 'embed' : undefined)
            : prompt.readMode
      lastReadingProgressRef.current = {
        entryId: target.id,
        ratio: prompt.scrollRatio > 0 ? prompt.scrollRatio : 0,
        mode: safeTargetReadMode ?? readModeRef.current,
      }
      if (prompt.scrollRatio > 0) {
        handoffSeqRef.current += 1
        setPendingHandoffTarget({
          entryId: target.id,
          ratio: prompt.scrollRatio,
          seq: handoffSeqRef.current,
        })
      }
      openEntryWithDefaultMode(target)
      if (safeTargetReadMode) {
        manualReadModeSeqRef.current = entryDetailReqSeqRef.current
        setReadMode(safeTargetReadMode)
      }
    } catch (err) {
      notifyError(err)
    }
  }, [handoffBanner, fetchEntryDetailDeduped, openEntryWithDefaultMode, notifyError])

  const handleDismissHandoffBanner = useCallback(() => {
    if (handoffBanner) {
      dismissedHandoffTsRef.current = handoffBanner.updatedAt
      saveDismissedHandoffTs(handoffBanner.updatedAt)
    }
    setHandoffBanner(null)
  }, [handoffBanner])

  const handleReadingProgressChange = useCallback((entryId: number, ratio: number, mode: ReadMode) => {
    lastReadingProgressRef.current = { entryId, ratio, mode }
    if (!userRef.current || !metadataReady || !urlHydratedRef.current) return
    if (selectedEntryIdRef.current !== entryId) return
    const curScope = scopeRef.current
    const curTitle = sanitizeWorkspaceTitle(selectedEntryRef.current?.title)
    const key = JSON.stringify({
      scope: curScope.scope,
      target_id: curScope.targetId,
      entry_id: entryId,
      ratio: Math.round(ratio * 100),
    })
    if (key === lastSavedWorkspaceKeyRef.current) return
    const epoch = sessionEpochRef.current
    if (workspaceSaveTimerRef.current !== null) {
      window.clearTimeout(workspaceSaveTimerRef.current)
    }
    workspaceSaveTimerRef.current = window.setTimeout(() => {
      workspaceSaveTimerRef.current = null
      if (!userRef.current || sessionEpochRef.current !== epoch) return
      lastSavedWorkspaceKeyRef.current = key
      void handleCommitSettings({
        last_workspace_state: JSON.stringify({
          scope: curScope.scope,
          target_id: curScope.targetId,
          entry_id: entryId,
          updated_at: Date.now(),
          scroll_ratio: Math.round(ratio * 100) / 100,
          read_mode: mode,
          device_id: deviceIdentityRef.current.deviceId,
          device_label: deviceIdentityRef.current.deviceLabel,
          entry_title: curTitle,
        }),
      }).catch((err) => {
        clientLog.warn('workspace', `save reading progress failed: ${(err as Error)?.message || String(err)}`)
        if (lastSavedWorkspaceKeyRef.current === key) {
          lastSavedWorkspaceKeyRef.current = ''
        }
      })
    }, 1800)
  }, [metadataReady, handleCommitSettings])

  const applyRouteFromLocation = useCallback(
    async (isInitial = false) => {
      pendingAutoOpenFeedIdRef.current = null
      const reqSeq = ++routeReqSeqRef.current
      const parsed = parseAppURL(window.location.pathname, window.location.search)
      skipHistoryPushRef.current = true
      setPageMode(parsed.pageMode)

      if (parsed.locator) {
        if (isInitial && userRef.current && reqSeq === routeReqSeqRef.current) {
          urlHydratedRef.current = true
        }
        await resolveLocatorRef.current(parsed.locator, { fromInitialURL: isInitial })
        return
      }

      let targetScope = parsed.scope
      if (!targetScope && parsed.feedPublicId) {
        const found = feeds.find((f) => f.public_id === parsed.feedPublicId)
        if (found) {
          targetScope = { scope: 'feed', targetId: found.id, label: found.title }
        }
      }
      let restoreEntryId: number | undefined
      if (
        isInitial &&
        !parsed.entryId &&
        parsed.scope?.scope === 'all' &&
        window.location.pathname === '/' &&
        !window.location.search
      ) {
        const sp = settings.start_page || 'all'
        if (sp === 'last' || sp === 'all') {
          const ws = parseWorkspaceState(settings.last_workspace_state)
          if (ws) {
            if (ws.scope === 'all') {
              targetScope = { scope: 'all', targetId: 0, label: '全部订阅源' }
            } else if (ws.scope === 'pinned') {
              targetScope = { scope: 'pinned', targetId: 0, label: '特别关注' }
            } else if (ws.scope === 'today') {
              targetScope = { scope: 'today', targetId: 0, label: '今日' }
            } else if (ws.scope === 'history') {
              targetScope = { scope: 'history', targetId: 0, label: '最近阅读' }
            } else if (ws.scope === 'archived') {
              targetScope = { scope: 'archived', targetId: 0, label: '低噪订阅' }
            } else if (ws.scope === 'read_later') {
              targetScope = { scope: 'read_later', targetId: 0, label: '稍后阅读' }
            } else if (ws.scope === 'annotations') {
              targetScope = { scope: 'annotations', targetId: 0, label: '划线与笔记' }
            } else if (ws.scope === 'feed' && ws.target_id > 0) {
              const found = feeds.find((f) => f.id === ws.target_id)
              if (found) targetScope = { scope: 'feed', targetId: found.id, label: found.title }
            } else if (ws.scope === 'folder' && ws.target_id > 0) {
              const found = folders.find((f) => f.id === ws.target_id)
              if (found) targetScope = { scope: 'folder', targetId: found.id, label: found.name }
            } else if (ws.scope === 'tag' && ws.target_id > 0) {
              const found = tags.find((t) => t.id === ws.target_id)
              if (found) targetScope = { scope: 'tag', targetId: found.id, label: found.name }
            }
            if (ws.entry_id > 0) {
              restoreEntryId = ws.entry_id
            }
          }
        } else {
          targetScope = parseStartPage(sp)
        }
      }

      if (targetScope) {
        let nextLabel = targetScope.label
        if (targetScope.scope === 'feed') {
          const found = feeds.find((f) => f.id === targetScope!.targetId)
          if (found) nextLabel = found.title
        } else if (targetScope.scope === 'folder') {
          const found = folders.find((f) => f.id === targetScope!.targetId)
          if (found) nextLabel = found.name
        } else if (targetScope.scope === 'tag') {
          const found = tags.find((t) => t.id === targetScope!.targetId)
          if (found) nextLabel = found.name
        }
        if (
          scopeRef.current.scope !== targetScope.scope ||
          scopeRef.current.targetId !== targetScope.targetId ||
          scopeRef.current.label !== nextLabel
        ) {
          setScope({ ...targetScope, label: nextLabel })
        }
      }

      const effectiveEntryId = parsed.entryId ?? restoreEntryId
      if (isInitial) {
        const finalScope = targetScope ?? scopeRef.current
        lastSavedWorkspaceKeyRef.current = JSON.stringify({
          scope: finalScope.scope,
          target_id: finalScope.targetId,
          entry_id: effectiveEntryId ?? 0,
        })
      }

      if (effectiveEntryId) {
        if (selectedEntryIdRef.current === effectiveEntryId && selectedEntryRef.current) {
          setActivePane('article')
        } else {
          const existing = entriesRef.current.find((e) => e.id === effectiveEntryId)
          if (existing) {
            openEntryWithDefaultMode(existing)
          } else {
            try {
              const fetched = await fetchEntryDetailDeduped(effectiveEntryId)
              if (!userRef.current || reqSeq !== routeReqSeqRef.current) return
              skipHistoryPushRef.current = true
              openEntryWithDefaultMode(fetched)
            } catch {
              if (!userRef.current || reqSeq !== routeReqSeqRef.current) return
              entryDetailReqSeqRef.current += 1
              setLoadingEntryDetail(false)
              setSelectedEntry(null)
              setActivePane('list')
            }
          }
        }
      } else if (parsed.entryPublicId) {
        const existing = entriesRef.current.find((e) => e.public_id === parsed.entryPublicId)
        if (existing) {
          if (selectedEntryIdRef.current === existing.id && selectedEntryRef.current) {
            setActivePane('article')
          } else {
            openEntryWithDefaultMode(existing)
          }
        } else {
          try {
            const fetched = await api.getEntry(parsed.entryPublicId)
            if (!userRef.current || reqSeq !== routeReqSeqRef.current) return
            skipHistoryPushRef.current = true
            openEntryWithDefaultMode(fetched)
          } catch {
            if (!userRef.current || reqSeq !== routeReqSeqRef.current) return
            entryDetailReqSeqRef.current += 1
            setLoadingEntryDetail(false)
            setSelectedEntry(null)
            setActivePane('list')
          }
        }
      } else {
        entryDetailReqSeqRef.current += 1
        setLoadingEntryDetail(false)
        setSelectedEntry(null)
        if (parsed.pageMode === 'reader') {
          setActivePane('list')
        }
      }

      if (isInitial && userRef.current && reqSeq === routeReqSeqRef.current) {
        urlHydratedRef.current = true
      }
    },
    [feeds, folders, tags, settings.start_page, settings.last_workspace_state, openEntryWithDefaultMode, fetchEntryDetailDeduped],
  )

  useEffect(() => {
    if (!user || !metadataReady) return
    if (!urlHydratedRef.current) {
      void applyRouteFromLocation(true)
    }
  }, [user, metadataReady, applyRouteFromLocation])

  // Check for cross-device handoff prompt once initial metadata is loaded.
  useEffect(() => {
    if (!user || !metadataReady) return
    maybeOfferRemoteHandoff(settings.last_workspace_state)
  }, [user, metadataReady, settings.last_workspace_state, maybeOfferRemoteHandoff])

  // Listen for desktop feedweir:// deep link launches (cold start & runtime events).
  useEffect(() => {
    if (!desktopMode) return
    let active = true
    const handleRaw = (raw: string | null) => {
      if (!raw || !active) return
      if (!userRef.current || !metadataReady) {
        pendingDeepLinkRef.current = raw
        return
      }
      const parsed = parseLocatorURL(raw)
      if (parsed) {
        void resolveLocatorRef.current(parsed)
      }
    }
    let queuedJustHandled: string | null = null
    if (user && metadataReady && pendingDeepLinkRef.current) {
      queuedJustHandled = pendingDeepLinkRef.current
      pendingDeepLinkRef.current = null
      handleRaw(queuedJustHandled)
    }
    void takePendingDesktopDeepLink().then((raw) => {
      if (raw && raw === queuedJustHandled) return
      handleRaw(raw)
    })
    const onDeepLink = (ev: Event) => {
      const detail = (ev as CustomEvent<unknown>).detail
      if (typeof detail === 'string') {
        handleRaw(detail)
        if (userRef.current && metadataReady) {
          // Consume the queued Rust slot so reload or account switch does not replay it.
          void takePendingDesktopDeepLink()
        }
      }
    }
    window.addEventListener('feedweir-deep-link', onDeepLink)
    return () => {
      active = false
      window.removeEventListener('feedweir-deep-link', onDeepLink)
    }
  }, [desktopMode, user, metadataReady])

  useEffect(() => {
    if (!user) return
    const onPopState = () => {
      void applyRouteFromLocation(false)
    }
    window.addEventListener('popstate', onPopState)
    return () => window.removeEventListener('popstate', onPopState)
  }, [user, applyRouteFromLocation])

  // Resolve deep-linked scope display label once metadata loads
  useEffect(() => {
    if (!user || scope.targetId <= 0) return
    if (scope.scope === 'feed') {
      const f = feeds.find((item) => item.id === scope.targetId)
      if (f && scope.label !== f.title) {
        setScope((prev) => (prev.scope === 'feed' && prev.targetId === f.id ? { ...prev, label: f.title } : prev))
      }
    } else if (scope.scope === 'folder') {
      const f = folders.find((item) => item.id === scope.targetId)
      if (f && scope.label !== f.name) {
        setScope((prev) => (prev.scope === 'folder' && prev.targetId === f.id ? { ...prev, label: f.name } : prev))
      }
    } else if (scope.scope === 'tag') {
      const t = tags.find((item) => item.id === scope.targetId)
      if (t && scope.label !== t.name) {
        setScope((prev) => (prev.scope === 'tag' && prev.targetId === t.id ? { ...prev, label: t.name } : prev))
      }
    }
  }, [user, scope.scope, scope.targetId, scope.label, feeds, folders, tags])

  // Sync reader/settings state to browser address bar & document title
  useEffect(() => {
    if (!user || !urlHydratedRef.current) return
    if (pageMode === 'settings') {
      document.title = '设置 - 讯堰 FeedWeir'
    } else if (selectedEntry) {
      document.title = `${selectedEntry.title} - 讯堰 FeedWeir`
    } else if (scope.label) {
      document.title = `${scope.label} - 讯堰 FeedWeir`
    } else {
      document.title = '讯堰 FeedWeir'
    }

    const nextURL = buildAppURL(pageMode, scope, selectedEntry, feeds)
    const curURL = `${window.location.pathname}${window.location.search}${window.location.hash}`
    if (skipHistoryPushRef.current) {
      skipHistoryPushRef.current = false
      if (nextURL !== curURL) {
        window.history.replaceState(null, '', nextURL)
      }
      return
    }
    if (nextURL !== curURL) {
      const [nextBeforeHash] = nextURL.split('#')
      const [nextPath, nextQuery = ''] = nextBeforeHash.split('?')
      const nextSearch = nextQuery ? `?${nextQuery}` : ''
      const isEntryPath = (p: string) => /^\/(?:post\/(?:p[0-9A-Za-z]{10}|\d+)|entries\/\d+)$/.test(p)
      if (nextPath === window.location.pathname && nextSearch === window.location.search) {
        window.history.replaceState(null, '', nextURL)
      } else if (isEntryPath(window.location.pathname) && isEntryPath(nextPath)) {
        window.history.replaceState({ kind: 'entry' }, '', nextURL)
      } else {
        window.history.pushState({ kind: isEntryPath(nextPath) ? 'entry' : pageMode }, '', nextURL)
      }
    }
  }, [user, pageMode, scope, selectedEntry, feeds])

  const selectAndOpenEntry = useCallback(
    async (entry: Entry) => {
      const wasUnread = !entry.is_read
      const nextEntry = wasUnread ? { ...entry, is_read: true } : entry
      if (wasUnread) {
        const cached = entryDetailCacheRef.current.get(entry.id)
        if (cached) {
          entryDetailCacheRef.current.set(entry.id, { ...cached, is_read: true })
        }
        entriesRef.current = entriesRef.current.map((e) => (e.id === entry.id ? { ...e, is_read: true } : e))
        setEntries((prev) => prev.map((e) => (e.id === entry.id ? { ...e, is_read: true } : e)))
        const entryFeedMeta = feedsRef.current.find((f) => f.id === entry.feed_id)
        if (!entry.is_archived) {
          if (!entryFeedMeta?.is_archived) {
            setTotalUnread((c) => Math.max(0, c - 1))
            if (entryFeedMeta?.is_pinned) {
              setPinnedUnread((c) => Math.max(0, c - 1))
            }
          }
          setFeeds((prev) =>
            prev.map((f) => (f.id === entry.feed_id ? { ...f, unread_count: Math.max(0, f.unread_count - 1) } : f)),
          )
        }
        const inCurrentList = entriesRef.current.some((e) => e.id === entry.id)
        const useGlobalListSearchNow = Boolean(debouncedQueryRef.current.trim() !== '' && searchScopeRef.current === 'all')
        const effectiveOnlyUnreadNow =
          onlyUnreadRef.current && shouldApplyOnlyUnread(scopeRef.current.scope, feedArchivedOnlyRef.current, useGlobalListSearchNow)
        if (effectiveOnlyUnreadNow && !isSemanticSearchActiveRef.current && inCurrentList) {
          setTotalEntries((c) => Math.max(0, c - 1))
        }
      }
      const prevSelectedId = selectedEntryIdRef.current
      setFocusAnnotation(null)
      openEntryWithDefaultMode(nextEntry)
      const alreadyTrackedOpen = openedEntryIdsRef.current.has(entry.id)
      if (wasUnread) {
        addBoundedSetItem(openedEntryIdsRef.current, entry.id)
        const epoch = sessionEpochRef.current
        try {
          await api.updateEntry(entry.id, { is_read: true, opened: true })
        } catch (err) {
          openedEntryIdsRef.current.delete(entry.id)
          if (sessionEpochRef.current !== epoch) return
          const cached = entryDetailCacheRef.current.get(entry.id)
          if (cached) {
            entryDetailCacheRef.current.set(entry.id, { ...cached, is_read: false })
          }
          entriesRef.current = entriesRef.current.map((e) => (e.id === entry.id ? { ...e, is_read: false } : e))
          setEntries((prev) => prev.map((e) => (e.id === entry.id ? { ...e, is_read: false } : e)))
          setSelectedEntry((prev) => (prev && prev.id === entry.id ? { ...prev, is_read: false } : prev))
          const rollbackFeedMeta = feedsRef.current.find((f) => f.id === entry.feed_id)
          if (!entry.is_archived) {
            if (!rollbackFeedMeta?.is_archived) {
              setTotalUnread((c) => c + 1)
              if (rollbackFeedMeta?.is_pinned) {
                setPinnedUnread((c) => c + 1)
              }
            }
            setFeeds((prev) =>
              prev.map((f) => (f.id === entry.feed_id ? { ...f, unread_count: f.unread_count + 1 } : f)),
            )
          }
          const useGlobalListSearchRollback = Boolean(debouncedQueryRef.current.trim() !== '' && searchScopeRef.current === 'all')
          if (
            onlyUnreadRef.current &&
            shouldApplyOnlyUnread(scopeRef.current.scope, feedArchivedOnlyRef.current, useGlobalListSearchRollback) &&
            !isSemanticSearchActiveRef.current
          ) {
            setTotalEntries((c) => c + 1)
          }
          notifyError(err)
          void loadMetadata()
        }
      } else if (!alreadyTrackedOpen || prevSelectedId !== entry.id) {
        addBoundedSetItem(openedEntryIdsRef.current, entry.id)
        void api.updateEntry(entry.id, { opened: true }).catch((err) => {
          openedEntryIdsRef.current.delete(entry.id)
          clientLog.warn('entry', `record opened_at failed for entry ${entry.id}: ${(err as Error)?.message || String(err)}`)
        })
      }
    },
    [openEntryWithDefaultMode, notifyError, loadMetadata],
  )
  selectAndOpenEntryRef.current = selectAndOpenEntry

  const handleToggleRead = useCallback(
    async (entry: Entry) => {
      const epoch = sessionEpochRef.current
      const syncAtStart = syncEpochRef.current
      const prevRead = entry.is_read
      const nextRead = !prevRead
      if (!nextRead) {
        scrollMarkQueueRef.current.delete(entry.id)
      }
      readMutationGenRef.current += 1
      try {
        const updated = await api.updateEntry(entry.id, { is_read: nextRead })
        if (sessionEpochRef.current !== epoch) return
        listLoadedAtRef.current = maxISOTimestamp([listLoadedAtRef.current, new Date().toISOString()])
        if (entryDetailCacheRef.current.has(updated.id) || selectedEntryIdRef.current === updated.id) {
          putEntryDetailCache(updated)
        }
        const stripped = stripEntryContent(updated)
        entriesRef.current = entriesRef.current.map((e) => (e.id === entry.id ? { ...stripped, score: e.score, match_snippet: e.match_snippet } : e))
        setEntries((prev) => prev.map((e) => (e.id === entry.id ? { ...stripped, score: e.score, match_snippet: e.match_snippet } : e)))
        if (selectedEntryIdRef.current === entry.id) {
          if (updated.content_html || updated.fulltext_html) {
            entryDetailReqSeqRef.current += 1
            setLoadingEntryDetail(false)
          }
          setSelectedEntry((prev) => (prev?.id === entry.id ? updated : prev))
        }
        if (syncEpochRef.current === syncAtStart && updated.is_read !== prevRead) {
          const delta = updated.is_read ? -1 : 1
          const entryFeedMeta = feedsRef.current.find((f) => f.id === entry.feed_id)
          if (!updated.is_archived) {
            if (!entryFeedMeta?.is_archived) {
              setTotalUnread((c) => Math.max(0, c + delta))
              if (entryFeedMeta?.is_pinned) {
                setPinnedUnread((c) => Math.max(0, c + delta))
              }
            }
            setFeeds((prev) =>
              prev.map((f) => (f.id === entry.feed_id ? { ...f, unread_count: Math.max(0, f.unread_count + delta) } : f)),
            )
          }
          const useGlobalListSearchToggle = Boolean(debouncedQueryRef.current.trim() !== '' && searchScopeRef.current === 'all')
          if (
            onlyUnreadRef.current &&
            shouldApplyOnlyUnread(scopeRef.current.scope, feedArchivedOnlyRef.current, useGlobalListSearchToggle) &&
            !isSemanticSearchActiveRef.current
          ) {
            setTotalEntries((c) => Math.max(0, c + delta))
          }
        }
      } catch (err) {
        if (sessionEpochRef.current === epoch) notifyError(err)
      }
    },
    [notifyError, putEntryDetailCache],
  )

  const handleToggleReadLater = useCallback(
    async (entry: Entry) => {
      const epoch = sessionEpochRef.current
      const syncAtStart = syncEpochRef.current
      const prevReadLater = entry.is_read_later
      try {
        const updated = await api.updateEntry(entry.id, { is_read_later: !prevReadLater })
        if (sessionEpochRef.current !== epoch) return
        if (entryDetailCacheRef.current.has(updated.id) || selectedEntryIdRef.current === updated.id) {
          putEntryDetailCache(updated)
        }
        const stripped = stripEntryContent(updated)
        entriesRef.current = entriesRef.current.map((e) => (e.id === entry.id ? { ...stripped, score: e.score, match_snippet: e.match_snippet } : e))
        setEntries((prev) => prev.map((e) => (e.id === entry.id ? { ...stripped, score: e.score, match_snippet: e.match_snippet } : e)))
        if (selectedEntryIdRef.current === entry.id) {
          if (updated.content_html || updated.fulltext_html) {
            entryDetailReqSeqRef.current += 1
            setLoadingEntryDetail(false)
          }
          setSelectedEntry((prev) => (prev?.id === entry.id ? updated : prev))
        }
        if (syncEpochRef.current === syncAtStart && updated.is_read_later !== prevReadLater) {
          const delta = updated.is_read_later ? 1 : -1
          setReadLaterCount((c) => Math.max(0, c + delta))
        }
      } catch (err) {
        if (sessionEpochRef.current === epoch) notifyError(err)
      }
    },
    [notifyError, putEntryDetailCache],
  )

  const handleToggleArchiveEntry = useCallback(
    async (entry: Entry) => {
      const epoch = sessionEpochRef.current
      const nextArchived = !entry.is_archived
      try {
        const updated = await api.updateEntry(entry.id, { is_archived: nextArchived })
        if (sessionEpochRef.current !== epoch) return
        if (entryDetailCacheRef.current.has(updated.id) || selectedEntryIdRef.current === updated.id) {
          putEntryDetailCache(updated)
        }
        if (selectedEntryIdRef.current === updated.id) {
          setSelectedEntry((prev) => (prev?.id === updated.id ? mergeEntryStateWithDetail(prev, updated) : prev))
        }
        await Promise.all([loadEntries(0, false), loadMetadata()])
        notifyInfo(nextArchived ? '已折叠此文章（可在该订阅「已折叠」找回）' : '已取消折叠，恢复到活跃列表')
      } catch (err) {
        if (sessionEpochRef.current === epoch) notifyError(err)
      }
    },
    [loadEntries, loadMetadata, notifyError, notifyInfo, putEntryDetailCache],
  )

  const handleArchiveMedia = useCallback(
    async (entry: Entry) => {
      const epoch = sessionEpochRef.current
      const unpin = Boolean(entry.is_media_pinned)
      setArchivingMedia(true)
      try {
        const res = unpin ? await api.unarchiveMedia(entry.id) : await api.archiveMedia(entry.id)
        if (sessionEpochRef.current !== epoch) return
        if (entryDetailCacheRef.current.has(res.entry.id) || selectedEntryIdRef.current === res.entry.id) {
          putEntryDetailCache(res.entry)
        }
        setEntries((prev) => prev.map((e) => (e.id === entry.id ? { ...stripEntryContent(res.entry), score: e.score, match_snippet: e.match_snippet } : e)))
        if (selectedEntryIdRef.current === entry.id) {
          entryDetailReqSeqRef.current += 1
          setLoadingEntryDetail(false)
          setSelectedEntry(res.entry)
        }
        notifyInfo(unpin ? '已取消永久珍藏' : '已设为永久珍藏（免自动清理 · 本地存图）')
      } catch (err) {
        if (sessionEpochRef.current === epoch) {
          notifyError(err)
        }
      } finally {
        if (sessionEpochRef.current === epoch) {
          setArchivingMedia(false)
        }
      }
    },
    [notifyError, notifyInfo, putEntryDetailCache],
  )

  const handleToggleEntryTag = useCallback(
    async (target: Entry, tagId: number, attached: boolean) => {
      const targetEntryId = target.id
      const epoch = sessionEpochRef.current
      const syncAtStart = syncEpochRef.current
      try {
        const updated = attached
          ? await api.detachTag(targetEntryId, tagId)
          : await api.attachTag(targetEntryId, tagId)
        if (sessionEpochRef.current !== epoch) return
        if (entryDetailCacheRef.current.has(updated.id) || selectedEntryIdRef.current === updated.id) {
          putEntryDetailCache(updated)
        }
        if (selectedEntryIdRef.current === targetEntryId) {
          if (updated.content_html || updated.fulltext_html) {
            entryDetailReqSeqRef.current += 1
            setLoadingEntryDetail(false)
          }
          setSelectedEntry((prev) => (prev?.id === targetEntryId ? updated : prev))
        }
        const stripped = stripEntryContent(updated)
        entriesRef.current = entriesRef.current.map((e) => (e.id === updated.id ? { ...stripped, score: e.score, match_snippet: e.match_snippet } : e))
        setEntries((prev) => prev.map((e) => (e.id === updated.id ? { ...stripped, score: e.score, match_snippet: e.match_snippet } : e)))
        if (syncEpochRef.current === syncAtStart) {
          const tagDelta = attached ? -1 : 1
          setTags((prev) =>
            prev.map((t) => (t.id === tagId ? { ...t, count: Math.max(0, t.count + tagDelta) } : t)),
          )
        }
      } catch (err) {
        if (sessionEpochRef.current === epoch) {
          notifyError(err)
        }
      }
    },
    [notifyError, putEntryDetailCache],
  )

  const handleToggleTag = useCallback(
    async (tagId: number, attached: boolean) => {
      const target = selectedEntryRef.current
      if (!target) return
      await handleToggleEntryTag(target, tagId, attached)
    },
    [handleToggleEntryTag],
  )

  const handleUpdateViewConfig = useCallback(
    async (next: ViewConfig, customForFeed: boolean) => {
      const globalKey = deviceKey === 'mobile' ? 'view_mobile_global' : 'view_desktop_global'
      const overrideKey = `${deviceKey}:${scope.targetId}`

      const patch: SettingsMap = {}
      if (scope.scope === 'feed' && scope.targetId > 0 && customForFeed) {
        patch.view_feed_overrides_patch = JSON.stringify({ [overrideKey]: next })
      } else {
        patch[globalKey] = JSON.stringify(next)
      }

      try {
        await handleCommitSettings(patch)
      } catch (err) {
        notifyError(err)
      }
    },
    [deviceKey, scope.scope, scope.targetId, handleCommitSettings, notifyError],
  )

  const handleResetFeedOverride = useCallback(async () => {
    if (scope.scope !== 'feed' || scope.targetId <= 0) return
    const overrides = parseJSONSafe<Record<string, Partial<ViewConfig>>>(settings.view_feed_overrides, {})
    const overrideKey = `${deviceKey}:${scope.targetId}`
    if (!overrides[overrideKey]) return
    try {
      await handleCommitSettings({ view_feed_overrides_patch: JSON.stringify({ [overrideKey]: null }) })
    } catch (err) {
      notifyError(err)
    }
  }, [scope.scope, scope.targetId, deviceKey, settings.view_feed_overrides, handleCommitSettings, notifyError])

  const advanceListLoadedAt = useCallback((serverTime?: string) => {
    listLoadedAtRef.current = maxISOTimestamp([
      listLoadedAtRef.current,
      new Date().toISOString(),
      serverTime,
    ])
  }, [])

  const consumeMarkReadResult = useCallback(
    (
      res: {
        ok: boolean
        marked_count?: number
        undoable?: boolean
        marked_entry_ids?: number[]
        server_time?: string
      },
      kind: 'older' | 'above' | 'all' | 'batch',
    ) => {
      advanceListLoadedAt(res.server_time)
      if (typeof res.marked_count !== 'number') {
        notifyInfo('已标记为已读')
        return
      }
      if (res.marked_count === 0) {
        if (kind === 'older') {
          notifyInfo('该时间段内没有符合条件的未读文章')
        } else if (kind === 'above') {
          notifyInfo('上方没有未读文章')
        } else {
          notifyInfo('当前范围没有符合条件的未读文章')
        }
        return
      }
      if (
        res.undoable &&
        Array.isArray(res.marked_entry_ids) &&
        res.marked_entry_ids.length > 0 &&
        serverCapabilitiesRef.current.mark_unread
      ) {
        openUndoToast(res.marked_entry_ids, `已将 ${res.marked_count} 篇标为已读`)
        return
      }
      if (res.marked_count > 2000) {
        notifyInfo(`已将 ${res.marked_count} 篇标为已读（超过 2000 篇不支持撤销）`)
        return
      }
      notifyInfo(`已将 ${res.marked_count} 篇标为已读`)
    },
    [advanceListLoadedAt, notifyInfo, openUndoToast],
  )

  const handleUndoMarkRead = useCallback(async () => {
    const snap = undoToast
    if (!snap || snap.undoing || snap.entryIds.length === 0) return
    const epoch = sessionEpochRef.current
    clearUndoToastTimer()
    undoToastPausedRef.current = false
    setUndoToast((cur) => (cur && cur.token === snap.token ? { ...cur, undoing: true, error: undefined } : cur))
    for (const id of snap.entryIds) {
      scrollMarkQueueRef.current.delete(id)
    }
    readMutationGenRef.current += 1
    try {
      const res = await api.markUnread({ entry_ids: snap.entryIds })
      if (sessionEpochRef.current !== epoch) return
      advanceListLoadedAt(res.server_time)
      clearEntryDetailCache()
      const restoredIdSet = new Set(snap.entryIds)
      const curSelected = selectedEntryRef.current
      if (curSelected && restoredIdSet.has(curSelected.id)) {
        setSelectedEntry((prev) => (prev && restoredIdSet.has(prev.id) ? { ...prev, is_read: false } : prev))
        void fetchEntryDetailDeduped(curSelected.id)
          .then((fresh) => {
            if (sessionEpochRef.current === epoch && selectedEntryIdRef.current === fresh.id) {
              setSelectedEntry(fresh)
            }
          })
          .catch(() => {})
      }
      await Promise.all([loadEntries(0, false), loadMetadata()])
      if (sessionEpochRef.current !== epoch) return
      dismissUndoToast()
      if (res.restored_count === 0) {
        notifyInfo('文章状态已变更，无可恢复条目')
      } else if (res.restored_count < snap.expectedCount) {
        notifyInfo(`已恢复 ${res.restored_count} 篇（其余 ${snap.expectedCount - res.restored_count} 篇状态已变更或已清理）`)
      } else {
        notifyInfo(`已恢复 ${res.restored_count} 篇为未读`)
      }
    } catch (err) {
      if (sessionEpochRef.current !== epoch) return
      const msg = err instanceof Error ? err.message : String(err)
      setUndoToast((cur) => (cur && cur.token === snap.token ? { ...cur, undoing: false, error: msg } : cur))
    }
  }, [
    undoToast,
    clearUndoToastTimer,
    advanceListLoadedAt,
    clearEntryDetailCache,
    fetchEntryDetailDeduped,
    loadEntries,
    loadMetadata,
    dismissUndoToast,
    notifyInfo,
  ])

  const handleMarkAboveRead = useCallback(async (anchorEntryId?: number) => {
    const useGlobalSearch = Boolean(debouncedQueryRef.current.trim() !== '' && searchScopeRef.current === 'all')
    if (scopeRef.current.scope === 'feed' && feedArchivedOnlyRef.current && !useGlobalSearch) {
      notifyInfo('已折叠列表不支持「标记以上为已读」，可使用批量选择处理')
      return
    }
    if (markReadInFlightRef.current) return
    const epoch = sessionEpochRef.current
    markReadInFlightRef.current = true
    setMarkReadInFlight(true)
    try {
      await flushScrollMarkQueueRef.current()
      if (sessionEpochRef.current !== epoch) return
      const curEntries = entriesRef.current
      if (curEntries.length === 0) return
      const curSelectedId = anchorEntryId ?? selectedEntryIdRef.current
      const idx = curSelectedId ? curEntries.findIndex((e) => e.id === curSelectedId) : -1
      if (idx < 0) {
        notifyInfo('请先选中一篇文章')
        return
      }
      const ids = curEntries.slice(0, idx + 1).filter((e) => !e.is_read).map((e) => e.id)
      if (ids.length === 0) {
        notifyInfo('上方没有未读文章')
        return
      }
      readMutationGenRef.current += 1
      const idSet = new Set(ids)
      const res = await api.markRead({ entry_ids: ids })
      if (sessionEpochRef.current !== epoch) return
      for (const id of ids) {
        const cached = entryDetailCacheRef.current.get(id)
        if (cached) entryDetailCacheRef.current.set(id, { ...cached, is_read: true })
      }
      setSelectedEntry((prev) => (prev && idSet.has(prev.id) ? { ...prev, is_read: true } : prev))
      await Promise.all([loadEntries(0, false), loadMetadata()])
      if (sessionEpochRef.current !== epoch) return
      consumeMarkReadResult(res, 'above')
    } catch (err) {
      if (sessionEpochRef.current === epoch) notifyError(err)
    } finally {
      markReadInFlightRef.current = false
      setMarkReadInFlight(false)
    }
  }, [loadEntries, loadMetadata, notifyInfo, notifyError, consumeMarkReadResult])

  const executeMarkAllRead = useCallback(
    async (targetScope: ScopeState, opts?: { query?: string; before?: string; since?: string }) => {
      if (markReadInFlightRef.current) return
      const epoch = sessionEpochRef.current
      markReadInFlightRef.current = true
      setMarkReadInFlight(true)
      try {
        await flushScrollMarkQueueRef.current()
        if (sessionEpochRef.current !== epoch) return
        let sinceISO = opts?.since
        if (!sinceISO && targetScope.scope === 'today') {
          const startOfDay = new Date()
          startOfDay.setHours(0, 0, 0, 0)
          sinceISO = startOfDay.toISOString()
        }
        readMutationGenRef.current += 1
        const res = await api.markRead({
          scope: targetScope.scope,
          target_id: targetScope.targetId,
          q: opts?.query || undefined,
          before: opts?.before || undefined,
          since: sinceISO,
        })
        if (sessionEpochRef.current !== epoch) return
        clearEntryDetailCache()
        const curSelected = selectedEntryRef.current
        if (curSelected && !curSelected.is_read) {
          void fetchEntryDetailDeduped(curSelected.id)
            .then((fresh) => {
              if (sessionEpochRef.current === epoch && selectedEntryIdRef.current === fresh.id) {
                setSelectedEntry(fresh)
              }
            })
            .catch(() => {})
        }
        await Promise.all([loadEntries(0, false), loadMetadata()])
        if (sessionEpochRef.current !== epoch) return
        consumeMarkReadResult(res, 'all')
      } catch (err) {
        if (sessionEpochRef.current === epoch) notifyError(err)
        throw err
      } finally {
        markReadInFlightRef.current = false
        setMarkReadInFlight(false)
      }
    },
    [loadEntries, loadMetadata, notifyError, fetchEntryDetailDeduped, clearEntryDetailCache, consumeMarkReadResult],
  )

  const handleMarkScopeRead = useCallback(
    (targetScope: ScopeState, opts?: { query?: string; before?: string }) => {
      // Reuse listLoadedAtRef only when the target matches the currently open scope and targetId.
      const matchesCurrentOpen =
        targetScope.scope === scopeRef.current.scope && targetScope.targetId === scopeRef.current.targetId
      const effectiveOpts =
        opts?.before !== undefined || !matchesCurrentOpen
          ? opts
          : { ...opts, before: listLoadedAtRef.current }
      const desc = opts?.query
        ? `确定将「${targetScope.label}」中匹配「${opts.query}」的未读文章标为已读吗？单次不超过 2000 篇可在完成后 8 秒内撤销。`
        : `确定将「${targetScope.label}」中的未读文章标为已读吗？单次不超过 2000 篇可在完成后 8 秒内撤销。`
      setActionDialog({
        kind: 'confirm',
        title: '全部标记为已读',
        description: desc,
        confirmLabel: '全部标已读',
        danger: true,
        onConfirm: () => executeMarkAllRead(targetScope, effectiveOpts),
      })
    },
    [executeMarkAllRead],
  )

  const handleMarkAllRead = useCallback(() => {
    const activeQuery = debouncedQueryRef.current.trim()
    const useGlobalSearch = Boolean(activeQuery !== '' && searchScopeRef.current === 'all')
    if (scopeRef.current.scope === 'feed' && feedArchivedOnlyRef.current && !useGlobalSearch) {
      notifyInfo('已折叠列表不支持「全部标记为已读」，可使用批量选择处理')
      return
    }
    if (isSemanticSearchActiveRef.current) {
      notifyInfo('语义搜索结果暂不支持「全部标记为已读」，请使用批量选择处理')
      return
    }
    const before = listLoadedAtRef.current
    if (useGlobalSearch) {
      handleMarkScopeRead(
        { scope: 'all', targetId: 0, label: '全部订阅源' },
        { query: activeQuery, before },
      )
      return
    }
    handleMarkScopeRead(scopeRef.current, {
      query: activeQuery || undefined,
      before,
    })
  }, [handleMarkScopeRead, notifyInfo])

  const handleRefreshAll = useCallback(async () => {
    const epoch = sessionEpochRef.current
    try {
      const res = await api.refreshAllFeeds()
      if (sessionEpochRef.current !== epoch) return
      if (res.already_running || res.queued > 0) {
        startRefreshStatusPolling()
      } else {
        showRefreshSummary('暂无可刷新的订阅源')
      }
    } catch (err) {
      if (sessionEpochRef.current === epoch) {
        notifyError(err)
      }
    }
  }, [startRefreshStatusPolling, showRefreshSummary, notifyError])

  const handleRefresh = useCallback(async () => {
    const epoch = sessionEpochRef.current
    if (scope.scope === 'feed' && scope.targetId > 0) {
      setSingleRefreshTarget('list')
      try {
        const res = await api.refreshFeed(scope.targetId)
        if (sessionEpochRef.current !== epoch) return
        showRefreshSummary(res.inserted > 0 ? `已更新 ${res.inserted} 篇` : '已是最新', 'list')
        if (res.inserted > 0) {
          await Promise.all([loadEntries(0, false, { silent: true }), loadMetadata()])
        } else {
          await loadMetadata()
        }
      } catch (err) {
        if (sessionEpochRef.current === epoch) {
          notifyError(err)
          void pollSyncChanges(true)
        }
      } finally {
        if (sessionEpochRef.current === epoch) {
          setSingleRefreshTarget((cur) => (cur === 'list' ? null : cur))
        }
      }
    } else {
      await handleRefreshAll()
    }
  }, [scope, handleRefreshAll, loadEntries, loadMetadata, pollSyncChanges, showRefreshSummary, notifyError])

  const selectedIndex = useMemo(
    () => (selectedEntry ? entries.findIndex((e) => e.id === selectedEntry.id) : -1),
    [entries, selectedEntry],
  )

  const stepEntry = useCallback(
    (delta: number) => {
      if (scopeRef.current.scope === 'annotations' || entries.length === 0) return
      const nextIdx =
        selectedIndex < 0
          ? delta > 0
            ? 0
            : entries.length - 1
          : Math.max(0, Math.min(entries.length - 1, selectedIndex + delta))
      void selectAndOpenEntry(entries[nextIdx])
    },
    [entries, selectedIndex, selectAndOpenEntry],
  )

  const handleChangeFontSize = useCallback(
    async (delta: number) => {
      const current = Number(settings.font_size || 17)
      const next = Math.max(13, Math.min(28, current + delta))
      try {
        await handleCommitSettings({ font_size: String(next) })
      } catch (err) {
        notifyError(err)
      }
    },
    [settings.font_size, handleCommitSettings, notifyError],
  )

  // Global Keyboard Shortcuts (including H / L / ArrowLeft / ArrowRight)
  useEffect(() => {
    if (
      !user ||
      pageMode !== 'reader' ||
      feedbackOpen ||
      globalSearch.open ||
      Boolean(shareHandoffModal) ||
      Boolean(locateFallback) ||
      Boolean(unsubscribingFeed) ||
      Boolean(editingFeed) ||
      Boolean(archiveRulesFeed) ||
      feedHealthOpen ||
      ingestRulesOpen ||
      shortcutsOpen ||
      addFeedOpen ||
      readerOverlayOpen ||
      Boolean(actionDialog)
    ) {
      return
    }
    const onKeyDown = (e: KeyboardEvent) => {
      if (isIMEComposing(e)) return
      const target = e.target as HTMLElement | null
      const tag = target?.tagName
      const isEditable =
        tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || Boolean(target?.isContentEditable)
      const isInteractiveTarget = Boolean(
        target?.closest('button, a, [role="button"], [role="menuitem"], summary'),
      )

      if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey) {
        const lowerMeta = e.key.toLowerCase()
        if (e.key === ',') {
          e.preventDefault()
          setSettingsInitialSection('safety')
          setPageMode('settings')
          return
        }
        if (lowerMeta === 'k') {
          e.preventDefault()
          handleOpenGlobalSearch()
          return
        }
        if (desktopMode && lowerMeta === 'r') {
          e.preventDefault()
          void handleRefresh()
          return
        }
      }

      if (isEditable) {
        return
      }
      if (e.metaKey || e.ctrlKey || e.altKey) return

      if (e.key === '?' || (e.shiftKey && e.key === '/')) {
        e.preventDefault()
        setShortcutsOpen((v) => !v)
        return
      }
      if (e.key === '/') {
        e.preventDefault()
        handleOpenCurrentSearch()
        return
      }
      if (e.key === 'Escape') {
        if (fullscreen) {
          e.preventDefault()
          setFullscreen(false)
        }
        return
      }

      const key = e.key.toLowerCase()
      const inAnnotations = scopeRef.current.scope === 'annotations'
      if (key === 'h' || e.key === 'ArrowLeft') {
        e.preventDefault()
        if (fullscreen) {
          setFullscreen(false)
          return
        }
        if (activePane === 'article') {
          setActivePane('list')
        } else {
          if (!isMobile && sidebarCollapsed) setSidebarCollapsed(false)
          setActivePane('sidebar')
        }
      } else if (key === 'l' || e.key === 'ArrowRight') {
        e.preventDefault()
        if (activePane === 'sidebar') {
          setActivePane('list')
        } else if (activePane === 'list') {
          if (inAnnotations) {
            if (selectedEntry) setActivePane('article')
          } else if (!selectedEntry && entries.length > 0) {
            void selectAndOpenEntry(entries[0])
          } else {
            setActivePane('article')
          }
        }
      } else if (key === 'j' || key === 'n') {
        e.preventDefault()
        stepEntry(1)
      } else if (key === 'k' || key === 'p') {
        e.preventDefault()
        stepEntry(-1)
      } else if (key === 'o' || (e.key === 'Enter' && !isInteractiveTarget)) {
        if (inAnnotations) return
        if (!selectedEntry && entries.length > 0) {
          e.preventDefault()
          void selectAndOpenEntry(entries[0])
        } else if (selectedEntry) {
          e.preventDefault()
          setActivePane('article')
        }
      } else if (key === 'a' && !e.shiftKey) {
        e.preventDefault()
        setAddFeedInitialTab('feed')
        setAddFeedOpen(true)
      } else if (key === 'r' && !e.shiftKey) {
        e.preventDefault()
        void handleRefresh()
      } else if (key === 'b' && !e.shiftKey) {
        if (inAnnotations) return
        e.preventDefault()
        if (!shouldApplyOnlyUnread(scopeRef.current.scope, feedArchivedOnlyRef.current, false)) {
          notifyInfo('当前视图默认显示全部文章，「只显示未读」不生效')
          return
        }
        void handleUpdateViewConfig({ ...viewConfig, only_unread: !viewConfig.only_unread }, isCustomFeed)
      } else if (key === 'm') {
        if (inAnnotations) return
        e.preventDefault()
        if (e.shiftKey) {
          void handleMarkAllRead()
        } else {
          void handleMarkAboveRead()
        }
      } else if (e.key === ',') {
        if (selectedEntry) {
          e.preventDefault()
          void handleToggleRead(selectedEntry)
        }
      } else if (e.key === ' ') {
        if (!isInteractiveTarget && selectedEntry && readMode !== 'embed') {
          e.preventDefault()
          const dir: 1 | -1 = e.shiftKey ? -1 : 1
          setReaderPageScrollReq((prev) => ({ seq: (prev?.seq ?? 0) + 1, dir }))
        }
      } else if (key === 'y') {
        if (selectedEntry) {
          e.preventDefault()
          void handleToggleReadLater(selectedEntry)
        }
      } else if (key === 'e' && !e.shiftKey) {
        if (selectedEntry && !inAnnotations) {
          e.preventDefault()
          void handleToggleArchiveEntry(selectedEntry)
        }
      } else if (key === 'f' && !e.shiftKey) {
        if (selectedEntry) {
          e.preventDefault()
          void handleArchiveMedia(selectedEntry)
        }
      } else if (key === 'i') {
        if (selectedEntry) {
          e.preventDefault()
          if (readMode === 'fulltext') {
            handleChangeReadMode('feed')
          } else if (selectedEntry.has_fulltext) {
            handleChangeReadMode('fulltext')
          } else {
            void handleFetchFulltext(selectedEntry)
          }
        }
      } else if (key === 'v') {
        if (e.shiftKey) {
          if (inAnnotations) return
          e.preventDefault()
          entries
            .filter((en) => !en.is_read && safeExternalURL(en.url))
            .slice(0, 10)
            .forEach((en) => openExternalURL(safeExternalURL(en.url)))
        } else if (safeExternalURL(selectedEntry?.url)) {
          e.preventDefault()
          openExternalURL(safeExternalURL(selectedEntry?.url))
        }
      } else if (key === 'c' && e.shiftKey && selectedEntry?.url) {
        e.preventDefault()
        const writeP = navigator.clipboard?.writeText(selectedEntry.url)
        if (writeP) {
          void writeP
            .then(() => notifyInfo('已复制文章链接'))
            .catch(() => notifyError(new Error('复制链接失败')))
        }
      } else if (key === 'u') {
        e.preventDefault()
        if (isMobile) {
          if (!selectedEntry) return
          setActivePane('article')
        }
        setFullscreen((v) => !v)
      } else if (key === 's' && !e.shiftKey) {
        if (!isMobile) {
          e.preventDefault()
          setSidebarCollapsed((v) => !v)
        }
      } else if (e.key === '=' || e.key === '+') {
        e.preventDefault()
        void handleChangeFontSize(1)
      } else if (e.key === '-') {
        e.preventDefault()
        void handleChangeFontSize(-1)
      } else if (key === 't' && selectedEntry) {
        e.preventDefault()
        setTtsToggleSeq((n) => n + 1)
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [
    user,
    pageMode,
    feedbackOpen,
    globalSearch.open,
    shareHandoffModal,
    locateFallback,
    unsubscribingFeed,
    editingFeed,
    archiveRulesFeed,
    feedHealthOpen,
    ingestRulesOpen,
    shortcutsOpen,
    addFeedOpen,
    readerOverlayOpen,
    actionDialog,
    activePane,
    isMobile,
    fullscreen,
    desktopMode,
    sidebarCollapsed,
    stepEntry,
    selectedEntry,
    entries,
    selectAndOpenEntry,
    handleRefresh,
    viewConfig,
    isCustomFeed,
    handleUpdateViewConfig,
    handleMarkAllRead,
    handleMarkAboveRead,
    handleToggleRead,
    handleToggleReadLater,
    handleToggleArchiveEntry,
    handleArchiveMedia,
    handleFetchFulltext,
    handleChangeReadMode,
    readMode,
    handleChangeFontSize,
    notifyInfo,
    notifyError,
  ])

  // Native desktop menu commands (Cmd+, settings, Cmd+R refresh)
  useEffect(() => {
    if (!desktopMode || !user || switchingServer) return
    const onDesktopCmd = (e: Event) => {
      const detail = (e as CustomEvent<string>).detail
      if (detail === 'open-settings') {
        setSettingsInitialSection('safety')
        setPageMode('settings')
      } else if (detail === 'refresh-all') {
        void handleRefresh()
      }
    }
    window.addEventListener('feedweir-desktop-cmd', onDesktopCmd)
    return () => window.removeEventListener('feedweir-desktop-cmd', onDesktopCmd)
  }, [desktopMode, user, switchingServer, handleRefresh])

  // Silent adjacent-entry detail & fulltext prefetch
  useEffect(() => {
    if (!user || pageMode !== 'reader' || selectedIndex < 0) return
    const next = entries[selectedIndex + 1]
    if (!next) return

    const resolved = resolveArticleReadMode(next, feeds, settings)
    const needsFulltextPrefetch =
      resolved.autoFetchFulltext &&
      !next.has_fulltext &&
      !autoFetchFailedIdsRef.current.has(next.id) &&
      !prefetchedIdsRef.current.has(next.id)
    const needsDetailPrewarm = !entryDetailCacheRef.current.has(next.id)

    if (!needsFulltextPrefetch && !needsDetailPrewarm) {
      return
    }

    const epoch = sessionEpochRef.current
    const timer = window.setTimeout(() => {
      if (!userRef.current || sessionEpochRef.current !== epoch) return
      if (needsFulltextPrefetch) {
        addBoundedSetItem(prefetchedIdsRef.current, next.id)
        void fetchFulltextDeduped(next.id)
          .then((updated) => {
            if (!userRef.current || sessionEpochRef.current !== epoch) return
            putEntryDetailCache(updated)
            setEntries((prev) => prev.map((e) => (e.id === next.id ? { ...stripEntryContent(updated), score: e.score, match_snippet: e.match_snippet } : e)))
            if (selectedEntryIdRef.current === next.id) {
              setSelectedEntry(updated)
            }
          })
          .catch(() => {
            // silent background prefetch failure
          })
      } else if (needsDetailPrewarm) {
        void fetchEntryDetailDeduped(next.id).catch(() => {
          // silent background prewarm failure
        })
      }
    }, needsFulltextPrefetch ? 650 : 350)
    return () => window.clearTimeout(timer)
  }, [user, pageMode, selectedIndex, entries, feeds, settings, fetchFulltextDeduped, fetchEntryDetailDeduped, putEntryDetailCache])

  const handleSelectDesktopProfile = async (id: string) => {
    setDesktopAuthNotice('')
    if (!id) {
      desktopConnectSeqRef.current += 1
      await updateDesktopConfig((cur) => ({ ...cur, activeProfileId: '' }))
      setConnectedUrl('')
      if (!switchingServer) {
        setUser(null)
      }
      setAuthError('')
      await syncActiveConnection('', '')
      return
    }
    const nextCfg = await updateDesktopConfig((cur) => ({ ...cur, activeProfileId: id }))
    if (switchingServer && userRef.current) {
      const profile = nextCfg.profiles.find((p) => p.id === id)
      if (!profile || (!profile.localUrl && !profile.remoteUrl && !profile.activeUrl)) {
        setConnectedUrl('')
        return
      }
      const seq = ++desktopConnectSeqRef.current
      setProbingServer(true)
      try {
        const probed = await probeServer(profile.localUrl, profile.remoteUrl || profile.activeUrl)
        if (seq !== desktopConnectSeqRef.current) return
        setConnectionMeta({
          source: probed.source,
          latencyMs: probed.latencyMs,
          profileName: profile.name || probed.url,
        })
        await updateDesktopConfig((cur) => ({
          ...cur,
          activeProfileId: profile.id,
          profiles: cur.profiles.map((p) => (p.id === profile.id ? { ...p, activeUrl: probed.url } : p)),
        }))
        if (seq !== desktopConnectSeqRef.current) return
        setConnectedUrl(probed.url)
        await syncActiveConnection(probed.url, profile.token)
        const res = await api.authStatus()
        if (seq !== desktopConnectSeqRef.current) return
        setHasUser(res.has_user)
        if (res.authenticated && res.user) {
          switchSnapshotRef.current = null
          resetSessionState(true, true)
          setSwitchingServer(false)
          setUser(res.user)
        } else if (profile.token) {
          setDesktopAuthNotice('上次保存的登录凭证已过期，请重新登录')
          await updateDesktopConfig((cur) => ({
            ...cur,
            profiles: cur.profiles.map((p) => (p.id === profile.id ? { ...p, token: '' } : p)),
          }))
          await syncActiveConnection(probed.url, '')
        }
      } catch (err) {
        if (seq === desktopConnectSeqRef.current) {
          setDesktopAuthNotice((err as Error).message || '无法连接到所选服务器')
        }
      } finally {
        if (seq === desktopConnectSeqRef.current) {
          setProbingServer(false)
        }
      }
      return
    }
    await connectDesktopProfile(nextCfg, id)
  }

  const handleSaveAndConnectDesktopProfile = async (draft: ServerProfile) => {
    const rawLocal = draft.localUrl.trim()
    const rawRemote = draft.remoteUrl.trim()
    const localUrl = normalizeServerURL(rawLocal)
    const remoteUrl = normalizeServerURL(rawRemote)
    if (rawLocal && !localUrl) {
      throw new Error('内网地址格式无效，请以 http:// 或 https:// 开头填写')
    }
    if (rawRemote && !remoteUrl) {
      throw new Error('外网/反代地址格式无效，请以 http:// 或 https:// 开头填写')
    }
    if (!localUrl && !remoteUrl) {
      throw new Error('请至少填写一个合法的 http:// 或 https:// 服务器地址')
    }
    setDesktopAuthNotice('')
    const seq = ++desktopConnectSeqRef.current
    setProbingServer(true)
    try {
      const probed = await probeServer(localUrl, remoteUrl)
      if (seq !== desktopConnectSeqRef.current) return
      let nextProfileToken = ''
      let changedEndpoints = false
      await updateDesktopConfig((cur) => {
        const existing = cur.profiles.find((p) => p.id === draft.id)
        changedEndpoints = Boolean(
          existing && (existing.localUrl !== localUrl || existing.remoteUrl !== remoteUrl),
        )
        nextProfileToken = changedEndpoints ? '' : existing?.token || draft.token || ''
        const nextProfile: ServerProfile = {
          ...draft,
          name: draft.name.trim() || probed.url,
          localUrl,
          remoteUrl,
          activeUrl: probed.url,
          token: nextProfileToken,
          username: existing?.username || draft.username || '',
        }
        const nextProfiles = existing
          ? cur.profiles.map((p) => (p.id === nextProfile.id ? nextProfile : p))
          : [...cur.profiles, nextProfile]
        return {
          ...cur,
          activeProfileId: nextProfile.id,
          profiles: nextProfiles,
        }
      })
      if (seq !== desktopConnectSeqRef.current) return
      setConnectionMeta({
        source: probed.source,
        latencyMs: probed.latencyMs,
        profileName: draft.name.trim() || probed.url,
      })
      if (changedEndpoints) {
        resetSessionState(true, true)
        setUser(null)
      }
      await authenticateProbedProfile(seq, probed.url, draft.id, nextProfileToken)
    } finally {
      if (seq === desktopConnectSeqRef.current) {
        setProbingServer(false)
      }
    }
  }

  const handleDeleteDesktopProfile = async (id: string) => {
    let nextId = ''
    const nextCfg = await updateDesktopConfig((cur) => {
      const nextProfiles = cur.profiles.filter((p) => p.id !== id)
      nextId = nextProfiles[0]?.id || ''
      return { ...cur, activeProfileId: nextId, profiles: nextProfiles }
    })
    if (!nextId) {
      desktopConnectSeqRef.current += 1
      setConnectedUrl('')
      setUser(null)
      await syncActiveConnection('', '')
    } else {
      await connectDesktopProfile(nextCfg, nextId)
    }
  }

  const handleUpdateReadingStyle = useCallback(
    async (patch: SettingsMap) => {
      try {
        await handleCommitSettings(patch)
      } catch (err) {
        notifyError(err)
      }
    },
    [handleCommitSettings, notifyError],
  )

  const handleTogglePinFeed = useCallback(
    async (feed: Feed) => {
      try {
        const nextPinned = !feed.is_pinned
        await api.updateFeed(feed.id, { is_pinned: nextPinned })
        await loadMetadata()
        if (scopeRef.current.scope === 'pinned') {
          void loadEntries(0, false)
        }
        notifyInfo(nextPinned ? `已将「${feed.title}」加入特别关注` : `已取消特别关注「${feed.title}」`)
      } catch (err) {
        notifyError(err)
      }
    },
    [loadMetadata, loadEntries, notifyInfo, notifyError],
  )

  const handleMoveFeed = useCallback(
    async (
      feed: Feed,
      target:
        | { kind: 'folder'; folderId: number }
        | { kind: 'unfoldered' }
        | { kind: 'pin' }
        | { kind: 'archive' },
    ) => {
      try {
        if (target.kind === 'folder') {
          await api.updateFeed(feed.id, { folder_id: target.folderId, is_archived: false })
          const folderName = folders.find((f) => f.id === target.folderId)?.name || '目标文件夹'
          notifyInfo(`已将「${feed.title}」移入「${folderName}」`)
        } else if (target.kind === 'unfoldered') {
          await api.updateFeed(feed.id, { clear_folder: true, is_archived: false })
          notifyInfo(`已将「${feed.title}」移至未分类`)
        } else if (target.kind === 'pin') {
          await api.updateFeed(feed.id, { is_pinned: true, is_archived: false })
          notifyInfo(`已将「${feed.title}」加入特别关注`)
        } else if (target.kind === 'archive') {
          await api.updateFeed(feed.id, { is_archived: true, is_pinned: false })
          notifyInfo(`已将「${feed.title}」移入低噪区`)
        }
        await Promise.all([loadMetadata(), loadEntries(0, false, { silent: true })])
      } catch (err) {
        notifyError(err)
      }
    },
    [folders, loadMetadata, loadEntries, notifyInfo, notifyError],
  )

  const handleToggleArchiveFeed = useCallback(
    async (feed: Feed) => {
      try {
        const nextArchived = !feed.is_archived
        await api.updateFeed(feed.id, { is_archived: nextArchived })
        await loadMetadata()
        const curScope = scopeRef.current.scope
        if (curScope === 'all' || curScope === 'today' || curScope === 'folder' || curScope === 'pinned' || curScope === 'archived') {
          void loadEntries(0, false)
        }
        notifyInfo(
          nextArchived
            ? `已将「${feed.title}」移入低噪区（不再计入全部与未读）`
            : `已将「${feed.title}」移出低噪区，恢复正常订阅`,
        )
      } catch (err) {
        notifyError(err)
      }
    },
    [loadMetadata, loadEntries, notifyInfo, notifyError],
  )

  const handleSetStartPage = useCallback(async () => {
    if (scope.scope === 'archived' || scope.scope === 'annotations') return
    const startPage = serializeStartPage(scope)
    try {
      await handleCommitSettings({ start_page: startPage })
      notifyInfo(`已将「${scope.label}」设为起始页`)
    } catch (err) {
      notifyError(err)
    }
  }, [scope, handleCommitSettings, notifyInfo, notifyError])

  const handleCreateFolder = useCallback(() => {
    setActionDialog({
      kind: 'prompt',
      title: '新建文件夹',
      label: '文件夹名称',
      placeholder: '请输入文件夹名称',
      confirmLabel: '创建',
      onSubmit: async (name) => {
        await api.createFolder(name)
        await loadMetadata()
      },
    })
  }, [loadMetadata])

  const handleRenameFolder = useCallback(
    (folder: Folder) => {
      setActionDialog({
        kind: 'prompt',
        title: '重命名文件夹',
        label: '文件夹名称',
        defaultValue: folder.name,
        confirmLabel: '保存',
        onSubmit: async (nextName) => {
          if (nextName === folder.name) return
          await api.updateFolder(folder.id, nextName)
          if (scopeRef.current.scope === 'folder' && scopeRef.current.targetId === folder.id) {
            setScope({ ...scopeRef.current, label: nextName })
          }
          await loadMetadata()
        },
      })
    },
    [loadMetadata],
  )

  const handleDeleteFolder = useCallback(
    (folder: Folder) => {
      setActionDialog({
        kind: 'confirm',
        title: `删除文件夹「${folder.name}」`,
        description: '其下订阅源将移至未分类，不会被删除或取消订阅。',
        confirmLabel: '删除文件夹',
        danger: true,
        onConfirm: async () => {
          await api.deleteFolder(folder.id)
          if (scopeRef.current.scope === 'folder' && scopeRef.current.targetId === folder.id) {
            setScope({ scope: 'all', targetId: 0, label: '全部订阅源' })
          }
          await loadMetadata()
        },
      })
    },
    [loadMetadata],
  )

  const handleCreateTag = useCallback(() => {
    setActionDialog({
      kind: 'tag',
      title: '新建标签',
      confirmLabel: '创建标签',
      onSubmit: async (name, color) => {
        await api.createTag(name, color)
        await loadMetadata()
      },
    })
  }, [loadMetadata])

  const handleCreateTagAndAttachToCurrent = useCallback(() => {
    const targetEntryId = selectedEntryRef.current?.id
    setActionDialog({
      kind: 'tag',
      title: targetEntryId ? '新建标签并打到当前文章' : '新建标签',
      confirmLabel: '创建',
      onSubmit: async (name, color) => {
        const created = await api.createTag(name, color)
        if (targetEntryId) {
          const updated = await api.attachTag(targetEntryId, created.id)
          putEntryDetailCache(updated)
          if (selectedEntryIdRef.current === targetEntryId) {
            setSelectedEntry((prev) => (prev?.id === targetEntryId ? updated : prev))
          }
          const stripped = stripEntryContent(updated)
          entriesRef.current = entriesRef.current.map((e) => (e.id === updated.id ? { ...stripped, score: e.score } : e))
          setEntries((prev) => prev.map((e) => (e.id === updated.id ? { ...stripped, score: e.score } : e)))
        }
        await loadMetadata()
      },
    })
  }, [loadMetadata, putEntryDetailCache])

  const handleRenameTag = useCallback(
    (tag: Tag) => {
      setActionDialog({
        kind: 'tag',
        title: '编辑标签',
        defaultName: tag.name,
        defaultColor: tag.color,
        confirmLabel: '保存修改',
        onSubmit: async (nextName, nextColor) => {
          if (nextName === tag.name && nextColor.toLowerCase() === tag.color.toLowerCase()) return
          await api.updateTag(tag.id, { name: nextName, color: nextColor })
          if (scopeRef.current.scope === 'tag' && scopeRef.current.targetId === tag.id) {
            setScope({ ...scopeRef.current, label: nextName })
          }
          entryDetailCacheRef.current.forEach((cached, id) => {
            if (cached.tags.some((t) => t.id === tag.id)) {
              entryDetailCacheRef.current.set(id, {
                ...cached,
                tags: cached.tags.map((t) => (t.id === tag.id ? { ...t, name: nextName, color: nextColor } : t)),
              })
            }
          })
          setSelectedEntry((prev) =>
            prev
              ? { ...prev, tags: prev.tags.map((t) => (t.id === tag.id ? { ...t, name: nextName, color: nextColor } : t)) }
              : prev,
          )
          await Promise.all([loadMetadata(), loadEntries(0, false)])
        },
      })
    },
    [loadMetadata, loadEntries],
  )

  const handleDeleteTag = useCallback(
    (id: number) => {
      setActionDialog({
        kind: 'confirm',
        title: '删除标签',
        description: '确认删除该标签吗？已关联的文章不会被删除，仅移除标签关系。',
        confirmLabel: '删除标签',
        danger: true,
        onConfirm: async () => {
          await api.deleteTag(id)
          if (scopeRef.current.scope === 'tag' && scopeRef.current.targetId === id) {
            setScope({ scope: 'all', targetId: 0, label: '全部订阅源' })
          }
          entryDetailCacheRef.current.forEach((cached, eid) => {
            if (cached.tags.some((t) => t.id === id)) {
              entryDetailCacheRef.current.set(eid, {
                ...cached,
                tags: cached.tags.filter((t) => t.id !== id),
              })
            }
          })
          setEntries((prev) =>
            prev.map((e) => (e.tags.some((t) => t.id === id) ? { ...e, tags: e.tags.filter((t) => t.id !== id) } : e)),
          )
          setSelectedEntry((prev) =>
            prev ? { ...prev, tags: prev.tags.filter((t) => t.id !== id) } : prev,
          )
          await loadMetadata()
        },
      })
    },
    [loadMetadata],
  )

  const handleBatchMarkRead = useCallback(
    async (entryIds: number[]) => {
      if (markReadInFlightRef.current) return
      const epoch = sessionEpochRef.current
      markReadInFlightRef.current = true
      setMarkReadInFlight(true)
      try {
        await flushScrollMarkQueueRef.current()
        if (sessionEpochRef.current !== epoch) return
        readMutationGenRef.current += 1
        const res = await api.markRead({ entry_ids: entryIds })
        if (sessionEpochRef.current !== epoch) return
        const idSet = new Set(entryIds)
        for (const id of entryIds) {
          const cached = entryDetailCacheRef.current.get(id)
          if (cached) entryDetailCacheRef.current.set(id, { ...cached, is_read: true })
        }
        setSelectedEntry((prev) => (prev && idSet.has(prev.id) ? { ...prev, is_read: true } : prev))
        await Promise.all([loadEntries(0, false), loadMetadata()])
        if (sessionEpochRef.current !== epoch) return
        consumeMarkReadResult(res, 'batch')
      } catch (err) {
        if (sessionEpochRef.current === epoch) notifyError(err)
        throw err
      } finally {
        markReadInFlightRef.current = false
        setMarkReadInFlight(false)
      }
    },
    [loadEntries, loadMetadata, notifyError, consumeMarkReadResult],
  )

  const handleBatchAttachTag = useCallback(
    async (entryIds: number[], tagId: number) => {
      try {
        await api.batchAttachTag(entryIds, tagId)
        const idSet = new Set(entryIds)
        for (const id of entryIds) {
          deleteEntryDetailCacheItem(id)
        }
        const curSelected = selectedEntryRef.current
        if (curSelected && idSet.has(curSelected.id)) {
          const epoch = sessionEpochRef.current
          void fetchEntryDetailDeduped(curSelected.id)
            .then((fresh) => {
              if (sessionEpochRef.current === epoch && selectedEntryIdRef.current === fresh.id) {
                setSelectedEntry(fresh)
              }
            })
            .catch(() => {})
        }
        await Promise.all([loadEntries(0, false), loadMetadata()])
        notifyInfo(`已为 ${entryIds.length} 篇文章添加标签`)
      } catch (err) {
        notifyError(err)
        throw err
      }
    },
    [loadEntries, loadMetadata, notifyInfo, notifyError, fetchEntryDetailDeduped, deleteEntryDetailCacheItem],
  )

  const handleLoadMore = useCallback(() => {
    const useGlobalListSearch = debouncedQuery.trim() !== '' && searchScope === 'all'
    const effectiveOnlyUnread =
      viewConfig.only_unread && shouldApplyOnlyUnread(scope.scope, feedArchivedOnly, useGlobalListSearch)
    const offset = effectiveOnlyUnread
      ? entriesRef.current.filter((e) => !e.is_read).length
      : entriesRef.current.length
    void loadEntries(offset, true)
  }, [scope.scope, feedArchivedOnly, debouncedQuery, searchScope, viewConfig.only_unread, loadEntries])

  const handleLoadMoreAnnotations = useCallback(() => {
    void loadUserAnnotations(userAnnotationsRef.current.length, true)
  }, [loadUserAnnotations])

  const handleSelectEntryFromList = useCallback(
    (entry: Entry) => {
      const q = vectorAvailable && searchMode === 'semantic' ? '' : searchQuery.trim()
      setReaderSearchHighlight(q ? { entryId: entry.id, query: q } : null)
      void selectAndOpenEntry(entry)
    },
    [vectorAvailable, searchMode, searchQuery, selectAndOpenEntry],
  )

  const handleOpenEntryById = useCallback(
    async (entryId: number) => {
      if (!entryId || entryId <= 0) return
      if (selectedEntryRef.current?.id === entryId) {
        setActivePane('article')
        return
      }
      const seq = ++openLinkedEntrySeqRef.current
      const cached =
        entryDetailCacheRef.current.get(entryId) ||
        entriesRef.current.find((e) => e.id === entryId)
      if (cached) {
        void selectAndOpenEntry(cached)
        return
      }
      const epoch = sessionEpochRef.current
      try {
        const detail = await fetchEntryDetailDeduped(entryId)
        if (!userRef.current || sessionEpochRef.current !== epoch || seq !== openLinkedEntrySeqRef.current) {
          return
        }
        void selectAndOpenEntry(detail)
      } catch (err) {
        if (sessionEpochRef.current === epoch && seq === openLinkedEntrySeqRef.current) {
          notifyError(err)
        }
      }
    },
    [selectAndOpenEntry, fetchEntryDetailDeduped, notifyError],
  )

  const handleSelectAnnotation = useCallback(
    async (item: EntryAnnotationItem) => {
      const seq = ++focusAnnotationSeqRef.current
      setSelectedAnnotationId(item.id)
      if (selectedEntryRef.current?.id === item.entry_id) {
        setFocusAnnotation({ id: item.id, viewMode: item.view_mode, seq })
        setActivePane('article')
        return
      }
      const cached =
        entryDetailCacheRef.current.get(item.entry_id) ||
        entriesRef.current.find((e) => e.id === item.entry_id)
      if (cached) {
        openEntryWithDefaultMode(cached)
        setFocusAnnotation({ id: item.id, viewMode: item.view_mode, seq })
        return
      }
      const epoch = sessionEpochRef.current
      try {
        const detail = await fetchEntryDetailDeduped(item.entry_id)
        if (!userRef.current || sessionEpochRef.current !== epoch || seq !== focusAnnotationSeqRef.current) {
          return
        }
        openEntryWithDefaultMode(detail)
        setFocusAnnotation({ id: item.id, viewMode: item.view_mode, seq })
      } catch (err) {
        if (sessionEpochRef.current === epoch && seq === focusAnnotationSeqRef.current) {
          notifyError(err)
        }
      }
    },
    [openEntryWithDefaultMode, fetchEntryDetailDeduped, notifyError],
  )

  const handleDeleteUserAnnotation = useCallback(
    (id: number) => {
      setActionDialog({
        kind: 'confirm',
        title: '删除这条划线与笔记？',
        description: '删除后将永久移除该条划线及关联评论，无法恢复。',
        confirmLabel: '确认删除',
        danger: true,
        onConfirm: async () => {
          const target = userAnnotationsRef.current.find((a) => a.id === id)
          const epoch = sessionEpochRef.current
          await api.deleteAnnotation(id)
          if (sessionEpochRef.current === epoch) {
            setUserAnnotations((prev) => prev.filter((a) => a.id !== id))
            setUserAnnotationsTotal((prev) => Math.max(0, prev - 1))
            setAnnotationsCount((prev) => Math.max(0, prev - 1))
            setSelectedAnnotationId((cur) => (cur === id ? null : cur))
            if (target && selectedEntryRef.current?.id === target.entry_id) {
              setAnnotationSyncVersion((v) => v + 1)
            }
            notifyInfo('已删除划线与笔记')
          }
        },
      })
    },
    [notifyInfo],
  )

  const handleAnnotationsChanged = useCallback(() => {
    void loadMetadata()
    if (scopeRef.current.scope === 'annotations') {
      void loadUserAnnotations(0, false)
    }
  }, [loadMetadata, loadUserAnnotations])

  const handleJumpToFeed = useCallback(
    (feedId: number, feedTitle: string, opts?: { keepEntry?: boolean }) => {
      if (feedId <= 0) return
      pendingAutoOpenFeedIdRef.current = null
      const found = feedsRef.current.find((f) => f.id === feedId)
      if (!found) {
        notifyError(new Error('该订阅源已退订或不存在'))
        return
      }
      const keepEntry = Boolean(opts?.keepEntry)
      if (!keepEntry) {
        entryDetailReqSeqRef.current += 1
        setLoadingEntryDetail(false)
        setFocusAnnotation(null)
      }
      if (!isMobile) {
        setSidebarCollapsed(false)
      }
      setFocusFeedRequest((prev) => ({ seq: (prev?.seq ?? 0) + 1, feedId: found.id }))
      startTransition(() => {
        setScope((cur) =>
          cur.scope === 'feed' && cur.targetId === found.id
            ? cur
            : { scope: 'feed', targetId: found.id, label: found.title || feedTitle },
        )
        if (!keepEntry) {
          setSelectedEntry(null)
        }
        setFullscreen(false)
        setActivePane('list')
      })
    },
    [isMobile, notifyError],
  )

  const handleRefreshSingleFeed = useCallback(
    async (feed: Feed) => {
      const epoch = sessionEpochRef.current
      setSingleRefreshTarget('sidebar')
      try {
        const res = await api.refreshFeed(feed.id)
        if (sessionEpochRef.current !== epoch) return
        showRefreshSummary(res.inserted > 0 ? `已更新 ${res.inserted} 篇` : '已是最新', 'sidebar')
        await Promise.all([loadEntries(0, false), loadMetadata()])
      } catch (err) {
        if (sessionEpochRef.current === epoch) {
          notifyError(err)
          void pollSyncChanges(true)
        }
      } finally {
        if (sessionEpochRef.current === epoch) {
          setSingleRefreshTarget((cur) => (cur === 'sidebar' ? null : cur))
        }
      }
    },
    [loadEntries, loadMetadata, pollSyncChanges, showRefreshSummary, notifyError],
  )

  const syncCurrentEntryReadMode = useCallback(
    (feedId: number, nextFeeds: Feed[], clearFailure = false): boolean => {
      const cur = selectedEntryRef.current
      if (!cur || cur.feed_id !== feedId) return false
      if (clearFailure) {
        autoFetchFailedIdsRef.current.delete(cur.id)
      }
      // If entry detail is still loading, let openEntryWithDefaultMode finish resolving once full HTML arrives
      if (!cur.content_html && !cur.fulltext_html) {
        return false
      }
      manualReadModeSeqRef.current = entryDetailReqSeqRef.current
      const resolved = resolveArticleReadMode(cur, nextFeeds, settingsRef.current)
      if (resolved.autoFetchFulltext) {
        if (!autoFetchFailedIdsRef.current.has(cur.id)) {
          setReadMode('fulltext')
          void triggerFulltextFetch(cur, true)
          return true
        }
        setReadMode('feed')
        return false
      }
      setReadMode(resolved.mode)
      return false
    },
    [triggerFulltextFetch],
  )

  const promptFulltextBackfill = useCallback(
    (feed: Feed, trigger: 'mode' | 'auto_fulltext' = 'mode') => {
      const lead =
        trigger === 'auto_fulltext'
          ? `已为「${feed.title}」开启新文章自动预存全文。`
          : `已将「${feed.title}」设为提取全文模式。`
      const suffix = trigger === 'mode' && !feed.auto_fulltext ? '（并开启新文章自动预存全文）' : ''
      setActionDialog({
        kind: 'confirm',
        title: '是否补抓历史文章全文？',
        description: `${lead}要顺便为最近 30 篇未读文章在后台抽取全文${suffix}吗？`,
        confirmLabel: '后台补抓 30 篇',
        onConfirm: async () => {
          if (trigger === 'mode' && !feed.auto_fulltext) {
            try {
              const updatedFeed = await api.updateFeed(feed.id, { auto_fulltext: true })
              const nextFeeds = feedsRef.current.map((f) => (f.id === feed.id ? updatedFeed : f))
              feedsRef.current = nextFeeds
              setFeeds(nextFeeds)
            } catch {
              // continue triggering backfill even if auto_fulltext toggle failed
            }
          }
          const res = await api.backfillFeedFulltext(feed.id, 30)
          if (res.already_running) {
            notifyInfo(`「${feed.title}」已有全文补抓任务在后台运行`)
          } else if (res.queued > 0) {
            notifyInfo(`已为「${feed.title}」将最近 ${res.queued} 篇未读加入后台补抓队列`)
          } else {
            notifyInfo(`「${feed.title}」当前未读均已有全文`)
          }
        },
      })
    },
    [notifyInfo],
  )

  const handleQuickUpdateFeedDefaultView = useCallback(
    async (feed: Feed, defaultView: FeedDefaultView) => {
      const epoch = sessionEpochRef.current
      const prevDefaultView = feed.default_view
      try {
        const updated = await api.updateFeed(feed.id, { default_view: defaultView })
        if (sessionEpochRef.current !== epoch) return
        const nextFeeds = feedsRef.current.map((f) => (f.id === feed.id ? updated : f))
        feedsRef.current = nextFeeds
        setFeeds(nextFeeds)
        notifyInfo(`已将「${updated.title}」默认阅读模式设为${FEED_DEFAULT_VIEW_LABELS[defaultView]}`)
        syncCurrentEntryReadMode(feed.id, nextFeeds)
        if (defaultView === 'fulltext' && prevDefaultView !== 'fulltext') {
          promptFulltextBackfill(updated)
        }
      } catch (err) {
        if (sessionEpochRef.current === epoch) {
          notifyError(err)
        }
      }
    },
    [notifyInfo, notifyError, syncCurrentEntryReadMode, promptFulltextBackfill],
  )

  const handleQuickUpdateFeedMarginNotes = useCallback(
    async (feed: Feed, mode: FeedMarginNotesMode) => {
      const epoch = sessionEpochRef.current
      try {
        const updated = await api.updateFeed(feed.id, { margin_notes_mode: mode })
        if (sessionEpochRef.current !== epoch) return
        const nextFeeds = feedsRef.current.map((f) => (f.id === feed.id ? updated : f))
        feedsRef.current = nextFeeds
        setFeeds(nextFeeds)
        notifyInfo(`已将「${updated.title}」文章边注设为${FEED_MARGIN_NOTES_LABELS[mode]}`)
      } catch (err) {
        if (sessionEpochRef.current === epoch) {
          notifyError(err)
        }
      }
    },
    [notifyInfo, notifyError],
  )

  const handleCollapsedFoldersChange = useCallback(
    (collapsedIds: number[]) => {
      if (!userRef.current) return
      const epoch = sessionEpochRef.current
      const encoded = JSON.stringify(collapsedIds)
      if (collapsedFoldersTimerRef.current !== null) {
        window.clearTimeout(collapsedFoldersTimerRef.current)
      }
      collapsedFoldersTimerRef.current = window.setTimeout(() => {
        collapsedFoldersTimerRef.current = null
        if (!userRef.current || sessionEpochRef.current !== epoch) return
        void handleCommitSettings({ collapsed_folder_ids: encoded }).catch(() => {})
      }, 500)
    },
    [handleCommitSettings],
  )

  useEffect(() => {
    if (!user || !metadataReady || !urlHydratedRef.current || pageMode !== 'reader') return
    const key = JSON.stringify({
      scope: scope.scope,
      target_id: scope.targetId,
      entry_id: selectedEntry?.id ?? 0,
    })
    if (key === lastSavedWorkspaceKeyRef.current) return
    const epoch = sessionEpochRef.current
    if (workspaceSaveTimerRef.current !== null) {
      window.clearTimeout(workspaceSaveTimerRef.current)
    }
    workspaceSaveTimerRef.current = window.setTimeout(() => {
      workspaceSaveTimerRef.current = null
      if (!userRef.current || sessionEpochRef.current !== epoch) return
      lastSavedWorkspaceKeyRef.current = key
      void handleCommitSettings({
        last_workspace_state: JSON.stringify({
          scope: scope.scope,
          target_id: scope.targetId,
          entry_id: selectedEntry?.id ?? 0,
          updated_at: Date.now(),
          scroll_ratio:
            selectedEntry?.id && lastReadingProgressRef.current.entryId === selectedEntry.id
              ? lastReadingProgressRef.current.ratio
              : 0,
          read_mode: readModeRef.current,
          device_id: deviceIdentityRef.current.deviceId,
          device_label: deviceIdentityRef.current.deviceLabel,
          entry_title: sanitizeWorkspaceTitle(selectedEntry?.title),
        }),
      }).catch((err) => {
        clientLog.warn('workspace', `save last_workspace_state failed: ${(err as Error)?.message || String(err)}`)
        if (lastSavedWorkspaceKeyRef.current === key) {
          lastSavedWorkspaceKeyRef.current = ''
        }
      })
    }, 800)
  }, [user, metadataReady, scope.scope, scope.targetId, selectedEntry?.id, pageMode, handleCommitSettings])

  const handleSelectScope = useCallback((s: ScopeState) => {
    pendingAutoOpenFeedIdRef.current = null
    entryDetailReqSeqRef.current += 1
    listLoadedAtRef.current = undefined
    setLoadingEntryDetail(false)
    setFocusAnnotation(null)
    setSelectedAnnotationId(null)
    setFulltextError(null)
    setSearchQuery('')
    setDebouncedQuery('')
    startTransition(() => {
      setScope(s)
      setSelectedEntry(null)
      setActivePane('list')
    })
  }, [])

  const handleSelectTagScope = useCallback(
    (tag: Tag) => {
      handleSelectScope({ scope: 'tag', targetId: tag.id, label: tag.name })
      setFullscreen(false)
    },
    [handleSelectScope],
  )

  const handleToggleSidebarCollapse = useCallback(() => setSidebarCollapsed((v) => !v), [])
  const handleExpandSidebar = useCallback(() => setSidebarCollapsed(false), [])
  const handleToggleFailedFeedBadge = useCallback(
    (show: boolean) => {
      void handleCommitSettings({ show_failed_feed_badge: String(show) })
        .then(() => {
          if (!show) {
            notifyInfo('已隐藏异常订阅提示，可在订阅源菜单或设置中重新开启')
          }
        })
        .catch(notifyError)
    },
    [handleCommitSettings, notifyInfo, notifyError],
  )
  const handleMobileBackToSidebar = useCallback(() => setActivePane('sidebar'), [])
  const handleBackToList = useCallback(() => setActivePane('list'), [])
  const handleToggleFullscreen = useCallback(() => {
    setFullscreen((v) => {
      if (!v && isMobile && !selectedEntryRef.current) {
        return false
      }
      if (!v && isMobile) {
        setActivePane('article')
      }
      return !v
    })
  }, [isMobile])
  const handleOpenSettings = useCallback((section: SettingsSection = 'safety') => {
    setSettingsInitialSection(section)
    setPageMode('settings')
  }, [])
  const handleOpenThemeSettings = useCallback(() => {
    setSettingsInitialSection('theme')
    setPageMode('settings')
  }, [])
  const handleCloseSettings = useCallback(() => {
    setPageMode('reader')
    void loadMetadata()
  }, [loadMetadata])
  const handleOpenShortcuts = useCallback(() => setShortcutsOpen(true), [])
  const handleOpenFeedback = useCallback(() => setFeedbackOpen(true), [])
  const handleOpenAddFeed = useCallback((tab: 'feed' | 'clip' | 'opml' = 'feed') => {
    setAddFeedInitialTab(tab)
    setAddFeedOpen(true)
  }, [])
  const handlePrevEntry = useCallback(() => stepEntry(-1), [stepEntry])
  const handleNextEntry = useCallback(() => stepEntry(1), [stepEntry])
  const handleReaderToggleRead = useCallback(() => {
    const cur = selectedEntryRef.current
    if (cur) void handleToggleRead(cur)
  }, [handleToggleRead])
  const handleReaderToggleReadLater = useCallback(() => {
    const cur = selectedEntryRef.current
    if (cur) void handleToggleReadLater(cur)
  }, [handleToggleReadLater])
  const handleReaderFetchFulltext = useCallback(() => {
    const cur = selectedEntryRef.current
    if (cur) void handleFetchFulltext(cur, false)
  }, [handleFetchFulltext])
  const handleRefetchFulltext = useCallback(() => {
    const cur = selectedEntryRef.current
    if (cur) void handleFetchFulltext(cur, true)
  }, [handleFetchFulltext])
  const handleReaderArchiveMedia = useCallback(() => {
    const cur = selectedEntryRef.current
    if (cur) void handleArchiveMedia(cur)
  }, [handleArchiveMedia])

  const markdownExportState = useMemo<{ disabled: boolean; reason: string }>(() => {
    if (!metadataReady) {
      return { disabled: true, reason: '' }
    }
    if (!serverCapabilities.markdown_export) {
      return { disabled: true, reason: '需升级服务端后可用' }
    }
    return { disabled: false, reason: '' }
  }, [metadataReady, serverCapabilities.markdown_export])

  const handleCopyEntryMarkdown = useCallback(
    async (mode: 'full' | 'highlights', activeReadMode: ReadMode): Promise<boolean> => {
      const cur = selectedEntryRef.current
      if (!cur || markdownExportingRef.current) return false
      if (markdownExportState.disabled) {
        if (markdownExportState.reason) notifyInfo(markdownExportState.reason)
        return false
      }
      const epoch = sessionEpochRef.current
      markdownExportingRef.current = true
      setMarkdownExporting(true)
      try {
        await copyTextFromAsync(async () => {
          const res = await api.exportEntryMarkdown(cur.public_id || cur.id, { mode })
          return res.text
        })
        if (sessionEpochRef.current !== epoch) return false
        if (mode === 'highlights') {
          notifyInfo('已复制本文全部视图的划线与笔记（Markdown）')
        } else if (activeReadMode === 'embed') {
          notifyInfo('已复制缓存正文 Markdown（不含内嵌网页实时内容）')
        } else {
          notifyInfo('已复制为 Markdown')
        }
        return true
      } catch (err) {
        if (sessionEpochRef.current === epoch) notifyError(err)
        return false
      } finally {
        if (sessionEpochRef.current === epoch) {
          markdownExportingRef.current = false
          setMarkdownExporting(false)
        }
      }
    },
    [markdownExportState, notifyInfo, notifyError],
  )

  const handleDownloadEntryMarkdown = useCallback(
    async (activeReadMode: ReadMode): Promise<void> => {
      const cur = selectedEntryRef.current
      if (!cur || markdownExportingRef.current) return
      if (markdownExportState.disabled) {
        if (markdownExportState.reason) notifyInfo(markdownExportState.reason)
        return
      }
      const epoch = sessionEpochRef.current
      markdownExportingRef.current = true
      setMarkdownExporting(true)
      try {
        const res = await api.exportEntryMarkdown(cur.public_id || cur.id, { mode: 'full', download: true })
        if (sessionEpochRef.current !== epoch) return
        const filename = extractFilenameFromContentDisposition(
          res.headers.get('Content-Disposition'),
          `feedweir-entry-${cur.id}.md`,
        )
        const saved = await saveTextFile(filename, res.text, 'text/markdown;charset=utf-8')
        if (!saved || sessionEpochRef.current !== epoch) return
        if (activeReadMode === 'embed') {
          notifyInfo('已下载缓存正文 Markdown（不含内嵌网页实时内容）')
        } else {
          notifyInfo(`已保存 ${filename}`)
        }
      } catch (err) {
        if (sessionEpochRef.current === epoch) notifyError(err)
      } finally {
        if (sessionEpochRef.current === epoch) {
          markdownExportingRef.current = false
          setMarkdownExporting(false)
        }
      }
    },
    [markdownExportState, notifyInfo, notifyError],
  )

  const handleExportAllAnnotations = useCallback(async () => {
    if (exportingAnnotationsRef.current) return
    if (markdownExportState.disabled) {
      if (markdownExportState.reason) notifyInfo(markdownExportState.reason)
      return
    }
    const epoch = sessionEpochRef.current
    exportingAnnotationsRef.current = true
    setExportingAnnotations(true)
    try {
      const res = await api.exportAnnotationsMarkdown()
      if (sessionEpochRef.current !== epoch) return
      const truncated = res.headers.get('X-Export-Truncated') === 'true'
      const filename = extractFilenameFromContentDisposition(
        res.headers.get('Content-Disposition'),
        'feedweir-highlights.md',
      )
      const saved = await saveTextFile(filename, res.text, 'text/markdown;charset=utf-8')
      if (!saved || sessionEpochRef.current !== epoch) return
      if (truncated) {
        showToast('info', '已导出最近 2000 条划线与笔记（超出单次导出上限）', 8000)
      } else {
        notifyInfo(`已导出全部划线与笔记：${filename}`)
      }
    } catch (err) {
      if (sessionEpochRef.current === epoch) notifyError(err)
    } finally {
      if (sessionEpochRef.current === epoch) {
        exportingAnnotationsRef.current = false
        setExportingAnnotations(false)
      }
    }
  }, [markdownExportState, notifyInfo, notifyError, showToast])

  const handleSyncCurrentToSiYuan = useCallback(async () => {
    const cur = selectedEntryRef.current
    if (!cur || syncingSiYuan) return
    setSyncingSiYuan(true)
    try {
      const res = await api.syncEntryToSiYuan(cur.id)
      const label =
        res.status === 'created'
          ? '已创建思源笔记文档'
          : res.status === 'updated'
            ? '已增量更新思源笔记文档'
            : '思源笔记已是最新内容'
      notifyInfo(res.uploaded_assets > 0 ? `${label}（上传 ${res.uploaded_assets} 张图片）` : label)
    } catch (err) {
      notifyError(err)
    } finally {
      setSyncingSiYuan(false)
    }
  }, [syncingSiYuan, notifyInfo, notifyError])

  useEffect(() => {
    if (!user) return
    let active = true
    void api
      .getSiYuanConfig()
      .then((cfg) => {
        if (active) {
          setSiYuanConfigured(Boolean(cfg.has_token && cfg.base_url && cfg.notebook_id))
        }
      })
      .catch(() => {})
    return () => {
      active = false
    }
  }, [user, pageMode])
  const handlePlayPodcast = useCallback((track: PodcastTrack) => {
    setActivePodcast(track)
    setPodcastPlayTrigger((n) => n + 1)
  }, [])
  const flushScrollMarkQueue = useCallback(async () => {
    scrollMarkTimerRef.current = null
    const resolvers = scrollMarkPendingResolversRef.current
    scrollMarkPendingResolversRef.current = []
    if (scrollMarkQueueRef.current.size === 0) {
      for (const item of resolvers) item.resolve(true)
      return
    }
    const ids = Array.from(scrollMarkQueueRef.current)
    scrollMarkQueueRef.current.clear()
    const epoch = sessionEpochRef.current
    try {
      await api.markRead({ entry_ids: ids })
      for (const item of resolvers) {
        item.resolve(true)
      }
    } catch (err) {
      if (sessionEpochRef.current !== epoch) {
        for (const item of resolvers) item.resolve(true)
        return
      }
      const idSet = new Set(ids)
      const feedRestored = new Map<number, number>()
      let totalRestored = 0
      let activeRestored = 0
      for (const entryId of ids) {
        const rollCached = entryDetailCacheRef.current.get(entryId)
        if (rollCached) {
          entryDetailCacheRef.current.set(entryId, { ...rollCached, is_read: false })
        }
        const row = entriesRef.current.find((e) => e.id === entryId)
        if (row && row.is_read) {
          totalRestored += 1
          if (!row.is_archived) {
            activeRestored += 1
            feedRestored.set(row.feed_id, (feedRestored.get(row.feed_id) ?? 0) + 1)
          }
        }
      }
      entriesRef.current = entriesRef.current.map((e) => (idSet.has(e.id) ? { ...e, is_read: false } : e))
      setEntries((prev) => prev.map((e) => (idSet.has(e.id) ? { ...e, is_read: false } : e)))
      setSelectedEntry((prev) => (prev && idSet.has(prev.id) ? { ...prev, is_read: false } : prev))
      const useGlobalListSearchBatch = Boolean(debouncedQueryRef.current.trim() !== '' && searchScopeRef.current === 'all')
      if (
        totalRestored > 0 &&
        onlyUnreadRef.current &&
        shouldApplyOnlyUnread(scopeRef.current.scope, feedArchivedOnlyRef.current, useGlobalListSearchBatch)
      ) {
        setTotalEntries((c) => c + totalRestored)
      }
      if (activeRestored > 0) {
        let nonArchivedRestored = 0
        let pinnedRestored = 0
        for (const [fid, cnt] of feedRestored.entries()) {
          const fm = feedsRef.current.find((f) => f.id === fid)
          if (!fm?.is_archived) {
            nonArchivedRestored += cnt
            if (fm?.is_pinned) pinnedRestored += cnt
          }
        }
        if (nonArchivedRestored > 0) {
          setTotalUnread((c) => c + nonArchivedRestored)
        }
        if (pinnedRestored > 0) {
          setPinnedUnread((c) => c + pinnedRestored)
        }
        setFeeds((prev) =>
          prev.map((f) => {
            const add = feedRestored.get(f.id)
            return add ? { ...f, unread_count: f.unread_count + add } : f
          }),
        )
      }
      for (const item of resolvers) {
        item.resolve(false)
      }
      notifyError(err)
      void loadMetadata()
    }
  }, [loadMetadata, notifyError])
  flushScrollMarkQueueRef.current = flushScrollMarkQueue

  const handleScrollMarkRead = useCallback(
    (entryId: number): Promise<boolean> => {
      const target = entriesRef.current.find((e) => e.id === entryId)
      if (!target || target.is_read) return Promise.resolve(true)
      const cached = entryDetailCacheRef.current.get(entryId)
      if (cached) {
        entryDetailCacheRef.current.set(entryId, { ...cached, is_read: true })
      }
      entriesRef.current = entriesRef.current.map((e) => (e.id === entryId ? { ...e, is_read: true } : e))
      setEntries((prev) => prev.map((e) => (e.id === entryId ? { ...e, is_read: true } : e)))
      setSelectedEntry((prev) => (prev && prev.id === entryId ? { ...prev, is_read: true } : prev))
      const scrollFeedMeta = feedsRef.current.find((f) => f.id === target.feed_id)
      if (!target.is_archived) {
        if (!scrollFeedMeta?.is_archived) {
          setTotalUnread((c) => Math.max(0, c - 1))
          if (scrollFeedMeta?.is_pinned) {
            setPinnedUnread((c) => Math.max(0, c - 1))
          }
        }
        setFeeds((prev) =>
          prev.map((f) => (f.id === target.feed_id ? { ...f, unread_count: Math.max(0, f.unread_count - 1) } : f)),
        )
      }
      const useGlobalListSearchScroll = Boolean(debouncedQueryRef.current.trim() !== '' && searchScopeRef.current === 'all')
      if (
        onlyUnreadRef.current &&
        shouldApplyOnlyUnread(scopeRef.current.scope, feedArchivedOnlyRef.current, useGlobalListSearchScroll)
      ) {
        setTotalEntries((c) => Math.max(0, c - 1))
      }
      scrollMarkQueueRef.current.add(entryId)
      if (scrollMarkTimerRef.current !== null) {
        window.clearTimeout(scrollMarkTimerRef.current)
      }
      scrollMarkTimerRef.current = window.setTimeout(() => {
        void flushScrollMarkQueue()
      }, SCROLL_MARK_FLUSH_MS)
      return new Promise<boolean>((resolve) => {
        scrollMarkPendingResolversRef.current.push({ id: entryId, resolve })
      })
    },
    [flushScrollMarkQueue],
  )
  const handleSwitchServer = useCallback(() => {
    const cfg = desktopConfigRef.current
    const active = cfg.profiles.find((p) => p.id === cfg.activeProfileId)
    switchSnapshotRef.current = {
      activeProfileId: cfg.activeProfileId,
      connectedUrl,
      connectionMeta,
      token: active?.token || '',
    }
    setDesktopAuthNotice('')
    setSwitchingServer(true)
  }, [connectedUrl, connectionMeta])
  const handleToggleCloseToTray = useCallback(
    async (next: boolean) => {
      try {
        await updateDesktopConfig((cur) => ({ ...cur, closeToTray: next }))
        notifyInfo(next ? '关闭主窗口将最小化到托盘' : '关闭主窗口将直接退出讯堰')
      } catch (err) {
        notifyError(err)
      }
    },
    [updateDesktopConfig, notifyInfo, notifyError],
  )
  const handleLogout = useCallback(async () => {
    try {
      await api.logout()
    } finally {
      resetSessionState(true, true)
      setDesktopAuthNotice('')
      setUser(null)
    }
  }, [resetSessionState])

  const startPageSerialized = useMemo(() => serializeStartPage(scope), [scope])
  const globalDefaultReadMode = useMemo(() => normalizeReadMode(settings.default_read_mode), [settings.default_read_mode])
  const activeFeed = useMemo(
    () => (scope.scope === 'feed' && scope.targetId > 0 ? feeds.find((f) => f.id === scope.targetId) ?? null : null),
    [scope.scope, scope.targetId, feeds],
  )
  const scopeUnreadCount = useMemo<number | undefined>(() => {
    if (scope.scope === 'all') return totalUnread
    if (scope.scope === 'pinned') return pinnedUnread
    if (scope.scope === 'feed') return activeFeed?.unread_count
    if (scope.scope === 'folder') {
      let sum = 0
      for (const f of feeds) {
        if (!f.is_archived && f.folder_id === scope.targetId) {
          sum += f.unread_count ?? 0
        }
      }
      return sum
    }
    return undefined
  }, [scope.scope, scope.targetId, totalUnread, pinnedUnread, activeFeed, feeds])

  const hasActiveSearchQuery = debouncedQuery.trim() !== ''
  const useGlobalListSearchActive = Boolean(hasActiveSearchQuery && searchScope === 'all')
  const isFeedArchivedViewActive = Boolean(scope.scope === 'feed' && feedArchivedOnly && !useGlobalListSearchActive)
  const isSemanticSearchModeActive = Boolean(vectorAvailable && searchMode === 'semantic' && hasActiveSearchQuery)

  const markOlderState = useMemo<{ hidden: boolean; disabled: boolean; reason: string }>(() => {
    if (isFeedArchivedViewActive) {
      return { hidden: true, disabled: true, reason: '' }
    }
    if (!serverCapabilities.mark_read_published_before) {
      return { hidden: false, disabled: true, reason: '需升级服务端后可用' }
    }
    if (scope.scope === 'today') {
      return { hidden: false, disabled: true, reason: '今日视图仅包含今天发布的文章，请直接全部标已读' }
    }
    if (scope.scope === 'history') {
      return { hidden: false, disabled: true, reason: '最近阅读按阅读时间排序，不支持按发布时间标已读' }
    }
    if (scope.scope === 'read_later') {
      return { hidden: false, disabled: true, reason: '稍后阅读为长期收藏队列，请手动或使用批量选择处理' }
    }
    if (isSemanticSearchModeActive) {
      return { hidden: false, disabled: true, reason: '语义搜索结果暂不支持按时间标已读，请使用批量选择处理' }
    }
    if (useGlobalListSearchActive) {
      return { hidden: false, disabled: true, reason: '全库搜索包含低噪与已折叠结果，请进入具体订阅或使用批量选择处理' }
    }
    if (loadingEntries) {
      return { hidden: false, disabled: true, reason: '正在加载' }
    }
    if (markReadInFlight) {
      return { hidden: false, disabled: true, reason: '正在处理' }
    }
    const hasLoadedUnread = entries.some((e) => !e.is_read)
    const effectiveOnlyUnreadNow = Boolean(
      viewConfig.only_unread && shouldApplyOnlyUnread(scope.scope, feedArchivedOnly, useGlobalListSearchActive),
    )
    const remaining = effectiveOnlyUnreadNow
      ? Math.max(0, totalEntries - entries.filter((e) => !e.is_read).length)
      : Math.max(0, totalEntries - entries.length)
    const hasUnreadCandidate = hasActiveSearchQuery
      ? hasLoadedUnread || remaining > 0
      : typeof scopeUnreadCount === 'number'
        ? scopeUnreadCount > 0 || hasLoadedUnread
        : hasLoadedUnread || remaining > 0
    if (!hasUnreadCandidate) {
      return { hidden: false, disabled: true, reason: '当前范围暂无未读文章' }
    }
    return { hidden: false, disabled: false, reason: '' }
  }, [
    isFeedArchivedViewActive,
    serverCapabilities.mark_read_published_before,
    scope.scope,
    isSemanticSearchModeActive,
    useGlobalListSearchActive,
    loadingEntries,
    markReadInFlight,
    entries,
    viewConfig.only_unread,
    feedArchivedOnly,
    totalEntries,
    hasActiveSearchQuery,
    scopeUnreadCount,
  ])

  const handleMarkOlderRead = useCallback(
    async (days: 1 | 3 | 7 | 30) => {
      if (markOlderState.hidden || markOlderState.disabled) {
        if (markOlderState.reason) notifyInfo(markOlderState.reason)
        return
      }
      if (markReadInFlightRef.current) return
      const epoch = sessionEpochRef.current
      markReadInFlightRef.current = true
      setMarkReadInFlight(true)
      try {
        await flushScrollMarkQueueRef.current()
        if (sessionEpochRef.current !== epoch) return
        const publishedBefore = new Date(Date.now() - days * 86400_000).toISOString()
        const activeQuery = debouncedQueryRef.current.trim()
        readMutationGenRef.current += 1
        const res = await api.markRead({
          scope: scopeRef.current.scope,
          target_id: scopeRef.current.targetId,
          published_before: publishedBefore,
          before: listLoadedAtRef.current,
          q: activeQuery || undefined,
        })
        if (sessionEpochRef.current !== epoch) return
        clearEntryDetailCache()
        const curSelected = selectedEntryRef.current
        if (curSelected && !curSelected.is_read) {
          void fetchEntryDetailDeduped(curSelected.id)
            .then((fresh) => {
              if (sessionEpochRef.current === epoch && selectedEntryIdRef.current === fresh.id) {
                setSelectedEntry(fresh)
              }
            })
            .catch(() => {})
        }
        await Promise.all([loadEntries(0, false), loadMetadata()])
        if (sessionEpochRef.current !== epoch) return
        consumeMarkReadResult(res, 'older')
      } catch (err) {
        if (sessionEpochRef.current === epoch) notifyError(err)
      } finally {
        markReadInFlightRef.current = false
        setMarkReadInFlight(false)
      }
    },
    [
      markOlderState,
      notifyInfo,
      clearEntryDetailCache,
      fetchEntryDetailDeduped,
      loadEntries,
      loadMetadata,
      consumeMarkReadResult,
      notifyError,
    ],
  )
  const sidebarVisible = !fullscreen && !(sidebarCollapsed && !isMobile) && (!isMobile || activePane === 'sidebar')
  const sidebarRefreshBar = useMemo<RefreshBarState | null>(() => {
    if (refreshStatus?.running) {
      return {
        active: true,
        indeterminate: refreshStatus.total <= 0,
        completed: refreshStatus.completed,
        total: refreshStatus.total,
        label: refreshStatus.total > 0 ? `刷新中 ${refreshStatus.completed}/${refreshStatus.total}` : '刷新中…',
      }
    }
    if (singleRefreshTarget === 'sidebar') {
      return { active: true, indeterminate: true, completed: 0, total: 1, label: '刷新中…' }
    }
    if (refreshSummary?.target === 'sidebar') {
      return { active: false, completed: 1, total: 1, label: refreshSummary.text }
    }
    return null
  }, [refreshStatus, singleRefreshTarget, refreshSummary])

  const listRefreshBar = useMemo<RefreshBarState | null>(() => {
    if (singleRefreshTarget === 'list') {
      return { active: true, indeterminate: true, completed: 0, total: 1, label: '刷新中…' }
    }
    if (!sidebarVisible && refreshStatus?.running) {
      return {
        active: true,
        indeterminate: refreshStatus.total <= 0,
        completed: refreshStatus.completed,
        total: refreshStatus.total,
        label: refreshStatus.total > 0 ? `刷新中 ${refreshStatus.completed}/${refreshStatus.total}` : '刷新中…',
      }
    }
    if (refreshSummary && (refreshSummary.target === 'list' || !sidebarVisible)) {
      return { active: false, completed: 1, total: 1, label: refreshSummary.text }
    }
    return null
  }, [refreshStatus, singleRefreshTarget, refreshSummary, sidebarVisible])

  const handleJumpToFolder = useCallback(
    (folderId: number, folderName: string) => {
      handleSelectScope({ scope: 'folder', targetId: folderId, label: folderName })
    },
    [handleSelectScope],
  )

  const handleDismissOnboarding = useCallback(() => {
    void handleCommitSettings({ onboarding_dismissed: 'true' }).catch(notifyError)
  }, [handleCommitSettings, notifyError])

  const showOnboarding = metadataReady && feeds.length === 0 && settings.onboarding_dismissed !== 'true'

  const paletteCommands = useMemo<CommandPaletteItem[]>(() => {
    const isDarkNow = themeState.isDark
    const isEinkNow = themeState.eink
    return [
      {
        id: 'nav-today',
        group: '导航',
        label: '前往「今日」',
        keywords: 'today 今天 最新',
        run: () => handleSelectScope({ scope: 'today', targetId: 0, label: '今日' }),
      },
      {
        id: 'nav-all',
        group: '导航',
        label: '前往「全部」',
        keywords: 'all 全部文章',
        run: () => handleSelectScope({ scope: 'all', targetId: 0, label: '全部' }),
      },
      {
        id: 'nav-read-later',
        group: '导航',
        label: '前往「稍后阅读」',
        keywords: 'read later 书签 收藏',
        run: () => handleSelectScope({ scope: 'read_later', targetId: 0, label: '稍后阅读' }),
      },
      {
        id: 'nav-annotations',
        group: '导航',
        label: '前往「划线与笔记」',
        keywords: 'annotations 批注 笔记 划线',
        run: () => handleSelectScope({ scope: 'annotations', targetId: 0, label: '划线与笔记' }),
      },
      {
        id: 'nav-history',
        group: '导航',
        label: '前往「最近阅读」',
        keywords: 'history 历史 最近',
        run: () => handleSelectScope({ scope: 'history', targetId: 0, label: '最近阅读' }),
      },
      {
        id: 'act-add-feed',
        group: '操作',
        label: '添加订阅源',
        shortcut: 'A',
        keywords: 'add feed rss 新建',
        run: () => handleOpenAddFeed('feed'),
      },
      {
        id: 'act-clip-web',
        group: '操作',
        label: '剪藏网页到稍后阅读',
        keywords: 'clip url 网页',
        run: () => handleOpenAddFeed('clip'),
      },
      {
        id: 'act-import-opml',
        group: '操作',
        label: '导入 OPML 订阅列表',
        keywords: 'opml import 导入',
        run: () => handleOpenAddFeed('opml'),
      },
      {
        id: 'act-refresh',
        group: '操作',
        label: '刷新当前订阅 / 全部刷新',
        shortcut: 'R',
        keywords: 'refresh reload 刷新',
        run: () => {
          void handleRefresh()
        },
      },
      {
        id: 'act-mark-all-read',
        group: '操作',
        label: '当前列表全部标为已读',
        shortcut: 'Shift+M',
        keywords: 'mark all read 已读 清零',
        run: () => {
          void handleMarkAllRead()
        },
      },
      ...(([1, 3, 7, 30] as const).map((days) => ({
        id: `act-mark-older-${days}d`,
        group: '操作',
        label: `将早于 ${days} 天的未读标为已读`,
        keywords: `mark older read ${days} 天前 清债 已读`,
        run: () => {
          void handleMarkOlderRead(days)
        },
      }))),
      {
        id: 'theme-toggle-polarity',
        group: '外观',
        label: isDarkNow ? '切换到浅色模式' : '切换到深色模式',
        keywords: 'theme light dark 浅色 深色 暗黑',
        run: () => {
          void handleCommitSettings({ theme_mode: isDarkNow ? 'light' : 'dark' }).catch(notifyError)
        },
      },
      {
        id: 'theme-toggle-eink',
        group: '外观',
        label: isEinkNow ? '关闭电子墨水屏模式' : '开启电子墨水屏模式',
        keywords: 'eink 墨水屏 黑白',
        run: () => {
          void handleCommitSettings({ eink_mode: isEinkNow ? 'false' : 'true' }).catch(notifyError)
        },
      },
      {
        id: 'mgmt-ingest-rules',
        group: '管理与设置',
        label: '打开入库与过滤规则',
        keywords: 'rules ingest webhook 折叠 规则',
        run: () => setIngestRulesOpen(true),
      },
      {
        id: 'mgmt-feed-health',
        group: '管理与设置',
        label: '打开订阅源健康度体检',
        keywords: 'health 体检 异常 失败',
        run: () => setFeedHealthOpen(true),
      },
      {
        id: 'mgmt-recovery',
        group: '管理与设置',
        label: '网络恢复与历史补图',
        keywords: 'recovery 恢复 补图 诊断',
        run: () => handleOpenSettings('safety'),
      },
      {
        id: 'mgmt-theme-settings',
        group: '管理与设置',
        label: '外观与独立纸面设置',
        keywords: 'theme paper 主题 纸面 暖沙',
        run: () => handleOpenSettings('theme'),
      },
      {
        id: 'mgmt-settings',
        group: '管理与设置',
        label: '打开设置中心',
        keywords: 'settings 配置',
        run: () => handleOpenSettings('reader'),
      },
      {
        id: 'mgmt-shortcuts',
        group: '管理与设置',
        label: '查看全部键盘快捷键',
        shortcut: '?',
        keywords: 'shortcuts keyboard 快捷键 帮助',
        run: () => handleOpenShortcuts(),
      },
    ]
  }, [
    themeState.isDark,
    themeState.eink,
    handleSelectScope,
    handleOpenAddFeed,
    handleRefresh,
    handleMarkAllRead,
    handleMarkOlderRead,
    handleCommitSettings,
    notifyError,
    handleOpenSettings,
    handleOpenShortcuts,
  ])

  const entryFeed = useMemo(
    () => (selectedEntry && selectedEntry.feed_id > 0 ? feeds.find((f) => f.id === selectedEntry.feed_id) ?? null : null),
    [selectedEntry, feeds],
  )
  const canJumpFromReader = Boolean(
    selectedEntry &&
      selectedEntry.feed_id > 0 &&
      feeds.some((f) => f.id === selectedEntry.feed_id),
  )

  if (!authReady) {
    return (
      <div className="relative flex h-screen flex-col items-center justify-center gap-3 bg-stone-50 dark:bg-zinc-950">
        {isMacDesktopApp() && <div data-tauri-drag-region className="fixed inset-x-0 top-0 h-10" />}
        <Loader2 className="h-6 w-6 animate-spin text-teal-600" />
        <p className="text-xs text-stone-500 dark:text-zinc-400">
          {desktopMode ? '正在探测并连接 FeedWeir 服务器…' : '正在加载讯堰…'}
        </p>
      </div>
    )
  }

  if (authError) {
    return (
      <div className="relative flex h-screen flex-col items-center justify-center gap-3 p-4 text-center">
        {isMacDesktopApp() && <div data-tauri-drag-region className="fixed inset-x-0 top-0 h-10" />}
        <p className="max-w-md whitespace-pre-line text-sm text-red-600 dark:text-red-400">{authError}</p>
        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={checkAuthStatus}
            className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-4 py-2 text-sm font-medium text-white hover:bg-teal-700"
          >
            <RefreshCw className="h-4 w-4" />
            重试连接
          </button>
          {desktopMode && (
            <button
              type="button"
              onClick={() => {
                setDesktopAuthNotice(authError)
                setAuthError('')
                setConnectedUrl('')
                setUser(null)
              }}
              className="inline-flex items-center gap-1.5 rounded-xl border border-stone-300 px-4 py-2 text-sm font-medium hover:bg-stone-100 dark:border-zinc-700 dark:hover:bg-zinc-800"
            >
              <Server className="h-4 w-4" />
              配置服务器
            </button>
          )}
        </div>
      </div>
    )
  }

  if (!user || switchingServer) {
    return (
      <AuthPage
        hasUser={hasUser}
        onAuthenticated={(u) => {
          void clearOfflineUserCaches().finally(() => {
            setHasUser(true)
            setSwitchingServer(false)
            setUser(u)
            setDesktopAuthNotice('')
            if (desktopMode && desktopConfigRef.current.activeProfileId) {
              void updateDesktopConfig((cur) => ({
                ...cur,
                profiles: cur.profiles.map((p) =>
                  p.id === cur.activeProfileId ? { ...p, username: u.username } : p,
                ),
              }))
            }
          })
        }}
        desktop={
          desktopMode
            ? {
                profiles: desktopConfig.profiles,
                activeProfileId: desktopConfig.activeProfileId,
                connectedUrl,
                probing: probingServer,
                initialError: desktopAuthNotice,
                canCancel: Boolean(user && switchingServer),
                onCancel: () => {
                  const snap = switchSnapshotRef.current
                  switchSnapshotRef.current = null
                  desktopConnectSeqRef.current += 1
                  setProbingServer(false)
                  if (snap) {
                    void updateDesktopConfig((cur) => ({ ...cur, activeProfileId: snap.activeProfileId }))
                    setConnectedUrl(snap.connectedUrl)
                    setConnectionMeta(snap.connectionMeta)
                    if (snap.connectedUrl) {
                      void syncActiveConnection(snap.connectedUrl, snap.token)
                    }
                  }
                  setSwitchingServer(false)
                  setDesktopAuthNotice('')
                },
                onSelectProfile: (id) => void handleSelectDesktopProfile(id),
                onSaveAndConnectProfile: handleSaveAndConnectDesktopProfile,
                onDeleteProfile: handleDeleteDesktopProfile,
              }
            : undefined
        }
      />
    )
  }

  const macInsetActive = isMacDesktopApp() && !macFullscreen
  let effectiveSidebarWidth = sidebarWidth
  let effectiveListWidth = listWidth
  if (!isMobile && !fullscreen) {
    const minReader = windowWidth < 840 ? 280 : 320
    const sUsed = sidebarCollapsed ? 0 : effectiveSidebarWidth
    if (sUsed + effectiveListWidth > windowWidth - minReader) {
      const budget = Math.max(260, windowWidth - minReader)
      if (sidebarCollapsed) {
        effectiveListWidth = Math.max(260, budget)
      } else {
        const nextList = Math.max(260, Math.min(effectiveListWidth, Math.round(budget * 0.6)))
        const nextSidebar = Math.max(180, Math.min(effectiveSidebarWidth, budget - nextList))
        effectiveListWidth = nextList
        effectiveSidebarWidth = nextSidebar
      }
    }
  }
  const connectionLabel = connectionMeta
    ? `${connectionMeta.profileName} · ${connectionMeta.source === 'local' ? '内网' : '外网'} ${connectionMeta.latencyMs}ms`
    : ''

  const showMobileThumbBar = Boolean(
    pageMode === 'reader' && isMobile && activePane === 'article' && !fullscreen && selectedEntry,
  )
  const effectivePodcastOffset = pageMode === 'reader' && activePodcast ? podcastBarHeight : 0
  const floatingStackBottom =
    effectivePodcastOffset > 0
      ? `${effectivePodcastOffset + (showMobileThumbBar ? 56 : 0) + 12}px`
      : showMobileThumbBar
        ? 'calc(env(safe-area-inset-bottom) + 68px)'
        : 'calc(env(safe-area-inset-bottom) + 16px)'

  return (
    <div
      style={{ ['--fw-podcast-bar-h' as string]: `${effectivePodcastOffset}px` }}
      className="relative flex h-screen w-screen flex-col overflow-hidden"
    >
      {(toast || undoToast || (handoffBanner && pageMode === 'reader')) && (
        <div
          style={{ bottom: floatingStackBottom }}
          className="pointer-events-none fixed left-4 right-4 z-50 flex flex-col items-end gap-2 sm:left-auto sm:right-4"
        >
          {undoToast && (
            <div
              role="status"
              aria-live="polite"
              onMouseEnter={pauseUndoToast}
              onMouseLeave={resumeUndoToast}
              onFocus={pauseUndoToast}
              onBlur={resumeUndoToast}
              className="pointer-events-auto flex w-full max-w-md items-center gap-3 rounded-2xl border border-stone-200 bg-white px-3.5 py-2.5 text-xs text-stone-900 shadow-xl dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-100 sm:w-auto"
            >
              <div className="min-w-0 flex-1">
                <div className="font-medium">{undoToast.message}</div>
                {undoToast.error && (
                  <div className="mt-0.5 text-[11px] text-red-600 dark:text-red-400">
                    撤销失败：{undoToast.error}
                  </div>
                )}
              </div>
              <button
                type="button"
                disabled={undoToast.undoing}
                onClick={() => void handleUndoMarkRead()}
                className="shrink-0 rounded-lg bg-teal-600 px-2.5 py-1.5 text-[11px] font-medium text-white hover:bg-teal-700 disabled:cursor-not-allowed disabled:opacity-60"
              >
                {undoToast.undoing ? '撤销中…' : '撤销'}
              </button>
              <button
                type="button"
                disabled={undoToast.undoing}
                onClick={dismissUndoToast}
                aria-label="关闭撤销提示"
                className="shrink-0 rounded-lg p-1 text-stone-500 hover:bg-stone-100 disabled:cursor-not-allowed disabled:opacity-40 dark:text-zinc-400 dark:hover:bg-zinc-800"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            </div>
          )}

          {toast && (
            <button
              type="button"
              role="status"
              aria-live="polite"
              onClick={() => {
                clearToastTimer()
                setToast(null)
              }}
              title="点击关闭提示"
              className={`pointer-events-auto max-w-md rounded-xl px-4 py-2 text-left text-xs font-medium text-white shadow-lg transition-all ${
                toast.kind === 'error' ? 'bg-red-600' : 'bg-teal-700 dark:bg-teal-600'
              }`}
            >
              {toast.message}
            </button>
          )}

          {handoffBanner && pageMode === 'reader' && (
            <div
              role="status"
              aria-live="polite"
              className="pointer-events-auto flex w-full max-w-md items-center gap-3 rounded-2xl border border-stone-200 bg-white px-3.5 py-2.5 text-xs shadow-xl dark:border-zinc-700 dark:bg-zinc-900 sm:w-auto"
            >
              <Smartphone className="h-4 w-4 shrink-0 text-teal-600 dark:text-teal-400" />
              <div className="min-w-0 flex-1">
                <div className="truncate font-medium text-stone-900 dark:text-zinc-100">
                  来自「{handoffBanner.deviceLabel}」的阅读接续
                </div>
                <div className="truncate text-[11px] text-stone-500 dark:text-zinc-400">
                  《{handoffBanner.entryTitle}》
                  {handoffBanner.scrollRatio > 0 ? ` · 已读 ${Math.round(handoffBanner.scrollRatio * 100)}%` : ''}
                </div>
              </div>
              <button
                type="button"
                onClick={() => void handleAcceptHandoffBanner()}
                className="shrink-0 rounded-lg bg-teal-600 px-2.5 py-1.5 text-[11px] font-medium text-white hover:bg-teal-700"
              >
                继续阅读
              </button>
              <button
                type="button"
                onClick={handleDismissHandoffBanner}
                aria-label="忽略阅读接续提示"
                className="shrink-0 rounded-lg p-1 text-stone-400 hover:bg-stone-100 hover:text-stone-700 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            </div>
          )}
        </div>
      )}

      <div
        ref={shellRef}
        style={{
          ['--fw-sidebar-w' as string]: `${effectiveSidebarWidth}px`,
          ['--fw-list-w' as string]: `${effectiveListWidth}px`,
        }}
        className="flex min-h-0 flex-1 overflow-hidden"
      >
        {!fullscreen && (!isMobile || activePane === 'sidebar') && (
          <Sidebar
            user={user}
            collapsed={sidebarCollapsed && !isMobile}
            onToggleCollapse={handleToggleSidebarCollapse}
            scope={scope}
            onSelectScope={handleSelectScope}
            folders={folders}
            feeds={feeds}
            tags={tags}
            totalUnread={totalUnread}
            pinnedUnread={pinnedUnread}
            readLaterCount={readLaterCount}
            annotationsCount={annotationsCount}
            showFeedIcons={settings.show_feed_icons !== 'false'}
            showFailedFeedBadge={settings.show_failed_feed_badge !== 'false'}
            onToggleFailedFeedBadge={handleToggleFailedFeedBadge}
            onOpenSettings={handleOpenSettings}
            onOpenFeedHealth={() => setFeedHealthOpen(true)}
            onOpenIngestRules={() => setIngestRulesOpen(true)}
            onOpenGlobalSearch={handleOpenGlobalSearch}
            onOpenFeedSearch={handleOpenFeedSearch}
            onOpenShortcuts={handleOpenShortcuts}
            onOpenAddFeed={handleOpenAddFeed}
            onOpenLocateLink={() => setShareHandoffModal({ mode: 'locate-input' })}
            onShareFeed={(feed) => setShareHandoffModal({ mode: 'share-feed', feed })}
            onCreateFolder={handleCreateFolder}
            onRenameFolder={handleRenameFolder}
            onDeleteFolder={handleDeleteFolder}
            onCreateTag={handleCreateTag}
            onRenameTag={handleRenameTag}
            onDeleteTag={handleDeleteTag}
            onEditFeed={setEditingFeed}
            onOpenArchiveRules={setArchiveRulesFeed}
            onUnsubscribeFeed={setUnsubscribingFeed}
            onTogglePinFeed={handleTogglePinFeed}
            onToggleArchiveFeed={handleToggleArchiveFeed}
            onMoveFeed={(feed, target) => void handleMoveFeed(feed, target)}
            onRefreshFeed={handleRefreshSingleFeed}
            onMarkScopeRead={handleMarkScopeRead}
            onQuickUpdateFeedDefaultView={handleQuickUpdateFeedDefaultView}
            onQuickUpdateFeedMarginNotes={handleQuickUpdateFeedMarginNotes}
            syncedCollapsedFolderIds={settings.collapsed_folder_ids}
            onCollapsedFoldersChange={handleCollapsedFoldersChange}
            globalDefaultReadMode={globalDefaultReadMode}
            onRefreshAll={handleRefreshAll}
            refreshBar={sidebarRefreshBar}
            focusFeedRequest={focusFeedRequest}
            desktopMode={desktopMode}
            macInset={macInsetActive}
            connectionLabel={connectionLabel}
            onSwitchServer={handleSwitchServer}
            onNotifyError={notifyError}
            onNotifyInfo={notifyInfo}
            onLogout={handleLogout}
          />
        )}

        {!fullscreen && (!isMobile || activePane === 'sidebar') && !sidebarCollapsed && (
          <div
            role="separator"
            aria-orientation="vertical"
            aria-label="调整侧边栏宽度"
            title="拖拽调整侧边栏宽度（双击恢复默认）"
            onMouseDown={(e) => {
              if (e.button !== 0) return
              e.preventDefault()
              resizeDragRef.current = {
                pane: 'sidebar',
                startX: e.clientX,
                startWidth: paneWidthsRef.current.sidebarWidth,
              }
              setResizingPane('sidebar')
            }}
            onDoubleClick={() => resetPaneWidth('sidebar')}
            className={`hidden md:block w-1.5 -mx-0.5 z-10 shrink-0 cursor-col-resize select-none transition-colors hover:bg-teal-500/35 ${
              resizingPane === 'sidebar' ? 'bg-teal-500/50' : 'bg-transparent'
            }`}
          />
        )}

        {!fullscreen && (!isMobile || activePane === 'list') && (
          scope.scope === 'annotations' ? (
            <Suspense fallback={null}>
              <AnnotationsList
                annotations={userAnnotations}
                total={userAnnotationsTotal}
                loading={loadingUserAnnotations}
                searchQuery={annotationsQuery}
                onOpenSearch={handleOpenCurrentSearch}
                sidebarCollapsed={sidebarCollapsed}
                macInset={macInsetActive && (isMobile || sidebarCollapsed)}
                selectedEntryId={selectedEntry?.id ?? null}
                selectedAnnotationId={selectedAnnotationId}
                onSearchChange={setAnnotationsQuery}
                onExpandSidebar={handleExpandSidebar}
                onMobileBack={handleMobileBackToSidebar}
                onSelectAnnotation={(item) => {
                  void handleSelectAnnotation(item)
                }}
                onOpenLinkedEntry={(entryId) => {
                  void handleOpenEntryById(entryId)
                }}
                onJumpToFeed={handleJumpToFeed}
                onDeleteAnnotation={handleDeleteUserAnnotation}
                onLoadMore={handleLoadMoreAnnotations}
                exporting={exportingAnnotations}
                exportUnsupportedReason={metadataReady && !serverCapabilities.markdown_export ? '需升级服务端后可用' : ''}
                onExportAllMarkdown={() => void handleExportAllAnnotations()}
              />
            </Suspense>
          ) : (
            <EntryList
              scope={scope}
              entries={entries}
              allTags={tags}
              total={totalEntries}
              scopeUnreadCount={scopeUnreadCount}
              loading={loadingEntries}
              selectedEntryId={selectedEntry?.id ?? null}
              searchQuery={searchQuery}
              searchScope={searchScope}
              searchMode={searchMode}
              vectorAvailable={vectorAvailable}
              onOpenSearch={handleOpenCurrentSearch}
              onSearchChange={setSearchQuery}
              onSearchScopeChange={setSearchScope}
              onSearchModeChange={setSearchMode}
              viewConfig={viewConfig}
              isCustomFeed={isCustomFeed}
              deviceKey={deviceKey}
              sidebarCollapsed={sidebarCollapsed}
              macInset={macInsetActive && (isMobile || sidebarCollapsed)}
              onExpandSidebar={handleExpandSidebar}
              onMobileBack={handleMobileBackToSidebar}
              onSelectEntry={handleSelectEntryFromList}
              onToggleRead={handleToggleRead}
              onToggleReadLater={handleToggleReadLater}
              onToggleArchiveEntry={handleToggleArchiveEntry}
              onToggleEntryTag={handleToggleEntryTag}
              onJumpToFeed={handleJumpToFeed}
              onMarkAboveRead={handleMarkAboveRead}
              onMarkAllRead={handleMarkAllRead}
              onMarkOlderRead={handleMarkOlderRead}
              markOlderState={markOlderState}
              hasActiveSearchQuery={hasActiveSearchQuery}
              onBatchMarkRead={handleBatchMarkRead}
              onBatchAttachTag={handleBatchAttachTag}
              onRefresh={handleRefresh}
              refreshBar={listRefreshBar}
              onUpdateViewConfig={handleUpdateViewConfig}
              onResetFeedOverride={handleResetFeedOverride}
              isStartPage={(settings.start_page || 'all') === startPageSerialized}
              onSetStartPage={handleSetStartPage}
              onLoadMore={handleLoadMore}
              infiniteScrollEnabled={settings.list_infinite_scroll !== 'false'}
              onScrollMarkRead={handleScrollMarkRead}
              activeFeed={activeFeed}
              feedArchivedOnly={feedArchivedOnly}
              onFeedArchivedOnlyChange={setFeedArchivedOnly}
              onEditFeed={setEditingFeed}
              onShareFeed={(feed) => setShareHandoffModal({ mode: 'share-feed', feed })}
              onOpenArchiveRules={setArchiveRulesFeed}
              onTogglePinFeed={handleTogglePinFeed}
              onToggleArchiveFeed={handleToggleArchiveFeed}
              onUnsubscribeFeed={setUnsubscribingFeed}
              einkMode={settings.eink_mode === 'true'}
              mobileOnboardingNode={
                showOnboarding ? (
                  <OnboardingGuide
                    isAdmin={user?.role === 'admin'}
                    settings={settings}
                    onOpenAddFeed={handleOpenAddFeed}
                    onOpenSettings={handleOpenSettings}
                    onQuickSelectTheme={async (patch) => {
                      await handleCommitSettings(patch).catch(notifyError)
                    }}
                    onDismiss={handleDismissOnboarding}
                  />
                ) : undefined
              }
            />
          )
        )}

        {!fullscreen && (!isMobile || activePane === 'list') && (
          <div
            role="separator"
            aria-orientation="vertical"
            aria-label="调整文章列表宽度"
            title="拖拽调整文章列表宽度（双击恢复默认）"
            onMouseDown={(e) => {
              if (e.button !== 0) return
              e.preventDefault()
              resizeDragRef.current = {
                pane: 'list',
                startX: e.clientX,
                startWidth: paneWidthsRef.current.listWidth,
              }
              setResizingPane('list')
            }}
            onDoubleClick={() => resetPaneWidth('list')}
            className={`hidden md:block w-1.5 -mx-0.5 z-10 shrink-0 cursor-col-resize select-none transition-colors hover:bg-teal-500/35 ${
              resizingPane === 'list' ? 'bg-teal-500/50' : 'bg-transparent'
            }`}
          />
        )}

        {(!isMobile || activePane === 'article') && (
          <ArticleReader
            entry={selectedEntry}
            entryFeed={entryFeed}
            globalDefaultReadMode={globalDefaultReadMode}
            allTags={tags}
            settings={settings}
            fullscreen={fullscreen}
            readMode={readMode}
            onChangeReadMode={handleChangeReadMode}
            hasPrev={scope.scope !== 'annotations' && selectedIndex > 0}
            hasNext={scope.scope !== 'annotations' && selectedIndex >= 0 && selectedIndex < entries.length - 1}
            loadingFulltext={loadingFulltext}
            fulltextError={fulltextError}
            onDismissFulltextError={() => setFulltextError(null)}
            loadingContent={loadingEntryDetail}
            archivingMedia={archivingMedia}
            isResizing={resizingPane !== null}
            hasAnyAnnotations={!metadataReady || annotationsCount > 0}
            focusAnnotation={focusAnnotation}
            searchHighlightQuery={
              readerSearchHighlight && selectedEntry && readerSearchHighlight.entryId === selectedEntry.id
                ? readerSearchHighlight.query
                : ''
            }
            onClearSearchHighlight={handleClearReaderSearchHighlight}
            annotationSyncVersion={annotationSyncVersion}
            activePodcastEntryId={activePodcast?.entryId ?? null}
            activePodcastPlaying={activePodcastPlaying}
            macInset={macInsetActive && (isMobile || fullscreen)}
            canJumpToFeed={canJumpFromReader}
            onJumpToFeed={handleJumpToFeed}
            onQuickUpdateFeedDefaultView={handleQuickUpdateFeedDefaultView}
            onQuickUpdateFeedMarginNotes={handleQuickUpdateFeedMarginNotes}
            onEditFeed={setEditingFeed}
            onRefetchFulltext={handleRefetchFulltext}
            onAnnotationsChanged={handleAnnotationsChanged}
            onOpenLinkedEntry={handleOpenEntryById}
            onBackToList={handleBackToList}
            onPrev={handlePrevEntry}
            onNext={handleNextEntry}
            onToggleRead={handleReaderToggleRead}
            onToggleReadLater={handleReaderToggleReadLater}
            onFetchFulltext={handleReaderFetchFulltext}
            onArchiveMedia={handleReaderArchiveMedia}
            syncingSiYuan={syncingSiYuan}
            onSyncToSiYuan={siyuanConfigured ? () => void handleSyncCurrentToSiYuan() : undefined}
            markdownExportState={markdownExportState}
            markdownExporting={markdownExporting}
            onCopyEntryMarkdown={handleCopyEntryMarkdown}
            onDownloadEntryMarkdown={handleDownloadEntryMarkdown}
            onOpenShareHandoff={
              selectedEntry
                ? ({ scrollRatio, selectedQuote }) =>
                    setShareHandoffModal({
                      mode: 'share-entry',
                      entry: selectedEntry,
                      feed: entryFeed,
                      initialPos: Math.round(scrollRatio * 100),
                      initialQuote: selectedQuote,
                    })
                : undefined
            }
            onReadingProgressChange={handleReadingProgressChange}
            pendingHandoffTarget={pendingHandoffTarget}
            onToggleTag={handleToggleTag}
            onSelectTagScope={handleSelectTagScope}
            onOpenCreateTagForEntry={handleCreateTagAndAttachToCurrent}
            ttsToggleSeq={ttsToggleSeq}
            onToggleFullscreen={handleToggleFullscreen}
            onChangeFontSize={handleChangeFontSize}
            onUpdateReadingStyle={handleUpdateReadingStyle}
            onOpenThemeSettings={handleOpenThemeSettings}
            onPlayPodcast={handlePlayPodcast}
            onOverlayStateChange={setReaderOverlayOpen}
            pageScrollReq={readerPageScrollReq}
            emptyStateNode={
              showOnboarding ? (
                <OnboardingGuide
                  isAdmin={user?.role === 'admin'}
                  settings={settings}
                  onOpenAddFeed={handleOpenAddFeed}
                  onOpenSettings={handleOpenSettings}
                  onQuickSelectTheme={async (patch) => {
                    await handleCommitSettings(patch).catch(notifyError)
                  }}
                  onDismiss={handleDismissOnboarding}
                />
              ) : undefined
            }
          />
        )}
      </div>

      {pageMode === 'settings' && (
        <Suspense fallback={null}>
          <SettingsPage
            user={user}
            settings={settings}
            prefersDark={prefersDark}
            initialSection={settingsInitialSection}
            disableEsc={feedbackOpen}
            onBack={handleCloseSettings}
            onCommitSettings={handleCommitSettings}
            onFeedsChanged={() => {
              clearEntryDetailCache()
              const cur = selectedEntryRef.current
              if (cur) {
                const eid = cur.id
                const epoch = sessionEpochRef.current
                void fetchEntryDetailDeduped(eid)
                  .then((fresh) => {
                    if (sessionEpochRef.current === epoch && selectedEntryIdRef.current === eid) {
                      setSelectedEntry(fresh)
                    }
                  })
                  .catch(() => {
                    if (sessionEpochRef.current === epoch && selectedEntryIdRef.current === eid) {
                      entryDetailReqSeqRef.current += 1
                      setLoadingEntryDetail(false)
                      setSelectedEntry(null)
                    }
                  })
              }
              void loadMetadata()
              void loadEntries(0, false)
              if (scopeRef.current.scope === 'annotations') {
                void loadUserAnnotations(0, false)
              }
              setAnnotationSyncVersion((v) => v + 1)
            }}
            onLogout={handleLogout}
            onOpenFeedback={handleOpenFeedback}
            desktopCloseToTray={desktopConfig.closeToTray ?? true}
            onToggleCloseToTray={desktopMode ? handleToggleCloseToTray : undefined}
            connectionLabel={connectionLabel}
          />
        </Suspense>
      )}

      {activePodcast && (
        <div ref={podcastBarWrapRef} className="shrink-0">
          <GlobalPodcastBar
            track={activePodcast}
            playTrigger={podcastPlayTrigger}
            onPlayingChange={setActivePodcastPlaying}
            onOpenEntry={(entryId) => {
              const existing = entries.find((e) => e.id === entryId)
              if (existing) {
                setPageMode('reader')
                openEntryWithDefaultMode(existing)
              } else {
                void fetchEntryDetailDeduped(entryId)
                  .then((fetched) => {
                    setPageMode('reader')
                    openEntryWithDefaultMode(fetched)
                  })
                  .catch(notifyError)
              }
            }}
            onClose={() => setActivePodcast(null)}
          />
        </div>
      )}

      {globalSearch.open && (
        <Suspense fallback={null}>
          <GlobalSearchModal
            open={globalSearch.open}
            initialTab={globalSearch.tab}
            currentScope={scope}
            feedArchivedOnly={feedArchivedOnly}
            vectorAvailable={vectorAvailable}
            archivedFeedIds={archivedFeedIds}
            feeds={feeds}
            folders={folders}
            tags={tags}
            commands={paletteCommands}
            onClose={() => setGlobalSearch((cur) => ({ ...cur, open: false }))}
            onSelectEntry={(entry, highlightQuery) => {
              setReaderSearchHighlight(highlightQuery ? { entryId: entry.id, query: highlightQuery } : null)
              void selectAndOpenEntry(entry)
            }}
            onSelectAnnotation={(item) => {
              setReaderSearchHighlight(null)
              void handleSelectAnnotation(item)
            }}
            onJumpToFeed={handleJumpToFeed}
            onJumpToFolder={handleJumpToFolder}
            onJumpToTag={handleSelectTagScope}
          />
        </Suspense>
      )}
      {shortcutsOpen && (
        <Suspense fallback={null}>
          <ShortcutsModal open={shortcutsOpen} onClose={() => setShortcutsOpen(false)} />
        </Suspense>
      )}
      {feedbackOpen && (
        <Suspense fallback={null}>
          <FeedbackModal open={feedbackOpen} onClose={() => setFeedbackOpen(false)} theme={themeState.summaryLabel} />
        </Suspense>
      )}
      {addFeedOpen && (
        <Suspense fallback={null}>
          <AddFeedModal
            open={addFeedOpen}
            initialTab={addFeedInitialTab}
            folders={folders}
            globalDefaultReadMode={globalDefaultReadMode}
            onClose={() => setAddFeedOpen(false)}
            onAdded={(opts) => {
              if (opts?.createdFeed) {
                const created = opts.createdFeed
                setFeeds((prev) => {
                  const next = prev.some((f) => f.id === created.id)
                    ? prev.map((f) => (f.id === created.id ? created : f))
                    : [...prev, created]
                  feedsRef.current = next
                  return next
                })
                const alreadyOnFeed = scopeRef.current.scope === 'feed' && scopeRef.current.targetId === created.id
                entryDetailReqSeqRef.current += 1
                setLoadingEntryDetail(false)
                setFocusAnnotation(null)
                setSelectedAnnotationId(null)
                setFulltextError(null)
                selectedEntryIdRef.current = null
                pendingAutoOpenFeedIdRef.current = isMobile ? null : created.id
                setFocusFeedRequest((prev) => ({ seq: (prev?.seq ?? 0) + 1, feedId: created.id }))
                setFullscreen(false)
                startTransition(() => {
                  setSearchQuery('')
                  setDebouncedQuery('')
                  setScope({ scope: 'feed', targetId: created.id, label: created.title })
                  setSelectedEntry(null)
                  setActivePane('list')
                })
                if (alreadyOnFeed) {
                  void loadEntries(0, false)
                }
                if (isMobile) {
                  void loadMetadata()
                }
                return
              }
              if (opts?.clippedEntry) {
                const clipped = opts.clippedEntry
                const alreadyCleanReadLater =
                  scopeRef.current.scope === 'read_later' &&
                  !feedArchivedOnlyRef.current &&
                  !debouncedQuery
                setFullscreen(false)
                setSelectedAnnotationId(null)
                setFulltextError(null)
                setSearchQuery('')
                setDebouncedQuery('')
                setFeedArchivedOnly(false)
                setScope({ scope: 'read_later', targetId: 0, label: '稍后阅读' })
                openEntryWithDefaultMode(clipped)
                notifyInfo(opts.clipDuplicate ? '该网页此前已剪藏，已确保受保护并打开' : '网页剪藏成功，正在后台本地化图片')
                void loadMetadata()
                if (alreadyCleanReadLater) {
                  void loadEntries(0, false)
                }
                return
              }
              void loadMetadata()
              void loadEntries(0, false)
              if (opts?.isOpml && opts?.shouldPollRefresh) {
                startRefreshStatusPolling()
              }
            }}
          />
        </Suspense>
      )}
      {editingFeed && (
        <Suspense fallback={null}>
          <FeedEditModal
            feed={editingFeed}
            folders={folders}
            globalDefaultReadMode={globalDefaultReadMode}
            onClose={() => setEditingFeed(null)}
            onRequestUnsubscribe={setUnsubscribingFeed}
            onOpenArchiveRules={setArchiveRulesFeed}
            onUpdated={(updatedFeed) => {
              clearEntryDetailCache()
              const prevFeed = editingFeed
              let nextFeeds = feedsRef.current
              if (updatedFeed) {
                nextFeeds = feedsRef.current.map((f) => (f.id === updatedFeed.id ? updatedFeed : f))
                feedsRef.current = nextFeeds
                setFeeds(nextFeeds)
                if (scopeRef.current.scope === 'feed' && scopeRef.current.targetId === updatedFeed.id && scopeRef.current.label !== updatedFeed.title) {
                  setScope((prev) => (prev.scope === 'feed' && prev.targetId === updatedFeed.id ? { ...prev, label: updatedFeed.title } : prev))
                }
                if (prevFeed) {
                  if (updatedFeed.default_view === 'fulltext' && prevFeed.default_view !== 'fulltext') {
                    promptFulltextBackfill(updatedFeed, 'mode')
                  } else if (updatedFeed.auto_fulltext && !prevFeed.auto_fulltext) {
                    promptFulltextBackfill(updatedFeed, 'auto_fulltext')
                  }
                }
              }
              const cur = selectedEntryRef.current
              if (prevFeed && cur?.feed_id === prevFeed.id) {
                const rulesChanged = Boolean(
                  updatedFeed &&
                    (updatedFeed.scraper_selector !== prevFeed.scraper_selector ||
                      updatedFeed.user_agent !== prevFeed.user_agent ||
                      updatedFeed.has_cookie !== prevFeed.has_cookie),
                )
                const triggeredFulltext =
                  updatedFeed && (updatedFeed.default_view !== prevFeed.default_view || rulesChanged)
                    ? syncCurrentEntryReadMode(prevFeed.id, nextFeeds, rulesChanged)
                    : false
                if (!triggeredFulltext) {
                  const eid = cur.id
                  const epoch = sessionEpochRef.current
                  const detailSeq = ++entryDetailReqSeqRef.current
                  void fetchEntryDetailDeduped(eid)
                    .then((fresh) => {
                      if (
                        sessionEpochRef.current === epoch &&
                        detailSeq === entryDetailReqSeqRef.current &&
                        selectedEntryIdRef.current === eid
                      ) {
                        setSelectedEntry(fresh)
                      }
                    })
                    .catch(() => {})
                }
              }
              void loadMetadata()
              void loadEntries(0, false)
              if (scopeRef.current.scope === 'annotations') {
                void loadUserAnnotations(0, false)
              }
            }}
          />
        </Suspense>
      )}
      {archiveRulesFeed && (
        <Suspense fallback={null}>
          <FeedArchiveRulesModal
            feed={feeds.find((f) => f.id === archiveRulesFeed.id) ?? archiveRulesFeed}
            onClose={() => setArchiveRulesFeed(null)}
            onChanged={() => {
              void pollSyncChanges(true)
              void loadEntries(0, false)
            }}
            onViewArchivedEntries={(targetFeed) => {
              pendingAutoOpenFeedIdRef.current = null
              entryDetailReqSeqRef.current += 1
              setLoadingEntryDetail(false)
              setFocusAnnotation(null)
              setSelectedAnnotationId(null)
              setFulltextError(null)
              setSearchQuery('')
              setDebouncedQuery('')
              if (!isMobile) {
                setSidebarCollapsed(false)
              }
              setFocusFeedRequest((prev) => ({ seq: (prev?.seq ?? 0) + 1, feedId: targetFeed.id }))
              const alreadyOnTarget = scopeRef.current.scope === 'feed' && scopeRef.current.targetId === targetFeed.id
              if (alreadyOnTarget) {
                setFeedArchivedOnly(true)
                setSelectedEntry(null)
                setActivePane('list')
                setFullscreen(false)
                return
              }
              pendingArchivedFeedIdRef.current = targetFeed.id
              startTransition(() => {
                setScope({ scope: 'feed', targetId: targetFeed.id, label: targetFeed.title })
                setFeedArchivedOnly(true)
                setSelectedEntry(null)
                setActivePane('list')
                setFullscreen(false)
              })
            }}
          />
        </Suspense>
      )}
      {feedHealthOpen && (
        <Suspense fallback={null}>
          <FeedHealthModal
            open={feedHealthOpen}
            onClose={() => setFeedHealthOpen(false)}
            showFeedIcons={settings.show_feed_icons !== 'false'}
            onSelectFeed={(feedId) => {
              const target = feedsRef.current.find((f) => f.id === feedId)
              if (!target) return
              if (!isMobile) {
                setSidebarCollapsed(false)
              }
              setFocusFeedRequest((prev) => ({ seq: (prev?.seq ?? 0) + 1, feedId: target.id }))
              setFeedArchivedOnly(false)
              setScope({ scope: 'feed', targetId: target.id, label: target.title })
              setSelectedEntry(null)
              setActivePane('list')
              setFullscreen(false)
            }}
            onRequestUnsubscribe={(feedId) => {
              const target = feedsRef.current.find((f) => f.id === feedId)
              if (target) {
                setUnsubscribingFeed(target)
              }
            }}
            onFeedsChanged={() => {
              void loadMetadata()
              void loadEntries(0, false)
            }}
          />
        </Suspense>
      )}
      {ingestRulesOpen && (
        <Suspense fallback={null}>
          <IngestRulesModal
            open={ingestRulesOpen}
            folders={folders}
            feeds={feeds}
            settings={settings}
            metadataReady={metadataReady}
            crossFeedDedupSupported={serverCapabilities.cross_feed_dedup}
            onCommitSettings={handleCommitSettings}
            onClose={() => setIngestRulesOpen(false)}
            onChanged={() => {
              void loadMetadata()
            }}
          />
        </Suspense>
      )}
      {unsubscribingFeed && (
        <Suspense fallback={null}>
          <UnsubscribeModal
            feed={unsubscribingFeed}
            onClose={() => setUnsubscribingFeed(null)}
            onCompleted={(removedFeed, cleanup) => {
              if (pendingAutoOpenFeedIdRef.current === removedFeed.id) {
                pendingAutoOpenFeedIdRef.current = null
              }
              clearEntryDetailCache()
              if (scope.scope === 'feed' && scope.targetId === removedFeed.id) {
                if (selectedEntryRef.current?.feed_id === removedFeed.id) {
                  entryDetailReqSeqRef.current += 1
                  setLoadingEntryDetail(false)
                  setSelectedEntry(null)
                }
                setScope({ scope: 'all', targetId: 0, label: '全部订阅源' })
              } else if (cleanup !== 'none' && selectedEntryRef.current?.feed_id === removedFeed.id) {
                const cur = selectedEntryRef.current
                if (cleanup === 'all') {
                  entryDetailReqSeqRef.current += 1
                  setLoadingEntryDetail(false)
                  setSelectedEntry(null)
                } else {
                  const eid = cur.id
                  const epoch = sessionEpochRef.current
                  void fetchEntryDetailDeduped(eid)
                    .then((fresh) => {
                      if (sessionEpochRef.current === epoch && selectedEntryIdRef.current === eid) {
                        setSelectedEntry(fresh)
                      }
                    })
                    .catch(() => {
                      if (sessionEpochRef.current === epoch && selectedEntryIdRef.current === eid) {
                        entryDetailReqSeqRef.current += 1
                        setLoadingEntryDetail(false)
                        setSelectedEntry(null)
                      }
                    })
                }
              }
              void loadMetadata()
              void loadEntries(0, false)
              if (cleanup !== 'none') {
                setAnnotationSyncVersion((v) => v + 1)
                if (scopeRef.current.scope === 'annotations') {
                  void loadUserAnnotations(0, false)
                }
              }
            }}
          />
        </Suspense>
      )}
      {shareHandoffModal && (
        <Suspense fallback={null}>
          <ShareHandoffModal
            state={shareHandoffModal}
            shareOrigin={desktopMode && connectedUrl ? connectedUrl : window.location.origin}
            onClose={() => setShareHandoffModal(null)}
            onLocateSubmit={(locator) => void resolveLocator(locator)}
            onNotifyInfo={notifyInfo}
          />
        </Suspense>
      )}

      {locateFallback && (
        <Suspense fallback={null}>
          <LocateFallbackModal
            state={locateFallback}
            busyAction={locateFallbackBusy}
            onClose={() => setLocateFallback(null)}
            onJumpToFeed={() => {
              const target = locateFallback.result.feed
              setLocateFallback(null)
              if (target) {
                setPageMode('reader')
                setFocusFeedRequest((prev) => ({ seq: (prev?.seq ?? 0) + 1, feedId: target.id }))
                setScope({ scope: 'feed', targetId: target.id, label: target.title })
                setSelectedEntry(null)
                setActivePane('list')
              }
            }}
            onRefreshAndRetry={() => {
              const target = locateFallback.result.feed
              const loc = locateFallback.locator
              if (!target) return
              setLocateFallbackBusy('refresh')
              void api
                .refreshFeed(target.id)
                .then(async () => {
                  await loadMetadata()
                  await resolveLocator(loc)
                })
                .catch(notifyError)
                .finally(() => setLocateFallbackBusy(null))
            }}
            onSubscribeFeed={() => {
              const feedUrl = locateFallback.result.feed_url || locateFallback.locator.feedUrl
              const loc = locateFallback.locator
              if (!feedUrl) return
              setLocateFallbackBusy('subscribe')
              void api
                .createFeed({ feed_url: feedUrl })
                .then(async (created) => {
                  await loadMetadata()
                  notifyInfo(`已订阅「${created.title}」`)
                  await resolveLocator({ ...loc, feedId: created.id })
                })
                .catch(notifyError)
                .finally(() => setLocateFallbackBusy(null))
            }}
            onClipArticle={() => {
              const articleUrl = locateFallback.result.article_url || locateFallback.locator.articleUrl
              if (!articleUrl) return
              const epoch = sessionEpochRef.current
              setLocateFallbackBusy('clip')
              void api
                .clipArticle({ url: articleUrl, title: locateFallback.locator.title })
                .then(async (clipped) => {
                  if (sessionEpochRef.current !== epoch) return
                  setLocateFallback(null)
                  await loadMetadata()
                  if (sessionEpochRef.current !== epoch) return
                  setPageMode('reader')
                  openEntryWithDefaultMode(clipped.entry)
                  notifyInfo(clipped.duplicate ? '已在稍后阅读中找到该文章' : '已剪藏到稍后阅读')
                })
                .catch((err) => {
                  if (sessionEpochRef.current === epoch) notifyError(err)
                })
                .finally(() => {
                  if (sessionEpochRef.current === epoch) setLocateFallbackBusy(null)
                })
            }}
          />
        </Suspense>
      )}

      <ActionDialog config={actionDialog} onClose={() => setActionDialog(null)} />
    </div>
  )
}
