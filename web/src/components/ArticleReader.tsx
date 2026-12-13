import {
  Archive,
  Bookmark,
  ChevronLeft,
  ChevronRight,
  Circle,
  Copy,
  ExternalLink,
  FileText,
  Globe,
  Loader2,
  Maximize2,
  Minimize2,
  Minus,
  Plus,
  Tag as TagIcon,
  Type,
  Volume2,
  VolumeX,
  X,
  ZoomIn,
  ZoomOut,
} from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import {
  handleExternalAnchorClick,
  isDesktopApp,
  isInternalMediaProtocolURL,
  isMacDesktopApp,
  openExternalURL,
  resolveMediaURL,
} from '../platform/bridge'
import type { Entry, PodcastTrack, ReadMode, SettingsMap, Tag } from '../types'
import { highlightCodeBlocks } from '../utils/highlight'
import { isSearchProxyURL, rewriteContentImages, safeEmbedURL, safeExternalURL } from '../utils/viewConfig'

interface Props {
  entry: Entry | null
  allTags: Tag[]
  settings: SettingsMap
  fullscreen: boolean
  focused?: boolean
  readMode: ReadMode
  onChangeReadMode: (mode: ReadMode) => void
  hasPrev: boolean
  hasNext: boolean
  loadingFulltext: boolean
  archivingMedia: boolean
  activePodcastEntryId?: number | null
  onBackToList: () => void
  onPrev: () => void
  onNext: () => void
  onToggleRead: () => void
  onToggleReadLater: () => void
  onFetchFulltext: () => void
  onArchiveMedia: () => void
  onToggleTag: (tagId: number, attached: boolean) => void
  onToggleFullscreen: () => void
  onChangeFontSize: (delta: number) => void
  onUpdateReadingStyle: (patch: SettingsMap) => void
  onPlayPodcast: (track: PodcastTrack) => void
}

export function ArticleReader({
  entry,
  allTags,
  settings,
  fullscreen,
  focused,
  readMode,
  onChangeReadMode,
  hasPrev,
  hasNext,
  loadingFulltext,
  archivingMedia,
  activePodcastEntryId,
  onBackToList,
  onPrev,
  onNext,
  onToggleRead,
  onToggleReadLater,
  onFetchFulltext,
  onArchiveMedia,
  onToggleTag,
  onToggleFullscreen,
  onChangeFontSize,
  onUpdateReadingStyle,
  onPlayPodcast,
}: Props) {
  const scrollRef = useRef<HTMLDivElement | null>(null)
  const proseRef = useRef<HTMLDivElement | null>(null)
  const lastScrollTop = useRef(0)
  const [toolbarHidden, setToolbarHidden] = useState(false)
  const [scrollProgress, setScrollProgress] = useState(0)
  const [tagMenuOpen, setTagMenuOpen] = useState(false)
  const [styleMenuOpen, setStyleMenuOpen] = useState(false)
  const [speaking, setSpeaking] = useState(false)
  const [copied, setCopied] = useState(false)
  const [lightboxURL, setLightboxURL] = useState<string | null>(null)
  const [lightboxOrigURL, setLightboxOrigURL] = useState<string | null>(null)
  const [lightboxZoomed, setLightboxZoomed] = useState(false)
  const [lightboxError, setLightboxError] = useState(false)

  const fontSize = Number(settings.font_size || 17)
  const fontFamily = settings.font_family || 'sans'
  const lineHeight = Number(settings.line_height || 1.78)
  const contentWidth = Number(settings.content_width || 720)
  const currentTheme = settings.theme || 'auto'
  const lazyLoad = settings.lazy_load_images !== 'false'
  const hideToolbarOnScroll = settings.hide_toolbar_on_scroll !== 'false'
  const clickToPage = settings.click_to_page === 'true'
  const wrapCode = settings.wrap_code_blocks !== 'false'
  const customCSS = settings.custom_css || ''

  useEffect(() => {
    setToolbarHidden(false)
    setScrollProgress(0)
    setTagMenuOpen(false)
    setStyleMenuOpen(false)
    setLightboxURL(null)
    setLightboxError(false)
    if (scrollRef.current) {
      scrollRef.current.scrollTop = 0
    }
    window.speechSynthesis?.cancel()
    setSpeaking(false)
  }, [entry?.id])

  useEffect(() => {
    return () => {
      window.speechSynthesis?.cancel()
    }
  }, [])

  useEffect(() => {
    if (!lightboxURL) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setLightboxURL(null)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [lightboxURL])

  const renderedHTML = useMemo(() => {
    if (!entry) return ''
    const raw =
      readMode === 'fulltext' && entry.has_fulltext && entry.fulltext_html
        ? entry.fulltext_html
        : entry.content_html || ''
    return rewriteContentImages(raw, entry.url, lazyLoad)
  }, [entry, readMode, lazyLoad])

  useEffect(() => {
    const container = proseRef.current
    if (!container) return
    highlightCodeBlocks(container)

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
    return () => container.removeEventListener('error', onImgError, true)
  }, [renderedHTML, readMode])

  const handleScroll = () => {
    if (!scrollRef.current) return
    const el = scrollRef.current
    const maxScroll = el.scrollHeight - el.clientHeight
    setScrollProgress(maxScroll > 0 ? Math.min(100, Math.round((el.scrollTop / maxScroll) * 100)) : 0)

    if (!hideToolbarOnScroll) return
    const st = el.scrollTop
    if (st > 80 && st > lastScrollTop.current + 12) {
      setToolbarHidden(true)
    } else if (st < lastScrollTop.current - 12 || st <= 40) {
      setToolbarHidden(false)
    }
    lastScrollTop.current = st
  }

  const handleInkClick = (e: React.MouseEvent<HTMLDivElement>) => {
    if (!clickToPage || !scrollRef.current) return
    const target = e.target as HTMLElement
    if (target.closest('a, button, audio, video, input, select, img')) return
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

  const toggleSpeech = () => {
    if (!entry || !('speechSynthesis' in window)) return
    if (speaking) {
      window.speechSynthesis.cancel()
      setSpeaking(false)
      return
    }
    const text = scrollRef.current?.innerText || `${entry.title}\n${entry.summary}`
    const utter = new SpeechSynthesisUtterance(text)
    utter.lang = 'zh-CN'
    utter.onend = () => setSpeaking(false)
    utter.onerror = () => setSpeaking(false)
    setSpeaking(true)
    window.speechSynthesis.speak(utter)
  }

  const copyLink = async () => {
    if (!entry?.url) return
    try {
      await navigator.clipboard.writeText(entry.url)
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
    } catch {
      // ignore clipboard permissions
    }
  }

  if (!entry) {
    return (
      <main className="hidden flex-1 flex-col items-center justify-center bg-stone-50/50 text-stone-400 md:flex dark:bg-zinc-950">
        <img src="/icon.svg" alt="" className="mb-3 h-12 w-12 opacity-40" />
        <p className="text-sm">选择一篇文章开始从容阅读</p>
        <p className="mt-1 text-xs">按 ? 查看全部快捷键 · J/K 切换条目</p>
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

  return (
    <main
      className={`relative flex h-full flex-1 flex-col bg-white dark:bg-zinc-950 ${
        focused ? 'ring-2 ring-inset ring-teal-500/40' : ''
      }`}
    >
      {customCSS && <style>{customCSS}</style>}

      {/* Toolbar */}
      <header
        data-tauri-drag-region={macDesktop ? '' : undefined}
        className={`z-20 flex h-12 shrink-0 items-center justify-between gap-2 border-b border-stone-200 bg-white/95 px-3 backdrop-blur transition-all dark:border-zinc-800 dark:bg-zinc-950/95 ${
          toolbarHidden ? '-mt-12 opacity-0 pointer-events-none' : 'mt-0 opacity-100'
        } ${macDesktop && fullscreen ? 'md:pl-[76px]' : ''}`}
      >
        <div className="flex items-center gap-1">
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

        <div className="flex items-center gap-1">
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
            disabled={loadingFulltext}
            title={
              readMode === 'fulltext'
                ? '切回订阅源文本 (I)'
                : entry.has_fulltext
                  ? '查看已存网页全文 (I)'
                  : searchProxyURL
                    ? '当前原文为搜狗搜索链接，订阅源通常已包含完整正文'
                    : '加载网页全文 (I)'
            }
            className={`inline-flex items-center gap-1 rounded-lg px-2 py-1.5 text-xs font-medium hover:bg-stone-100 dark:hover:bg-zinc-800 ${
              readMode === 'fulltext' ? 'bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300' : 'text-stone-600 dark:text-zinc-300'
            }`}
          >
            {loadingFulltext ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <FileText className="h-3.5 w-3.5" />}
            <span className="hidden sm:inline">
              {readMode === 'fulltext' && entry.has_fulltext
                ? '已存全文'
                : entry.has_fulltext
                  ? '网页全文'
                  : '加载全文'}
            </span>
          </button>

          {embedArticleURL && (
            <button
              type="button"
              onClick={() => onChangeReadMode(readMode === 'embed' ? (entry.has_fulltext ? 'fulltext' : 'feed') : 'embed')}
              title={readMode === 'embed' ? '退出内嵌网页' : '内嵌源网页'}
              className={`inline-flex items-center gap-1 rounded-lg px-2 py-1.5 text-xs font-medium hover:bg-stone-100 dark:hover:bg-zinc-800 ${
                readMode === 'embed' ? 'bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300' : 'text-stone-600 dark:text-zinc-300'
              }`}
            >
              <Globe className="h-3.5 w-3.5" />
              <span className="hidden md:inline">内嵌网页</span>
            </button>
          )}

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
          <div className="relative">
            <button
              type="button"
              onClick={() => setTagMenuOpen((v) => !v)}
              title="标签"
              className={`rounded-lg p-1.5 hover:bg-stone-100 dark:hover:bg-zinc-800 ${
                entry.tags.length > 0 ? 'text-teal-600' : 'text-stone-500'
              }`}
            >
              <TagIcon className="h-4 w-4" />
            </button>
            {tagMenuOpen && (
              <>
                <div className="fixed inset-0 z-30" onClick={() => setTagMenuOpen(false)} />
                <div className="absolute right-0 top-9 z-40 w-48 rounded-xl border border-stone-200 bg-white p-2 shadow-xl dark:border-zinc-800 dark:bg-zinc-900">
                  <div className="mb-1 px-1 text-xs font-semibold text-stone-500">文章标签</div>
                  {allTags.length === 0 ? (
                    <p className="px-1 py-2 text-xs text-stone-400">暂无标签，请在左侧栏创建</p>
                  ) : (
                    allTags.map((t) => {
                      const attached = entry.tags.some((et) => et.id === t.id)
                      return (
                        <label
                          key={t.id}
                          className="flex cursor-pointer items-center justify-between rounded-lg px-2 py-1.5 text-xs hover:bg-stone-100 dark:hover:bg-zinc-800"
                        >
                          <span className="inline-flex items-center gap-1.5 truncate">
                            <span className="h-2 w-2 rounded-full" style={{ backgroundColor: t.color }} />
                            {t.name}
                          </span>
                          <input
                            type="checkbox"
                            checked={attached}
                            onChange={() => onToggleTag(t.id, attached)}
                          />
                        </label>
                      )
                    })
                  )}
                </div>
              </>
            )}
          </div>

          <button
            type="button"
            onClick={onArchiveMedia}
            disabled={archivingMedia}
            title={
              entry.is_media_pinned
                ? '已永久离线归档（免自动清理，点击可补全图片）'
                : '设为永久离线归档（免自动清理并本地保存全部配图）'
            }
            className={`rounded-lg p-1.5 hover:bg-stone-100 dark:hover:bg-zinc-800 ${
              entry.is_media_pinned ? 'text-emerald-600' : entry.is_media_archived ? 'text-teal-600' : 'text-stone-500'
            }`}
          >
            {archivingMedia ? <Loader2 className="h-4 w-4 animate-spin" /> : <Archive className="h-4 w-4" />}
          </button>

          <button
            type="button"
            onClick={toggleSpeech}
            title="语音朗读 (T)"
            className={`rounded-lg p-1.5 hover:bg-stone-100 dark:hover:bg-zinc-800 ${
              speaking ? 'text-teal-600' : 'text-stone-500'
            }`}
          >
            {speaking ? <VolumeX className="h-4 w-4" /> : <Volume2 className="h-4 w-4" />}
          </button>

          {/* Typography Aa Popover */}
          <div className="relative">
            <button
              type="button"
              onClick={() => setStyleMenuOpen((v) => !v)}
              title="排版与主题设置"
              className={`rounded-lg px-2 py-1.5 text-xs font-semibold hover:bg-stone-100 dark:hover:bg-zinc-800 ${
                styleMenuOpen ? 'bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300' : 'text-stone-600 dark:text-zinc-300'
              }`}
            >
              <span className="inline-flex items-center gap-1">
                <Type className="h-3.5 w-3.5" />
                Aa
              </span>
            </button>
            {styleMenuOpen && (
              <>
                <div className="fixed inset-0 z-30" onClick={() => setStyleMenuOpen(false)} />
                <div className="absolute right-0 top-9 z-40 w-72 space-y-3 rounded-xl border border-stone-200 bg-white p-3.5 text-xs shadow-xl dark:border-zinc-800 dark:bg-zinc-900">
                  <div>
                    <div className="mb-1.5 font-medium text-stone-500">阅读主题</div>
                    <div className="grid grid-cols-4 gap-1">
                      {[
                        { id: 'auto', label: '自动' },
                        { id: 'light', label: '浅色' },
                        { id: 'sepia', label: '纸质' },
                        { id: 'dark', label: '深色' },
                      ].map((t) => (
                        <button
                          key={t.id}
                          type="button"
                          onClick={() => onUpdateReadingStyle({ theme: t.id })}
                          className={`rounded-lg border px-2 py-1.5 font-medium ${
                            currentTheme === t.id
                              ? 'border-teal-600 bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                              : 'border-stone-200 hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800'
                          }`}
                        >
                          {t.label}
                        </button>
                      ))}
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
                        onClick={() => onChangeFontSize(-1)}
                        className="rounded-lg border border-stone-200 p-1 hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800"
                      >
                        <Minus className="h-3.5 w-3.5" />
                      </button>
                      <span className="w-10 text-center font-mono">{fontSize}px</span>
                      <button
                        type="button"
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
                        { val: '720', label: '中 (720)' },
                        { val: '880', label: '宽 (880)' },
                      ].map((w) => (
                        <button
                          key={w.val}
                          type="button"
                          onClick={() => onUpdateReadingStyle({ content_width: w.val })}
                          className={`rounded-lg border px-2 py-1 ${
                            String(contentWidth) === w.val
                              ? 'border-teal-600 bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                              : 'border-stone-200 hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800'
                          }`}
                        >
                          {w.label}
                        </button>
                      ))}
                    </div>
                  </div>
                </div>
              </>
            )}
          </div>

          <button
            type="button"
            onClick={copyLink}
            title={copied ? '已复制链接' : '复制链接 (Shift+C)'}
            className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 dark:hover:bg-zinc-800"
          >
            <Copy className={`h-4 w-4 ${copied ? 'text-teal-600' : ''}`} />
          </button>

          {safeArticleURL && (
            <a
              href={safeArticleURL}
              target="_blank"
              rel="noopener noreferrer"
              onClick={(e) => handleExternalAnchorClick(e, safeArticleURL)}
              title="打开源网页 (V)"
              className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 dark:hover:bg-zinc-800"
            >
              <ExternalLink className="h-4 w-4" />
            </a>
          )}

          <button
            type="button"
            onClick={onToggleFullscreen}
            title="切换全屏 (U)"
            className="hidden rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 md:inline-flex dark:hover:bg-zinc-800"
          >
            {fullscreen ? <Minimize2 className="h-4 w-4" /> : <Maximize2 className="h-4 w-4" />}
          </button>
        </div>
      </header>

      {readMode !== 'embed' && (
        <div className="h-0.5 w-full shrink-0 bg-stone-100 dark:bg-zinc-900">
          <div className="h-full bg-teal-500 transition-[width] duration-150" style={{ width: `${scrollProgress}%` }} />
        </div>
      )}

      {/* Scrollable article body or embedded webpage */}
      {readMode === 'embed' && embedArticleURL ? (
        <div className="flex flex-1 flex-col overflow-hidden">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-stone-200 bg-stone-50 px-4 py-1.5 text-xs text-stone-600 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-400">
            <span className="truncate">内嵌源网页视图 · 若页面因站点防嵌入策略显示空白，可一键切换：</span>
            <div className="flex items-center gap-2 shrink-0">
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
                网页全文
              </button>
              <button
                type="button"
                onClick={() => onChangeReadMode('feed')}
                className="rounded-md border border-stone-300 bg-white px-2 py-0.5 font-medium text-stone-700 hover:bg-stone-100 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 dark:hover:bg-zinc-700"
              >
                订阅源文本
              </button>
              <a
                href={embedArticleURL}
                target="_blank"
                rel="noopener noreferrer"
                onClick={(e) => handleExternalAnchorClick(e, embedArticleURL)}
                className="rounded-md bg-teal-600 px-2 py-0.5 font-medium text-white hover:bg-teal-700"
              >
                新标签页打开
              </a>
            </div>
          </div>
          <iframe
            src={embedArticleURL}
            title={entry.title}
            className="h-full w-full flex-1 border-0 bg-white"
            sandbox="allow-scripts allow-same-origin allow-forms allow-popups"
            referrerPolicy="no-referrer"
          />
        </div>
      ) : (
        <div
          ref={scrollRef}
          onScroll={handleScroll}
          onClick={handleInkClick}
          className="flex-1 overflow-y-auto px-5 py-8 sm:px-10"
        >
          <article className="mx-auto" style={{ maxWidth: `${contentWidth}px`, fontSize: `${fontSize}px` }}>
            {readMode === 'fulltext' && loadingFulltext && !entry.has_fulltext && (
              <div className="mb-5 flex items-center gap-2 rounded-xl border border-teal-200 bg-teal-50/70 px-3.5 py-2 text-xs text-teal-800 dark:border-teal-900 dark:bg-teal-950/40 dark:text-teal-300">
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
                正在自动提取网页全文…
              </div>
            )}
            <header className="mb-6 border-b border-stone-200/80 pb-5 dark:border-zinc-800">
            <h1 className="text-2xl font-bold leading-snug tracking-tight text-stone-900 dark:text-zinc-50">
              {safeArticleURL ? (
                <a
                  href={safeArticleURL}
                  target="_blank"
                  rel="noopener noreferrer"
                  onClick={(e) => handleExternalAnchorClick(e, safeArticleURL)}
                  className="hover:text-teal-600 dark:hover:text-teal-400"
                >
                  {entry.title}
                </a>
              ) : (
                entry.title
              )}
            </h1>
            <div className="mt-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-stone-500 dark:text-zinc-400">
              <span className="font-medium text-teal-700 dark:text-teal-400">{entry.feed_title}</span>
              {entry.author && <span>作者：{entry.author}</span>}
              <span>{new Date(entry.published_at).toLocaleString('zh-CN')}</span>
              {entry.is_media_pinned ? (
                <span className="rounded bg-emerald-100 px-1.5 py-0.5 text-[11px] text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300">
                  永久离线归档（免清理）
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
                  className="rounded-full px-2 py-0.5 text-[11px] font-medium text-white"
                  style={{ backgroundColor: t.color }}
                >
                  {t.name}
                </span>
              ))}
            </div>
            </header>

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
                {activePodcastEntryId === entry.id ? '正在底部播放' : '播放播客'}
              </button>
            </div>
          )}

          {renderedHTML ? (
            <div
              ref={proseRef}
              onClick={(e) => {
                const target = e.target as HTMLElement
                const anchor = target.closest('a')
                if (anchor && isDesktopApp()) {
                  const href = safeExternalURL(anchor.getAttribute('href') || undefined)
                  if (href) {
                    e.preventDefault()
                    e.stopPropagation()
                    openExternalURL(href)
                    return
                  }
                }
                if (target.tagName === 'IMG' && !anchor) {
                  e.stopPropagation()
                  const img = target as HTMLImageElement
                  const rawOrig = img.dataset.origSrc || img.currentSrc || img.src
                  setLightboxZoomed(false)
                  setLightboxError(false)
                  setLightboxURL(img.currentSrc || img.src)
                  setLightboxOrigURL(isInternalMediaProtocolURL(rawOrig) ? null : rawOrig)
                }
              }}
              style={{ lineHeight }}
              className={`feedweir-prose ${wrapCode ? 'wrap-code' : ''} ${
                fontFamily === 'serif' ? 'font-serif-reading' : fontFamily === 'mono' ? 'font-mono-reading' : ''
              }`}
              dangerouslySetInnerHTML={{ __html: renderedHTML }}
            />
          ) : (
            <div className="feedweir-prose" style={{ lineHeight }}>
              <p>{entry.summary || '（无正文内容）'}</p>
            </div>
          )}
          </article>
        </div>
      )}

      {lightboxURL && (
        <div
          role="dialog"
          aria-modal="true"
          aria-label="图片预览"
          className="fixed inset-0 z-50 flex flex-col items-center justify-center bg-black/85 p-4 backdrop-blur-sm"
          onClick={() => setLightboxURL(null)}
        >
          <div className="mb-3 flex items-center gap-2 rounded-full bg-zinc-900/90 px-3 py-1.5 text-xs text-zinc-200" onClick={(e) => e.stopPropagation()}>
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
                    直接在新标签页打开原图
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
    </main>
  )
}
