import {
  Bookmark,
  BookOpen,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  ExternalLink,
  FileText,
  Loader2,
  Minimize2,
  Type,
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
} from '../platform/bridge'
import type { AnnotationColor, Entry, EntryAnnotation, EntryLinksResult, Feed, FeedDefaultView, FeedMarginNotesMode, PodcastTrack, ReadMode, SettingsMap, Tag } from '../types'
import { resolvePaperPreset, resolveThemeState } from '../themes/presets'
import { ANNOTATION_COLORS, applyAnnotationsToDOM, captureSelectionAnchor, type SelectionAnchor } from '../utils/annotations'
import { extractArticleToc, findActiveTocId, type TocItem } from '../utils/articleToc'
import { highlightCodeBlocks } from '../utils/highlight'
import { clientLog } from '../utils/logger'
import { applySearchHighlightsToDOM, clearSearchHighlights } from '../utils/searchHighlight'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'
import {
  type AnnotationDisplayMode,
  type AnnotationMarkStyle,
  estimateReadingStats,
  formatRelativeTime,
  getAnnotationDisplayMode,
  getAnnotationMarkStyle,
  getEffectiveFeedReadMode,
  isMarginNotesEnabled,
  isReaderTocEnabled,
  isSearchProxyURL,
  parseReaderToolbarPins,
  rewriteContentImages,
  safeEmbedURL,
  safeExternalURL,
} from '../utils/viewConfig'
import { ReaderAnnotationLayer } from './reader/ReaderAnnotationLayer'
import { ReaderContentBody } from './reader/ReaderContentBody'
import { ReaderTocDrawer } from './reader/ReaderTocDrawer'
import { ReaderToolbar } from './reader/ReaderToolbar'
import { type PopupAnchorRect } from './AnnotationHoverPopup'
import { MentionText } from './MentionText'
import { type ReaderSidePanelTab } from './ReaderSidePanel'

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
  markdownExportState?: { disabled: boolean; reason: string }
  markdownExporting?: boolean
  onCopyEntryMarkdown?: (mode: 'full' | 'highlights', readMode: ReadMode) => Promise<boolean> | void
  onDownloadEntryMarkdown?: (readMode: ReadMode) => Promise<void> | void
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
  markdownExportState,
  markdownExporting = false,
  onCopyEntryMarkdown,
  onDownloadEntryMarkdown,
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
  const proseRef = useRef<HTMLDivElement | null>(null)
  const bodyWrapRef = useRef<HTMLDivElement | null>(null)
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

  const pageScrollCtxRef = useRef({ entry, readMode })
  pageScrollCtxRef.current = { entry, readMode }

  useEffect(() => {
    if (!pageScrollReq || pageScrollReq.seq === lastHandledPageScrollSeqRef.current) return
    lastHandledPageScrollSeqRef.current = pageScrollReq.seq
    const ctx = pageScrollCtxRef.current
    if (!ctx.entry || ctx.readMode === 'embed') return
    const el = scrollRef.current
    if (!el) return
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

  const contentProps = {
    entry,
    entryFeed,
    readMode,
    embedArticleURL,
    safeArticleURL,
    safeEnclosureURL,
    canRememberCurrentMode,
    canJumpToFeed,
    isResizing,
    anyHeaderMenuOpen,
    typography: {
      paperPreset,
      paperStyleVars,
      fontFamily,
      fontSize,
      lineHeight,
      wrapCode,
      contentWidth,
      isAdaptiveWidth,
    },
    loadingContent,
    loadingFulltext,
    fulltextError,
    renderedHTML,
    proseHTMLObj,
    readingStats,
    trimmedSearchHighlight,
    searchHitCount,
    activeSearchHitIdx,
    hasAudio,
    activePodcastEntryId,
    activePodcastPlaying,
    annotationsLoadErr,
    otherModeAnnotations,
    otherModeKey,
    annotationMarkStyle,
    showMarginRail,
    proseRef,
    onQuickUpdateFeedDefaultView,
    onChangeReadMode,
    onFetchFulltext,
    onJumpToFeed,
    onEditFeed,
    onSelectTagScope,
    onToggleTag,
    onPlayPodcast,
    onDismissFulltextError,
    onClearSearchHighlight,
    focusSearchHitAt,
    loadAnnotationsForEntry,
    handleProseMouseUp,
    handleProseClick,
    handleProseMouseOver,
    handleProseMouseOut,
  }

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
      <ReaderToolbar
        entry={entry}
        entryFeed={entryFeed}
        allTags={allTags}
        settings={settings}
        fullscreen={fullscreen}
        readMode={readMode}
        hasPrev={hasPrev}
        hasNext={hasNext}
        loadingFulltext={loadingFulltext}
        archivingMedia={archivingMedia}
        syncingSiYuan={syncingSiYuan}
        markdownExportState={markdownExportState}
        markdownExporting={markdownExporting}
        macDesktop={macDesktop}
        showMacInset={showMacInset}
        effectiveToolbarHidden={effectiveToolbarHidden}
        hideToolbarOnScroll={hideToolbarOnScroll}
        anyHeaderMenuOpen={anyHeaderMenuOpen}
        einkMode={einkMode}
        currentThemeMode={currentThemeMode}
        typography={{
          paperPreset,
          fontSize,
          fontFamily,
          lineHeight,
          contentWidth,
          isAdaptiveWidth,
        }}
        menuState={{
          tagMenuOpen,
          styleMenuOpen,
          moreMenuOpen,
          tagMenuRef,
          styleMenuRef,
          moreMenuRef,
          setTagMenuOpen,
          setStyleMenuOpen,
          setMoreMenuOpen,
        }}
        pinnedToolbarSet={pinnedToolbarSet}
        speaking={speaking}
        copiedUrl={copiedUrl}
        safeArticleURL={safeArticleURL}
        embedArticleURL={embedArticleURL}
        searchProxyURL={searchProxyURL}
        tocEnabled={tocEnabled}
        tocItems={tocItems}
        annotations={annotations}
        entryLinks={entryLinks}
        effectiveSidePanelTab={effectiveSidePanelTab}
        scrollRef={scrollRef}
        copiedTimerRef={copiedTimerRef}
        annotationDisplayMode={annotationDisplayMode}
        annotationMarkStyle={annotationMarkStyle}
        setCopiedUrl={setCopiedUrl}
        updateSidePanelTab={updateSidePanelTab}
        toggleSpeech={toggleSpeech}
        onBackToList={onBackToList}
        onPrev={onPrev}
        onNext={onNext}
        onChangeReadMode={onChangeReadMode}
        onToggleRead={onToggleRead}
        onToggleReadLater={onToggleReadLater}
        onFetchFulltext={onFetchFulltext}
        onRefetchFulltext={onRefetchFulltext}
        onArchiveMedia={onArchiveMedia}
        onSyncToSiYuan={onSyncToSiYuan}
        onCopyEntryMarkdown={onCopyEntryMarkdown}
        onDownloadEntryMarkdown={onDownloadEntryMarkdown}
        onOpenShareHandoff={onOpenShareHandoff}
        onToggleTag={onToggleTag}
        onOpenCreateTagForEntry={onOpenCreateTagForEntry}
        onToggleFullscreen={onToggleFullscreen}
        onChangeFontSize={onChangeFontSize}
        onUpdateReadingStyle={onUpdateReadingStyle}
        onOpenThemeSettings={onOpenThemeSettings}
        onQuickUpdateFeedDefaultView={onQuickUpdateFeedDefaultView}
        onQuickUpdateFeedMarginNotes={onQuickUpdateFeedMarginNotes}
        onEditFeed={onEditFeed}
      />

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
        <ReaderContentBody mode="embed" {...contentProps} />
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

            <ReaderContentBody mode="header" {...contentProps} />

            <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden">
              <ReaderContentBody mode="searchBar" {...contentProps} />

              <div
                ref={scrollRef}
                data-fw-paper={paperPreset ? 'custom' : undefined}
                data-fw-paper-mode={paperPreset?.mode}
                style={paperStyleVars}
                onScroll={handleScroll}
                onClick={handleInkClick}
                className="min-h-0 min-w-0 flex-1 overflow-y-auto px-5 pb-16 pt-5 sm:px-10 sm:pt-6"
              >
                <div ref={bodyWrapRef} className={showMarginRail ? 'mx-auto flex items-start justify-center gap-6' : ''}>
                  <ReaderContentBody mode="article" {...contentProps} />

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

          <ReaderTocDrawer mode="docked"
        effectiveSidePanelTab={effectiveSidePanelTab}
        isDockedPanel={isDockedPanel}
        panelWidth={panelWidth}
        savedPanelWidth={savedPanelWidth}
        panelResizeCleanupRef={panelResizeCleanupRef}
        setDragPanelWidth={setDragPanelWidth}
        onUpdateReadingStyle={onUpdateReadingStyle}
        effectiveTocEnabled={effectiveTocEnabled}
        tocEnabled={tocEnabled}
        tocItems={tocItems}
        activeTocId={activeTocId}
        activeAnnotationId={activeAnnotationId}
        entry={entry}
        readMode={readMode}
        settings={settings}
        annotations={annotations}
        annotationsLoadErr={annotationsLoadErr}
        otherModeAnnotations={otherModeAnnotations}
        otherModeKey={otherModeKey}
        canPinPanel={canPinPanel}
        isPanelPinned={isPanelPinned}
        savingAnnotation={savingAnnotation}
        entryLinks={entryLinks}
        linksLoadErr={linksLoadErr}
        savingLink={savingLink}
        markdownExportState={markdownExportState}
        onCopyEntryMarkdown={onCopyEntryMarkdown}
        onTogglePanelPin={handleTogglePanelPin}
        updateSidePanelTab={updateSidePanelTab}
        handleSelectTocItem={handleSelectTocItem}
        handleJumpToAnnotation={handleJumpToAnnotation}
        openEditModalForAnnotation={openEditModalForAnnotation}
        handleDeleteAnnotation={handleDeleteAnnotation}
        handleAddAnnotationComment={handleAddAnnotationComment}
        handleUpdateAnnotationComment={handleUpdateAnnotationComment}
        handleDeleteAnnotationComment={handleDeleteAnnotationComment}
        loadAnnotationsForEntry={loadAnnotationsForEntry}
        onChangeReadMode={onChangeReadMode}
        onFetchFulltext={onFetchFulltext}
        handleCreateEntryLink={handleCreateEntryLink}
        handleDeleteEntryLink={handleDeleteEntryLink}
        loadLinksForEntry={loadLinksForEntry}
        onOpenLinkedEntry={onOpenLinkedEntry}
          />
        </div>
      )}

      <ReaderTocDrawer mode="floating"
        effectiveSidePanelTab={effectiveSidePanelTab}
        isDockedPanel={isDockedPanel}
        panelWidth={panelWidth}
        savedPanelWidth={savedPanelWidth}
        panelResizeCleanupRef={panelResizeCleanupRef}
        setDragPanelWidth={setDragPanelWidth}
        onUpdateReadingStyle={onUpdateReadingStyle}
        effectiveTocEnabled={effectiveTocEnabled}
        tocEnabled={tocEnabled}
        tocItems={tocItems}
        activeTocId={activeTocId}
        activeAnnotationId={activeAnnotationId}
        entry={entry}
        readMode={readMode}
        settings={settings}
        annotations={annotations}
        annotationsLoadErr={annotationsLoadErr}
        otherModeAnnotations={otherModeAnnotations}
        otherModeKey={otherModeKey}
        canPinPanel={canPinPanel}
        isPanelPinned={isPanelPinned}
        savingAnnotation={savingAnnotation}
        entryLinks={entryLinks}
        linksLoadErr={linksLoadErr}
        savingLink={savingLink}
        markdownExportState={markdownExportState}
        onCopyEntryMarkdown={onCopyEntryMarkdown}
        onTogglePanelPin={handleTogglePanelPin}
        updateSidePanelTab={updateSidePanelTab}
        handleSelectTocItem={handleSelectTocItem}
        handleJumpToAnnotation={handleJumpToAnnotation}
        openEditModalForAnnotation={openEditModalForAnnotation}
        handleDeleteAnnotation={handleDeleteAnnotation}
        handleAddAnnotationComment={handleAddAnnotationComment}
        handleUpdateAnnotationComment={handleUpdateAnnotationComment}
        handleDeleteAnnotationComment={handleDeleteAnnotationComment}
        loadAnnotationsForEntry={loadAnnotationsForEntry}
        onChangeReadMode={onChangeReadMode}
        onFetchFulltext={onFetchFulltext}
        handleCreateEntryLink={handleCreateEntryLink}
        handleDeleteEntryLink={handleDeleteEntryLink}
        loadLinksForEntry={loadLinksForEntry}
        onOpenLinkedEntry={onOpenLinkedEntry}
      />

      <ReaderAnnotationLayer
        entry={entry}
        annotations={annotations}
        visibleAnnotations={visibleAnnotations}
        hoverPopup={hoverPopup}
        selectionAnchor={selectionAnchor}
        noteModal={noteModal}
        noteModalRef={noteModalRef}
        savingAnnotation={savingAnnotation}
        annotationErr={annotationErr}
        confirmDeleteNoteId={confirmDeleteNoteId}
        hoverLeaveTimerRef={hoverLeaveTimerRef}
        flushCommentEditRef={flushCommentEditRef}
        clearHoverTimers={clearHoverTimers}
        scheduleCloseHoverPopup={scheduleCloseHoverPopup}
        setHoverPopup={setHoverPopup}
        setSelectionAnchor={setSelectionAnchor}
        setNoteModal={setNoteModal}
        setConfirmDeleteNoteId={setConfirmDeleteNoteId}
        flashActiveAnnotation={flashActiveAnnotation}
        updateSidePanelTab={updateSidePanelTab}
        openEditModalForAnnotation={openEditModalForAnnotation}
        handleCreateQuickHighlight={handleCreateQuickHighlight}
        handleQuickChangeAnnotationColor={handleQuickChangeAnnotationColor}
        handleSaveNoteModal={handleSaveNoteModal}
        handleDeleteAnnotation={handleDeleteAnnotation}
        handleAddAnnotationComment={handleAddAnnotationComment}
        handleUpdateAnnotationComment={handleUpdateAnnotationComment}
        handleDeleteAnnotationComment={handleDeleteAnnotationComment}
        onOpenLinkedEntry={onOpenLinkedEntry}
      />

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
              disabled={loadingFulltext}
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
              className={`flex min-h-[44px] flex-col items-center justify-center gap-0.5 text-[10px] font-medium disabled:cursor-not-allowed disabled:opacity-50 ${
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

