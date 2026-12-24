import {
  Archive,
  Bookmark,
  BookOpen,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  Circle,
  Copy,
  ExternalLink,
  FileText,
  Globe,
  Highlighter,
  ListTree,
  Loader2,
  Maximize2,
  MessageSquareText,
  Minimize2,
  Minus,
  MoreVertical,
  Palette,
  Pin,
  Plus,
  RefreshCw,
  Search,
  Send,
  Settings2,
  Share2,
  Tag as TagIcon,
  Trash2,
  Type,
  Volume2,
  VolumeX,
  X,
  ZoomIn,
  ZoomOut,
} from 'lucide-react'
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { api } from '../api/client'
import {
  handleExternalAnchorClick,
  isDesktopApp,
  isInternalMediaProtocolURL,
  isMacDesktopApp,
  openExternalURL,
  resolveMediaURL,
} from '../platform/bridge'
import type { AnnotationColor, Entry, EntryAnnotation, EntryLinksResult, Feed, FeedDefaultView, FeedMarginNotesMode, PodcastTrack, ReadMode, SettingsMap, Tag } from '../types'
import { resolvePaperPreset, resolveThemeState } from '../themes/presets'
import { ANNOTATION_COLORS, applyAnnotationsToDOM, captureSelectionAnchor, type SelectionAnchor } from '../utils/annotations'
import { extractArticleToc, findActiveTocId, type TocItem } from '../utils/articleToc'
import { highlightCodeBlocks } from '../utils/highlight'
import { clientLog } from '../utils/logger'
import { applySearchHighlightsToDOM, clearSearchHighlights, renderHighlightedText } from '../utils/searchHighlight'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'
import {
  ANNOTATION_DISPLAY_MODE_LABELS,
  ANNOTATION_MARK_STYLE_LABELS,
  type AnnotationDisplayMode,
  type AnnotationMarkStyle,
  estimateReadingStats,
  FEED_MARGIN_NOTES_LABELS,
  formatRelativeTime,
  getAnnotationDisplayMode,
  getAnnotationMarkStyle,
  getEffectiveFeedReadMode,
  isMarginNotesEnabled,
  isReaderTocEnabled,
  isSearchProxyURL,
  parseReaderToolbarPins,
  READ_MODE_LABELS,
  rewriteContentImages,
  safeEmbedURL,
  safeExternalURL,
} from '../utils/viewConfig'
import { AnnotationHoverPopup, type PopupAnchorRect } from './AnnotationHoverPopup'
import { MentionText } from './MentionText'
import { MentionTextarea } from './MentionTextarea'
import { AnnotationCommentsSection, ReaderSidePanelBody, type ReaderSidePanelTab } from './ReaderSidePanel'

interface Props {
  entry: Entry | null
  entryFeed?: Feed | null
  globalDefaultReadMode?: ReadMode
  allTags: Tag[]
  settings: SettingsMap
  fullscreen: boolean
  readMode: ReadMode
  onChangeReadMode: (mode: ReadMode) => void
  hasPrev: boolean
  hasNext: boolean
  nextEntry?: Entry | null
  loadingFulltext: boolean
  fulltextError?: { entryId: number; message: string } | null
  onDismissFulltextError?: () => void
  loadingContent?: boolean
  archivingMedia: boolean
  isResizing?: boolean
  hasAnyAnnotations?: boolean
  focusAnnotation?: { id: number; viewMode: 'feed' | 'fulltext'; seq: number } | null
  searchHighlightQuery?: string
  onClearSearchHighlight?: () => void
  annotationSyncVersion?: number
  activePodcastEntryId?: number | null
  activePodcastPlaying?: boolean
  macInset?: boolean
  canJumpToFeed?: boolean
  onJumpToFeed?: (feedId: number, feedTitle: string, opts?: { keepEntry?: boolean }) => void
  onQuickUpdateFeedDefaultView?: (feed: Feed, defaultView: FeedDefaultView) => void
  onQuickUpdateFeedMarginNotes?: (feed: Feed, mode: FeedMarginNotesMode) => void
  onEditFeed?: (feed: Feed) => void
  onTogglePinFeed?: (feed: Feed) => void
  onRefetchFulltext?: () => void
  onAnnotationsChanged?: () => void
  onOpenLinkedEntry?: (entryId: number) => void
  onBackToList: () => void
  onPrev: () => void
  onNext: () => void
  onToggleRead: () => void
  onToggleReadLater: () => void
  onFetchFulltext: () => void
  onArchiveMedia: () => void
  syncingSiYuan?: boolean
  onSyncToSiYuan?: () => void
  onOpenShareHandoff?: (info: { scrollRatio: number; selectedQuote: string }) => void
  onReadingProgressChange?: (entryId: number, ratio: number, mode: ReadMode) => void
  pendingHandoffTarget?: { entryId: number; ratio?: number; quote?: string; seq: number } | null
  onToggleTag: (tagId: number, attached: boolean) => void
  onSelectTagScope?: (tag: Tag) => void
  onOpenCreateTagForEntry?: () => void
  ttsToggleSeq?: number
  onToggleFullscreen: () => void
  onChangeFontSize: (delta: number) => void
  onUpdateReadingStyle: (patch: SettingsMap) => void
  onOpenThemeSettings?: () => void
  onPlayPodcast: (track: PodcastTrack) => void
  onOverlayStateChange?: (blocking: boolean) => void
  pageScrollReq?: { seq: number; dir: 1 | -1 } | null
  emptyStateNode?: React.ReactNode
}

const READER_SIDE_PANEL_TAB_KEY = 'feedweir.reader_side_panel_tab'
const READER_SCROLL_STORAGE_KEY = 'feedweir.reader_scroll_v1'
const READER_SCROLL_CACHE_LIMIT = 30

interface SavedScrollMap {
  [key: string]: { top: number; ts: number }
}

function loadSavedScrollMap(): SavedScrollMap {
  try {
    const raw = window.sessionStorage.getItem(READER_SCROLL_STORAGE_KEY)
    if (!raw) return {}
    const parsed = JSON.parse(raw) as unknown
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {}
    return parsed as SavedScrollMap
  } catch {
    return {}
  }
}

function getSavedScrollTop(entryId: number, mode: ReadMode): number {
  const key = `${entryId}:${mode}`
  const rec = loadSavedScrollMap()[key]
  if (!rec || typeof rec.top !== 'number' || !Number.isFinite(rec.top) || rec.top <= 0) {
    return 0
  }
  return rec.top
}

function saveScrollTop(entryId: number, mode: ReadMode, top: number): void {
  try {
    const map = loadSavedScrollMap()
    const key = `${entryId}:${mode}`
    const rounded = Math.max(0, Math.round(top))
    if (rounded <= 0) {
      if (!(key in map)) return
      delete map[key]
    } else {
      map[key] = { top: rounded, ts: Date.now() }
    }
    const entries = Object.entries(map)
    if (entries.length > READER_SCROLL_CACHE_LIMIT) {
      entries.sort((a, b) => (b[1]?.ts ?? 0) - (a[1]?.ts ?? 0))
      const trimmed: SavedScrollMap = {}
      for (const [k, v] of entries.slice(0, READER_SCROLL_CACHE_LIMIT)) {
        trimmed[k] = v
      }
      window.sessionStorage.setItem(READER_SCROLL_STORAGE_KEY, JSON.stringify(trimmed))
      return
    }
    window.sessionStorage.setItem(READER_SCROLL_STORAGE_KEY, JSON.stringify(map))
  } catch {
    // ignore storage quota/privacy failures
  }
}

function parseSidePanelTab(raw: string | null | undefined): ReaderSidePanelTab | null {
  if (raw === 'toc' || raw === 'annotations') return raw
  return null
}

function loadCachedSidePanelTab(): ReaderSidePanelTab | null {
  try {
    return parseSidePanelTab(window.localStorage.getItem(READER_SIDE_PANEL_TAB_KEY))
  } catch {
    return null
  }
}

function saveCachedSidePanelTab(tab: ReaderSidePanelTab | null) {
  try {
    window.localStorage.setItem(READER_SIDE_PANEL_TAB_KEY, tab ?? '')
  } catch {
    // ignore storage failures
  }
}

export const ArticleReader = memo(function ArticleReader({
  entry,
  entryFeed,
  globalDefaultReadMode = 'feed',
  allTags,
  settings,
  fullscreen,
  readMode,
  onChangeReadMode,
  hasPrev,
  hasNext,
  nextEntry = null,
  loadingFulltext,
  fulltextError = null,
  onDismissFulltextError,
  loadingContent,
  archivingMedia,
  isResizing,
  hasAnyAnnotations: _hasAnyAnnotations = true,
  focusAnnotation,
  searchHighlightQuery = '',
  onClearSearchHighlight,
  annotationSyncVersion = 0,
  activePodcastEntryId,
  activePodcastPlaying = false,
  macInset,
  canJumpToFeed,
  onJumpToFeed,
  onQuickUpdateFeedDefaultView,
  onQuickUpdateFeedMarginNotes,
  onEditFeed,
  onTogglePinFeed,
  onRefetchFulltext,
  onAnnotationsChanged,
  onOpenLinkedEntry,
  onBackToList,
  onPrev,
  onNext,
  onToggleRead,
  onToggleReadLater,
  onFetchFulltext,
  onArchiveMedia,
  syncingSiYuan = false,
  onSyncToSiYuan,
  onOpenShareHandoff,
  onReadingProgressChange,
  pendingHandoffTarget = null,
  onToggleTag,
  onSelectTagScope,
  onOpenCreateTagForEntry,
  ttsToggleSeq = 0,
  onToggleFullscreen,
  onChangeFontSize,
  onUpdateReadingStyle,
  onOpenThemeSettings,
  onPlayPodcast,
  onOverlayStateChange,
  pageScrollReq = null,
  emptyStateNode,
}: Props) {
  const mainRef = useRef<HTMLElement | null>(null)
  const scrollRef = useRef<HTMLDivElement | null>(null)
  const articleTitleRef = useRef<HTMLDivElement | null>(null)
  const proseRef = useRef<HTMLDivElement | null>(null)
  const bodyWrapRef = useRef<HTMLDivElement | null>(null)
  const [showStickyTitle, setShowStickyTitle] = useState(false)
  const edgeSwipeRef = useRef<{ x: number; y: number } | null>(null)
  const marginRailRef = useRef<HTMLDivElement | null>(null)
  const marginCardRefs = useRef<Map<number, HTMLDivElement>>(new Map())
  const progressFillRef = useRef<HTMLDivElement | null>(null)
  const [readerWidth, setReaderWidth] = useState<number>(0)
  const [dragPanelWidth, setDragPanelWidth] = useState<number | null>(null)
  const panelResizeCleanupRef = useRef<(() => void) | null>(null)
  const [marginPositions, setMarginPositions] = useState<Record<number, number>>({})
  const [marginRailMinHeight, setMarginRailMinHeight] = useState(0)
  const [activeAnnotationId, setActiveAnnotationId] = useState<number | null>(null)
  const activeAnnTimerRef = useRef<number | null>(null)
  const [highlightLayoutSeq, setHighlightLayoutSeq] = useState(0)
  const searchHitsRef = useRef<HTMLElement[]>([])
  const autoScrolledSearchKeyRef = useRef('')
  const [searchHitCount, setSearchHitCount] = useState(0)
  const [activeSearchHitIdx, setActiveSearchHitIdx] = useState(0)
  const lastScrollTop = useRef(0)
  const scrollRafRef = useRef<number | null>(null)
  const scrollSaveTimerRef = useRef<number | null>(null)
  const pendingScrollSaveRef = useRef<{ entryId: number; mode: ReadMode; top: number } | null>(null)
  const lastProgressReportRef = useRef<{ entryId: number; mode: ReadMode; ratio: number; ts: number }>({
    entryId: 0,
    mode: 'feed',
    ratio: 0,
    ts: 0,
  })
  const handledHandoffSeqRef = useRef<number>(0)
  const restoredScrollKeyRef = useRef('')
  const hasSearchHighlightRef = useRef(false)
  const toolbarToggleLockUntilRef = useRef(0)
  const toolbarHiddenRef = useRef(false)
  const [toolbarHidden, setToolbarHidden] = useState(false)
  const [tagMenuOpen, setTagMenuOpen] = useState(false)
  const [styleMenuOpen, setStyleMenuOpen] = useState(false)
  const [moreMenuOpen, setMoreMenuOpen] = useState(false)
  const [copiedUrl, setCopiedUrl] = useState(false)
  const copiedTimerRef = useRef<number | null>(null)
  const tagMenuRef = useRef<HTMLDivElement | null>(null)
  const styleMenuRef = useRef<HTMLDivElement | null>(null)
  const mobileStyleBtnRef = useRef<HTMLButtonElement | null>(null)
  const moreMenuRef = useRef<HTMLDivElement | null>(null)
  const lastHandledPageScrollSeqRef = useRef(0)
  const anyHeaderMenuOpen = tagMenuOpen || styleMenuOpen || moreMenuOpen
  const anyHeaderMenuOpenRef = useRef(anyHeaderMenuOpen)
  anyHeaderMenuOpenRef.current = anyHeaderMenuOpen
  const [speaking, setSpeaking] = useState(false)
  const speakingRef = useRef(speaking)
  speakingRef.current = speaking
  const lastTtsSeqRef = useRef(ttsToggleSeq)
  const [lightboxURL, setLightboxURL] = useState<string | null>(null)
  const [lightboxOrigURL, setLightboxOrigURL] = useState<string | null>(null)
  const [lightboxItems, setLightboxItems] = useState<Array<{ src: string; orig: string | null }>>([])
  const [lightboxIndex, setLightboxIndex] = useState(0)
  const [lightboxZoomed, setLightboxZoomed] = useState(false)
  const [lightboxError, setLightboxError] = useState(false)
  const [confirmDeleteNoteId, setConfirmDeleteNoteId] = useState<number | null>(null)
  const noteModalRef = useRef<HTMLFormElement | null>(null)
  const lightboxRef = useRef<HTMLDivElement | null>(null)
  const flushCommentEditRef = useRef<(() => Promise<boolean>) | null>(null)

  // Text highlights & notes state
  const currentEntryIdRef = useRef<number | undefined>(entry?.id)
  currentEntryIdRef.current = entry?.id
  const annotationReqSeqRef = useRef(0)
  const savingAnnotationRef = useRef(false)
  const pendingJumpAnnotationIdRef = useRef<number | null>(null)
  const handledFocusSeqRef = useRef<number | null>(null)
  const annotationsLoadedEntryIdRef = useRef<number | null>(null)
  const mouseupTimerRef = useRef<number | null>(null)
  const pulseTimerRef = useRef<number | null>(null)
  const [highlightVersion, setHighlightVersion] = useState(0)
  const [annotations, setAnnotations] = useState<EntryAnnotation[]>([])
  const [persistedPanelTab, setPersistedPanelTab] = useState<ReaderSidePanelTab | null>(() =>
    settings.reader_side_panel_tab !== undefined
      ? parseSidePanelTab(settings.reader_side_panel_tab)
      : loadCachedSidePanelTab(),
  )
  const [transientPanelTab, setTransientPanelTab] = useState<ReaderSidePanelTab | null>(null)
  const [optimisticPinned, setOptimisticPinned] = useState<boolean | null>(null)
  const lastSyncedSidePanelTabRef = useRef<string | undefined>(settings.reader_side_panel_tab)
  const sidePanelTabRef = useRef<ReaderSidePanelTab | null>(null)
  const [tocItems, setTocItems] = useState<TocItem[]>([])
  const tocItemsRef = useRef<TocItem[]>([])
  tocItemsRef.current = tocItems
  const [activeTocId, setActiveTocId] = useState<string | null>(null)
  const tocPinnedIdRef = useRef<string | null>(null)
  const tocStabilizeCleanupRef = useRef<(() => void) | null>(null)
  const cancelTocJumpStabilizer = useCallback((clearPin = false) => {
    tocStabilizeCleanupRef.current?.()
    tocStabilizeCleanupRef.current = null
    if (clearPin) {
      tocPinnedIdRef.current = null
    }
  }, [])
  const [hoverPopup, setHoverPopup] = useState<{
    annotationId: number
    anchorRect: PopupAnchorRect
    touch: boolean
  } | null>(null)
  const hoverPopupRef = useRef(hoverPopup)
  hoverPopupRef.current = hoverPopup
  const hoverEnterTimerRef = useRef<number | null>(null)
  const hoverLeaveTimerRef = useRef<number | null>(null)
  const clearHoverTimers = useCallback(() => {
    if (hoverEnterTimerRef.current !== null) {
      window.clearTimeout(hoverEnterTimerRef.current)
      hoverEnterTimerRef.current = null
    }
    if (hoverLeaveTimerRef.current !== null) {
      window.clearTimeout(hoverLeaveTimerRef.current)
      hoverLeaveTimerRef.current = null
    }
  }, [])
  const [selectionAnchor, setSelectionAnchor] = useState<SelectionAnchor | null>(null)
  const selectionAnchorRef = useRef<SelectionAnchor | null>(null)
  selectionAnchorRef.current = selectionAnchor
  const [noteModal, setNoteModal] = useState<{
    mode: 'create' | 'edit'
    annotationId?: number
    viewMode: 'feed' | 'fulltext'
    quote_text: string
    prefix_context: string
    suffix_context: string
    color: AnnotationColor
    note: string
  } | null>(null)
  const [savingAnnotation, setSavingAnnotation] = useState(false)
  const [annotationErr, setAnnotationErr] = useState('')
  const [annotationsLoadErr, setAnnotationsLoadErr] = useState('')
  const [entryLinks, setEntryLinks] = useState<EntryLinksResult>({ outgoing: [], incoming: [] })
  const [linksLoadErr, setLinksLoadErr] = useState('')
  const [savingLink, setSavingLink] = useState(false)
  const linksReqSeqRef = useRef(0)
  const savingLinkRef = useRef(false)
  const selectionChangeTimerRef = useRef<number | null>(null)

  const fontSize = Number(settings.font_size || 17)
  const fontFamily = settings.font_family || 'sans'
  const lineHeight = Number(settings.line_height || 1.78)
  const contentWidthRaw = settings.content_width ?? '720'
  const isAdaptiveWidth = contentWidthRaw === '0' || Number(contentWidthRaw) === 0
  const contentWidth = isAdaptiveWidth ? 0 : Number(contentWidthRaw) || 720
  const isPanelPinned = optimisticPinned ?? (settings.annotations_panel_pinned === 'true')
  const isPanelPinnedRef = useRef(isPanelPinned)
  isPanelPinnedRef.current = isPanelPinned
  const savedPanelWidth = Math.max(260, Math.min(480, Number(settings.annotations_panel_width || 320) || 320))
  const panelWidth = dragPanelWidth ?? savedPanelWidth
  const canPinPanel = readerWidth >= 760
  const canDockPanel = canPinPanel && readMode !== 'embed'
  const canDockPanelRef = useRef(canDockPanel)
  canDockPanelRef.current = canDockPanel
  const canShowMarginRail = readerWidth >= 820
  const annotationMarkStyle: AnnotationMarkStyle = getAnnotationMarkStyle(settings)
  const annotationDisplayMode: AnnotationDisplayMode = getAnnotationDisplayMode(settings)
  const tocEnabled = isReaderTocEnabled(settings)
  const effectiveTocEnabled = tocEnabled && readMode !== 'embed'
  const dockedCandidateTab: ReaderSidePanelTab | null =
    canDockPanel && isPanelPinned
      ? (persistedPanelTab === 'toc' && !effectiveTocEnabled ? null : persistedPanelTab)
      : null
  const transientCandidateTab: ReaderSidePanelTab | null =
    transientPanelTab === 'toc' && !effectiveTocEnabled ? null : transientPanelTab
  const isDockedPanel = Boolean(entry && dockedCandidateTab !== null)
  const effectiveSidePanelTab: ReaderSidePanelTab | null = dockedCandidateTab ?? transientCandidateTab
  sidePanelTabRef.current = effectiveSidePanelTab

  // Clear optimistic pin override once server settings reconcile.
  useEffect(() => {
    setOptimisticPinned(null)
  }, [settings])

  // Sync persisted side-panel preference when settings finish hydrating or change from another device.
  useEffect(() => {
    const remote = settings.reader_side_panel_tab
    if (remote === undefined || remote === lastSyncedSidePanelTabRef.current) return
    lastSyncedSidePanelTabRef.current = remote
    const parsed = parseSidePanelTab(remote)
    setPersistedPanelTab(parsed)
    saveCachedSidePanelTab(parsed)
  }, [settings.reader_side_panel_tab])

  // Clear any transient drawer when docked panel takes over on wide viewports.
  useEffect(() => {
    if (isDockedPanel) {
      setTransientPanelTab(null)
    }
  }, [isDockedPanel])

  const updateSidePanelTab = useCallback(
    (next: ReaderSidePanelTab | null, opts?: { autoPinOnWide?: boolean }) => {
      // Narrow viewports and embed mode only use transient floating drawer and never mutate persisted preference.
      if (!canDockPanelRef.current) {
        setTransientPanelTab(next)
        return
      }
      if (next === null) {
        setTransientPanelTab(null)
        if (isPanelPinnedRef.current) {
          setPersistedPanelTab(null)
          lastSyncedSidePanelTabRef.current = ''
          saveCachedSidePanelTab(null)
          onUpdateReadingStyle({ reader_side_panel_tab: '' })
        }
        return
      }
      const willPin = Boolean(opts?.autoPinOnWide && !isPanelPinnedRef.current)
      if (isPanelPinnedRef.current || willPin) {
        setTransientPanelTab(null)
        setPersistedPanelTab(next)
        lastSyncedSidePanelTabRef.current = next
        saveCachedSidePanelTab(next)
        const patch: SettingsMap = { reader_side_panel_tab: next }
        if (willPin) {
          setOptimisticPinned(true)
          patch.annotations_panel_pinned = 'true'
        }
        onUpdateReadingStyle(patch)
        return
      }
      setTransientPanelTab(next)
    },
    [onUpdateReadingStyle],
  )

  const handleTogglePanelPin = useCallback(() => {
    const nextPinned = !isPanelPinnedRef.current
    const currentTab = sidePanelTabRef.current
    setOptimisticPinned(nextPinned)
    if (nextPinned) {
      const persistedTab = currentTab ?? ''
      setTransientPanelTab(null)
      setPersistedPanelTab(currentTab)
      lastSyncedSidePanelTabRef.current = persistedTab
      saveCachedSidePanelTab(currentTab)
      onUpdateReadingStyle({
        annotations_panel_pinned: 'true',
        reader_side_panel_tab: persistedTab,
      })
    } else {
      // Keep the currently open panel visible as a transient drawer for this article, without auto-popping on reload.
      setPersistedPanelTab(null)
      setTransientPanelTab(currentTab)
      lastSyncedSidePanelTabRef.current = ''
      saveCachedSidePanelTab(null)
      onUpdateReadingStyle({
        annotations_panel_pinned: 'false',
        reader_side_panel_tab: '',
      })
    }
  }, [onUpdateReadingStyle])
  const marginNotesEnabled = isMarginNotesEnabled(entryFeed, settings)
  const einkMode = settings.eink_mode === 'true'
  const currentThemeMode =
    settings.theme_mode === 'light' || settings.theme_mode === 'dark' || settings.theme_mode === 'auto'
      ? settings.theme_mode
      : settings.theme === 'dark'
        ? 'dark'
        : settings.theme === 'light' || settings.theme === 'sepia'
          ? 'light'
          : 'auto'
  const lazyLoad = settings.lazy_load_images !== 'false'
  const hideToolbarOnScroll = settings.hide_toolbar_on_scroll === 'true'
  const showReadingProgress = settings.show_reading_progress === 'true'
  const clickToPage = settings.click_to_page === 'true'
  const wrapCode = settings.wrap_code_blocks !== 'false'
  const customCSS = settings.custom_css || ''
  const prefersDark =
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia('(prefers-color-scheme: dark)').matches
      : false
  const resolvedTheme = useMemo(() => resolveThemeState(settings, prefersDark), [settings, prefersDark])
  const paperPreset = useMemo(() => resolvePaperPreset(settings, resolvedTheme), [settings, resolvedTheme])
  const paperStyleVars = useMemo(() => {
    if (!paperPreset) return undefined
    return {
      ['--fw-paper-bg' as string]: paperPreset.bg,
      ['--fw-paper-surface' as string]: paperPreset.surface,
      ['--fw-paper-text' as string]: paperPreset.text,
      ['--fw-paper-secondary' as string]: paperPreset.muted,
      ['--fw-paper-tertiary' as string]: `color-mix(in srgb, ${paperPreset.muted} 68%, ${paperPreset.bg})`,
      ['--fw-paper-border' as string]: paperPreset.border,
      ['--fw-paper-accent' as string]: paperPreset.accent,
      ['--fw-paper-accent-soft' as string]: paperPreset.accentSoft,
      ['--fw-paper-code-bg' as string]: paperPreset.codeBg,
    } as React.CSSProperties
  }, [paperPreset])
  const pinnedToolbarIds = useMemo(
    () => parseReaderToolbarPins(settings.reader_toolbar_pins),
    [settings.reader_toolbar_pins],
  )
  const pinnedToolbarSet = useMemo(() => new Set(pinnedToolbarIds), [pinnedToolbarIds])

  useEffect(() => {
    setShowStickyTitle(false)
    toolbarHiddenRef.current = false
    setToolbarHidden(false)
    if (progressFillRef.current) {
      progressFillRef.current.style.transform = 'scaleX(0)'
    }
    setTagMenuOpen(false)
    setStyleMenuOpen(false)
    setMoreMenuOpen(false)
    setCopiedUrl(false)
    if (copiedTimerRef.current !== null) {
      window.clearTimeout(copiedTimerRef.current)
      copiedTimerRef.current = null
    }
    setLightboxURL(null)
    setLightboxError(false)
    setSelectionAnchor(null)
    setHoverPopup(null)
    if (hoverEnterTimerRef.current !== null) {
      window.clearTimeout(hoverEnterTimerRef.current)
      hoverEnterTimerRef.current = null
    }
    if (hoverLeaveTimerRef.current !== null) {
      window.clearTimeout(hoverLeaveTimerRef.current)
      hoverLeaveTimerRef.current = null
    }
    setTransientPanelTab(null)
    setTocItems([])
    setActiveTocId(null)
    cancelTocJumpStabilizer(true)
    setNoteModal(null)
    setAnnotationErr('')
    setAnnotationsLoadErr('')
    setAnnotations([])
    setEntryLinks({ outgoing: [], incoming: [] })
    setLinksLoadErr('')
    annotationsLoadedEntryIdRef.current = null
    pendingJumpAnnotationIdRef.current = null
    if (mouseupTimerRef.current !== null) {
      window.clearTimeout(mouseupTimerRef.current)
      mouseupTimerRef.current = null
    }
    if (selectionChangeTimerRef.current !== null) {
      window.clearTimeout(selectionChangeTimerRef.current)
      selectionChangeTimerRef.current = null
    }
    if (pulseTimerRef.current !== null) {
      window.clearTimeout(pulseTimerRef.current)
      pulseTimerRef.current = null
    }
    if (activeAnnTimerRef.current !== null) {
      window.clearTimeout(activeAnnTimerRef.current)
      activeAnnTimerRef.current = null
    }
    setActiveAnnotationId(null)
    searchHitsRef.current = []
    autoScrolledSearchKeyRef.current = ''
    setSearchHitCount(0)
    setActiveSearchHitIdx(0)
    if (scrollRafRef.current !== null) {
      window.cancelAnimationFrame(scrollRafRef.current)
      scrollRafRef.current = null
    }
    if (scrollSaveTimerRef.current !== null) {
      window.clearTimeout(scrollSaveTimerRef.current)
      scrollSaveTimerRef.current = null
    }
    if (pendingScrollSaveRef.current) {
      const p = pendingScrollSaveRef.current
      pendingScrollSaveRef.current = null
      saveScrollTop(p.entryId, p.mode, p.top)
    }
    restoredScrollKeyRef.current = ''
    toolbarToggleLockUntilRef.current = 0
    lastScrollTop.current = 0
    if (scrollRef.current) {
      scrollRef.current.scrollTop = 0
    }
    window.speechSynthesis?.cancel()
    setSpeaking(false)
  }, [entry?.id])

  const scrollAndPulseMark = useCallback((el: HTMLElement) => {
    el.scrollIntoView({ behavior: 'smooth', block: 'center' })
    el.classList.add('fw-hl-pulse')
    if (pulseTimerRef.current !== null) {
      window.clearTimeout(pulseTimerRef.current)
    }
    pulseTimerRef.current = window.setTimeout(() => {
      pulseTimerRef.current = null
      el.classList.remove('fw-hl-pulse')
    }, 1400)
  }, [])

  const focusAnnotationRef = useRef(focusAnnotation)
  focusAnnotationRef.current = focusAnnotation

  // Reset scroll-hide state when switching into embed mode or toggling hide-on-scroll
  useEffect(() => {
    lastScrollTop.current = scrollRef.current?.scrollTop ?? 0
    if (readMode === 'embed' || !hideToolbarOnScroll) {
      toolbarHiddenRef.current = false
      setToolbarHidden(false)
    }
  }, [readMode, hideToolbarOnScroll])

  const loadAnnotationsForEntry = useCallback((targetId: number | undefined) => {
    const seq = ++annotationReqSeqRef.current
    if (!targetId) {
      annotationsLoadedEntryIdRef.current = null
      setAnnotationsLoadErr('')
      setAnnotations([])
      return
    }
    setAnnotationsLoadErr('')
    void api
      .listAnnotations(targetId)
      .then((res) => {
        if (seq === annotationReqSeqRef.current) {
          annotationsLoadedEntryIdRef.current = targetId
          setAnnotationsLoadErr('')
          setAnnotations(res.annotations || [])
        }
      })
      .catch((err) => {
        if (seq === annotationReqSeqRef.current) {
          annotationsLoadedEntryIdRef.current = targetId
          setAnnotationsLoadErr((err as Error).message || '加载划线与笔记失败')
        }
      })
  }, [])

  const loadLinksForEntry = useCallback((targetId: number | undefined) => {
    const seq = ++linksReqSeqRef.current
    if (!targetId) {
      setLinksLoadErr('')
      setEntryLinks({ outgoing: [], incoming: [] })
      return
    }
    setLinksLoadErr('')
    void api
      .listEntryLinks(targetId)
      .then((res) => {
        if (seq === linksReqSeqRef.current) {
          setLinksLoadErr('')
          setEntryLinks({
            outgoing: res.outgoing || [],
            incoming: res.incoming || [],
          })
        }
      })
      .catch((err) => {
        if (seq === linksReqSeqRef.current) {
          setLinksLoadErr((err as Error).message || '加载文章关联失败')
        }
      })
  }, [])

  // Load highlights, notes, and article links when entry switches or external annotation sync occurs
  useEffect(() => {
    loadAnnotationsForEntry(entry?.id)
    loadLinksForEntry(entry?.id)
  }, [entry?.id, annotationSyncVersion, loadAnnotationsForEntry, loadLinksForEntry])

  useEffect(() => {
    if (!focusAnnotation || !entry) return
    if (handledFocusSeqRef.current === focusAnnotation.seq) return
    if (focusAnnotation.viewMode === 'fulltext' && !entry.has_fulltext && loadingContent) {
      return
    }
    pendingJumpAnnotationIdRef.current = focusAnnotation.id
    const targetMode: ReadMode = focusAnnotation.viewMode === 'fulltext' && entry.has_fulltext ? 'fulltext' : 'feed'
    if (readMode !== targetMode) {
      onChangeReadMode(targetMode)
      return
    }
    handledFocusSeqRef.current = focusAnnotation.seq
    const el = proseRef.current?.querySelector<HTMLElement>(`mark[data-annotation-id="${focusAnnotation.id}"]`)
    if (el) {
      pendingJumpAnnotationIdRef.current = null
      scrollAndPulseMark(el)
    }
  }, [focusAnnotation, entry?.id, entry?.has_fulltext, loadingContent, readMode, onChangeReadMode, scrollAndPulseMark])

  useModalFocusTrap(noteModalRef, Boolean(noteModal))
  useModalFocusTrap(lightboxRef, Boolean(lightboxURL))

  useEffect(() => {
    setConfirmDeleteNoteId(null)
  }, [noteModal?.annotationId, noteModal?.mode])

  useEffect(() => {
    if (!noteModal && !selectionAnchor) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing) {
        if (document.querySelector('[data-fw-mention-open="1"]')) return
        e.stopPropagation()
        e.stopImmediatePropagation()
        setSelectionAnchor(null)
        if (!savingAnnotationRef.current) {
          setNoteModal(null)
        }
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [noteModal, selectionAnchor])

  useEffect(() => {
    if (!anyHeaderMenuOpen) return
    const closeAll = () => {
      setTagMenuOpen(false)
      setStyleMenuOpen(false)
      setMoreMenuOpen(false)
    }
    const onPointerOrContext = (e: Event) => {
      const target = e.target as Node | null
      if (!target) return
      if (tagMenuOpen && tagMenuRef.current?.contains(target)) return
      if (styleMenuOpen && (styleMenuRef.current?.contains(target) || mobileStyleBtnRef.current?.contains(target))) return
      if (moreMenuOpen && moreMenuRef.current?.contains(target)) return
      closeAll()
    }
    const onWindowBlur = () => {
      closeAll()
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing && e.keyCode !== 229) {
        e.stopPropagation()
        e.stopImmediatePropagation()
        closeAll()
      }
    }
    window.addEventListener('pointerdown', onPointerOrContext, true)
    window.addEventListener('contextmenu', onPointerOrContext, true)
    window.addEventListener('blur', onWindowBlur)
    window.addEventListener('keydown', onKey, true)
    return () => {
      window.removeEventListener('pointerdown', onPointerOrContext, true)
      window.removeEventListener('contextmenu', onPointerOrContext, true)
      window.removeEventListener('blur', onWindowBlur)
      window.removeEventListener('keydown', onKey, true)
    }
  }, [anyHeaderMenuOpen, tagMenuOpen, styleMenuOpen, moreMenuOpen])

  useEffect(() => {
    if (!hoverPopup && (!effectiveSidePanelTab || isDockedPanel)) return
    if (noteModal || selectionAnchor || lightboxURL || anyHeaderMenuOpen) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing && e.keyCode !== 229) {
        if (document.querySelector('[role="dialog"][aria-modal="true"], [data-fw-mention-open="1"], [data-fw-link-picker-open="1"]')) return
        e.stopPropagation()
        e.stopImmediatePropagation()
        if (hoverPopupRef.current) {
          clearHoverTimers()
          setHoverPopup(null)
        } else if (!isDockedPanel) {
          updateSidePanelTab(null)
        }
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [hoverPopup, effectiveSidePanelTab, isDockedPanel, noteModal, selectionAnchor, lightboxURL, anyHeaderMenuOpen, clearHoverTimers, updateSidePanelTab])

  useEffect(() => {
    clearHoverTimers()
    setHoverPopup(null)
  }, [readMode, clearHoverTimers])

  useEffect(() => {
    const container = proseRef.current
    if (!container) return
    const hoveredId = hoverPopup?.annotationId ?? null
    const allMarks = container.querySelectorAll<HTMLElement>('mark.fw-hl[data-annotation-id]')
    allMarks.forEach((el) => {
      const isMatch = hoveredId !== null && Number(el.dataset.annotationId) === hoveredId
      el.classList.toggle('fw-hl-hovered', isMatch)
    })
  }, [hoverPopup?.annotationId, highlightLayoutSeq])

  useEffect(() => {
    onOverlayStateChange?.(Boolean(noteModal || lightboxURL))
  }, [noteModal, lightboxURL, onOverlayStateChange])

  useEffect(() => {
    return () => {
      onOverlayStateChange?.(false)
    }
  }, [onOverlayStateChange])

  useEffect(() => {
    return () => {
      cancelTocJumpStabilizer(true)
      window.speechSynthesis?.cancel()
      if (copiedTimerRef.current !== null) {
        window.clearTimeout(copiedTimerRef.current)
      }
      if (mouseupTimerRef.current !== null) {
        window.clearTimeout(mouseupTimerRef.current)
      }
      if (selectionChangeTimerRef.current !== null) {
        window.clearTimeout(selectionChangeTimerRef.current)
      }
      if (pulseTimerRef.current !== null) {
        window.clearTimeout(pulseTimerRef.current)
      }
      if (hoverEnterTimerRef.current !== null) {
        window.clearTimeout(hoverEnterTimerRef.current)
      }
      if (hoverLeaveTimerRef.current !== null) {
        window.clearTimeout(hoverLeaveTimerRef.current)
      }
      if (scrollRafRef.current !== null) {
        window.cancelAnimationFrame(scrollRafRef.current)
      }
      if (scrollSaveTimerRef.current !== null) {
        window.clearTimeout(scrollSaveTimerRef.current)
      }
      if (pendingScrollSaveRef.current) {
        const p = pendingScrollSaveRef.current
        pendingScrollSaveRef.current = null
        saveScrollTop(p.entryId, p.mode, p.top)
      }
    }
  }, [])

  const stepLightbox = useCallback(
    (delta: number) => {
      if (lightboxItems.length <= 1) return
      const nextIdx = (lightboxIndex + delta + lightboxItems.length) % lightboxItems.length
      const item = lightboxItems[nextIdx]
      if (!item) return
      setLightboxIndex(nextIdx)
      setLightboxURL(item.src)
      setLightboxOrigURL(item.orig)
      setLightboxZoomed(false)
      setLightboxError(false)
    },
    [lightboxItems, lightboxIndex],
  )

  useEffect(() => {
    if (!lightboxURL) return
    const onKey = (e: KeyboardEvent) => {
      if (e.isComposing) return
      if (e.key === 'Escape') {
        e.stopPropagation()
        e.stopImmediatePropagation()
        setLightboxURL(null)
      } else if (e.key === 'ArrowLeft') {
        e.preventDefault()
        e.stopPropagation()
        stepLightbox(-1)
      } else if (e.key === 'ArrowRight') {
        e.preventDefault()
        e.stopPropagation()
        stepLightbox(1)
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [lightboxURL, stepLightbox])

  const renderedHTML = useMemo(() => {
    if (!entry) return ''
    const raw =
      readMode === 'fulltext' && entry.has_fulltext && entry.fulltext_html
        ? entry.fulltext_html
        : entry.content_html || ''
    return rewriteContentImages(raw, entry.url, lazyLoad)
  }, [entry?.id, entry?.url, entry?.has_fulltext, entry?.fulltext_html, entry?.content_html, readMode, lazyLoad])

  const readingStats = useMemo(() => {
    if (!entry || readMode === 'embed') return { chars: 0, minutes: 0, label: '' }
    const raw =
      readMode === 'fulltext' && entry.has_fulltext && entry.fulltext_html
        ? entry.fulltext_html
        : entry.content_html || entry.summary || ''
    return estimateReadingStats(raw)
  }, [entry?.id, entry?.has_fulltext, entry?.fulltext_html, entry?.content_html, entry?.summary, readMode])

  // Reveal compact single-line title in toolbar once the in-flow article title scrolls out of view.
  useEffect(() => {
    const root = scrollRef.current
    const target = articleTitleRef.current
    if (!root || !target || !entry || readMode === 'embed' || typeof IntersectionObserver === 'undefined') {
      setShowStickyTitle(false)
      return
    }
    const io = new IntersectionObserver(
      (entries) => {
        const hit = entries[0]
        if (!hit) return
        setShowStickyTitle(
          Boolean(hit.rootBounds && !hit.isIntersecting && hit.boundingClientRect.bottom <= hit.rootBounds.top + 8),
        )
      },
      { root, threshold: 0 },
    )
    io.observe(target)
    return () => io.disconnect()
  }, [entry?.id, readMode])

  const proseHTMLObj = useMemo(() => ({ __html: renderedHTML }), [renderedHTML])

  // Recover from broken srcset/<picture> candidates or proxy failures and record sanitized client warnings.
  useEffect(() => {
    const container = proseRef.current
    if (!container || readMode === 'embed') return
    const safeHost = (raw: string | null): string => {
      if (!raw) return ''
      try {
        const u = new URL(raw, window.location.origin)
        return `${u.protocol}//${u.host}`
      } catch {
        return ''
      }
    }
    const isMediaProxyPath = (raw: string): boolean => {
      if (!raw) return false
      try {
        const u = new URL(raw, window.location.origin)
        return u.pathname === '/api/media/proxy'
      } catch {
        return false
      }
    }
    const isPrivateOrLocalClientURL = (raw: string): boolean => {
      try {
        const u = new URL(raw)
        const h = u.hostname.toLowerCase().replace(/^\[|\]$/g, '').replace(/\.$/, '')
        if (
          h === 'localhost' ||
          h.endsWith('.localhost') ||
          h.endsWith('.local') ||
          h.endsWith('.internal') ||
          h.endsWith('.lan') ||
          h === '::1' ||
          h.startsWith('fc') ||
          h.startsWith('fd') ||
          h.startsWith('fe80:')
        ) {
          return true
        }
        const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(h)
        if (m) {
          const a = Number(m[1])
          const b = Number(m[2])
          if (a === 0 || a === 10 || a === 127) return true
          if (a === 169 && b === 254) return true
          if (a === 172 && b >= 16 && b <= 31) return true
          if (a === 192 && b === 168) return true
          if (a === 100 && b >= 64 && b <= 127) return true
        }
        return false
      } catch {
        return true
      }
    }
    const onImgError = (ev: Event) => {
      const target = ev.target
      if (!(target instanceof HTMLImageElement)) return
      const curAttrSrc = (target.getAttribute('src') || '').trim()
      const origSrc = (target.getAttribute('data-orig-src') || '').trim()
      const stage = target.dataset.fwImgStage || '0'
      const isProxied = isMediaProxyPath(curAttrSrc)
      if (isProxied) {
        target.dataset.fwImgWasProxied = '1'
      }
      const parentPic = target.parentElement?.tagName === 'PICTURE' ? target.parentElement : null
      const hasResponsiveAlt = target.hasAttribute('srcset') || Boolean(parentPic?.querySelector('source'))

      if (stage === '0' && hasResponsiveAlt) {
        target.dataset.fwImgStage = '1'
        target.removeAttribute('srcset')
        if (parentPic) {
          parentPic.querySelectorAll('source').forEach((s) => s.remove())
        }
        if (curAttrSrc) {
          target.src = curAttrSrc
          return
        }
      }

      if (
        stage !== '2' &&
        (isProxied || target.dataset.fwImgWasProxied === '1') &&
        /^https?:\/\//i.test(origSrc) &&
        !isPrivateOrLocalClientURL(origSrc)
      ) {
        target.dataset.fwImgStage = '2'
        target.referrerPolicy = 'no-referrer'
        target.removeAttribute('srcset')
        target.src = origSrc
        return
      }

      if (target.dataset.fwImgFailed === '1') return
      target.dataset.fwImgFailed = '1'
      if (origSrc && !target.title) {
        target.title = '图片加载失败，点击可查看原图'
      }
      clientLog.warn(
        'reader',
        `image load failed entry_id=${entry?.id ?? 0} stage=${stage} orig_host=${safeHost(origSrc) || '-'} is_asset=${curAttrSrc.includes('/api/media/asset/')} is_proxied=${target.dataset.fwImgWasProxied === '1'}`,
      )
    }
    container.addEventListener('error', onImgError, true)
    return () => container.removeEventListener('error', onImgError, true)
  }, [renderedHTML, entry?.id, readMode])

  const activeModeKey: 'feed' | 'fulltext' = readMode === 'fulltext' && entry?.has_fulltext ? 'fulltext' : 'feed'
  const otherModeKey: 'feed' | 'fulltext' = activeModeKey === 'fulltext' ? 'feed' : 'fulltext'

  const visibleAnnotations = useMemo(() => {
    if (readMode === 'embed') return []
    return annotations.filter((a) => a.view_mode === activeModeKey)
  }, [annotations, readMode, activeModeKey])

  const otherModeAnnotations = useMemo(() => {
    if (readMode === 'embed') return []
    return annotations.filter((a) => a.view_mode === otherModeKey)
  }, [annotations, readMode, otherModeKey])

  const showMarginRail = Boolean(
    entry && readMode !== 'embed' && marginNotesEnabled && canShowMarginRail && !isDockedPanel && visibleAnnotations.length > 0,
  )
  const showMarginRailRef = useRef(showMarginRail)
  showMarginRailRef.current = showMarginRail

  // Dismiss hover popup on conflicting UI overlays or when switching to margin rail / floating drawer.
  useEffect(() => {
    if (
      noteModal ||
      selectionAnchor ||
      lightboxURL ||
      anyHeaderMenuOpen ||
      showMarginRail ||
      (effectiveSidePanelTab !== null && !isDockedPanel)
    ) {
      clearHoverTimers()
      setHoverPopup(null)
    }
  }, [noteModal, selectionAnchor, lightboxURL, anyHeaderMenuOpen, showMarginRail, effectiveSidePanelTab, isDockedPanel, clearHoverTimers])

  // Clear stale hover popup if its backing annotation is deleted or no longer in the active view mode.
  useEffect(() => {
    if (!hoverPopup) return
    if (!visibleAnnotations.some((a) => a.id === hoverPopup.annotationId)) {
      clearHoverTimers()
      setHoverPopup(null)
    }
  }, [hoverPopup, visibleAnnotations, clearHoverTimers])

  // Dismiss touch-triggered hover popup when tapping anywhere outside the popup or highlight marks.
  useEffect(() => {
    if (!hoverPopup?.touch) return
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as HTMLElement | null
      if (!target) return
      if (target.closest('[data-fw-hover-popup]') || target.closest('mark[data-annotation-id]')) return
      clearHoverTimers()
      setHoverPopup(null)
    }
    window.addEventListener('pointerdown', onPointerDown, true)
    return () => window.removeEventListener('pointerdown', onPointerDown, true)
  }, [hoverPopup?.touch, clearHoverTimers])

  useEffect(() => {
    if (!entry?.id || readMode === 'embed' || noteModal) return
    const targetEntryId = entry.id
    const onSelectionChange = () => {
      if (selectionChangeTimerRef.current !== null) {
        window.clearTimeout(selectionChangeTimerRef.current)
      }
      selectionChangeTimerRef.current = window.setTimeout(() => {
        selectionChangeTimerRef.current = null
        if (currentEntryIdRef.current !== targetEntryId) return
        const container = proseRef.current
        if (!container) return
        const sel = window.getSelection()
        if (!sel || sel.isCollapsed || sel.rangeCount === 0) {
          if (selectionAnchorRef.current) {
            setSelectionAnchor(null)
          }
          return
        }
        const anchor = captureSelectionAnchor(container, sel)
        if (anchor) {
          setSelectionAnchor(anchor)
        }
      }, 180)
    }
    document.addEventListener('selectionchange', onSelectionChange)
    return () => {
      document.removeEventListener('selectionchange', onSelectionChange)
      if (selectionChangeTimerRef.current !== null) {
        window.clearTimeout(selectionChangeTimerRef.current)
        selectionChangeTimerRef.current = null
      }
    }
  }, [entry?.id, readMode, noteModal])

  useEffect(() => {
    const container = proseRef.current
    if (!container) return
    let cancelHighlight: (() => void) | null = null
    const rafId = window.requestAnimationFrame(() => {
      cancelHighlight = highlightCodeBlocks(container, () => {
        setHighlightVersion((v) => v + 1)
      })
    })

    const onImgError = (e: Event) => {
      const img = e.target as HTMLImageElement
      if (!img || img.tagName !== 'IMG') return
      const orig = img.dataset.origSrc
      if (!img.dataset.retriedDirect) {
        img.dataset.retriedDirect = '1'
        img.dataset.loadFailed = '1'
        if (orig) {
          img.title = '图片加载失败（点击查看原图）'
        }
        img.alt = img.alt ? `${img.alt}（加载失败，点击查看原图）` : '图片加载失败（点击查看原图）'
      }
    }
    container.addEventListener('error', onImgError, true)
    return () => {
      window.cancelAnimationFrame(rafId)
      cancelHighlight?.()
      container.removeEventListener('error', onImgError, true)
    }
  }, [renderedHTML, readMode])

  // Measure reader pane width before first paint to avoid docked/floating flicker on three-pane viewports.
  useLayoutEffect(() => {
    const el = mainRef.current
    if (!el) return
    const updateWidth = () => {
      const w = Math.round(el.getBoundingClientRect().width)
      if (w > 0) setReaderWidth(w)
    }
    updateWidth()
    if (typeof ResizeObserver === 'undefined') return
    const obs = new ResizeObserver(updateWidth)
    obs.observe(el)
    return () => obs.disconnect()
  }, [Boolean(entry)])

  useEffect(() => {
    return () => {
      panelResizeCleanupRef.current?.()
      panelResizeCleanupRef.current = null
      if (activeAnnTimerRef.current !== null) {
        window.clearTimeout(activeAnnTimerRef.current)
        activeAnnTimerRef.current = null
      }
    }
  }, [])

  const flashActiveAnnotation = useCallback((annId: number) => {
    setActiveAnnotationId(annId)
    if (activeAnnTimerRef.current !== null) {
      window.clearTimeout(activeAnnTimerRef.current)
    }
    activeAnnTimerRef.current = window.setTimeout(() => {
      activeAnnTimerRef.current = null
      setActiveAnnotationId((cur) => (cur === annId ? null : cur))
    }, 1600)
  }, [])

  useEffect(() => {
    cancelTocJumpStabilizer(true)
    if (readMode === 'embed' || !renderedHTML) {
      setTocItems([])
      setActiveTocId(null)
      return
    }
    const container = proseRef.current
    if (!container) return
    const rafId = window.requestAnimationFrame(() => {
      const nextToc = extractArticleToc(container)
      setTocItems(nextToc)
      setActiveTocId(findActiveTocId(container, scrollRef.current, nextToc))
    })
    return () => window.cancelAnimationFrame(rafId)
  }, [renderedHTML, readMode, entry?.id, cancelTocJumpStabilizer])

  // Release TOC jump stabilizer & highlight pin as soon as the user scrolls manually.
  useEffect(() => {
    const scrollEl = scrollRef.current
    if (!scrollEl || readMode === 'embed') return
    const onManualScrollIntent = () => {
      if (tocStabilizeCleanupRef.current || tocPinnedIdRef.current) {
        cancelTocJumpStabilizer(true)
      }
    }
    const onKeyScrollIntent = (e: KeyboardEvent) => {
      if (!tocStabilizeCleanupRef.current && !tocPinnedIdRef.current) return
      const target = e.target as HTMLElement | null
      if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable)) return
      if (
        e.key === 'ArrowDown' ||
        e.key === 'ArrowUp' ||
        e.key === 'PageDown' ||
        e.key === 'PageUp' ||
        e.key === 'Home' ||
        e.key === 'End' ||
        e.key === ' '
      ) {
        cancelTocJumpStabilizer(true)
      }
    }
    scrollEl.addEventListener('wheel', onManualScrollIntent, { passive: true })
    scrollEl.addEventListener('touchstart', onManualScrollIntent, { passive: true })
    scrollEl.addEventListener('pointerdown', onManualScrollIntent, { passive: true })
    window.addEventListener('keydown', onKeyScrollIntent)
    return () => {
      scrollEl.removeEventListener('wheel', onManualScrollIntent)
      scrollEl.removeEventListener('touchstart', onManualScrollIntent)
      scrollEl.removeEventListener('pointerdown', onManualScrollIntent)
      window.removeEventListener('keydown', onKeyScrollIntent)
    }
  }, [entry?.id, readMode, cancelTocJumpStabilizer])

  // Immediately sync ScrollSpy active heading when opening or switching to the TOC tab.
  useEffect(() => {
    if (effectiveSidePanelTab !== 'toc' || readMode === 'embed' || tocItems.length === 0) return
    if (tocPinnedIdRef.current) return
    const nextActive = findActiveTocId(proseRef.current, scrollRef.current, tocItems)
    setActiveTocId((cur) => (cur === nextActive ? cur : nextActive))
  }, [effectiveSidePanelTab, readMode, tocItems])

  useEffect(() => {
    const container = proseRef.current
    if (!container) return
    const rafId = window.requestAnimationFrame(() => {
      // Unwrap search highlights before re-anchoring annotations so text nodes stay contiguous.
      clearSearchHighlights(container)
      applyAnnotationsToDOM(container, visibleAnnotations, {
        suppressNativeTitle: !showMarginRail,
      })
      setHighlightLayoutSeq((v) => v + 1)
      if (pendingJumpAnnotationIdRef.current) {
        const targetId = pendingJumpAnnotationIdRef.current
        const el = container.querySelector<HTMLElement>(`mark[data-annotation-id="${targetId}"]`)
        if (el) {
          pendingJumpAnnotationIdRef.current = null
          scrollAndPulseMark(el)
        } else if (entry && annotationsLoadedEntryIdRef.current === entry.id && renderedHTML) {
          pendingJumpAnnotationIdRef.current = null
        }
      }
    })
    return () => window.cancelAnimationFrame(rafId)
  }, [renderedHTML, readMode, visibleAnnotations, entry?.id, scrollAndPulseMark, highlightVersion, showMarginRail])

  const scrollToSearchHit = useCallback((hitEl: HTMLElement) => {
    const scrollEl = scrollRef.current
    if (!scrollEl || !hitEl.isConnected) return
    const scrollRect = scrollEl.getBoundingClientRect()
    const hitRect = hitEl.getBoundingClientRect()
    const targetOffset = Math.max(96, Math.round(scrollEl.clientHeight * 0.28))
    const maxScroll = Math.max(0, scrollEl.scrollHeight - scrollEl.clientHeight)
    const desiredTop = Math.max(0, Math.min(maxScroll, scrollEl.scrollTop + (hitRect.top - scrollRect.top) - targetOffset))
    scrollEl.scrollTo({ top: desiredTop, behavior: 'smooth' })
  }, [])

  const focusSearchHitAt = useCallback(
    (nextIdx: number, shouldScroll: boolean) => {
      const hits = searchHitsRef.current
      if (hits.length === 0) {
        setActiveSearchHitIdx(0)
        return
      }
      const wrapped = ((nextIdx % hits.length) + hits.length) % hits.length
      hits.forEach((el, i) => {
        el.classList.toggle('fw-search-hl-active', i === wrapped)
      })
      setActiveSearchHitIdx(wrapped)
      if (shouldScroll) {
        scrollToSearchHit(hits[wrapped])
      }
    },
    [scrollToSearchHit],
  )

  const trimmedSearchHighlight = searchHighlightQuery.trim()
  hasSearchHighlightRef.current = Boolean(trimmedSearchHighlight)

  useEffect(() => {
    const container = proseRef.current
    if (!container) return
    if (!trimmedSearchHighlight || readMode === 'embed' || !renderedHTML) {
      clearSearchHighlights(container)
      searchHitsRef.current = []
      setSearchHitCount(0)
      setActiveSearchHitIdx(0)
      return
    }
    const hits = applySearchHighlightsToDOM(container, trimmedSearchHighlight)
    searchHitsRef.current = hits
    setSearchHitCount(hits.length)
    if (hits.length === 0) {
      setActiveSearchHitIdx(0)
      return
    }
    const autoKey = `${entry?.id ?? 0}|${readMode}|${trimmedSearchHighlight}`
    const shouldAutoScroll = autoScrolledSearchKeyRef.current !== autoKey && !pendingJumpAnnotationIdRef.current
    if (shouldAutoScroll) {
      autoScrolledSearchKeyRef.current = autoKey
      focusSearchHitAt(0, true)
    } else {
      setActiveSearchHitIdx((cur) => {
        const clamped = Math.min(cur, hits.length - 1)
        hits.forEach((el, i) => el.classList.toggle('fw-search-hl-active', i === clamped))
        return clamped
      })
    }
  }, [trimmedSearchHighlight, readMode, renderedHTML, highlightLayoutSeq, entry?.id, focusSearchHitAt])

  useEffect(() => {
    if (!showReadingProgress || !scrollRef.current || !progressFillRef.current) return
    const el = scrollRef.current
    const maxScroll = el.scrollHeight - el.clientHeight
    const ratio = maxScroll > 0 ? Math.min(1, Math.max(0, el.scrollTop / maxScroll)) : 0
    progressFillRef.current.style.transform = `scaleX(${ratio})`
  }, [showReadingProgress, entry?.id, readMode])

  // Restore last reading scroll position within the current browser session when reopening an article.
  useEffect(() => {
    if (!entry?.id || readMode === 'embed' || !renderedHTML || loadingContent) return
    if (focusAnnotationRef.current || pendingJumpAnnotationIdRef.current || hasSearchHighlightRef.current) return
    if (pendingHandoffTarget && pendingHandoffTarget.entryId === entry.id && pendingHandoffTarget.seq !== handledHandoffSeqRef.current) return
    const restoreKey = `${entry.id}:${readMode}`
    if (restoredScrollKeyRef.current === restoreKey) return
    const savedTop = getSavedScrollTop(entry.id, readMode)
    if (savedTop <= 0) {
      restoredScrollKeyRef.current = restoreKey
      return
    }
    const rafId = window.requestAnimationFrame(() => {
      const el = scrollRef.current
      if (!el || currentEntryIdRef.current !== entry.id) return
      restoredScrollKeyRef.current = restoreKey
      const maxScroll = Math.max(0, el.scrollHeight - el.clientHeight)
      if (maxScroll <= 0) return
      const clamped = Math.min(savedTop, maxScroll)
      el.scrollTop = clamped
      lastScrollTop.current = clamped
      if (showReadingProgress && progressFillRef.current) {
        progressFillRef.current.style.transform = `scaleX(${Math.min(1, Math.max(0, clamped / maxScroll))})`
      }
    })
    return () => window.cancelAnimationFrame(rafId)
  }, [entry?.id, readMode, renderedHTML, loadingContent, showReadingProgress, pendingHandoffTarget])

  // Apply explicit cross-device handoff scroll target when arriving via /open or handoff banner.
  useEffect(() => {
    if (!pendingHandoffTarget || !entry?.id || pendingHandoffTarget.entryId !== entry.id) return
    if (pendingHandoffTarget.seq === handledHandoffSeqRef.current) return
    if (readMode === 'embed' || !renderedHTML || loadingContent) return
    if (pendingHandoffTarget.quote) {
      // Quote positioning is handled by the search highlight bar; mark handled so ratio doesn't override it.
      handledHandoffSeqRef.current = pendingHandoffTarget.seq
      return
    }
    const targetRatio = pendingHandoffTarget.ratio
    if (typeof targetRatio !== 'number' || !Number.isFinite(targetRatio) || targetRatio <= 0) {
      handledHandoffSeqRef.current = pendingHandoffTarget.seq
      return
    }
    const rafId = window.requestAnimationFrame(() => {
      const el = scrollRef.current
      if (!el || currentEntryIdRef.current !== entry.id) return
      const maxScroll = Math.max(0, el.scrollHeight - el.clientHeight)
      if (maxScroll <= 0) return
      handledHandoffSeqRef.current = pendingHandoffTarget.seq
      restoredScrollKeyRef.current = `${entry.id}:${readMode}`
      const clamped = Math.max(0, Math.min(maxScroll, Math.round(maxScroll * Math.min(1, targetRatio))))
      el.scrollTo({ top: clamped, behavior: 'smooth' })
      lastScrollTop.current = clamped
      if (showReadingProgress && progressFillRef.current) {
        progressFillRef.current.style.transform = `scaleX(${Math.min(1, Math.max(0, clamped / maxScroll))})`
      }
    })
    return () => window.cancelAnimationFrame(rafId)
  }, [pendingHandoffTarget, entry?.id, readMode, renderedHTML, loadingContent, showReadingProgress])

  const handleScroll = useCallback(() => {
    if (scrollRafRef.current !== null) return
    scrollRafRef.current = window.requestAnimationFrame(() => {
      scrollRafRef.current = null
      const el = scrollRef.current
      if (!el) return
      const st = el.scrollTop
      const maxScroll = el.scrollHeight - el.clientHeight
      if (showReadingProgress && progressFillRef.current) {
        const ratio = maxScroll > 0 ? Math.min(1, Math.max(0, st / maxScroll)) : 0
        progressFillRef.current.style.transform = `scaleX(${ratio})`
      }

      if (readMode !== 'embed' && !loadingContent && currentEntryIdRef.current) {
        const activeId = currentEntryIdRef.current
        const activeMode = readMode
        pendingScrollSaveRef.current = { entryId: activeId, mode: activeMode, top: st }
        if (scrollSaveTimerRef.current !== null) {
          window.clearTimeout(scrollSaveTimerRef.current)
        }
        scrollSaveTimerRef.current = window.setTimeout(() => {
          scrollSaveTimerRef.current = null
          const p = pendingScrollSaveRef.current
          pendingScrollSaveRef.current = null
          if (p) {
            saveScrollTop(p.entryId, p.mode, p.top)
          }
        }, 200)
        if (onReadingProgressChange && maxScroll > 0) {
          const ratio = Math.min(1, Math.max(0, Math.round((st / maxScroll) * 100) / 100))
          const nowTs = Date.now()
          const prev = lastProgressReportRef.current
          if (
            prev.entryId !== activeId ||
            prev.mode !== activeMode ||
            (Math.abs(prev.ratio - ratio) >= 0.03 && nowTs - prev.ts >= 1500)
          ) {
            lastProgressReportRef.current = { entryId: activeId, mode: activeMode, ratio, ts: nowTs }
            onReadingProgressChange(activeId, ratio, activeMode)
          }
        }
      }

      if (selectionAnchorRef.current) {
        setSelectionAnchor(null)
      }
      clearHoverTimers()
      if (hoverPopupRef.current) {
        setHoverPopup(null)
      }
      if (
        sidePanelTabRef.current === 'toc' &&
        tocItemsRef.current.length > 0 &&
        !tocPinnedIdRef.current
      ) {
        const nextActive = findActiveTocId(proseRef.current, el, tocItemsRef.current)
        setActiveTocId((cur) => (cur === nextActive ? cur : nextActive))
      }
      if (!hideToolbarOnScroll || anyHeaderMenuOpenRef.current) return
      const now = performance.now()
      // Always allow immediate reveal when returning to the top so short articles never deadlock hidden.
      if (st <= 40) {
        if (toolbarHiddenRef.current) {
          toolbarHiddenRef.current = false
          toolbarToggleLockUntilRef.current = now + 260
          setToolbarHidden(false)
        }
        lastScrollTop.current = st
        return
      }
      if (now < toolbarToggleLockUntilRef.current) {
        lastScrollTop.current = st
        return
      }
      // Require enough remaining scroll range before collapsing both headers to avoid clamp-back oscillation.
      if (st > 80 && st > lastScrollTop.current + 12 && maxScroll > 220) {
        if (!toolbarHiddenRef.current) {
          toolbarHiddenRef.current = true
          toolbarToggleLockUntilRef.current = now + 260
          setToolbarHidden(true)
        }
      } else if (st < lastScrollTop.current - 12) {
        if (toolbarHiddenRef.current) {
          toolbarHiddenRef.current = false
          toolbarToggleLockUntilRef.current = now + 260
          setToolbarHidden(false)
        }
      }
      lastScrollTop.current = st
    })
  }, [showReadingProgress, hideToolbarOnScroll, readMode, loadingContent, clearHoverTimers, onReadingProgressChange])

  const handleProseMouseUp = useCallback(() => {
    const container = proseRef.current
    const activeEntryId = currentEntryIdRef.current
    if (!container || !activeEntryId || readMode === 'embed') return
    if (mouseupTimerRef.current !== null) {
      window.clearTimeout(mouseupTimerRef.current)
    }
    mouseupTimerRef.current = window.setTimeout(() => {
      mouseupTimerRef.current = null
      if (currentEntryIdRef.current !== activeEntryId) return
      const sel = window.getSelection()
      const anchor = captureSelectionAnchor(container, sel)
      setSelectionAnchor(anchor)
    }, 10)
  }, [readMode])

  const handleCreateQuickHighlight = useCallback(
    async (color: AnnotationColor, withNote = false) => {
      if (!entry || !selectionAnchor) return
      const viewMode: 'feed' | 'fulltext' = readMode === 'fulltext' && entry.has_fulltext ? 'fulltext' : 'feed'
      if (withNote) {
        setNoteModal({
          mode: 'create',
          viewMode,
          quote_text: selectionAnchor.quote_text,
          prefix_context: selectionAnchor.prefix_context,
          suffix_context: selectionAnchor.suffix_context,
          color,
          note: '',
        })
        setAnnotationErr('')
        setSelectionAnchor(null)
        window.getSelection()?.removeAllRanges()
        return
      }
      if (savingAnnotationRef.current) return
      savingAnnotationRef.current = true
      setSavingAnnotation(true)
      setAnnotationErr('')
      const targetEntryId = entry.id
      try {
        const created = await api.createAnnotation(targetEntryId, {
          view_mode: viewMode,
          quote_text: selectionAnchor.quote_text,
          prefix_context: selectionAnchor.prefix_context,
          suffix_context: selectionAnchor.suffix_context,
          color,
          note: '',
        })
        if (currentEntryIdRef.current === targetEntryId) {
          setAnnotations((prev) => [...prev, created])
          setSelectionAnchor(null)
          window.getSelection()?.removeAllRanges()
        }
        onAnnotationsChanged?.()
      } catch (err) {
        if (currentEntryIdRef.current === targetEntryId) {
          setAnnotationErr((err as Error).message || '保存划线失败')
        }
      } finally {
        savingAnnotationRef.current = false
        setSavingAnnotation(false)
      }
    },
    [entry, readMode, selectionAnchor, onAnnotationsChanged],
  )

  const handleSaveNoteModal = useCallback(
    async (e: React.FormEvent) => {
      e.preventDefault()
      if (!entry || !noteModal || savingAnnotationRef.current) return
      savingAnnotationRef.current = true
      setSavingAnnotation(true)
      setAnnotationErr('')
      const targetEntryId = entry.id
      try {
        if (noteModal.mode === 'create') {
          const created = await api.createAnnotation(targetEntryId, {
            view_mode: noteModal.viewMode,
            quote_text: noteModal.quote_text,
            prefix_context: noteModal.prefix_context,
            suffix_context: noteModal.suffix_context,
            color: noteModal.color,
            note: noteModal.note,
          })
          if (currentEntryIdRef.current === targetEntryId) {
            setAnnotations((prev) => [...prev, created])
            setNoteModal(null)
            loadLinksForEntry(targetEntryId)
          }
          onAnnotationsChanged?.()
        } else if (noteModal.annotationId) {
          if (flushCommentEditRef.current) {
            const flushedOk = await flushCommentEditRef.current()
            if (!flushedOk) {
              return
            }
          }
          let latestUpdated: EntryAnnotation | null = null
          const existing = annotationsRef.current.find((a) => a.id === noteModal.annotationId)
          if (!existing || existing.color !== noteModal.color) {
            latestUpdated = await api.updateAnnotation(noteModal.annotationId, {
              color: noteModal.color,
            })
          }
          const trimmedNewNote = noteModal.note.trim()
          if (trimmedNewNote) {
            latestUpdated = await api.createAnnotationComment(noteModal.annotationId, trimmedNewNote)
          }
          if (currentEntryIdRef.current === targetEntryId) {
            if (latestUpdated) {
              setAnnotations((prev) => prev.map((a) => (a.id === latestUpdated!.id ? latestUpdated! : a)))
              loadLinksForEntry(targetEntryId)
            }
            setNoteModal(null)
          }
          if (latestUpdated) {
            onAnnotationsChanged?.()
          }
        }
      } catch (err) {
        if (currentEntryIdRef.current === targetEntryId) {
          setAnnotationErr((err as Error).message || '保存笔记失败')
        }
      } finally {
        savingAnnotationRef.current = false
        setSavingAnnotation(false)
      }
    },
    [entry, noteModal, onAnnotationsChanged, loadLinksForEntry],
  )

  const handleDeleteAnnotation = useCallback(
    async (annId: number) => {
      if (!entry || savingAnnotationRef.current) return
      savingAnnotationRef.current = true
      setSavingAnnotation(true)
      setAnnotationErr('')
      const targetEntryId = entry.id
      try {
        await api.deleteAnnotation(annId)
        if (currentEntryIdRef.current === targetEntryId) {
          setAnnotations((prev) => prev.filter((a) => a.id !== annId))
          setNoteModal((cur) => (cur?.annotationId === annId ? null : cur))
          setHoverPopup((cur) => (cur?.annotationId === annId ? null : cur))
          loadLinksForEntry(targetEntryId)
        }
        onAnnotationsChanged?.()
      } catch (err) {
        if (currentEntryIdRef.current === targetEntryId) {
          setAnnotationErr((err as Error).message || '删除划线失败')
        }
      } finally {
        savingAnnotationRef.current = false
        setSavingAnnotation(false)
      }
    },
    [entry, onAnnotationsChanged, loadLinksForEntry],
  )

  const handleAddAnnotationComment = useCallback(
    async (annId: number, content: string): Promise<boolean> => {
      if (!entry || savingAnnotationRef.current) return false
      const trimmed = content.trim()
      if (!trimmed) return false
      savingAnnotationRef.current = true
      setSavingAnnotation(true)
      setAnnotationErr('')
      const targetEntryId = entry.id
      try {
        const updated = await api.createAnnotationComment(annId, trimmed)
        if (currentEntryIdRef.current === targetEntryId) {
          setAnnotations((prev) => prev.map((a) => (a.id === updated.id ? updated : a)))
          loadLinksForEntry(targetEntryId)
        }
        onAnnotationsChanged?.()
        return true
      } catch (err) {
        if (currentEntryIdRef.current === targetEntryId) {
          setAnnotationErr((err as Error).message || '添加笔记失败')
        }
        return false
      } finally {
        savingAnnotationRef.current = false
        setSavingAnnotation(false)
      }
    },
    [entry, onAnnotationsChanged, loadLinksForEntry],
  )

  const handleUpdateAnnotationComment = useCallback(
    async (annId: number, commentId: number, content: string): Promise<boolean> => {
      if (!entry || savingAnnotationRef.current) return false
      const trimmed = content.trim()
      if (!trimmed) return false
      savingAnnotationRef.current = true
      setSavingAnnotation(true)
      setAnnotationErr('')
      const targetEntryId = entry.id
      try {
        const updated = await api.updateAnnotationComment(annId, commentId, trimmed)
        if (currentEntryIdRef.current === targetEntryId) {
          setAnnotations((prev) => prev.map((a) => (a.id === updated.id ? updated : a)))
          loadLinksForEntry(targetEntryId)
        }
        onAnnotationsChanged?.()
        return true
      } catch (err) {
        if (currentEntryIdRef.current === targetEntryId) {
          setAnnotationErr((err as Error).message || '更新笔记失败')
        }
        return false
      } finally {
        savingAnnotationRef.current = false
        setSavingAnnotation(false)
      }
    },
    [entry, onAnnotationsChanged, loadLinksForEntry],
  )

  const handleDeleteAnnotationComment = useCallback(
    async (annId: number, commentId: number): Promise<void> => {
      if (!entry || savingAnnotationRef.current) return
      savingAnnotationRef.current = true
      setSavingAnnotation(true)
      setAnnotationErr('')
      const targetEntryId = entry.id
      try {
        const updated = await api.deleteAnnotationComment(annId, commentId)
        if (currentEntryIdRef.current === targetEntryId) {
          setAnnotations((prev) => prev.map((a) => (a.id === updated.id ? updated : a)))
          loadLinksForEntry(targetEntryId)
        }
        onAnnotationsChanged?.()
      } catch (err) {
        if (currentEntryIdRef.current === targetEntryId) {
          setAnnotationErr((err as Error).message || '删除笔记失败')
        }
      } finally {
        savingAnnotationRef.current = false
        setSavingAnnotation(false)
      }
    },
    [entry, onAnnotationsChanged, loadLinksForEntry],
  )

  const handleCreateEntryLink = useCallback(
    async (targetEntryId: number, note: string): Promise<boolean> => {
      if (!entry || savingLinkRef.current) return false
      savingLinkRef.current = true
      setSavingLink(true)
      setLinksLoadErr('')
      const sourceId = entry.id
      try {
        await api.createEntryLink(sourceId, { target_entry_id: targetEntryId, note: note.trim() })
        if (currentEntryIdRef.current === sourceId) {
          loadLinksForEntry(sourceId)
        }
        return true
      } catch (err) {
        if (currentEntryIdRef.current === sourceId) {
          setLinksLoadErr((err as Error).message || '添加文章关联失败')
        }
        return false
      } finally {
        savingLinkRef.current = false
        setSavingLink(false)
      }
    },
    [entry, loadLinksForEntry],
  )

  const handleDeleteEntryLink = useCallback(
    async (linkId: number): Promise<void> => {
      if (!entry || savingLinkRef.current) return
      savingLinkRef.current = true
      setSavingLink(true)
      setLinksLoadErr('')
      const sourceId = entry.id
      try {
        await api.deleteEntryLink(sourceId, linkId)
        if (currentEntryIdRef.current === sourceId) {
          setEntryLinks((prev) => ({
            outgoing: prev.outgoing.filter((l) => l.id !== linkId),
            incoming: prev.incoming,
          }))
        }
      } catch (err) {
        if (currentEntryIdRef.current === sourceId) {
          setLinksLoadErr((err as Error).message || '删除文章关联失败')
        }
      } finally {
        savingLinkRef.current = false
        setSavingLink(false)
      }
    },
    [entry],
  )

  const handleQuickChangeAnnotationColor = useCallback(
    async (annId: number, color: AnnotationColor) => {
      if (!entry || savingAnnotationRef.current) return
      const existing = annotationsRef.current.find((a) => a.id === annId)
      if (!existing || existing.color === color) return
      savingAnnotationRef.current = true
      setSavingAnnotation(true)
      setAnnotationErr('')
      const targetEntryId = entry.id
      try {
        const updated = await api.updateAnnotation(annId, { color })
        if (currentEntryIdRef.current === targetEntryId) {
          setAnnotations((prev) => prev.map((a) => (a.id === updated.id ? updated : a)))
        }
        onAnnotationsChanged?.()
      } catch (err) {
        if (currentEntryIdRef.current === targetEntryId) {
          setAnnotationErr((err as Error).message || '更新划线颜色失败')
        }
      } finally {
        savingAnnotationRef.current = false
        setSavingAnnotation(false)
      }
    },
    [entry, onAnnotationsChanged],
  )

  const handleJumpToAnnotation = useCallback(
    (ann: EntryAnnotation) => {
      if (!entry) return
      flashActiveAnnotation(ann.id)
      const targetMode: ReadMode = ann.view_mode === 'fulltext' && entry.has_fulltext ? 'fulltext' : 'feed'
      if (readMode !== targetMode) {
        pendingJumpAnnotationIdRef.current = ann.id
        onChangeReadMode(targetMode)
        return
      }
      const el = proseRef.current?.querySelector<HTMLElement>(`mark[data-annotation-id="${ann.id}"]`)
      if (el) {
        scrollAndPulseMark(el)
      }
    },
    [entry, readMode, onChangeReadMode, scrollAndPulseMark, flashActiveAnnotation],
  )

  const handleInkClick = (e: React.MouseEvent<HTMLDivElement>) => {
    const target = e.target as HTMLElement
    if (hoverPopupRef.current && !target.closest('mark[data-annotation-id]')) {
      setHoverPopup(null)
    }
    if (!clickToPage || !scrollRef.current) return
    if (target.closest('a, button, audio, video, input, select, img, mark[data-annotation-id]')) return
    if (window.getSelection()?.toString()) return

    const rect = scrollRef.current.getBoundingClientRect()
    const relY = (e.clientY - rect.top) / rect.height
    const step = rect.height * 0.85
    if (relY < 0.35) {
      scrollRef.current.scrollBy({ top: -step, behavior: 'smooth' })
    } else {
      scrollRef.current.scrollBy({ top: step, behavior: 'smooth' })
    }
  }

  const toggleSpeech = useCallback(() => {
    if (!entry) return
    if (!('speechSynthesis' in window)) {
      setAnnotationErr('当前浏览器不支持语音朗读 (TTS)')
      return
    }
    if (speakingRef.current) {
      window.speechSynthesis.cancel()
      setSpeaking(false)
      return
    }
    const bodyText = proseRef.current?.innerText?.trim() || entry.summary || ''
    const text = `${entry.title}。${bodyText}`
    const utter = new SpeechSynthesisUtterance(text)
    utter.lang = /[\u4e00-\u9fff]/.test(text) ? 'zh-CN' : 'en-US'
    utter.onend = () => setSpeaking(false)
    utter.onerror = () => setSpeaking(false)
    setSpeaking(true)
    window.speechSynthesis.speak(utter)
  }, [entry])

  useEffect(() => {
    if (ttsToggleSeq === 0 || ttsToggleSeq === lastTtsSeqRef.current) return
    lastTtsSeqRef.current = ttsToggleSeq
    toggleSpeech()
  }, [ttsToggleSeq, toggleSpeech])

  const annotationsRef = useRef<EntryAnnotation[]>(annotations)
  annotationsRef.current = annotations

  const scheduleCloseHoverPopup = useCallback(() => {
    if (hoverEnterTimerRef.current !== null) {
      window.clearTimeout(hoverEnterTimerRef.current)
      hoverEnterTimerRef.current = null
    }
    if (hoverLeaveTimerRef.current !== null) {
      window.clearTimeout(hoverLeaveTimerRef.current)
    }
    hoverLeaveTimerRef.current = window.setTimeout(() => {
      hoverLeaveTimerRef.current = null
      setHoverPopup((cur) => (cur && !cur.touch ? null : cur))
    }, 220)
  }, [])

  const handleProseMouseOver = useCallback((e: React.MouseEvent<HTMLDivElement>) => {
    if (showMarginRailRef.current || selectionAnchorRef.current) return
    if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
      if (!window.matchMedia('(hover: hover) and (pointer: fine)').matches) return
    }
    if (window.getSelection()?.toString().trim()) return
    const target = e.target as HTMLElement | null
    const mark = target?.closest<HTMLElement>('mark[data-annotation-id]')
    if (!mark) return
    const annId = Number(mark.dataset.annotationId)
    if (!annId || !annotationsRef.current.some((a) => a.id === annId)) return
    if (hoverLeaveTimerRef.current !== null) {
      window.clearTimeout(hoverLeaveTimerRef.current)
      hoverLeaveTimerRef.current = null
    }
    if (hoverPopupRef.current?.annotationId === annId) return
    if (hoverEnterTimerRef.current !== null) {
      window.clearTimeout(hoverEnterTimerRef.current)
    }
    hoverEnterTimerRef.current = window.setTimeout(() => {
      hoverEnterTimerRef.current = null
      if (showMarginRailRef.current || anyHeaderMenuOpenRef.current || selectionAnchorRef.current || window.getSelection()?.toString().trim()) return
      if (!mark.isConnected) return
      const rect = mark.getBoundingClientRect()
      if (rect.width === 0 && rect.height === 0) return
      setHoverPopup({
        annotationId: annId,
        anchorRect: {
          top: rect.top,
          bottom: rect.bottom,
          left: rect.left,
          width: rect.width,
        },
        touch: false,
      })
    }, 160)
  }, [])

  const handleProseMouseOut = useCallback(
    (e: React.MouseEvent<HTMLDivElement>) => {
      const fromMark = (e.target as HTMLElement | null)?.closest<HTMLElement>('mark[data-annotation-id]')
      if (!fromMark) return
      const toMark = (e.relatedTarget as HTMLElement | null)?.closest<HTMLElement>('mark[data-annotation-id]')
      if (toMark && toMark.dataset.annotationId === fromMark.dataset.annotationId) return
      scheduleCloseHoverPopup()
    },
    [scheduleCloseHoverPopup],
  )

  const openEditModalForAnnotation = useCallback((found: EntryAnnotation) => {
    clearHoverTimers()
    setHoverPopup(null)
    setSelectionAnchor(null)
    setAnnotationErr('')
    setNoteModal({
      mode: 'edit',
      annotationId: found.id,
      viewMode: found.view_mode,
      quote_text: found.quote_text,
      prefix_context: found.prefix_context,
      suffix_context: found.suffix_context,
      color: found.color,
      note: '',
    })
  }, [clearHoverTimers])

  const handleProseClick = useCallback((e: React.MouseEvent<HTMLDivElement>) => {
    const target = e.target as HTMLElement
    const mark = target.closest<HTMLElement>('mark[data-annotation-id]')
    if (mark) {
      const annId = Number(mark.dataset.annotationId)
      const found = annotationsRef.current.find((a) => a.id === annId)
      if (found) {
        e.stopPropagation()
        flashActiveAnnotation(found.id)
        const isFinePointer =
          typeof window !== 'undefined' && typeof window.matchMedia === 'function'
            ? window.matchMedia('(hover: hover) and (pointer: fine)').matches
            : true
        if (!isFinePointer && hoverPopupRef.current?.annotationId !== found.id) {
          clearHoverTimers()
          setSelectionAnchor(null)
          const rect = mark.getBoundingClientRect()
          setHoverPopup({
            annotationId: found.id,
            anchorRect: {
              top: rect.top,
              bottom: rect.bottom,
              left: rect.left,
              width: rect.width,
            },
            touch: true,
          })
          return
        }
        openEditModalForAnnotation(found)
        return
      }
    }
    const anchor = target.closest('a')
    if (anchor) {
      const rawHref = (anchor.getAttribute('href') || '').trim()
      // Handle in-page anchor links inside the article scroll container without mutating the outer SPA hash.
      if (rawHref.startsWith('#')) {
        e.preventDefault()
        e.stopPropagation()
        let fragId = rawHref.slice(1)
        try {
          fragId = decodeURIComponent(fragId)
        } catch {
          // fallback to raw fragment text
        }
        const proseEl = proseRef.current
        const scrollEl = scrollRef.current
        if (fragId && proseEl && scrollEl) {
          let dest: HTMLElement | null = null
          const candidates = proseEl.querySelectorAll<HTMLElement>('[id], a[name]')
          for (const el of candidates) {
            if (el.id === fragId || el.getAttribute('name') === fragId) {
              dest = el
              break
            }
          }
          if (dest) {
            const scrollRect = scrollEl.getBoundingClientRect()
            const destRect = dest.getBoundingClientRect()
            const maxScroll = Math.max(0, scrollEl.scrollHeight - scrollEl.clientHeight)
            const desiredTop = Math.max(0, Math.min(maxScroll, scrollEl.scrollTop + (destRect.top - scrollRect.top) - 16))
            scrollEl.scrollTo({ top: desiredTop, behavior: 'smooth' })
          }
        }
        return
      }
      if (!/^mailto:/i.test(rawHref)) {
        const href = safeExternalURL(rawHref || undefined)
        if (isDesktopApp()) {
          if (href) {
            e.preventDefault()
            e.stopPropagation()
            openExternalURL(href)
            return
          }
        } else if (
          /^https?:\/\//i.test(rawHref) &&
          anchor.getAttribute('target') !== '_blank' &&
          !e.metaKey &&
          !e.ctrlKey &&
          !e.shiftKey &&
          !e.altKey &&
          e.button === 0 &&
          href
        ) {
          // Defensive fallback so Web never replaces the reading tab even if target is unexpectedly absent.
          e.preventDefault()
          e.stopPropagation()
          openExternalURL(href)
          return
        }
      }
    }
    if (target.tagName === 'IMG' && !anchor) {
      e.stopPropagation()
      const img = target as HTMLImageElement
      const allImgs = proseRef.current
        ? Array.from(proseRef.current.querySelectorAll<HTMLImageElement>('img')).filter((el) => !el.closest('a'))
        : [img]
      const items = allImgs.map((el) => {
        const raw = el.dataset.origSrc || el.currentSrc || el.src
        return {
          src: el.currentSrc || el.src,
          orig: isInternalMediaProtocolURL(raw) ? null : raw,
        }
      })
      const idx = Math.max(0, allImgs.indexOf(img))
      const rawOrig = img.dataset.origSrc || img.currentSrc || img.src
      setLightboxItems(items)
      setLightboxIndex(idx)
      setLightboxZoomed(false)
      setLightboxError(false)
      setLightboxURL(img.currentSrc || img.src)
      setLightboxOrigURL(isInternalMediaProtocolURL(rawOrig) ? null : rawOrig)
    }
  }, [flashActiveAnnotation, clearHoverTimers, openEditModalForAnnotation])

  const handleSelectTocItem = useCallback(
    (item: TocItem) => {
      cancelTocJumpStabilizer(false)
      const container = proseRef.current
      const scrollEl = scrollRef.current
      const heading = container?.querySelector<HTMLElement>(`[data-fw-toc-id="${item.id}"]`)
      if (heading && container && scrollEl) {
        // Eager-load lazy images above and near the target heading so layout height settles before/during scroll.
        const imgs = Array.from(container.querySelectorAll<HTMLImageElement>('img'))
        let afterCount = 0
        for (const img of imgs) {
          const isBefore = Boolean(img.compareDocumentPosition(heading) & Node.DOCUMENT_POSITION_FOLLOWING)
          if (!isBefore) {
            afterCount += 1
            if (afterCount > 3) break
          }
          if (img.loading === 'lazy' || img.getAttribute('loading') === 'lazy') {
            img.loading = 'eager'
            img.removeAttribute('loading')
          }
        }

        const headerOffset = 16
        const computeTargetTop = () => {
          const scrollRect = scrollEl.getBoundingClientRect()
          const headingRect = heading.getBoundingClientRect()
          const maxScroll = Math.max(0, scrollEl.scrollHeight - scrollEl.clientHeight)
          const rawTop = scrollEl.scrollTop + (headingRect.top - scrollRect.top) - headerOffset
          return Math.max(0, Math.min(maxScroll, rawTop))
        }

        tocPinnedIdRef.current = item.id
        setActiveTocId(item.id)
        scrollEl.scrollTo({ top: computeTargetTop(), behavior: 'smooth' })

        // Re-align target heading if lazy images or code highlighting shift layout height after the jump starts.
        let rafId: number | null = null
        let cleaned = false
        const realign = () => {
          if (cleaned || !heading.isConnected || !scrollEl.isConnected) return
          const desiredTop = computeTargetTop()
          if (Math.abs(scrollEl.scrollTop - desiredTop) > 4) {
            scrollEl.scrollTo({ top: desiredTop, behavior: 'auto' })
          }
        }
        const scheduleRealign = () => {
          if (cleaned || rafId !== null) return
          rafId = window.requestAnimationFrame(() => {
            rafId = null
            realign()
          })
        }
        const onMediaSettle = (e: Event) => {
          const target = e.target as HTMLElement | null
          if (target?.tagName === 'IMG') {
            scheduleRealign()
          }
        }
        container.addEventListener('load', onMediaSettle, true)
        container.addEventListener('error', onMediaSettle, true)
        const resizeObs = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(scheduleRealign) : null
        resizeObs?.observe(container)
        const settleTimer = window.setTimeout(realign, 520)
        const expireTimer = window.setTimeout(() => {
          cancelTocJumpStabilizer(false)
        }, 2200)

        tocStabilizeCleanupRef.current = () => {
          if (cleaned) return
          cleaned = true
          if (rafId !== null) {
            window.cancelAnimationFrame(rafId)
            rafId = null
          }
          window.clearTimeout(settleTimer)
          window.clearTimeout(expireTimer)
          resizeObs?.disconnect()
          container.removeEventListener('load', onMediaSettle, true)
          container.removeEventListener('error', onMediaSettle, true)
        }
      }
      if (!isDockedPanel) {
        updateSidePanelTab(null)
      }
    },
    [isDockedPanel, cancelTocJumpStabilizer, updateSidePanelTab],
  )

  const recomputeMarginPositions = useCallback(() => {
    const wrap = bodyWrapRef.current
    const prose = proseRef.current
    if (!showMarginRail || !wrap || !prose) return
    const wrapRect = wrap.getBoundingClientRect()
    const rawItems = visibleAnnotations.map((ann, idx) => {
      const markEl = prose.querySelector<HTMLElement>(`mark[data-annotation-id="${ann.id}"]`)
      const rawTop = markEl ? Math.max(0, Math.round(markEl.getBoundingClientRect().top - wrapRect.top)) : idx * 96
      const cardEl = marginCardRefs.current.get(ann.id)
      const height = cardEl ? Math.ceil(cardEl.getBoundingClientRect().height) : 76
      return { id: ann.id, rawTop, height, idx }
    })
    rawItems.sort((a, b) => a.rawTop - b.rawTop || a.idx - b.idx)

    const nextPos: Record<number, number> = {}
    let cursorBottom = 0
    for (const item of rawItems) {
      const top = Math.max(item.rawTop, cursorBottom)
      nextPos[item.id] = top
      cursorBottom = top + item.height + 10
    }
    setMarginRailMinHeight((prev) => (prev === cursorBottom ? prev : cursorBottom))
    setMarginPositions((prev) => {
      const prevKeys = Object.keys(prev)
      const nextKeys = Object.keys(nextPos)
      if (prevKeys.length === nextKeys.length && nextKeys.every((k) => prev[Number(k)] === nextPos[Number(k)])) {
        return prev
      }
      return nextPos
    })
  }, [showMarginRail, visibleAnnotations])

  useEffect(() => {
    if (!isDockedPanel) {
      panelResizeCleanupRef.current?.()
      setDragPanelWidth(null)
    }
  }, [isDockedPanel])

  useLayoutEffect(() => {
    if (!showMarginRail || isResizing || dragPanelWidth !== null) return
    recomputeMarginPositions()
    const prose = proseRef.current
    if (!prose || typeof ResizeObserver === 'undefined') return
    const obs = new ResizeObserver(() => recomputeMarginPositions())
    obs.observe(prose)
    return () => obs.disconnect()
  }, [showMarginRail, recomputeMarginPositions, highlightLayoutSeq, fontSize, lineHeight, contentWidthRaw, isResizing, dragPanelWidth])

  const pageScrollCtxRef = useRef({ entry, readMode, hasNext, onNext })
  pageScrollCtxRef.current = { entry, readMode, hasNext, onNext }

  useEffect(() => {
    if (!pageScrollReq || pageScrollReq.seq === lastHandledPageScrollSeqRef.current) return
    lastHandledPageScrollSeqRef.current = pageScrollReq.seq
    const ctx = pageScrollCtxRef.current
    if (!ctx.entry || ctx.readMode === 'embed') return
    const el = scrollRef.current
    if (!el) return
    if (pageScrollReq.dir === 1 && el.scrollTop + el.clientHeight >= el.scrollHeight - 24 && ctx.hasNext) {
      ctx.onNext()
      return
    }
    const step = Math.round(el.clientHeight * 0.85)
    el.scrollBy({ top: pageScrollReq.dir * step, behavior: 'smooth' })
  }, [pageScrollReq])

  if (!entry) {
    const emptyMacDesktop = isMacDesktopApp()
    return (
      <main
        className={`relative ${
          fullscreen ? 'flex' : 'hidden md:flex'
        } min-w-0 flex-1 flex-col items-center justify-center overflow-y-auto bg-stone-50/50 text-stone-400 dark:bg-zinc-950`}
      >
        {emptyMacDesktop && (
          <div data-tauri-drag-region className="absolute inset-x-0 top-0 h-10" />
        )}
        {emptyStateNode ? (
          emptyStateNode
        ) : (
          <>
            <img src="/icon.svg" alt="" className="mb-3 h-12 w-12 opacity-40" />
            <p className="text-sm">选择一篇文章开始从容阅读</p>
            <p className="mt-1 text-xs">按 ? 查看全部快捷键 · J/K 切换条目</p>
          </>
        )}
        {fullscreen && (
          <button
            type="button"
            onClick={onToggleFullscreen}
            className="mt-4 inline-flex items-center gap-1.5 rounded-xl border border-stone-200 bg-white px-3.5 py-1.5 text-xs font-medium text-stone-700 shadow-xs hover:bg-stone-100 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:bg-zinc-800"
          >
            <Minimize2 className="h-3.5 w-3.5" />
            退出全屏 (U)
          </button>
        )}
      </main>
    )
  }

  const safeArticleURL = safeExternalURL(entry.url)
  const embedArticleURL = safeEmbedURL(entry.url)
  const searchProxyURL = isSearchProxyURL(entry.url)
  const safeLightboxOrig = safeExternalURL(lightboxOrigURL || '')
  const safeEnclosureURL = safeExternalURL(entry.enclosure_url)
  const hasAudio =
    Boolean(safeEnclosureURL) &&
    (entry.enclosure_type.startsWith('audio/') || /\.(mp3|m4a|aac|ogg|opus|wav)(\?|$)/i.test(safeEnclosureURL))
  const macDesktop = isMacDesktopApp()
  const showMacInset = macInset ?? (macDesktop && fullscreen)
  const effectiveToolbarHidden = toolbarHidden && readMode !== 'embed' && !anyHeaderMenuOpen && !(macDesktop && fullscreen)
  const effectiveFeedMode = entryFeed ? getEffectiveFeedReadMode(entryFeed, globalDefaultReadMode) : globalDefaultReadMode
  const canRememberCurrentMode = Boolean(
    entryFeed &&
      onQuickUpdateFeedDefaultView &&
      readMode !== effectiveFeedMode &&
      (readMode !== 'embed' || Boolean(embedArticleURL)),
  )

  return (
    <main
      ref={mainRef}
      onTouchStart={(e) => {
        if (e.touches.length !== 1 || lightboxURL || noteModal) {
          edgeSwipeRef.current = null
          return
        }
        const t = e.touches[0]
        if (t.clientX <= 24) {
          edgeSwipeRef.current = { x: t.clientX, y: t.clientY }
        } else {
          edgeSwipeRef.current = null
        }
      }}
      onTouchEnd={(e) => {
        const start = edgeSwipeRef.current
        edgeSwipeRef.current = null
        if (!start || e.changedTouches.length !== 1) return
        const t = e.changedTouches[0]
        const dx = t.clientX - start.x
        const dy = t.clientY - start.y
        if (dx >= 80 && Math.abs(dx) > Math.abs(dy) * 1.5) {
          onBackToList()
        }
      }}
      onTouchCancel={() => {
        edgeSwipeRef.current = null
      }}
      className="relative flex h-full min-w-0 flex-1 flex-col overflow-hidden bg-white dark:bg-zinc-950"
    >
      {customCSS && <style>{customCSS}</style>}

      {effectiveToolbarHidden && (
        <div
          aria-hidden="true"
          data-tauri-drag-region={macDesktop ? '' : undefined}
          onMouseEnter={() => {
            toolbarHiddenRef.current = false
            setToolbarHidden(false)
          }}
          className="absolute left-0 right-0 top-0 z-[25] h-3"
        />
      )}

      {/* Toolbar (in-flow by default; collapses together with the pinned article header only when hide_toolbar_on_scroll is enabled) */}
      <header
        data-tauri-drag-region={macDesktop ? '' : undefined}
        inert={effectiveToolbarHidden || undefined}
        className={`relative shrink-0 ${
          anyHeaderMenuOpen ? 'z-[35]' : 'z-20'
        } flex items-center justify-between gap-1 bg-white px-2 transition-[max-height,opacity] duration-200 sm:gap-2 sm:px-3 dark:bg-zinc-950 ${
          effectiveToolbarHidden
            ? 'pointer-events-none max-h-0 overflow-hidden border-b-0 opacity-0'
            : 'h-12 max-h-12 overflow-visible border-b border-stone-200 opacity-100 dark:border-zinc-800'
        } ${showMacInset ? 'pl-[76px]' : ''}`}
      >
        <div className="flex shrink-0 items-center gap-0.5 sm:gap-1">
          <button
            type="button"
            onClick={onBackToList}
            className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 md:hidden dark:hover:bg-zinc-800"
            title="回到文章列表"
          >
            <ChevronLeft className="h-5 w-5" />
          </button>
          <button
            type="button"
            disabled={!hasPrev}
            onClick={onPrev}
            title="前一篇文章 (P)"
            className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 disabled:opacity-30 dark:hover:bg-zinc-800"
          >
            <ChevronLeft className="h-4 w-4" />
          </button>
          <button
            type="button"
            disabled={!hasNext}
            onClick={onNext}
            title="下一篇文章 (N)"
            className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 disabled:opacity-30 dark:hover:bg-zinc-800"
          >
            <ChevronRight className="h-4 w-4" />
          </button>
          <button
            type="button"
            onClick={onToggleRead}
            title={entry.is_read ? '标记为未读 (,)' : '标记为已读 (,)'}
            className={`rounded-lg p-1.5 hover:bg-stone-100 dark:hover:bg-zinc-800 ${
              entry.is_read ? 'text-stone-400' : 'text-teal-600'
            }`}
          >
            <Circle className={`h-4 w-4 ${entry.is_read ? '' : 'fill-current'}`} />
          </button>
        </div>

        <div className="flex shrink-0 items-center gap-0.5 sm:gap-1">
          <div
            role="group"
            aria-label="当前文章阅读模式"
            className="inline-flex items-center rounded-lg border border-stone-200 bg-stone-100/70 p-0.5 dark:border-zinc-700 dark:bg-zinc-800/80"
          >
            <button
              type="button"
              aria-pressed={readMode === 'feed'}
              onClick={() => onChangeReadMode('feed')}
              title="订阅源自带的 RSS 正文 (I)"
              className={`inline-flex items-center gap-1 rounded-md px-1.5 py-1 text-xs font-medium transition sm:px-2 ${
                readMode === 'feed'
                  ? 'bg-white text-teal-700 shadow-xs dark:bg-zinc-900 dark:text-teal-300'
                  : 'text-stone-600 hover:text-stone-900 dark:text-zinc-300 dark:hover:text-zinc-100'
              }`}
            >
              <FileText className="h-3.5 w-3.5" />
              <span className="hidden sm:inline">RSS原文</span>
            </button>
            <button
              type="button"
              aria-pressed={readMode === 'fulltext'}
              onClick={() => {
                if (entry.has_fulltext) {
                  onChangeReadMode('fulltext')
                } else {
                  onFetchFulltext()
                }
              }}
              disabled={loadingFulltext}
              title={
                entry.has_fulltext
                  ? '切换至提取的网页全文（若订阅源已是全文源，内容可能与 RSS 原文相近，I）'
                  : searchProxyURL
                    ? '当前原文为搜狗搜索链接，订阅源通常已包含完整正文'
                    : '从原网页重新提取正文全文（仅当前文章，I）'
              }
              className={`inline-flex items-center gap-1 rounded-md px-1.5 py-1 text-xs font-medium transition disabled:opacity-60 sm:px-2 ${
                readMode === 'fulltext'
                  ? 'bg-white text-teal-700 shadow-xs dark:bg-zinc-900 dark:text-teal-300'
                  : 'text-stone-600 hover:text-stone-900 dark:text-zinc-300 dark:hover:text-zinc-100'
              }`}
            >
              {loadingFulltext ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <BookOpen className="h-3.5 w-3.5" />}
              <span className="hidden sm:inline">提取全文</span>
            </button>
            {embedArticleURL && (
              <button
                type="button"
                aria-pressed={readMode === 'embed'}
                onClick={() => onChangeReadMode('embed')}
                title="内嵌源网页（仅当前文章）"
                className={`inline-flex items-center gap-1 rounded-md px-1.5 py-1 text-xs font-medium transition sm:px-2 ${
                  readMode === 'embed'
                    ? 'bg-white text-teal-700 shadow-xs dark:bg-zinc-900 dark:text-teal-300'
                    : 'text-stone-600 hover:text-stone-900 dark:text-zinc-300 dark:hover:text-zinc-100'
                }`}
              >
                <Globe className="h-3.5 w-3.5" />
                <span className="hidden md:inline">网页</span>
              </button>
            )}
          </div>
        </div>

        {/* Sticky single-line article title revealed after scrolling past the in-flow title */}
        <div className="hidden min-w-0 flex-1 justify-center px-2 lg:flex">
          <button
            type="button"
            tabIndex={showStickyTitle && readMode !== 'embed' ? 0 : -1}
            onClick={() => scrollRef.current?.scrollTo({ top: 0, behavior: 'smooth' })}
            title={entry.title}
            className={`max-w-full truncate rounded-md px-2 py-1 text-xs font-medium text-stone-700 transition-opacity duration-150 hover:bg-stone-100 dark:text-zinc-200 dark:hover:bg-zinc-800 ${
              showStickyTitle && readMode !== 'embed' ? 'opacity-100' : 'pointer-events-none opacity-0'
            }`}
          >
            {entry.title}
          </button>
        </div>

        <div className="flex shrink-0 items-center gap-0.5 sm:gap-1">
          <button
            type="button"
            onClick={onToggleReadLater}
            title="稍后阅读 (Y)"
            className={`rounded-lg p-1.5 hover:bg-stone-100 dark:hover:bg-zinc-800 ${
              entry.is_read_later ? 'text-amber-500' : 'text-stone-500'
            }`}
          >
            <Bookmark className={`h-4 w-4 ${entry.is_read_later ? 'fill-current' : ''}`} />
          </button>

          {/* Tag dropdown */}
          <div ref={tagMenuRef} className="relative">
            <button
              type="button"
              aria-haspopup="true"
              aria-expanded={tagMenuOpen}
              onClick={() => {
                setStyleMenuOpen(false)
                setMoreMenuOpen(false)
                setTagMenuOpen((v) => !v)
              }}
              title="标签"
              className={`rounded-lg p-1.5 hover:bg-stone-100 dark:hover:bg-zinc-800 ${
                tagMenuOpen
                  ? 'bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                  : entry.tags.length > 0
                    ? 'text-teal-600'
                    : 'text-stone-500'
              }`}
            >
              <TagIcon className="h-4 w-4" />
            </button>
            {tagMenuOpen && (
              <div
                onContextMenu={(e) => e.preventDefault()}
                className="absolute right-0 top-9 z-40 w-52 rounded-xl border border-stone-200 bg-white p-2 shadow-xl dark:border-zinc-800 dark:bg-zinc-900"
              >
                <div className="mb-1 flex items-center justify-between px-1">
                  <span className="text-xs font-semibold text-stone-500">文章标签</span>
                  <button
                    type="button"
                    onClick={() => setTagMenuOpen(false)}
                    aria-label="关闭标签菜单"
                    className="rounded p-0.5 text-stone-400 hover:bg-stone-100 hover:text-stone-600 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
                  >
                    <X className="h-3.5 w-3.5" />
                  </button>
                </div>
                {allTags.length === 0 ? (
                  <p className="px-1 py-2 text-xs text-stone-400">暂无标签</p>
                ) : (
                  <div className="max-h-60 overflow-y-auto">
                    {allTags.map((t) => {
                      const attached = entry.tags.some((et) => et.id === t.id)
                      return (
                        <label
                          key={t.id}
                          className="flex cursor-pointer items-center justify-between rounded-lg px-2 py-1.5 text-xs hover:bg-stone-100 dark:hover:bg-zinc-800"
                        >
                          <span className="inline-flex items-center gap-1.5 truncate">
                            <span className="h-2 w-2 shrink-0 rounded-full" style={{ backgroundColor: t.color }} />
                            <span className="truncate">{t.name}</span>
                          </span>
                          <input
                            type="checkbox"
                            checked={attached}
                            onChange={() => onToggleTag(t.id, attached)}
                          />
                        </label>
                      )
                    })}
                  </div>
                )}
                {onOpenCreateTagForEntry && (
                  <div className="mt-1.5 border-t border-stone-100 pt-1.5 dark:border-zinc-800">
                    <button
                      type="button"
                      onClick={() => {
                        setTagMenuOpen(false)
                        onOpenCreateTagForEntry()
                      }}
                      className="flex w-full items-center gap-1.5 rounded-lg px-2 py-1.5 text-xs font-medium text-teal-700 hover:bg-teal-50 dark:text-teal-300 dark:hover:bg-teal-950/40"
                    >
                      <Plus className="h-3.5 w-3.5" />
                      新建标签
                    </button>
                  </div>
                )}
              </div>
            )}
          </div>

          {pinnedToolbarSet.has('archive_media') && (
            <button
              type="button"
              onClick={onArchiveMedia}
              disabled={archivingMedia}
              title={
                entry.is_media_pinned
                  ? '已设为永久珍藏（免自动清理 · 本地存图，点击取消）'
                  : '设为永久珍藏（免自动清理并本地保存全部配图）'
              }
              className={`hidden rounded-lg p-1.5 hover:bg-stone-100 sm:inline-flex dark:hover:bg-zinc-800 ${
                entry.is_media_pinned
                  ? 'bg-emerald-50 text-emerald-600 dark:bg-emerald-950/50 dark:text-emerald-400'
                  : 'text-stone-500'
              }`}
            >
              {archivingMedia ? <Loader2 className="h-4 w-4 animate-spin" /> : <Archive className="h-4 w-4" />}
            </button>
          )}

          {pinnedToolbarSet.has('share') && onOpenShareHandoff && (
            <button
              type="button"
              onClick={() => {
                const el = scrollRef.current
                const maxScroll = el ? Math.max(0, el.scrollHeight - el.clientHeight) : 0
                const scrollRatio = el && maxScroll > 0 ? Math.min(1, Math.max(0, el.scrollTop / maxScroll)) : 0
                const selectedQuote = (window.getSelection()?.toString() || '').trim().slice(0, 160)
                onOpenShareHandoff({ scrollRatio, selectedQuote })
              }}
              title="分享与跨端接续"
              aria-label="分享与跨端接续"
              className="hidden rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 sm:inline-flex dark:hover:bg-zinc-800"
            >
              <Share2 className="h-4 w-4" />
            </button>
          )}

          {pinnedToolbarSet.has('siyuan') && onSyncToSiYuan && (
            <button
              type="button"
              onClick={onSyncToSiYuan}
              disabled={syncingSiYuan}
              title="推送当前文章与批注到思源笔记"
              className="hidden rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 disabled:opacity-50 sm:inline-flex dark:hover:bg-zinc-800"
            >
              {syncingSiYuan ? <Loader2 className="h-4 w-4 animate-spin" /> : <Send className="h-4 w-4" />}
            </button>
          )}

          {tocEnabled && readMode !== 'embed' && (
            <button
              type="button"
              onClick={() => {
                if (effectiveSidePanelTab === 'toc') {
                  updateSidePanelTab(null)
                } else {
                  updateSidePanelTab('toc', { autoPinOnWide: true })
                }
              }}
              title={tocItems.length > 0 ? `文章目录 (${tocItems.length})` : '文章目录（本文暂无章节标题）'}
              aria-label="文章目录"
              aria-pressed={effectiveSidePanelTab === 'toc'}
              className={`hidden rounded-lg p-1.5 hover:bg-stone-100 sm:inline-flex dark:hover:bg-zinc-800 ${
                effectiveSidePanelTab === 'toc'
                  ? 'bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                  : tocItems.length > 0
                    ? 'text-stone-600 dark:text-zinc-300'
                    : 'text-stone-400 dark:text-zinc-500'
              }`}
            >
              <ListTree className="h-4 w-4" />
            </button>
          )}

          {(() => {
            const linksTotal = entryLinks.outgoing.length + entryLinks.incoming.length
            const badgeCount = annotations.length + linksTotal
            return (
              <button
                type="button"
                onClick={() => {
                  if (effectiveSidePanelTab === 'annotations') {
                    updateSidePanelTab(null)
                  } else {
                    updateSidePanelTab('annotations')
                  }
                }}
                title={`划线、笔记与关联 (${annotations.length} 条批注 · ${linksTotal} 条关联)`}
                aria-label="划线、笔记与关联"
                aria-pressed={effectiveSidePanelTab === 'annotations'}
                className={`relative hidden rounded-lg p-1.5 hover:bg-stone-100 sm:inline-flex dark:hover:bg-zinc-800 ${
                  effectiveSidePanelTab === 'annotations'
                    ? 'bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                    : annotations.length > 0
                      ? 'text-amber-600 dark:text-amber-400'
                      : linksTotal > 0
                        ? 'text-teal-600 dark:text-teal-400'
                        : 'text-stone-500'
                }`}
              >
                <Highlighter className="h-4 w-4" />
                {badgeCount > 0 && (
                  <span
                    className={`absolute -right-0.5 -top-0.5 min-w-[14px] rounded-full px-1 text-center text-[9px] font-bold leading-[14px] text-white ${
                      annotations.length > 0 ? 'bg-amber-500' : 'bg-teal-600'
                    }`}
                  >
                    {badgeCount}
                  </span>
                )}
              </button>
            )
          })()}

          {pinnedToolbarSet.has('tts') && (
            <button
              type="button"
              onClick={toggleSpeech}
              title="语音朗读 (T)"
              className={`hidden rounded-lg p-1.5 hover:bg-stone-100 sm:inline-flex dark:hover:bg-zinc-800 ${
                speaking ? 'text-teal-600' : 'text-stone-500'
              }`}
            >
              {speaking ? <VolumeX className="h-4 w-4" /> : <Volume2 className="h-4 w-4" />}
            </button>
          )}

          {/* Typography Aa Popover */}
          <div ref={styleMenuRef} className="relative">
            <button
              type="button"
              aria-haspopup="true"
              aria-expanded={styleMenuOpen}
              onClick={() => {
                setTagMenuOpen(false)
                setMoreMenuOpen(false)
                setStyleMenuOpen((v) => !v)
              }}
              title="排版与主题设置"
              className={`rounded-lg px-1.5 py-1.5 text-xs font-semibold hover:bg-stone-100 sm:px-2 dark:hover:bg-zinc-800 ${
                styleMenuOpen ? 'bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300' : 'text-stone-600 dark:text-zinc-300'
              }`}
            >
              <span className="inline-flex items-center gap-1">
                <Type className="h-3.5 w-3.5" />
                <span className="hidden sm:inline">Aa</span>
              </span>
            </button>
            {styleMenuOpen && (
              <div
                onContextMenu={(e) => e.preventDefault()}
                className="absolute right-0 top-9 z-40 max-h-[calc(100vh-72px)] w-72 space-y-3 overflow-y-auto rounded-xl border border-stone-200 bg-white p-3.5 text-xs shadow-xl dark:border-zinc-800 dark:bg-zinc-900"
              >
                <div>
                  <div className="mb-1.5 flex items-center justify-between gap-2">
                    <span className="font-medium text-stone-500">外观主题</span>
                    <div className="flex items-center gap-1.5">
                      {onOpenThemeSettings && (
                        <button
                          type="button"
                          onClick={() => {
                            setStyleMenuOpen(false)
                            onOpenThemeSettings()
                          }}
                          className="inline-flex items-center gap-1 text-[11px] font-medium text-teal-600 hover:underline dark:text-teal-400"
                        >
                          <Palette className="h-3 w-3" />
                          32套主题 / 墨水屏
                        </button>
                      )}
                      <button
                        type="button"
                        onClick={() => setStyleMenuOpen(false)}
                        aria-label="关闭排版设置"
                        className="rounded p-0.5 text-stone-400 hover:bg-stone-100 hover:text-stone-600 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
                      >
                        <X className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </div>
                    <div className="grid grid-cols-4 gap-1">
                      {[
                        { id: 'auto', label: '自动' },
                        { id: 'light', label: '浅色' },
                        { id: 'dark', label: '深色' },
                      ].map((t) => (
                        <button
                          key={t.id}
                          type="button"
                          onClick={() =>
                            onUpdateReadingStyle({
                              theme_mode: t.id,
                              eink_mode: 'false',
                            })
                          }
                          className={`rounded-lg border px-2 py-1.5 font-medium ${
                            !einkMode && currentThemeMode === t.id
                              ? 'border-teal-600 bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                              : 'border-stone-200 hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800'
                          }`}
                        >
                          {t.label}
                        </button>
                      ))}
                      <button
                        type="button"
                        onClick={() =>
                          onUpdateReadingStyle({
                            eink_mode: einkMode ? 'false' : 'true',
                          })
                        }
                        className={`rounded-lg border px-1.5 py-1.5 font-medium ${
                          einkMode
                            ? 'border-teal-600 bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                            : 'border-stone-200 hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800'
                        }`}
                      >
                        墨水屏
                      </button>
                    </div>
                  </div>
                  <div>
                    <div className="mb-1.5 font-medium text-stone-500">正文字体</div>
                    <div className="grid grid-cols-3 gap-1">
                      {[
                        { id: 'sans', label: '无衬线' },
                        { id: 'serif', label: '衬线' },
                        { id: 'mono', label: '等宽' },
                      ].map((f) => (
                        <button
                          key={f.id}
                          type="button"
                          onClick={() => onUpdateReadingStyle({ font_family: f.id })}
                          className={`rounded-lg border px-2 py-1.5 font-medium ${
                            fontFamily === f.id
                              ? 'border-teal-600 bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                              : 'border-stone-200 hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800'
                          }`}
                        >
                          {f.label}
                        </button>
                      ))}
                    </div>
                  </div>
                  <div className="flex items-center justify-between">
                    <span className="font-medium text-stone-500">字号</span>
                    <div className="flex items-center gap-2">
                      <button
                        type="button"
                        aria-label="减小字号"
                        title="减小字号 (-)"
                        onClick={() => onChangeFontSize(-1)}
                        className="rounded-lg border border-stone-200 p-1 hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800"
                      >
                        <Minus className="h-3.5 w-3.5" />
                      </button>
                      <span className="w-10 text-center font-mono">{fontSize}px</span>
                      <button
                        type="button"
                        aria-label="增大字号"
                        title="增大字号 (+)"
                        onClick={() => onChangeFontSize(1)}
                        className="rounded-lg border border-stone-200 p-1 hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800"
                      >
                        <Plus className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </div>
                  <div>
                    <div className="mb-1.5 font-medium text-stone-500">行高</div>
                    <div className="grid grid-cols-4 gap-1">
                      {['1.5', '1.78', '2.0', '2.2'].map((lh) => (
                        <button
                          key={lh}
                          type="button"
                          onClick={() => onUpdateReadingStyle({ line_height: lh })}
                          className={`rounded-lg border px-2 py-1 font-mono ${
                            Math.abs(lineHeight - Number(lh)) < 0.01
                              ? 'border-teal-600 bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                              : 'border-stone-200 hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800'
                          }`}
                        >
                          {lh}
                        </button>
                      ))}
                    </div>
                  </div>
                  <div>
                    <div className="mb-1.5 font-medium text-stone-500">版心宽度</div>
                    <div className="grid grid-cols-3 gap-1">
                      {[
                        { val: '620', label: '窄 (620)' },
                        { val: '720', label: '标准 (720)' },
                        { val: '840', label: '较宽 (840)' },
                        { val: '960', label: '超宽 (960)' },
                        { val: '0', label: '自适应' },
                      ].map((w) => (
                        <button
                          key={w.val}
                          type="button"
                          onClick={() => onUpdateReadingStyle({ content_width: w.val })}
                          className={`rounded-lg border px-2 py-1 ${
                            (isAdaptiveWidth ? w.val === '0' : String(contentWidth) === w.val)
                              ? 'border-teal-600 bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                              : 'border-stone-200 hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800'
                          }`}
                        >
                          {w.label}
                        </button>
                      ))}
                    </div>
                  </div>
                  <div>
                    <div className="mb-1.5 font-medium text-stone-500">批注标记形态</div>
                    <div className="grid grid-cols-3 gap-1">
                      {(['underline', 'highlight', 'wavy'] as const).map((style) => (
                        <button
                          key={style}
                          type="button"
                          onClick={() => onUpdateReadingStyle({ annotation_mark_style: style })}
                          className={`rounded-lg border px-2 py-1 font-medium ${
                            annotationMarkStyle === style
                              ? 'border-teal-600 bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                              : 'border-stone-200 hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800'
                          }`}
                        >
                          {ANNOTATION_MARK_STYLE_LABELS[style]}
                        </button>
                      ))}
                    </div>
                  </div>
                  <div>
                    <div className="mb-1.5 flex items-center justify-between gap-2">
                      <span className="font-medium text-stone-500">阅读纸面</span>
                      <span className="text-[10px] text-stone-400">
                        {paperPreset ? paperPreset.name : '跟随外壳'}
                      </span>
                    </div>
                    <div className="grid grid-cols-3 gap-1">
                      {[
                        { id: '', label: '跟随外壳' },
                        { id: 'pure-white', label: '纯白' },
                        { id: 'warm-sand', label: '暖沙' },
                        { id: 'parchment', label: '羊皮' },
                        { id: 'zinc-dark', label: '炭灰' },
                        { id: 'oled-black', label: '纯黑' },
                      ].map((opt) => {
                        const active = !einkMode && (settings.reader_paper_theme || '') === opt.id
                        return (
                          <button
                            key={opt.id || 'follow'}
                            type="button"
                            disabled={einkMode}
                            onClick={() => onUpdateReadingStyle({ reader_paper_theme: opt.id })}
                            className={`rounded-lg border px-1.5 py-1 text-[11px] font-medium disabled:opacity-45 ${
                              active
                                ? 'border-teal-600 bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                                : 'border-stone-200 hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800'
                            }`}
                          >
                            {opt.label}
                          </button>
                        )
                      })}
                    </div>
                  </div>
                  <div className="border-t border-stone-100 pt-2.5 dark:border-zinc-800">
                    <label className="flex cursor-pointer items-center justify-between gap-2">
                      <span className="font-medium text-stone-500">滚动时固定顶部工具栏</span>
                      <input
                        type="checkbox"
                        checked={!hideToolbarOnScroll}
                        onChange={(e) => onUpdateReadingStyle({ hide_toolbar_on_scroll: String(!e.target.checked) })}
                        className="h-3.5 w-3.5 accent-teal-600"
                      />
                    </label>
                  </div>
                </div>
            )}
          </div>

          {speaking && (
            <button
              type="button"
              onClick={toggleSpeech}
              title="停止语音朗读 (T)"
              aria-label="停止语音朗读"
              className="inline-flex items-center gap-1 rounded-lg bg-teal-50 px-2 py-1 text-xs font-medium text-teal-700 hover:bg-teal-100 dark:bg-teal-950/50 dark:text-teal-300 dark:hover:bg-teal-950/80"
            >
              <VolumeX className="h-3.5 w-3.5" />
              <span className="hidden sm:inline">停止朗读</span>
            </button>
          )}

          {pinnedToolbarSet.has('fullscreen') && (
            <button
              type="button"
              onClick={onToggleFullscreen}
              title="切换全屏 (U)"
              className="hidden rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 md:inline-flex dark:hover:bg-zinc-800"
            >
              {fullscreen ? <Minimize2 className="h-4 w-4" /> : <Maximize2 className="h-4 w-4" />}
            </button>
          )}

          {/* More actions menu */}
          <div ref={moreMenuRef} className="relative">
            <button
              type="button"
              aria-haspopup="true"
              aria-expanded={moreMenuOpen}
              onClick={() => {
                setTagMenuOpen(false)
                setStyleMenuOpen(false)
                setCopiedUrl(false)
                setMoreMenuOpen((v) => !v)
              }}
              title="更多文章与订阅源操作"
              className={`rounded-lg p-1.5 hover:bg-stone-100 dark:hover:bg-zinc-800 ${
                moreMenuOpen ? 'bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300' : 'text-stone-500'
              }`}
            >
              <MoreVertical className="h-4 w-4" />
            </button>
            {moreMenuOpen && (
              <div
                onContextMenu={(e) => e.preventDefault()}
                className="absolute right-0 top-9 z-40 max-h-[calc(100vh-72px)] w-64 overflow-y-auto rounded-xl border border-stone-200 bg-white py-1.5 text-xs text-stone-800 shadow-xl dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-200"
              >
                {entryFeed && (
                  <>
                    {onQuickUpdateFeedMarginNotes && (
                      <div className="border-b border-stone-100 px-3 py-2 dark:border-zinc-800">
                        <div className="mb-1.5 text-[11px] text-stone-500 dark:text-zinc-400">此源文章边注</div>
                        <div className="grid grid-cols-3 gap-1">
                          {(['global', 'on', 'off'] as const).map((mode) => {
                            const active = (entryFeed.margin_notes_mode || 'global') === mode
                            return (
                              <button
                                key={mode}
                                type="button"
                                onClick={() => {
                                  setMoreMenuOpen(false)
                                  onQuickUpdateFeedMarginNotes(entryFeed, mode)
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
                    {onEditFeed && (
                      <button
                        type="button"
                        onClick={() => {
                          setMoreMenuOpen(false)
                          onEditFeed(entryFeed)
                        }}
                        className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                      >
                        <Settings2 className="h-3.5 w-3.5 text-teal-600" />
                        编辑此订阅源设置
                      </button>
                    )}
                    {onQuickUpdateFeedDefaultView && (entryFeed.default_view || 'global') !== 'global' && (
                      <button
                        type="button"
                        onClick={() => {
                          setMoreMenuOpen(false)
                          onQuickUpdateFeedDefaultView(entryFeed, 'global')
                        }}
                        className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                      >
                        <RefreshCw className="h-3.5 w-3.5 text-stone-500" />
                        默认阅读模式恢复跟随全局
                      </button>
                    )}
                  </>
                )}

                {onRefetchFulltext && (
                  <button
                    type="button"
                    disabled={loadingFulltext || searchProxyURL || !safeArticleURL}
                    onClick={() => {
                      setMoreMenuOpen(false)
                      onRefetchFulltext()
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 disabled:opacity-40 dark:hover:bg-zinc-800"
                  >
                    <RefreshCw className={`h-3.5 w-3.5 ${loadingFulltext ? 'animate-spin' : ''}`} />
                    重新提取网页全文
                  </button>
                )}

                {(entryFeed || onRefetchFulltext) && (
                  <div className="my-1 border-t border-stone-100 dark:border-zinc-800" />
                )}

                {onOpenShareHandoff && (
                  <button
                    type="button"
                    onClick={() => {
                      setMoreMenuOpen(false)
                      const el = scrollRef.current
                      const maxScroll = el ? Math.max(0, el.scrollHeight - el.clientHeight) : 0
                      const scrollRatio = el && maxScroll > 0 ? Math.min(1, Math.max(0, el.scrollTop / maxScroll)) : 0
                      const selectedQuote = (window.getSelection()?.toString() || '').trim().slice(0, 160)
                      onOpenShareHandoff({ scrollRatio, selectedQuote })
                    }}
                    className={`flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800 ${
                      pinnedToolbarSet.has('share') ? 'sm:hidden' : ''
                    }`}
                  >
                    <Share2 className="h-3.5 w-3.5 text-teal-600" />
                    分享与跨端接续
                  </button>
                )}

                {safeArticleURL && (
                  <>
                    <button
                      type="button"
                      onClick={() => {
                        setMoreMenuOpen(false)
                        openExternalURL(safeArticleURL)
                      }}
                      className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                    >
                      <ExternalLink className="h-3.5 w-3.5" />
                      在浏览器打开原文 (V)
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        const writeP = navigator.clipboard?.writeText(safeArticleURL)
                        if (!writeP) return
                        void writeP
                          .then(() => {
                            setCopiedUrl(true)
                            if (copiedTimerRef.current !== null) {
                              window.clearTimeout(copiedTimerRef.current)
                            }
                            copiedTimerRef.current = window.setTimeout(() => {
                              copiedTimerRef.current = null
                              setCopiedUrl(false)
                            }, 1200)
                          })
                          .catch(() => {})
                      }}
                      className="flex w-full items-center justify-between gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                    >
                      <span className="inline-flex items-center gap-2">
                        {copiedUrl ? <Check className="h-3.5 w-3.5 text-teal-600" /> : <Copy className="h-3.5 w-3.5" />}
                        {copiedUrl ? '已复制链接' : '复制原文链接 (Shift+C)'}
                      </span>
                    </button>
                  </>
                )}

                <button
                  type="button"
                  disabled={archivingMedia}
                  onClick={() => {
                    setMoreMenuOpen(false)
                    onArchiveMedia()
                  }}
                  className={`flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 disabled:opacity-40 dark:hover:bg-zinc-800 ${
                    pinnedToolbarSet.has('archive_media') ? 'sm:hidden' : ''
                  }`}
                >
                  <Archive className={`h-3.5 w-3.5 ${entry.is_media_pinned ? 'text-emerald-600' : ''}`} />
                  {entry.is_media_pinned ? '取消永久珍藏' : '设为永久珍藏'}
                </button>

                {onSyncToSiYuan && (
                  <button
                    type="button"
                    disabled={syncingSiYuan}
                    onClick={() => {
                      setMoreMenuOpen(false)
                      onSyncToSiYuan()
                    }}
                    className={`flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 disabled:opacity-40 dark:hover:bg-zinc-800 ${
                      pinnedToolbarSet.has('siyuan') ? 'sm:hidden' : ''
                    }`}
                  >
                    {syncingSiYuan ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Send className="h-3.5 w-3.5 text-teal-600" />}
                    推送到思源笔记
                  </button>
                )}

                <button
                  type="button"
                  onClick={() => {
                    setMoreMenuOpen(false)
                    const nextMode: AnnotationDisplayMode = annotationDisplayMode === 'sidebar' ? 'popup' : 'sidebar'
                    onUpdateReadingStyle({
                      annotation_display_mode: nextMode,
                      annotation_margin_notes: nextMode === 'sidebar' ? 'true' : 'false',
                    })
                  }}
                  className="flex w-full items-center justify-between gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800"
                >
                  <span className="inline-flex items-center gap-2">
                    <MessageSquareText className="h-3.5 w-3.5 text-teal-600" />
                    批注展示方式
                  </span>
                  <span className="text-[11px] text-stone-500 dark:text-zinc-400">
                    {ANNOTATION_DISPLAY_MODE_LABELS[annotationDisplayMode]}
                  </span>
                </button>

                {tocEnabled && readMode !== 'embed' && (
                  <button
                    type="button"
                    onClick={() => {
                      setMoreMenuOpen(false)
                      if (effectiveSidePanelTab === 'toc') {
                        updateSidePanelTab(null)
                      } else {
                        updateSidePanelTab('toc', { autoPinOnWide: true })
                      }
                    }}
                    className="flex w-full items-center justify-between gap-2 px-3 py-1.5 text-left hover:bg-stone-100 sm:hidden dark:hover:bg-zinc-800"
                  >
                    <span className="inline-flex items-center gap-2">
                      <ListTree className="h-3.5 w-3.5 text-teal-600" />
                      文章目录
                    </span>
                    {tocItems.length > 0 && (
                      <span className="rounded-full bg-stone-100 px-1.5 py-0.5 text-[10px] font-semibold text-stone-600 dark:bg-zinc-800 dark:text-zinc-300">
                        {tocItems.length}
                      </span>
                    )}
                  </button>
                )}

                <button
                  type="button"
                  onClick={() => {
                    setMoreMenuOpen(false)
                    if (effectiveSidePanelTab === 'annotations') {
                      updateSidePanelTab(null)
                    } else {
                      updateSidePanelTab('annotations')
                    }
                  }}
                  className="flex w-full items-center justify-between gap-2 px-3 py-1.5 text-left hover:bg-stone-100 sm:hidden dark:hover:bg-zinc-800"
                >
                  <span className="inline-flex items-center gap-2">
                    <Highlighter className="h-3.5 w-3.5 text-amber-500" />
                    划线、笔记与关联
                  </span>
                  {annotations.length + entryLinks.outgoing.length + entryLinks.incoming.length > 0 && (
                    <span className="rounded-full bg-amber-100 px-1.5 py-0.5 text-[10px] font-semibold text-amber-800 dark:bg-amber-950 dark:text-amber-300">
                      {annotations.length + entryLinks.outgoing.length + entryLinks.incoming.length}
                    </span>
                  )}
                </button>

                <button
                  type="button"
                  onClick={() => {
                    setMoreMenuOpen(false)
                    toggleSpeech()
                  }}
                  className={`flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800 ${
                    pinnedToolbarSet.has('tts') ? 'sm:hidden' : ''
                  }`}
                >
                  {speaking ? <VolumeX className="h-3.5 w-3.5 text-teal-600" /> : <Volume2 className="h-3.5 w-3.5" />}
                  {speaking ? '停止语音朗读 (T)' : '语音朗读 (T)'}
                </button>

                <button
                  type="button"
                  onClick={() => {
                    setMoreMenuOpen(false)
                    onToggleFullscreen()
                  }}
                  className={`hidden w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 dark:hover:bg-zinc-800 ${
                    pinnedToolbarSet.has('fullscreen') ? '' : 'md:flex'
                  }`}
                >
                  {fullscreen ? <Minimize2 className="h-3.5 w-3.5" /> : <Maximize2 className="h-3.5 w-3.5" />}
                  {fullscreen ? '退出全屏 (U)' : '进入全屏 (U)'}
                </button>
              </div>
            )}
          </div>
        </div>
      </header>

      {annotationErr && !noteModal && (
        <button
          type="button"
          onClick={() => setAnnotationErr('')}
          title="点击关闭错误提示"
          className="relative z-10 mx-4 mt-2 flex shrink-0 items-center justify-between gap-2 rounded-xl border border-red-200 bg-red-50 px-3 py-1.5 text-left text-xs text-red-700 dark:border-red-900/50 dark:bg-red-950/30 dark:text-red-300"
        >
          <span>{annotationErr}</span>
          <X className="h-3.5 w-3.5 shrink-0" />
        </button>
      )}

      {/* Scrollable article body or embedded webpage */}
      {readMode === 'embed' && embedArticleURL ? (
        <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-stone-200 bg-stone-50 px-4 py-1.5 text-xs text-stone-600 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-400">
            <span className="truncate">内嵌源网页视图 · 若页面因站点防嵌入策略显示空白，可一键切换：</span>
            <div className="flex items-center gap-2 shrink-0">
              {canRememberCurrentMode && entryFeed && onQuickUpdateFeedDefaultView && (
                <button
                  type="button"
                  onClick={() => onQuickUpdateFeedDefaultView(entryFeed, 'embed')}
                  className="rounded-md border border-teal-300 bg-teal-50 px-2 py-0.5 font-medium text-teal-700 hover:bg-teal-100 dark:border-teal-800 dark:bg-teal-950/50 dark:text-teal-300"
                >
                  设为本源默认
                </button>
              )}
              <button
                type="button"
                onClick={() => {
                  if (entry.has_fulltext) {
                    onChangeReadMode('fulltext')
                  } else {
                    onFetchFulltext()
                  }
                }}
                className="rounded-md border border-stone-300 bg-white px-2 py-0.5 font-medium text-stone-700 hover:bg-stone-100 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 dark:hover:bg-zinc-700"
              >
                提取全文
              </button>
              <button
                type="button"
                onClick={() => onChangeReadMode('feed')}
                className="rounded-md border border-stone-300 bg-white px-2 py-0.5 font-medium text-stone-700 hover:bg-stone-100 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 dark:hover:bg-zinc-700"
              >
                RSS原文
              </button>
              <a
                href={embedArticleURL}
                target="_blank"
                rel="noopener noreferrer"
                onClick={(e) => handleExternalAnchorClick(e, embedArticleURL)}
                className="rounded-md bg-teal-600 px-2 py-0.5 font-medium text-white hover:bg-teal-700"
              >
                {isDesktopApp() ? '在默认浏览器打开' : '新标签页打开'}
              </a>
            </div>
          </div>
          <iframe
            src={embedArticleURL}
            title={entry.title}
            className={`h-full w-full flex-1 border-0 bg-white ${isResizing || anyHeaderMenuOpen ? 'pointer-events-none' : ''}`}
            sandbox="allow-scripts allow-same-origin allow-forms allow-popups"
            referrerPolicy="no-referrer"
          />
        </div>
      ) : (
        <div className="flex min-h-0 flex-1 overflow-hidden">
          <div className="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
            {showReadingProgress && (
              <div className="fw-progress-track pointer-events-none h-0.5 w-full shrink-0 overflow-hidden">
                <div
                  ref={progressFillRef}
                  className="fw-progress-fill h-full w-full origin-left will-change-transform"
                  style={{ transform: 'scaleX(0)' }}
                />
              </div>
            )}

            <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden">
              {trimmedSearchHighlight && (
                <div className="absolute left-1/2 top-2.5 z-[19] flex max-w-[calc(100%-1.5rem)] -translate-x-1/2 items-center gap-1.5 rounded-full border border-stone-200 bg-white/95 px-3 py-1 text-xs shadow-md backdrop-blur-xs dark:border-zinc-700 dark:bg-zinc-900/95">
                  <Search className="h-3.5 w-3.5 shrink-0 text-amber-600 dark:text-amber-400" />
                  <span className="max-w-[140px] truncate font-medium text-stone-800 dark:text-zinc-200" title={trimmedSearchHighlight}>
                    {trimmedSearchHighlight}
                  </span>
                  <span className="shrink-0 tabular-nums text-[11px] text-stone-500 dark:text-zinc-400">
                    {searchHitCount > 0 ? `${activeSearchHitIdx + 1} / ${searchHitCount}` : '本视图未命中'}
                  </span>
                  {searchHitCount === 0 && readMode === 'feed' && entry.has_fulltext && (
                    <button
                      type="button"
                      onClick={() => onChangeReadMode('fulltext')}
                      className="shrink-0 rounded-md bg-teal-50 px-1.5 py-0.5 text-[11px] font-medium text-teal-700 hover:bg-teal-100 dark:bg-teal-950/50 dark:text-teal-300"
                    >
                      看全文
                    </button>
                  )}
                  {searchHitCount > 1 && (
                    <>
                      <button
                        type="button"
                        onClick={() => focusSearchHitAt(activeSearchHitIdx - 1, true)}
                        title="上一处匹配"
                        aria-label="上一处匹配"
                        className="rounded-full p-0.5 text-stone-500 hover:bg-stone-100 hover:text-stone-800 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-100"
                      >
                        <ChevronUp className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        onClick={() => focusSearchHitAt(activeSearchHitIdx + 1, true)}
                        title="下一处匹配"
                        aria-label="下一处匹配"
                        className="rounded-full p-0.5 text-stone-500 hover:bg-stone-100 hover:text-stone-800 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-100"
                      >
                        <ChevronDown className="h-3.5 w-3.5" />
                      </button>
                    </>
                  )}
                  {onClearSearchHighlight && (
                    <button
                      type="button"
                      onClick={onClearSearchHighlight}
                      title="关闭搜索高亮"
                      aria-label="关闭搜索高亮"
                      className="rounded-full p-0.5 text-stone-400 hover:bg-stone-100 hover:text-stone-700 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
                    >
                      <X className="h-3.5 w-3.5" />
                    </button>
                  )}
                </div>
              )}

              <div
                ref={scrollRef}
                data-fw-paper={paperPreset ? 'custom' : undefined}
                data-fw-paper-mode={paperPreset?.mode}
                style={paperStyleVars}
                onScroll={handleScroll}
                onClick={handleInkClick}
                className="min-h-0 min-w-0 flex-1 overflow-y-auto px-5 pb-10 pt-6 sm:px-10 sm:pt-8"
              >
                {/* In-flow article title & metadata (scrolls naturally with paper; positioned above bodyWrapRef so marginRail coordinates stay exact) */}
                <div
                  ref={articleTitleRef}
                  className={showMarginRail ? 'mx-auto mb-6 flex items-start justify-center gap-6' : 'mb-6'}
                >
                  <div
                    className={
                      showMarginRail
                        ? 'fw-paper-divider min-w-0 flex-1 border-b border-stone-200/80 pb-5 dark:border-zinc-800'
                        : 'fw-paper-divider mx-auto border-b border-stone-200/80 pb-5 dark:border-zinc-800'
                    }
                    style={{ maxWidth: isAdaptiveWidth ? '100%' : `${contentWidth}px` }}
                  >
                    <h1 className="fw-paper-title text-xl font-bold leading-snug tracking-tight text-stone-900 sm:text-[1.7rem] dark:text-zinc-50">
                      {safeArticleURL ? (
                        <a
                          href={safeArticleURL}
                          target="_blank"
                          rel="noopener noreferrer"
                          onClick={(e) => handleExternalAnchorClick(e, safeArticleURL)}
                          className="hover:text-teal-600 dark:hover:text-teal-400"
                        >
                          {renderHighlightedText(entry.title, trimmedSearchHighlight)}
                        </a>
                      ) : (
                        renderHighlightedText(entry.title, trimmedSearchHighlight)
                      )}
                    </h1>
                    <div className="fw-paper-meta mt-3 flex flex-wrap items-center gap-x-2.5 gap-y-1.5 text-xs text-stone-500 dark:text-zinc-400">
                      <div className="inline-flex items-center gap-1">
                        {canJumpToFeed && onJumpToFeed && entry.feed_id > 0 ? (
                          <button
                            type="button"
                            onClick={() => onJumpToFeed(entry.feed_id, entry.feed_title, { keepEntry: true })}
                            title={`在左侧定位订阅源：${entry.feed_title}`}
                            className="fw-paper-accent font-medium text-teal-700 hover:underline dark:text-teal-400"
                          >
                            {entry.feed_title}
                          </button>
                        ) : (
                          <span className="fw-paper-accent font-medium text-teal-700 dark:text-teal-400">{entry.feed_title}</span>
                        )}
                        {entryFeed && !entryFeed.is_archived && onTogglePinFeed && (
                          <button
                            type="button"
                            onClick={() => onTogglePinFeed(entryFeed)}
                            title={entryFeed.is_pinned ? `取消特别关注「${entryFeed.title}」` : `将「${entryFeed.title}」加入特别关注（置顶）`}
                            aria-label={entryFeed.is_pinned ? '取消特别关注此订阅源' : '加入特别关注此订阅源'}
                            aria-pressed={entryFeed.is_pinned}
                            className={`rounded p-0.5 transition hover:bg-stone-100 dark:hover:bg-zinc-800 ${
                              entryFeed.is_pinned
                                ? 'fw-paper-accent text-teal-600 dark:text-teal-400'
                                : 'fw-paper-muted text-stone-400 hover:text-teal-700 dark:hover:text-teal-300'
                            }`}
                          >
                            <Pin className={`h-3.5 w-3.5 ${entryFeed.is_pinned ? 'fill-current' : ''}`} />
                          </button>
                        )}
                        {entryFeed?.is_archived && (
                          <span className="rounded bg-stone-200/80 px-1.5 py-0.5 text-[10px] font-medium text-stone-600 dark:bg-zinc-800 dark:text-zinc-400">
                            低噪源
                          </span>
                        )}
                        {entryFeed && onEditFeed && (
                          <button
                            type="button"
                            onClick={() => onEditFeed(entryFeed)}
                            title={`编辑「${entryFeed.title}」订阅源设置`}
                            aria-label="编辑此订阅源设置"
                            className="fw-paper-muted rounded p-0.5 text-stone-400 hover:bg-stone-100 hover:text-teal-700 dark:hover:bg-zinc-800 dark:hover:text-teal-300"
                          >
                            <Settings2 className="h-3.5 w-3.5" />
                          </button>
                        )}
                      </div>
                      {canRememberCurrentMode && entryFeed && onQuickUpdateFeedDefaultView && (
                        <button
                          type="button"
                          onClick={() => onQuickUpdateFeedDefaultView(entryFeed, readMode)}
                          title={`将「${READ_MODE_LABELS[readMode]}」设为「${entryFeed.title}」的默认阅读模式`}
                          className="inline-flex items-center gap-1 rounded-full border border-teal-300/80 bg-teal-50/70 px-2 py-0.5 text-[11px] font-medium text-teal-700 hover:bg-teal-100/80 dark:border-teal-800 dark:bg-teal-950/40 dark:text-teal-300 dark:hover:bg-teal-950/70"
                        >
                          将「{READ_MODE_LABELS[readMode]}」设为本源默认
                        </button>
                      )}
                      {entry.author && <span>作者：{entry.author}</span>}
                      <span>{new Date(entry.published_at).toLocaleString('zh-CN')}</span>
                      {readingStats.chars > 0 && (
                        <span className="fw-paper-muted tabular-nums">
                          {readingStats.label}
                        </span>
                      )}
                      {entry.is_media_pinned ? (
                        <span className="rounded bg-emerald-100 px-1.5 py-0.5 text-[11px] text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300">
                          永久珍藏（免清理）
                        </span>
                      ) : (
                        entry.is_media_archived && (
                          <span className="rounded bg-teal-100 px-1.5 py-0.5 text-[11px] text-teal-800 dark:bg-teal-950 dark:text-teal-300">
                            图片已转内链
                          </span>
                        )
                      )}
                      {entry.tags.map((t) => (
                        <span
                          key={t.id}
                          className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium text-white"
                          style={{ backgroundColor: t.color }}
                        >
                          {onSelectTagScope ? (
                            <button
                              type="button"
                              onClick={() => onSelectTagScope(t)}
                              title={`查看「${t.name}」标签下的全部文章`}
                              className="hover:underline"
                            >
                              {t.name}
                            </button>
                          ) : (
                            <span>{t.name}</span>
                          )}
                          <button
                            type="button"
                            onClick={() => onToggleTag(t.id, true)}
                            title={`移除标签「${t.name}」`}
                            aria-label={`移除标签 ${t.name}`}
                            className="rounded-full p-0.5 opacity-80 hover:bg-black/20 hover:opacity-100"
                          >
                            <X className="h-2.5 w-2.5" />
                          </button>
                        </span>
                      ))}
                      {otherModeAnnotations.length > 0 && (
                        <button
                          type="button"
                          onClick={() => {
                            if (otherModeKey === 'fulltext' && !entry.has_fulltext) {
                              onFetchFulltext()
                            } else {
                              onChangeReadMode(otherModeKey)
                            }
                          }}
                          className="inline-flex items-center gap-1 rounded-full border border-amber-300/80 bg-amber-50/80 px-2 py-0.5 text-[11px] font-medium text-amber-800 hover:bg-amber-100/80 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-300 dark:hover:bg-amber-950/70"
                        >
                          <Highlighter className="h-3 w-3" />
                          {otherModeKey === 'fulltext' ? '提取全文' : 'RSS原文'}中有 {otherModeAnnotations.length} 条划线 · 切换查看
                        </button>
                      )}
                      {annotationsLoadErr && (
                        <button
                          type="button"
                          onClick={() => loadAnnotationsForEntry(entry.id)}
                          className="inline-flex items-center gap-1 rounded-full border border-red-200 bg-red-50 px-2 py-0.5 text-[11px] font-medium text-red-700 hover:bg-red-100 dark:border-red-900/60 dark:bg-red-950/40 dark:text-red-300 dark:hover:bg-red-950/70"
                        >
                          划线加载失败 · 点击重试
                        </button>
                      )}
                    </div>
                  </div>
                  {showMarginRail && <div aria-hidden="true" className="w-56 shrink-0" />}
                </div>

                <div ref={bodyWrapRef} className={showMarginRail ? 'mx-auto flex items-start justify-center gap-6' : ''}>
                  <article
                    className={showMarginRail ? 'min-w-0 flex-1' : 'mx-auto'}
                    style={{ maxWidth: isAdaptiveWidth ? '100%' : `${contentWidth}px`, fontSize: `${fontSize}px` }}
                  >
            {loadingFulltext && (
              <div className="mb-5 flex items-center gap-2 rounded-xl border border-teal-200 bg-teal-50/70 px-3.5 py-2 text-xs text-teal-800 dark:border-teal-900 dark:bg-teal-950/40 dark:text-teal-300">
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
                正在提取网页全文…
              </div>
            )}
            {fulltextError && fulltextError.entryId === entry.id && !loadingFulltext && (
              <div className="mb-5 flex flex-wrap items-center justify-between gap-2 rounded-xl border border-amber-200 bg-amber-50/80 px-3.5 py-2.5 text-xs text-amber-900 dark:border-amber-900/60 dark:bg-amber-950/35 dark:text-amber-200">
                <span className="min-w-0 flex-1 break-words">全文提取失败：{fulltextError.message}</span>
                <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                  {embedArticleURL && (
                    <button
                      type="button"
                      onClick={() => onChangeReadMode('embed')}
                      className="rounded-md border border-amber-300 bg-white px-2 py-0.5 font-medium text-amber-900 hover:bg-amber-100 dark:border-amber-800 dark:bg-zinc-900 dark:text-amber-200 dark:hover:bg-amber-950/70"
                    >
                      改用内嵌网页
                    </button>
                  )}
                  {safeArticleURL && (
                    <button
                      type="button"
                      onClick={() => openExternalURL(safeArticleURL)}
                      className="rounded-md border border-amber-300 bg-white px-2 py-0.5 font-medium text-amber-900 hover:bg-amber-100 dark:border-amber-800 dark:bg-zinc-900 dark:text-amber-200 dark:hover:bg-amber-950/70"
                    >
                      浏览器打开
                    </button>
                  )}
                  {entryFeed && onEditFeed && (
                    <button
                      type="button"
                      onClick={() => onEditFeed(entryFeed)}
                      className="rounded-md border border-amber-300 bg-white px-2 py-0.5 font-medium text-amber-900 hover:bg-amber-100 dark:border-amber-800 dark:bg-zinc-900 dark:text-amber-200 dark:hover:bg-amber-950/70"
                    >
                      编辑源规则
                    </button>
                  )}
                  {onDismissFulltextError && (
                    <button
                      type="button"
                      aria-label="关闭全文提取失败提示"
                      onClick={onDismissFulltextError}
                      className="rounded p-0.5 opacity-70 hover:opacity-100"
                    >
                      <X className="h-3.5 w-3.5" />
                    </button>
                  )}
                </div>
              </div>
            )}

          {hasAudio && (
            <div className="my-4 flex items-center justify-between gap-3 rounded-xl border border-teal-200/80 bg-teal-50/70 px-4 py-3 dark:border-teal-900/60 dark:bg-teal-950/30">
              <div className="flex min-w-0 items-center gap-2.5">
                <Volume2 className="h-4 w-4 shrink-0 text-teal-600" />
                <div className="min-w-0">
                  <div className="truncate text-xs font-semibold text-teal-900 dark:text-teal-200">播客音频附件</div>
                  <div className="truncate text-[11px] text-teal-700/80 dark:text-teal-400">
                    在底部全局播放器中持续收听（切文章不中断）
                  </div>
                </div>
              </div>
              <button
                type="button"
                onClick={() =>
                  onPlayPodcast({
                    entryId: entry.id,
                    title: entry.title,
                    feedTitle: entry.feed_title,
                    src: resolveMediaURL(safeEnclosureURL),
                  })
                }
                className="shrink-0 rounded-lg bg-teal-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-teal-700"
              >
                {activePodcastEntryId === entry.id
                  ? activePodcastPlaying
                    ? '正在底部播放 · 点击暂停'
                    : '底部已暂停 · 点击继续'
                  : '播放播客'}
              </button>
            </div>
          )}

          {renderedHTML ? (
            <ArticleProse
              proseRef={proseRef}
              proseHTMLObj={proseHTMLObj}
              lineHeight={lineHeight}
              wrapCode={wrapCode}
              fontFamily={fontFamily}
              markStyle={annotationMarkStyle}
              onMouseUp={handleProseMouseUp}
              onTouchEnd={handleProseMouseUp}
              onClick={handleProseClick}
              onMouseOver={handleProseMouseOver}
              onMouseOut={handleProseMouseOut}
            />
          ) : readMode === 'fulltext' && loadingFulltext && !entry.has_fulltext ? (
            <div className="flex items-center gap-2 py-8 text-sm text-teal-700 dark:text-teal-300">
              <Loader2 className="h-4 w-4 animate-spin" />
              正在提取网页全文…
            </div>
          ) : loadingContent || (readMode === 'fulltext' && loadingFulltext) ? (
            <div className="flex items-center gap-2 py-8 text-sm text-stone-400 dark:text-zinc-500">
              <Loader2 className="h-4 w-4 animate-spin" />
              正在加载正文…
            </div>
          ) : (
            <div className="feedweir-prose" style={{ lineHeight }}>
              <p>{entry.summary || '（无正文内容）'}</p>
            </div>
          )}

          {/* End-of-article reading footer & next-entry preview card */}
          {!loadingContent && !(readMode === 'fulltext' && loadingFulltext && !entry.has_fulltext) && (
            <footer className="fw-paper-divider mt-10 border-t border-stone-200/80 pt-6 text-xs dark:border-zinc-800">
              <div className="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  onClick={onToggleReadLater}
                  className={`inline-flex items-center gap-1.5 rounded-xl border px-3 py-1.5 font-medium transition ${
                    entry.is_read_later
                      ? 'border-amber-300 bg-amber-50 text-amber-800 dark:border-amber-800 dark:bg-amber-950/50 dark:text-amber-300'
                      : 'fw-paper-card border-stone-200 bg-stone-50 text-stone-700 hover:bg-stone-100 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:bg-zinc-800'
                  }`}
                >
                  <Bookmark className={`h-3.5 w-3.5 ${entry.is_read_later ? 'fill-current' : ''}`} />
                  {entry.is_read_later ? '已加入稍后阅读' : '稍后阅读'}
                </button>
                <button
                  type="button"
                  disabled={archivingMedia}
                  onClick={onArchiveMedia}
                  className={`inline-flex items-center gap-1.5 rounded-xl border px-3 py-1.5 font-medium transition disabled:opacity-50 ${
                    entry.is_media_pinned
                      ? 'border-emerald-300 bg-emerald-50 text-emerald-800 dark:border-emerald-800 dark:bg-emerald-950/50 dark:text-emerald-300'
                      : 'fw-paper-card border-stone-200 bg-stone-50 text-stone-700 hover:bg-stone-100 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:bg-zinc-800'
                  }`}
                >
                  {archivingMedia ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Archive className="h-3.5 w-3.5" />}
                  {entry.is_media_pinned ? '已永久珍藏' : '永久珍藏'}
                </button>
                {onSyncToSiYuan && (
                  <button
                    type="button"
                    disabled={syncingSiYuan}
                    onClick={onSyncToSiYuan}
                    className="fw-paper-card inline-flex items-center gap-1.5 rounded-xl border border-stone-200 bg-stone-50 px-3 py-1.5 font-medium text-stone-700 transition hover:bg-stone-100 disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:bg-zinc-800"
                  >
                    {syncingSiYuan ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Send className="h-3.5 w-3.5" />}
                    推送思源
                  </button>
                )}
                {safeArticleURL && (
                  <a
                    href={safeArticleURL}
                    target="_blank"
                    rel="noopener noreferrer"
                    onClick={(e) => handleExternalAnchorClick(e, safeArticleURL)}
                    className="fw-paper-card inline-flex items-center gap-1.5 rounded-xl border border-stone-200 bg-stone-50 px-3 py-1.5 font-medium text-stone-700 transition hover:bg-stone-100 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:bg-zinc-800"
                  >
                    <ExternalLink className="h-3.5 w-3.5" />
                    打开原文
                  </a>
                )}
              </div>

              {hasNext && nextEntry ? (
                <button
                  type="button"
                  onClick={onNext}
                  className="fw-paper-card group mt-4 flex w-full items-center justify-between gap-3 rounded-2xl border border-stone-200 bg-stone-50/80 px-4 py-3.5 text-left transition hover:border-teal-500/60 hover:bg-teal-50/40 dark:border-zinc-800 dark:bg-zinc-900/70 dark:hover:border-teal-700 dark:hover:bg-teal-950/30"
                >
                  <div className="min-w-0 flex-1">
                    <div className="fw-paper-muted text-[11px] text-stone-500 dark:text-zinc-400">
                      下一篇 · {nextEntry.feed_title} · {formatRelativeTime(nextEntry.published_at)}
                    </div>
                    <div className="fw-paper-title mt-1 line-clamp-2 text-sm font-semibold text-stone-900 dark:text-zinc-100">
                      {nextEntry.title}
                    </div>
                  </div>
                  <ChevronRight className="fw-paper-accent h-4 w-4 shrink-0 text-stone-400 transition group-hover:translate-x-0.5 group-hover:text-teal-600 dark:group-hover:text-teal-400" />
                </button>
              ) : (
                <div className="fw-paper-muted mt-4 text-center text-[11px] text-stone-400 dark:text-zinc-500">
                  已读至当前列表末尾
                </div>
              )}
            </footer>
          )}
              </article>

              {showMarginRail && (
                <aside
                  ref={marginRailRef}
                  aria-label="正文边注栏"
                  style={{ minHeight: `${marginRailMinHeight}px` }}
                  className="relative w-56 shrink-0"
                >
                  {visibleAnnotations.map((ann) => {
                    const top = marginPositions[ann.id] ?? 0
                    const dotClass = ANNOTATION_COLORS.find((c) => c.id === ann.color)?.dotClass ?? 'bg-amber-400'
                    const isActive = activeAnnotationId === ann.id
                    const commentList = ann.comments && ann.comments.length > 0 ? ann.comments : []
                    return (
                      <div
                        key={ann.id}
                        ref={(el) => {
                          if (el) marginCardRefs.current.set(ann.id, el)
                          else marginCardRefs.current.delete(ann.id)
                        }}
                        style={{ top: `${top}px` }}
                        onClick={(e) => {
                          e.stopPropagation()
                          handleJumpToAnnotation(ann)
                        }}
                        className={`fw-paper-margin-card absolute left-0 right-0 cursor-pointer rounded-xl border bg-white/95 p-2.5 text-xs shadow-xs transition hover:border-teal-500/70 dark:bg-zinc-900/95 ${
                          isActive
                            ? 'border-amber-500 ring-2 ring-amber-400/40 dark:border-amber-400'
                            : 'border-stone-200/90 dark:border-zinc-800'
                        }`}
                      >
                        <div className="mb-1 flex items-center justify-between gap-1.5 text-[10px] text-stone-400 dark:text-zinc-500">
                          <span className="inline-flex items-center gap-1">
                            <span className={`h-2 w-2 rounded-full ${dotClass}`} />
                            <span>{formatRelativeTime(ann.updated_at)}</span>
                          </span>
                          <button
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation()
                              setAnnotationErr('')
                              setNoteModal({
                                mode: 'edit',
                                annotationId: ann.id,
                                viewMode: ann.view_mode,
                                quote_text: ann.quote_text,
                                prefix_context: ann.prefix_context,
                                suffix_context: ann.suffix_context,
                                color: ann.color,
                                note: '',
                              })
                            }}
                            className="fw-paper-muted rounded px-1 py-0.5 text-[10px] text-stone-500 hover:bg-stone-100 hover:text-stone-800 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
                          >
                            {commentList.length > 0 || ann.note ? '编辑/追记' : '写笔记'}
                          </button>
                        </div>
                        <div className="fw-paper-margin-quote line-clamp-2 border-l-2 border-amber-400 pl-1.5 text-[11px] leading-snug text-stone-600 dark:text-zinc-300">
                          {ann.quote_text}
                        </div>
                        {commentList.length > 0 ? (
                          <div className="mt-1.5 space-y-1">
                            {commentList.map((c) => (
                              <div
                                key={c.id}
                                className="fw-paper-margin-note rounded-md bg-stone-50 px-2 py-1 text-[11px] leading-snug text-stone-700 dark:bg-zinc-800/80 dark:text-zinc-200"
                              >
                                <div className="line-clamp-3 whitespace-pre-wrap">
                                  <MentionText text={c.content} onOpenEntry={onOpenLinkedEntry} />
                                </div>
                              </div>
                            ))}
                          </div>
                        ) : ann.note ? (
                          <div className="fw-paper-margin-note mt-1.5 line-clamp-3 rounded-md bg-stone-50 px-2 py-1 text-[11px] leading-snug text-stone-700 dark:bg-zinc-800/80 dark:text-zinc-200">
                            <MentionText text={ann.note} onOpenEntry={onOpenLinkedEntry} />
                          </div>
                        ) : null}
                      </div>
                    )
                  })}
                </aside>
              )}
                </div>
              </div>
            </div>
          </div>

          {isDockedPanel && effectiveSidePanelTab && (
            <aside
              style={{ width: `${panelWidth}px` }}
              className="relative flex h-full shrink-0 flex-col border-l border-stone-200 bg-white dark:border-zinc-800 dark:bg-zinc-900"
            >
              <div
                role="separator"
                aria-orientation="vertical"
                aria-label="拖拽调整侧栏宽度"
                title="拖拽调整宽度（260~480px）"
                onMouseDown={(e) => {
                  if (e.button !== 0) return
                  e.preventDefault()
                  panelResizeCleanupRef.current?.()
                  const startX = e.clientX
                  const startW = panelWidth
                  let latestW = startW
                  let rafId: number | null = null
                  const prevUserSelect = document.body.style.userSelect
                  const prevCursor = document.body.style.cursor
                  document.body.style.userSelect = 'none'
                  document.body.style.cursor = 'col-resize'
                  const onMove = (ev: MouseEvent) => {
                    latestW = Math.max(260, Math.min(480, Math.round(startW + (startX - ev.clientX))))
                    if (rafId === null) {
                      rafId = window.requestAnimationFrame(() => {
                        rafId = null
                        setDragPanelWidth(latestW)
                      })
                    }
                  }
                  const onUp = () => {
                    cleanup()
                    setDragPanelWidth(null)
                    if (latestW !== savedPanelWidth) {
                      onUpdateReadingStyle({ annotations_panel_width: String(latestW) })
                    }
                  }
                  const cleanup = () => {
                    if (rafId !== null) {
                      window.cancelAnimationFrame(rafId)
                      rafId = null
                    }
                    window.removeEventListener('mousemove', onMove)
                    window.removeEventListener('mouseup', onUp)
                    window.removeEventListener('blur', onUp)
                    document.body.style.userSelect = prevUserSelect
                    document.body.style.cursor = prevCursor
                    panelResizeCleanupRef.current = null
                  }
                  panelResizeCleanupRef.current = cleanup
                  window.addEventListener('mousemove', onMove)
                  window.addEventListener('mouseup', onUp)
                  window.addEventListener('blur', onUp)
                }}
                className="absolute bottom-0 left-0 top-0 z-10 w-1.5 -ml-0.5 cursor-col-resize select-none transition-colors hover:bg-teal-500/40"
              />
              <ReaderSidePanelBody
                activeTab={effectiveSidePanelTab}
                tocEnabled={effectiveTocEnabled}
                tocItems={tocItems}
                activeTocId={activeTocId}
                activeAnnotationId={activeAnnotationId}
                entry={entry}
                annotations={annotations}
                annotationsLoadErr={annotationsLoadErr}
                entryLinks={entryLinks}
                linksLoadErr={linksLoadErr}
                savingLink={savingLink}
                vectorAvailable={settings.vector_available === 'true'}
                otherModeAnnotationsCount={otherModeAnnotations.length}
                otherModeKey={otherModeKey}
                savingAnnotation={savingAnnotation}
                canPinPanel={canPinPanel}
                isPanelPinned={isPanelPinned}
                onSelectTab={(tab) => updateSidePanelTab(tab)}
                onSelectTocItem={handleSelectTocItem}
                onRetryLoad={() => loadAnnotationsForEntry(entry.id)}
                onRetryLinks={() => loadLinksForEntry(entry.id)}
                onSwitchOtherMode={() => {
                  if (otherModeKey === 'fulltext' && !entry.has_fulltext) {
                    onFetchFulltext()
                  } else {
                    onChangeReadMode(otherModeKey)
                  }
                }}
                onTogglePin={handleTogglePanelPin}
                onClose={() => updateSidePanelTab(null)}
                onJump={handleJumpToAnnotation}
                onOpenEdit={openEditModalForAnnotation}
                onDelete={(annId) => void handleDeleteAnnotation(annId)}
                onAddComment={handleAddAnnotationComment}
                onUpdateComment={handleUpdateAnnotationComment}
                onDeleteComment={handleDeleteAnnotationComment}
                onCreateLink={handleCreateEntryLink}
                onDeleteLink={handleDeleteEntryLink}
                onOpenLinkedEntry={onOpenLinkedEntry}
              />
            </aside>
          )}
        </div>
      )}

      {/* Unified Floating Drawer (TOC / Annotations mutually exclusive) */}
      {effectiveSidePanelTab && !isDockedPanel && (
        <aside className="absolute bottom-3 right-3 top-14 z-30 flex w-80 max-w-[calc(100vw-1.5rem)] flex-col rounded-2xl border border-stone-200 bg-white shadow-2xl dark:border-zinc-700 dark:bg-zinc-900">
          <ReaderSidePanelBody
            activeTab={effectiveSidePanelTab}
            tocEnabled={effectiveTocEnabled}
            tocItems={tocItems}
            activeTocId={activeTocId}
            activeAnnotationId={activeAnnotationId}
            entry={entry}
            annotations={annotations}
            annotationsLoadErr={annotationsLoadErr}
            entryLinks={entryLinks}
            linksLoadErr={linksLoadErr}
            savingLink={savingLink}
            vectorAvailable={settings.vector_available === 'true'}
            otherModeAnnotationsCount={otherModeAnnotations.length}
            otherModeKey={otherModeKey}
            savingAnnotation={savingAnnotation}
            canPinPanel={canPinPanel && readMode !== 'embed'}
            isPanelPinned={isPanelPinned}
            onSelectTab={(tab) => updateSidePanelTab(tab)}
            onSelectTocItem={handleSelectTocItem}
            onRetryLoad={() => loadAnnotationsForEntry(entry.id)}
            onRetryLinks={() => loadLinksForEntry(entry.id)}
            onSwitchOtherMode={() => {
              if (otherModeKey === 'fulltext' && !entry.has_fulltext) {
                onFetchFulltext()
              } else {
                onChangeReadMode(otherModeKey)
              }
            }}
            onTogglePin={handleTogglePanelPin}
            onClose={() => updateSidePanelTab(null)}
            onJump={handleJumpToAnnotation}
            onOpenEdit={openEditModalForAnnotation}
            onDelete={(annId) => void handleDeleteAnnotation(annId)}
            onAddComment={handleAddAnnotationComment}
            onUpdateComment={handleUpdateAnnotationComment}
            onDeleteComment={handleDeleteAnnotationComment}
            onCreateLink={handleCreateEntryLink}
            onDeleteLink={handleDeleteEntryLink}
            onOpenLinkedEntry={onOpenLinkedEntry}
          />
        </aside>
      )}

      {/* Annotation Hover / Tap Preview Popup */}
      {hoverPopup && !noteModal && !selectionAnchor && (() => {
        const popupAnn = visibleAnnotations.find((a) => a.id === hoverPopup.annotationId)
        if (!popupAnn) return null
        return (
          <AnnotationHoverPopup
            annotation={popupAnn}
            anchorRect={hoverPopup.anchorRect}
            saving={savingAnnotation}
            isTouchTriggered={hoverPopup.touch}
            onMouseEnter={() => {
              if (hoverLeaveTimerRef.current !== null) {
                window.clearTimeout(hoverLeaveTimerRef.current)
                hoverLeaveTimerRef.current = null
              }
            }}
            onMouseLeave={scheduleCloseHoverPopup}
            onClose={() => setHoverPopup(null)}
            onChangeColor={(annId, color) => void handleQuickChangeAnnotationColor(annId, color)}
            onOpenEdit={openEditModalForAnnotation}
            onLocateInSidebar={(ann) => {
              clearHoverTimers()
              setHoverPopup(null)
              flashActiveAnnotation(ann.id)
              updateSidePanelTab('annotations')
            }}
            onDelete={(annId) => void handleDeleteAnnotation(annId)}
            onOpenLinkedEntry={(targetId) => {
              clearHoverTimers()
              setHoverPopup(null)
              onOpenLinkedEntry?.(targetId)
            }}
          />
        )
      })()}

      {/* Floating Selection Toolbar */}
      {selectionAnchor && !noteModal && (
        <div
          style={{
            top: `${
              selectionAnchor.rect.top < 96
                ? Math.min(window.innerHeight - 52, selectionAnchor.rect.bottom + 8)
                : Math.max(54, selectionAnchor.rect.top - 46)
            }px`,
            left: `${Math.max(16, Math.min(window.innerWidth - 260, selectionAnchor.rect.left + selectionAnchor.rect.width / 2 - 115))}px`,
          }}
          onMouseDown={(e) => e.preventDefault()}
          className="fixed z-40 flex items-center gap-1.5 rounded-full border border-stone-200 bg-white px-2.5 py-1.5 shadow-xl dark:border-zinc-700 dark:bg-zinc-900"
        >
          {ANNOTATION_COLORS.map((c) => (
            <button
              key={c.id}
              type="button"
              disabled={savingAnnotation}
              onClick={() => void handleCreateQuickHighlight(c.id, false)}
              title={`高亮：${c.label}`}
              className={`h-5 w-5 rounded-full ${c.dotClass} ring-2 ring-transparent transition hover:scale-110 hover:ring-stone-400 disabled:opacity-50`}
            />
          ))}
          <div className="mx-0.5 h-4 w-px bg-stone-200 dark:bg-zinc-700" />
          <button
            type="button"
            onClick={() => void handleCreateQuickHighlight('yellow', true)}
            className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium text-stone-700 hover:bg-stone-100 dark:text-zinc-200 dark:hover:bg-zinc-800"
          >
            <MessageSquareText className="h-3.5 w-3.5 text-teal-600" />
            写笔记
          </button>
          <button
            type="button"
            onClick={() => {
              void navigator.clipboard?.writeText(selectionAnchor.quote_text).catch(() => {})
              setSelectionAnchor(null)
              window.getSelection()?.removeAllRanges()
            }}
            className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs text-stone-600 hover:bg-stone-100 dark:text-zinc-300 dark:hover:bg-zinc-800"
          >
            <Copy className="h-3.5 w-3.5" />
            复制
          </button>
        </div>
      )}

      {/* Annotation Note Editor Modal */}
      {noteModal && (() => {
        const modalAnn =
          noteModal.mode === 'edit' && noteModal.annotationId
            ? annotations.find((a) => a.id === noteModal.annotationId) ?? null
            : null
        return (
          <div
            role="dialog"
            aria-modal="true"
            aria-label="编辑划线与笔记"
            className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-xs"
            onMouseDown={(e) => {
              if (e.target === e.currentTarget && !savingAnnotation) setNoteModal(null)
            }}
          >
            <form
              ref={noteModalRef}
              onSubmit={(e) => void handleSaveNoteModal(e)}
              className="flex max-h-[88vh] w-full max-w-md flex-col space-y-3 overflow-y-auto rounded-2xl border border-stone-200 bg-white p-5 shadow-2xl dark:border-zinc-800 dark:bg-zinc-900"
            >
              <div className="flex items-center justify-between">
                <h3 className="text-sm font-semibold">{noteModal.mode === 'create' ? '添加划线笔记' : '编辑划线与笔记'}</h3>
                <button
                  type="button"
                  disabled={savingAnnotation}
                  aria-label="关闭"
                  onClick={() => {
                    if (!savingAnnotation) setNoteModal(null)
                  }}
                  className="rounded-lg p-1 text-stone-400 hover:bg-stone-100 disabled:opacity-50 dark:hover:bg-zinc-800"
                >
                  <X className="h-4 w-4" />
                </button>
              </div>
              <blockquote className="max-h-28 overflow-y-auto rounded-lg border-l-2 border-amber-400 bg-stone-50 p-2.5 text-xs text-stone-700 dark:bg-zinc-800/70 dark:text-zinc-300">
                {noteModal.quote_text}
              </blockquote>
              <div className="flex items-center gap-2">
                <span className="text-xs text-stone-500">颜色：</span>
                {ANNOTATION_COLORS.map((c) => (
                  <button
                    key={c.id}
                    type="button"
                    onClick={() => setNoteModal((prev) => (prev ? { ...prev, color: c.id } : prev))}
                    title={c.label}
                    className={`h-5 w-5 rounded-full ${c.dotClass} ${
                      noteModal.color === c.id ? 'ring-2 ring-teal-600 ring-offset-2 dark:ring-offset-zinc-900' : 'opacity-70 hover:opacity-100'
                    }`}
                  />
                ))}
              </div>
              {modalAnn && (
                <AnnotationCommentsSection
                  ann={modalAnn}
                  currentEntryId={entry.id}
                  saving={savingAnnotation}
                  showInlineAdd={false}
                  flushEditRef={flushCommentEditRef}
                  onAddComment={handleAddAnnotationComment}
                  onUpdateComment={handleUpdateAnnotationComment}
                  onDeleteComment={handleDeleteAnnotationComment}
                  onOpenLinkedEntry={(targetId) => {
                    setNoteModal(null)
                    onOpenLinkedEntry?.(targetId)
                  }}
                />
              )}
              <div>
                <MentionTextarea
                  rows={modalAnn ? 3 : 4}
                  value={noteModal.note}
                  onChange={(next) => setNoteModal((prev) => (prev ? { ...prev, note: next } : prev))}
                  currentEntryId={entry.id}
                  placeholder={modalAnn ? '追加一条新笔记（输入 @ 可引用其他文章，留空仅保存颜色）…' : '输入阅读笔记或想法（输入 @ 可引用其他文章，可留空仅保留划线）…'}
                  autoFocus
                  className="w-full rounded-xl border border-stone-300 px-3 py-2 text-sm focus:border-teal-600 focus:outline-none dark:border-zinc-700 dark:bg-zinc-800"
                />
              </div>
              {annotationErr && (
                <div className="rounded-lg bg-red-50 px-3 py-1.5 text-xs text-red-600 dark:bg-red-950/40 dark:text-red-400">
                  {annotationErr}
                </div>
              )}
              <div className="flex items-center justify-between gap-2 pt-1">
                {noteModal.mode === 'edit' && noteModal.annotationId ? (
                  confirmDeleteNoteId === noteModal.annotationId ? (
                    <div className="inline-flex items-center gap-1.5">
                      <button
                        type="button"
                        disabled={savingAnnotation}
                        onClick={() => {
                          setConfirmDeleteNoteId(null)
                          void handleDeleteAnnotation(noteModal.annotationId!)
                        }}
                        className="rounded-lg bg-red-600 px-2.5 py-1.5 text-xs font-medium text-white hover:bg-red-700 disabled:opacity-50"
                      >
                        确认删除
                      </button>
                      <button
                        type="button"
                        disabled={savingAnnotation}
                        onClick={() => setConfirmDeleteNoteId(null)}
                        className="rounded-lg border border-stone-200 px-2 py-1.5 text-xs text-stone-600 hover:bg-stone-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
                      >
                        取消
                      </button>
                    </div>
                  ) : (
                    <button
                      type="button"
                      disabled={savingAnnotation}
                      onClick={() => setConfirmDeleteNoteId(noteModal.annotationId!)}
                      className="inline-flex items-center gap-1 rounded-lg border border-red-200 px-3 py-1.5 text-xs font-medium text-red-600 hover:bg-red-50 disabled:opacity-50 dark:border-red-900/60 dark:text-red-400 dark:hover:bg-red-950/40"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                      删除
                    </button>
                  )
                ) : (
                  <span />
                )}
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    disabled={savingAnnotation}
                    onClick={() => {
                      if (!savingAnnotation) setNoteModal(null)
                    }}
                    className="rounded-lg border border-stone-200 px-3 py-1.5 text-xs font-medium text-stone-600 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
                  >
                    取消
                  </button>
                  <button
                    type="submit"
                    disabled={savingAnnotation}
                    className="inline-flex items-center gap-1 rounded-lg bg-teal-600 px-3.5 py-1.5 text-xs font-medium text-white hover:bg-teal-700 disabled:opacity-50"
                  >
                    {savingAnnotation && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                    {modalAnn && noteModal.note.trim() ? '追加并保存' : '保存'}
                  </button>
                </div>
              </div>
            </form>
          </div>
        )
      })()}

      {lightboxURL && (
        <div
          ref={lightboxRef}
          role="dialog"
          aria-modal="true"
          aria-label="图片预览"
          className="fixed inset-0 z-50 flex flex-col items-center justify-center bg-black/85 p-4 backdrop-blur-sm"
          onClick={() => setLightboxURL(null)}
        >
          <div className="mb-3 flex items-center gap-2 rounded-full bg-zinc-900/90 px-3 py-1.5 text-xs text-zinc-200" onClick={(e) => e.stopPropagation()}>
            {lightboxItems.length > 1 && (
              <>
                <button
                  type="button"
                  onClick={() => stepLightbox(-1)}
                  aria-label="上一张图片"
                  className="rounded-full p-1 hover:bg-zinc-800"
                >
                  <ChevronLeft className="h-3.5 w-3.5" />
                </button>
                <span className="font-mono text-[11px] tabular-nums text-zinc-400">
                  {lightboxIndex + 1} / {lightboxItems.length}
                </span>
                <button
                  type="button"
                  onClick={() => stepLightbox(1)}
                  aria-label="下一张图片"
                  className="rounded-full p-1 hover:bg-zinc-800"
                >
                  <ChevronRight className="h-3.5 w-3.5" />
                </button>
              </>
            )}
            <button
              type="button"
              onClick={() => setLightboxZoomed((v) => !v)}
              className="inline-flex items-center gap-1 rounded-full px-2 py-1 hover:bg-zinc-800"
            >
              {lightboxZoomed ? <ZoomOut className="h-3.5 w-3.5" /> : <ZoomIn className="h-3.5 w-3.5" />}
              {lightboxZoomed ? '适应窗口' : '原始尺寸'}
            </button>
            {safeLightboxOrig && (
              <a
                href={safeLightboxOrig}
                target="_blank"
                rel="noopener noreferrer"
                onClick={(e) => handleExternalAnchorClick(e, safeLightboxOrig)}
                className="inline-flex items-center gap-1 rounded-full px-2 py-1 hover:bg-zinc-800"
              >
                <ExternalLink className="h-3.5 w-3.5" />
                打开原图
              </a>
            )}
            <button
              type="button"
              onClick={() => setLightboxURL(null)}
              className="rounded-full p-1 hover:bg-zinc-800"
              title="关闭 (Esc)"
              aria-label="关闭预览"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
          <div className="max-h-[85vh] max-w-[92vw] overflow-auto" onClick={(e) => e.stopPropagation()}>
            {lightboxError ? (
              <div className="flex flex-col items-center gap-3 rounded-xl bg-zinc-900/95 px-6 py-8 text-center text-sm text-zinc-300">
                <p>图片代理加载失败，可能是源站防盗链或暂时不可达。</p>
                {safeLightboxOrig && (
                  <a
                    href={safeLightboxOrig}
                    target="_blank"
                    rel="noopener noreferrer"
                    onClick={(e) => handleExternalAnchorClick(e, safeLightboxOrig)}
                    className="inline-flex items-center gap-1.5 rounded-lg bg-teal-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-teal-700"
                  >
                    <ExternalLink className="h-3.5 w-3.5" />
                    {isDesktopApp() ? '在默认浏览器打开原图' : '直接在新标签页打开原图'}
                  </a>
                )}
              </div>
            ) : (
              <img
                src={lightboxURL}
                alt="放大预览图片"
                onError={() => setLightboxError(true)}
                onClick={() => setLightboxZoomed((v) => !v)}
                className={`rounded-lg shadow-2xl transition-transform ${
                  lightboxZoomed ? 'max-w-none cursor-zoom-out' : 'max-h-[82vh] max-w-[90vw] cursor-zoom-in object-contain'
                }`}
              />
            )}
          </div>
        </div>
      )}

      {/* Mobile bottom thumb bar (auto-hides with reader chrome, sits above safe area and GlobalPodcastBar) */}
      {!fullscreen && (
        <nav
          aria-label="移动端快捷阅读栏"
          inert={effectiveToolbarHidden || undefined}
          className={`shrink-0 border-stone-200 bg-white/95 backdrop-blur-sm transition-[max-height,opacity] duration-200 md:hidden dark:border-zinc-800 dark:bg-zinc-950/95 ${
            effectiveToolbarHidden
              ? 'pointer-events-none max-h-0 overflow-hidden border-t-0 opacity-0'
              : 'max-h-24 border-t pb-[env(safe-area-inset-bottom)] opacity-100'
          }`}
        >
          <div className="grid grid-cols-5 items-center px-1">
            <button
              type="button"
              disabled={!hasPrev}
              onClick={onPrev}
              aria-label="上一篇"
              className="flex min-h-[44px] flex-col items-center justify-center gap-0.5 text-[10px] font-medium text-stone-600 disabled:opacity-35 dark:text-zinc-300"
            >
              <ChevronUp className="h-4 w-4" />
              <span>上一篇</span>
            </button>
            <button
              type="button"
              onClick={() => {
                if (readMode === 'fulltext') {
                  onChangeReadMode('feed')
                } else if (entry.has_fulltext) {
                  onChangeReadMode('fulltext')
                } else {
                  onFetchFulltext()
                }
              }}
              aria-label={readMode === 'fulltext' ? '切回原文' : '提取全文'}
              className={`flex min-h-[44px] flex-col items-center justify-center gap-0.5 text-[10px] font-medium ${
                readMode === 'fulltext'
                  ? 'text-teal-700 dark:text-teal-300'
                  : 'text-stone-600 dark:text-zinc-300'
              }`}
            >
              {loadingFulltext ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : readMode === 'fulltext' ? (
                <FileText className="h-4 w-4" />
              ) : (
                <BookOpen className="h-4 w-4" />
              )}
              <span>{readMode === 'fulltext' ? '原文' : '全文'}</span>
            </button>
            <button
              type="button"
              onClick={onToggleReadLater}
              aria-label={entry.is_read_later ? '取消稍后阅读' : '稍后阅读'}
              className={`flex min-h-[44px] flex-col items-center justify-center gap-0.5 text-[10px] font-medium ${
                entry.is_read_later
                  ? 'text-amber-600 dark:text-amber-400'
                  : 'text-stone-600 dark:text-zinc-300'
              }`}
            >
              <Bookmark className={`h-4 w-4 ${entry.is_read_later ? 'fill-amber-500 text-amber-500' : ''}`} />
              <span>稍后读</span>
            </button>
            <button
              ref={mobileStyleBtnRef}
              type="button"
              onClick={() => {
                toolbarHiddenRef.current = false
                setToolbarHidden(false)
                setTagMenuOpen(false)
                setMoreMenuOpen(false)
                setStyleMenuOpen((v) => !v)
              }}
              aria-label="排版设置"
              className={`flex min-h-[44px] flex-col items-center justify-center gap-0.5 text-[10px] font-medium ${
                styleMenuOpen
                  ? 'text-teal-700 dark:text-teal-300'
                  : 'text-stone-600 dark:text-zinc-300'
              }`}
            >
              <Type className="h-4 w-4" />
              <span>排版</span>
            </button>
            <button
              type="button"
              disabled={!hasNext}
              onClick={onNext}
              aria-label="下一篇"
              className="flex min-h-[44px] flex-col items-center justify-center gap-0.5 text-[10px] font-medium text-stone-600 disabled:opacity-35 dark:text-zinc-300"
            >
              <ChevronDown className="h-4 w-4" />
              <span>下一篇</span>
            </button>
          </div>
        </nav>
      )}
    </main>
  )
})

const ArticleProse = memo(function ArticleProse({
  proseRef,
  proseHTMLObj,
  lineHeight,
  wrapCode,
  fontFamily,
  markStyle,
  onMouseUp,
  onTouchEnd,
  onClick,
  onMouseOver,
  onMouseOut,
}: {
  proseRef: React.RefObject<HTMLDivElement | null>
  proseHTMLObj: { __html: string }
  lineHeight: number
  wrapCode: boolean
  fontFamily: string
  markStyle: AnnotationMarkStyle
  onMouseUp: () => void
  onTouchEnd: () => void
  onClick: (e: React.MouseEvent<HTMLDivElement>) => void
  onMouseOver: (e: React.MouseEvent<HTMLDivElement>) => void
  onMouseOut: (e: React.MouseEvent<HTMLDivElement>) => void
}) {
  return (
    <div
      ref={proseRef}
      onMouseUp={onMouseUp}
      onTouchEnd={onTouchEnd}
      onClick={onClick}
      onMouseOver={onMouseOver}
      onMouseOut={onMouseOut}
      style={{ lineHeight }}
      className={`feedweir-prose fw-hl-style-${markStyle} ${wrapCode ? 'wrap-code' : ''} ${
        fontFamily === 'serif' ? 'font-serif-reading' : fontFamily === 'mono' ? 'font-mono-reading' : ''
      }`}
      dangerouslySetInnerHTML={proseHTMLObj}
    />
  )
})

