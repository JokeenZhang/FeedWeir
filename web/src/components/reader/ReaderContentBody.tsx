import { ChevronDown, ChevronUp, Highlighter, Loader2, Search, Volume2, X } from 'lucide-react'
import { memo, type CSSProperties, type MouseEvent, type RefObject } from 'react'
import { handleExternalAnchorClick, isDesktopApp, openExternalURL, resolveMediaURL } from '../../platform/bridge'
import type { ThemePreset } from '../../themes/presets'
import type {
  Entry,
  EntryAnnotation,
  Feed,
  FeedDefaultView,
  PodcastTrack,
  ReadMode,
  Tag,
} from '../../types'
import { renderHighlightedText } from '../../utils/searchHighlight'
import {
  type AnnotationMarkStyle,
  READ_MODE_LABELS,
} from '../../utils/viewConfig'

export interface ReaderContentTypographyProps {
  paperPreset: ThemePreset | null
  paperStyleVars?: CSSProperties
  fontFamily: string
  fontSize: number
  lineHeight: number
  wrapCode: boolean
  contentWidth: number
  isAdaptiveWidth: boolean
}

export interface ReaderContentBodyProps {
  mode: 'embed' | 'header' | 'searchBar' | 'article'
  entry: Entry
  entryFeed?: Feed | null
  readMode: ReadMode
  embedArticleURL: string | null
  safeArticleURL: string | null
  safeEnclosureURL: string | null
  canRememberCurrentMode: boolean
  canJumpToFeed?: boolean
  isResizing?: boolean
  anyHeaderMenuOpen: boolean
  typography: ReaderContentTypographyProps
  loadingContent?: boolean
  loadingFulltext: boolean
  fulltextError?: { entryId: number; message: string } | null
  renderedHTML: string
  proseHTMLObj: { __html: string }
  readingStats: { chars: number; minutes: number; label: string }
  trimmedSearchHighlight: string
  searchHitCount: number
  activeSearchHitIdx: number
  hasAudio: boolean
  activePodcastEntryId?: number | null
  activePodcastPlaying: boolean
  annotationsLoadErr: string
  otherModeAnnotations: EntryAnnotation[]
  otherModeKey: 'feed' | 'fulltext'
  annotationMarkStyle: AnnotationMarkStyle
  showMarginRail: boolean
  proseRef: RefObject<HTMLDivElement | null>
  onQuickUpdateFeedDefaultView?: (feed: Feed, defaultView: FeedDefaultView) => void
  onChangeReadMode: (mode: ReadMode) => void
  onFetchFulltext: () => void
  onJumpToFeed?: (feedId: number, feedTitle: string, opts?: { keepEntry?: boolean }) => void
  onEditFeed?: (feed: Feed) => void
  onSelectTagScope?: (tag: Tag) => void
  onToggleTag: (tagId: number, attached: boolean) => void
  onPlayPodcast: (track: PodcastTrack) => void
  onDismissFulltextError?: () => void
  onClearSearchHighlight?: () => void
  focusSearchHitAt: (nextIdx: number, shouldScroll: boolean) => void
  loadAnnotationsForEntry: (entryId: number, mode?: 'feed' | 'fulltext') => void
  handleProseMouseUp: () => void
  handleProseClick: (e: MouseEvent<HTMLDivElement>) => void
  handleProseMouseOver: (e: MouseEvent<HTMLDivElement>) => void
  handleProseMouseOut: (e: MouseEvent<HTMLDivElement>) => void
}

export function ReaderContentBody(props: ReaderContentBodyProps) {
  const {
    mode,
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
    typography,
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
  } = props
  const {
    paperPreset,
    paperStyleVars,
    fontFamily,
    fontSize,
    lineHeight,
    wrapCode,
    contentWidth,
    isAdaptiveWidth,
  } = typography
  if (mode === 'embed' && embedArticleURL) {
    return (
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
    )
  }
  if (mode === 'header') {
    return (
      <>
            {/* Always-pinned article title & metadata (stays visible while scrolling, inherits custom paper theme) */}
            <div
              data-fw-paper={paperPreset ? 'custom' : undefined}
              data-fw-paper-mode={paperPreset?.mode}
              style={paperStyleVars}
              className="fw-paper-divider max-h-[38vh] shrink-0 overflow-y-auto border-b border-stone-200/80 bg-white px-5 py-3.5 sm:px-10 sm:py-4 dark:border-zinc-800 dark:bg-zinc-950"
            >
              <div className={showMarginRail ? 'mx-auto flex items-start justify-center gap-6' : ''}>
                <div
                  className={showMarginRail ? 'min-w-0 flex-1' : 'mx-auto'}
                  style={{ maxWidth: isAdaptiveWidth ? '100%' : `${contentWidth}px` }}
                >
                  <h1 className="fw-paper-title text-lg font-bold leading-snug tracking-tight text-stone-900 sm:text-2xl dark:text-zinc-50">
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
                  <div className="fw-paper-meta mt-2.5 flex flex-wrap items-center gap-x-2.5 gap-y-1.5 text-xs text-stone-500 dark:text-zinc-400">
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
                      {entryFeed?.is_archived && (
                        <span className="rounded bg-stone-200/80 px-1.5 py-0.5 text-[10px] font-medium text-stone-600 dark:bg-zinc-800 dark:text-zinc-400">
                          低噪源
                        </span>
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
            </div>
      </>
    )
  }
  if (mode === 'searchBar') {
    return (
      <>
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
      </>
    )
  }
  return (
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
                    src: resolveMediaURL(safeEnclosureURL!),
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
              </article>
  )
}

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
  proseRef: RefObject<HTMLDivElement | null>
  proseHTMLObj: { __html: string }
  lineHeight: number
  wrapCode: boolean
  fontFamily: string
  markStyle: AnnotationMarkStyle
  onMouseUp: () => void
  onTouchEnd: () => void
  onClick: (e: MouseEvent<HTMLDivElement>) => void
  onMouseOver: (e: MouseEvent<HTMLDivElement>) => void
  onMouseOut: (e: MouseEvent<HTMLDivElement>) => void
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
