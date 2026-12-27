import { Archive, BookOpen, Bookmark, Check, ChevronLeft, ChevronRight, Circle, Copy, Download, ExternalLink, FileCode2, FileText, Globe, Highlighter, ListTree, Loader2, Maximize2, MessageSquareText, Minimize2, Minus, MoreVertical, Palette, Plus, RefreshCw, Send, Settings2, Share2, TagIcon, Type, Volume2, VolumeX, X } from 'lucide-react'
import type { RefObject } from 'react'
import { openExternalURL } from '../../platform/bridge'
import type { ThemePreset } from '../../themes/presets'
import type {
  Entry,
  EntryLinksResult,
  Feed,
  FeedDefaultView,
  FeedMarginNotesMode,
  ReadMode,
  SettingsMap,
  Tag,
} from '../../types'
import type { TocItem } from '../../utils/articleToc'
import {
  ANNOTATION_DISPLAY_MODE_LABELS,
  ANNOTATION_MARK_STYLE_LABELS,
  type AnnotationDisplayMode,
  type AnnotationMarkStyle,
  FEED_MARGIN_NOTES_LABELS,
} from '../../utils/viewConfig'
import type { ReaderSidePanelTab } from '../ReaderSidePanel'

export interface ReaderTypographyProps {
  paperPreset: ThemePreset | null
  fontSize: number
  fontFamily: string
  lineHeight: number
  contentWidth: number
  isAdaptiveWidth: boolean
}

export interface ReaderToolbarMenuState {
  tagMenuOpen: boolean
  styleMenuOpen: boolean
  moreMenuOpen: boolean
  tagMenuRef: RefObject<HTMLDivElement | null>
  styleMenuRef: RefObject<HTMLDivElement | null>
  moreMenuRef: RefObject<HTMLDivElement | null>
  setTagMenuOpen: (fn: boolean | ((v: boolean) => boolean)) => void
  setStyleMenuOpen: (fn: boolean | ((v: boolean) => boolean)) => void
  setMoreMenuOpen: (fn: boolean | ((v: boolean) => boolean)) => void
}

export interface ReaderToolbarProps {
  entry: Entry
  entryFeed?: Feed | null
  allTags: Tag[]
  settings: SettingsMap
  fullscreen: boolean
  readMode: ReadMode
  hasPrev: boolean
  hasNext: boolean
  loadingFulltext: boolean
  archivingMedia: boolean
  syncingSiYuan?: boolean
  markdownExportState?: { disabled: boolean; reason: string }
  markdownExporting?: boolean
  macDesktop: boolean
  showMacInset: boolean
  effectiveToolbarHidden: boolean
  hideToolbarOnScroll: boolean
  anyHeaderMenuOpen: boolean
  einkMode: boolean
  currentThemeMode: 'auto' | 'light' | 'dark'
  typography: ReaderTypographyProps
  menuState: ReaderToolbarMenuState
  pinnedToolbarSet: Set<string>
  speaking: boolean
  copiedUrl: boolean
  safeArticleURL: string | null
  embedArticleURL: string | null
  searchProxyURL: boolean
  tocEnabled: boolean
  tocItems: TocItem[]
  annotations: { length: number }
  entryLinks: EntryLinksResult
  effectiveSidePanelTab: ReaderSidePanelTab | null
  scrollRef: RefObject<HTMLDivElement | null>
  copiedTimerRef: RefObject<number | null>
  annotationDisplayMode: AnnotationDisplayMode
  annotationMarkStyle: AnnotationMarkStyle
  setCopiedUrl: (v: boolean) => void
  updateSidePanelTab: (tab: ReaderSidePanelTab | null, opts?: { autoPinOnWide?: boolean }) => void
  toggleSpeech: () => void
  onBackToList: () => void
  onPrev: () => void
  onNext: () => void
  onChangeReadMode: (mode: ReadMode) => void
  onToggleRead: () => void
  onToggleReadLater: () => void
  onFetchFulltext: () => void
  onRefetchFulltext?: () => void
  onArchiveMedia: () => void
  onSyncToSiYuan?: () => void
  onCopyEntryMarkdown?: (mode: 'full' | 'highlights', readMode: ReadMode) => Promise<boolean> | void
  onDownloadEntryMarkdown?: (readMode: ReadMode) => Promise<void> | void
  onOpenShareHandoff?: (info: { scrollRatio: number; selectedQuote: string }) => void
  onToggleTag: (tagId: number, attached: boolean) => void
  onOpenCreateTagForEntry?: () => void
  onToggleFullscreen: () => void
  onChangeFontSize: (delta: number) => void
  onUpdateReadingStyle: (patch: SettingsMap) => void
  onOpenThemeSettings?: () => void
  onQuickUpdateFeedDefaultView?: (feed: Feed, defaultView: FeedDefaultView) => void
  onQuickUpdateFeedMarginNotes?: (feed: Feed, mode: FeedMarginNotesMode) => void
  onEditFeed?: (feed: Feed) => void
}

export function ReaderToolbar(props: ReaderToolbarProps) {
  const {
    entry,
    entryFeed,
    allTags,
    settings,
    fullscreen,
    readMode,
    hasPrev,
    hasNext,
    loadingFulltext,
    archivingMedia,
    syncingSiYuan,
    markdownExportState,
    markdownExporting,
    macDesktop,
    showMacInset,
    effectiveToolbarHidden,
    hideToolbarOnScroll,
    anyHeaderMenuOpen,
    einkMode,
    currentThemeMode,
    typography,
    menuState,
    pinnedToolbarSet,
    speaking,
    copiedUrl,
    safeArticleURL,
    embedArticleURL,
    searchProxyURL,
    tocEnabled,
    tocItems,
    annotations,
    entryLinks,
    effectiveSidePanelTab,
    scrollRef,
    copiedTimerRef,
    annotationDisplayMode,
    annotationMarkStyle,
    setCopiedUrl,
    updateSidePanelTab,
    toggleSpeech,
    onBackToList,
    onPrev,
    onNext,
    onChangeReadMode,
    onToggleRead,
    onToggleReadLater,
    onFetchFulltext,
    onRefetchFulltext,
    onArchiveMedia,
    onSyncToSiYuan,
    onCopyEntryMarkdown,
    onDownloadEntryMarkdown,
    onOpenShareHandoff,
    onToggleTag,
    onOpenCreateTagForEntry,
    onToggleFullscreen,
    onChangeFontSize,
    onUpdateReadingStyle,
    onOpenThemeSettings,
    onQuickUpdateFeedDefaultView,
    onQuickUpdateFeedMarginNotes,
    onEditFeed,
  } = props
  const {
    paperPreset,
    fontSize,
    fontFamily,
    lineHeight,
    contentWidth,
    isAdaptiveWidth,
  } = typography
  const {
    tagMenuOpen,
    styleMenuOpen,
    moreMenuOpen,
    tagMenuRef,
    styleMenuRef,
    moreMenuRef,
    setTagMenuOpen,
    setStyleMenuOpen,
    setMoreMenuOpen,
  } = menuState
  return (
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
          <span aria-hidden="true" className="mx-0.5 h-4 w-px bg-stone-200 dark:bg-zinc-800" />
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
              title={speaking ? '停止语音朗读 (T)' : '语音朗读 (T)'}
              aria-label={speaking ? '停止语音朗读' : '语音朗读'}
              className={`hidden rounded-lg p-1.5 hover:bg-stone-100 sm:inline-flex dark:hover:bg-zinc-800 ${
                speaking
                  ? 'bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                  : 'text-stone-500'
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

          {speaking && !pinnedToolbarSet.has('tts') && (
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
                    title={
                      loadingFulltext
                        ? '正在提取网页全文…'
                        : searchProxyURL
                          ? '当前为搜索代理链接，无需重新提取'
                          : !safeArticleURL
                            ? '暂无可用的原文链接'
                            : undefined
                    }
                    onClick={() => {
                      setMoreMenuOpen(false)
                      onRefetchFulltext()
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 disabled:cursor-not-allowed disabled:opacity-40 dark:hover:bg-zinc-800"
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

                {(onCopyEntryMarkdown || onDownloadEntryMarkdown) && (
                  <div className="my-1 border-t border-stone-100 dark:border-zinc-800">
                    {onCopyEntryMarkdown && (
                      <button
                        type="button"
                        disabled={markdownExporting || Boolean(markdownExportState?.disabled)}
                        title={
                          markdownExportState?.disabled
                            ? markdownExportState.reason
                            : '复制正文与划线批注为 Markdown'
                        }
                        onClick={() => {
                          if (markdownExporting || markdownExportState?.disabled) return
                          setMoreMenuOpen(false)
                          void onCopyEntryMarkdown('full', readMode)
                        }}
                        className="mt-1 flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 disabled:cursor-not-allowed disabled:opacity-50 dark:hover:bg-zinc-800"
                      >
                        {markdownExporting ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        ) : (
                          <FileCode2 className="h-3.5 w-3.5 text-teal-600" />
                        )}
                        复制为 Markdown
                      </button>
                    )}
                    {onDownloadEntryMarkdown && (
                      <button
                        type="button"
                        disabled={markdownExporting || Boolean(markdownExportState?.disabled)}
                        title={
                          markdownExportState?.disabled
                            ? markdownExportState.reason
                            : '下载正文与划线批注为 .md 文件'
                        }
                        onClick={() => {
                          if (markdownExporting || markdownExportState?.disabled) return
                          setMoreMenuOpen(false)
                          void onDownloadEntryMarkdown(readMode)
                        }}
                        className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-stone-100 disabled:cursor-not-allowed disabled:opacity-50 dark:hover:bg-zinc-800"
                      >
                        {markdownExporting ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        ) : (
                          <Download className="h-3.5 w-3.5 text-teal-600" />
                        )}
                        下载 .md
                      </button>
                    )}
                    {markdownExportState?.disabled && markdownExportState.reason && (
                      <p className="px-3 pb-1 text-[11px] leading-snug text-stone-500 dark:text-zinc-400">
                        {markdownExportState.reason}
                      </p>
                    )}
                  </div>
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
  )
}
