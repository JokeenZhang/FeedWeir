import { Check, ChevronDown, ChevronRight, Folder as FolderIcon, Globe, Loader2, Plus, RotateCcw, Search, Upload, X } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../api/client'
import type {
  Entry,
  Feed,
  FeedDefaultView,
  Folder,
  OPMLPreviewItem,
  OPMLPreviewResult,
  OPMLPreviewStatus,
  ReadMode,
} from '../types'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'
import { READ_MODE_LABELS } from '../utils/viewConfig'

interface Props {
  open: boolean
  initialTab?: 'feed' | 'clip' | 'opml'
  folders: Folder[]
  globalDefaultReadMode?: ReadMode
  onClose: () => void
  onAdded: (opts?: {
    createdFeed?: Feed
    clippedEntry?: Entry
    clipDuplicate?: boolean
    isOpml?: boolean
    shouldPollRefresh?: boolean
  }) => void
}

type PreviewFilter = 'all' | OPMLPreviewStatus

const STATUS_BADGE: Record<OPMLPreviewStatus, { label: string; className: string }> = {
  new: {
    label: '新增',
    className: 'bg-teal-100 text-teal-800 dark:bg-teal-950/60 dark:text-teal-300',
  },
  active: {
    label: '已订阅',
    className: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950/70 dark:text-emerald-300',
  },
  archived: {
    label: '低噪中',
    className: 'bg-stone-200 text-stone-700 dark:bg-zinc-800 dark:text-zinc-300',
  },
  unsubscribed: {
    label: '已退订',
    className: 'bg-amber-100 text-amber-800 dark:bg-amber-950/70 dark:text-amber-300',
  },
}

const MAX_OPML_IMPORT_BATCH = 1000

export function AddFeedModal({ open, initialTab = 'feed', folders, globalDefaultReadMode = 'feed', onClose, onAdded }: Props) {
  const cardRef = useRef<HTMLDivElement | null>(null)
  useModalFocusTrap(cardRef, open)
  const [tab, setTab] = useState<'feed' | 'clip' | 'opml'>(initialTab)

  const [clipUrl, setClipUrl] = useState('')
  const [clipTitle, setClipTitle] = useState('')
  const [clipTagsInput, setClipTagsInput] = useState('')
  const [clipUseProxy, setClipUseProxy] = useState(false)
  const [clipForceRefresh, setClipForceRefresh] = useState(false)

  const [dragOverOpml, setDragOverOpml] = useState(false)
  const [rawUrl, setRawUrl] = useState('')
  const [useProxy, setUseProxy] = useState(false)
  const [discovering, setDiscovering] = useState(false)
  const [candidates, setCandidates] = useState<Array<{ title: string; feed_url: string; site_url: string }>>([])
  const [selectedUrl, setSelectedUrl] = useState('')
  const [title, setTitle] = useState('')
  const [siteUrl, setSiteUrl] = useState('')
  const [folderId, setFolderId] = useState<string>('')
  const [defaultView, setDefaultView] = useState<FeedDefaultView>('global')
  const [autoFulltext, setAutoFulltext] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState('')
  const [opmlResult, setOpmlResult] = useState('')

  // OPML preview & secondary confirmation state
  const [opmlFileName, setOpmlFileName] = useState('')
  const [opmlPreview, setOpmlPreview] = useState<OPMLPreviewResult | null>(null)
  const [selectedOpmlKeys, setSelectedOpmlKeys] = useState<Record<string, boolean>>({})
  const [previewFilter, setPreviewFilter] = useState<PreviewFilter>('all')
  const [previewQuery, setPreviewQuery] = useState('')
  const [collapsedPreviewFolders, setCollapsedPreviewFolders] = useState<Record<string, boolean>>({})
  const [confirmingImport, setConfirmingImport] = useState(false)

  useEffect(() => {
    if (open) {
      setTab(initialTab)
      setClipUrl('')
      setClipTitle('')
      setClipTagsInput('')
      setClipUseProxy(false)
      setClipForceRefresh(false)
      setRawUrl('')
      setUseProxy(false)
      setDiscovering(false)
      setCandidates([])
      setSelectedUrl('')
      setTitle('')
      setSiteUrl('')
      setFolderId('')
      setDefaultView('global')
      setAutoFulltext(false)
      setError('')
      setOpmlResult('')
      setOpmlFileName('')
      setOpmlPreview(null)
      setSelectedOpmlKeys({})
      setPreviewFilter('all')
      setPreviewQuery('')
      setCollapsedPreviewFolders({})
      setConfirmingImport(false)
      setDragOverOpml(false)
    }
  }, [open, initialTab])

  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing && !submitting && !confirmingImport) {
        e.stopPropagation()
        e.stopImmediatePropagation()
        onClose()
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [open, submitting, confirmingImport, onClose])

  const previewItems = opmlPreview?.items ?? []

  const filteredPreviewItems = useMemo(() => {
    const q = previewQuery.trim().toLowerCase()
    return previewItems.filter((item) => {
      if (previewFilter !== 'all' && item.status !== previewFilter) return false
      if (!q) return true
      return (
        item.title.toLowerCase().includes(q) ||
        item.feed_url.toLowerCase().includes(q) ||
        (item.folder_name || '').toLowerCase().includes(q)
      )
    })
  }, [previewItems, previewFilter, previewQuery])

  const groupedPreview = useMemo(() => {
    const map = new Map<string, OPMLPreviewItem[]>()
    for (const item of filteredPreviewItems) {
      const groupName = item.folder_name || '未分类'
      let list = map.get(groupName)
      if (!list) {
        list = []
        map.set(groupName, list)
      }
      list.push(item)
    }
    return Array.from(map.entries())
  }, [filteredPreviewItems])

  const selectedImportItems = useMemo(
    () => previewItems.filter((item) => item.status !== 'active' && Boolean(selectedOpmlKeys[item.canonical_url])),
    [previewItems, selectedOpmlKeys],
  )

  if (!open) return null

  const handleDiscover = async () => {
    setError('')
    setDiscovering(true)
    try {
      const res = await api.discoverFeeds(rawUrl, useProxy)
      setCandidates(res.feeds)
      if (res.feeds.length > 0) {
        setSelectedUrl(res.feeds[0].feed_url)
        setTitle(res.feeds[0].title)
        setSiteUrl(res.feeds[0].site_url)
      }
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setDiscovering(false)
    }
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    const feedUrl = (selectedUrl || rawUrl).trim()
    if (!feedUrl) {
      setError('请输入订阅源地址或先自动探测')
      return
    }
    setError('')
    setSubmitting(true)
    try {
      const createdFeed = await api.createFeed({
        feed_url: feedUrl,
        title: title.trim() || undefined,
        site_url: siteUrl.trim() || undefined,
        folder_id: folderId ? Number(folderId) : null,
        default_view: defaultView,
        auto_fulltext: autoFulltext,
        use_proxy: useProxy,
      })
      setRawUrl('')
      setCandidates([])
      setSelectedUrl('')
      setTitle('')
      setSiteUrl('')
      setFolderId('')
      setDefaultView('global')
      setAutoFulltext(false)
      setUseProxy(false)
      onAdded({ createdFeed })
      onClose()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setSubmitting(false)
    }
  }

  const previewOPMLFile = async (file: File) => {
    setError('')
    setOpmlResult('')
    setOpmlPreview(null)
    setSelectedOpmlKeys({})
    setPreviewFilter('all')
    setPreviewQuery('')
    setCollapsedPreviewFolders({})
    setSubmitting(true)
    try {
      const res = await api.previewOPML(file)
      setOpmlFileName(file.name)
      setOpmlPreview(res)
      // Default-check only brand-new feeds so archived/unsubscribed/active feeds are never imported by accident.
      const initialSelected: Record<string, boolean> = {}
      for (const item of res.items) {
        if (item.status === 'new') {
          initialSelected[item.canonical_url] = true
        }
      }
      setSelectedOpmlKeys(initialSelected)
      if (res.items.length === 0) {
        setError('未在该 OPML 文件中解析到有效的 HTTP/HTTPS 订阅源')
      }
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setSubmitting(false)
    }
  }

  const handleOPMLUpload = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const inputEl = e.target
    const file = inputEl.files?.[0]
    if (!file) return
    try {
      await previewOPMLFile(file)
    } finally {
      inputEl.value = ''
    }
  }

  const hasActivePreviewFilter = previewFilter !== 'all' || previewQuery.trim() !== ''

  const selectOnlyNew = () => {
    const next: Record<string, boolean> = {}
    for (const item of previewItems) {
      if (item.status === 'new') next[item.canonical_url] = true
    }
    setSelectedOpmlKeys(next)
  }

  const selectAllVisibleImportable = () => {
    const targetList = hasActivePreviewFilter ? filteredPreviewItems : previewItems
    setSelectedOpmlKeys((prev) => {
      const next = hasActivePreviewFilter ? { ...prev } : {}
      for (const item of targetList) {
        if (item.status !== 'active') next[item.canonical_url] = true
      }
      return next
    })
  }

  const clearVisibleSelection = () => {
    if (!hasActivePreviewFilter) {
      setSelectedOpmlKeys({})
      return
    }
    setSelectedOpmlKeys((prev) => {
      const next = { ...prev }
      for (const item of filteredPreviewItems) {
        delete next[item.canonical_url]
      }
      return next
    })
  }

  const toggleFolderSelection = (items: OPMLPreviewItem[]) => {
    const selectable = items.filter((i) => i.status !== 'active')
    if (selectable.length === 0) return
    const allChecked = selectable.every((i) => Boolean(selectedOpmlKeys[i.canonical_url]))
    setSelectedOpmlKeys((prev) => {
      const next = { ...prev }
      for (const item of selectable) {
        next[item.canonical_url] = !allChecked
      }
      return next
    })
  }

  const handleConfirmImport = async () => {
    if (selectedImportItems.length === 0) return
    setError('')
    setConfirmingImport(true)
    try {
      const payload = selectedImportItems.map((item) => ({
        feed_url: item.feed_url,
        title: item.title,
        site_url: item.site_url,
        folder_name: item.folder_name || '',
      }))
      const res = await api.importSelectedOPML(payload)
      const parts: string[] = []
      if (res.imported_feeds > 0) parts.push(`新增 ${res.imported_feeds} 个`)
      if (res.unarchived_feeds > 0) parts.push(`移出低噪区 ${res.unarchived_feeds} 个`)
      if (res.restored_feeds > 0) parts.push(`恢复已退订 ${res.restored_feeds} 个`)
      if (res.created_folders > 0) parts.push(`新建文件夹 ${res.created_folders} 个`)
      if (res.skipped_feeds > 0) parts.push(`跳过 ${res.skipped_feeds} 个`)
      setOpmlResult(`导入完成：${parts.length > 0 ? parts.join('、') : '无变更'}。后台已开始刷新。`)
      setOpmlPreview(null)
      setSelectedOpmlKeys({})
      onAdded({ isOpml: true, shouldPollRefresh: Boolean(res.new_feed_ids?.length) })
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setConfirmingImport(false)
    }
  }

  const handleClipSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    const targetUrl = clipUrl.trim()
    if (!targetUrl) {
      setError('请粘贴要剪藏的网页链接')
      return
    }
    const tags = clipTagsInput
      .split(/[,，]+/)
      .map((t) => t.trim())
      .filter(Boolean)
    setSubmitting(true)
    setError('')
    try {
      const res = await api.clipArticle({
        url: targetUrl,
        title: clipTitle.trim() || undefined,
        tags: tags.length > 0 ? tags : undefined,
        use_proxy: clipUseProxy,
        force_refresh: clipForceRefresh,
      })
      onAdded({ clippedEntry: res.entry, clipDuplicate: res.duplicate })
      onClose()
    } catch (err) {
      setError((err as Error).message || '剪藏网页失败')
    } finally {
      setSubmitting(false)
    }
  }

  const isPreviewMode = tab === 'opml' && opmlPreview !== null && opmlPreview.items.length > 0

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={tab === 'feed' ? '添加订阅源' : tab === 'clip' ? '剪藏网页' : '导入 OPML'}
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !submitting && !confirmingImport) onClose()
      }}
    >
      <div
        ref={cardRef}
        className={`flex max-h-[90vh] w-full flex-col overflow-hidden rounded-2xl border border-stone-200 bg-white p-6 shadow-xl transition-[max-width] dark:border-zinc-800 dark:bg-zinc-900 ${
          isPreviewMode ? 'max-w-2xl' : 'max-w-lg'
        }`}
      >
        <div className="mb-4 flex shrink-0 items-center justify-between">
          <div className="flex gap-2">
            <button
              type="button"
              disabled={submitting || confirmingImport}
              onClick={() => {
                setError('')
                setTab('feed')
              }}
              className={`rounded-lg px-3 py-1.5 text-sm font-medium disabled:opacity-50 ${
                tab === 'feed'
                  ? 'bg-teal-600 text-white'
                  : 'text-stone-600 hover:bg-stone-100 dark:text-zinc-300 dark:hover:bg-zinc-800'
              }`}
            >
              添加订阅源
            </button>
            <button
              type="button"
              disabled={submitting || confirmingImport}
              onClick={() => {
                setError('')
                setTab('clip')
              }}
              className={`rounded-lg px-3 py-1.5 text-sm font-medium disabled:opacity-50 ${
                tab === 'clip'
                  ? 'bg-teal-600 text-white'
                  : 'text-stone-600 hover:bg-stone-100 dark:text-zinc-300 dark:hover:bg-zinc-800'
              }`}
            >
              剪藏网页
            </button>
            <button
              type="button"
              disabled={submitting || confirmingImport}
              onClick={() => {
                setError('')
                setTab('opml')
              }}
              className={`rounded-lg px-3 py-1.5 text-sm font-medium disabled:opacity-50 ${
                tab === 'opml'
                  ? 'bg-teal-600 text-white'
                  : 'text-stone-600 hover:bg-stone-100 dark:text-zinc-300 dark:hover:bg-zinc-800'
              }`}
            >
              导入 OPML
            </button>
          </div>
          <button
            type="button"
            disabled={submitting || confirmingImport}
            onClick={onClose}
            aria-label="关闭"
            className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 disabled:opacity-50 dark:hover:bg-zinc-800"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        {error && (
          <div className="mb-3 shrink-0 rounded-lg bg-red-50 px-3 py-2 text-sm text-red-700 dark:bg-red-950/40 dark:text-red-300">
            {error}
          </div>
        )}

        {tab === 'feed' ? (
          <form onSubmit={handleSubmit} className="space-y-4 overflow-y-auto">
            <div>
              <label className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">
                网站主页或 RSS / Atom / JSON Feed 地址
              </label>
              <div className="flex gap-2">
                <input
                  type="url"
                  value={rawUrl}
                  onChange={(e) => setRawUrl(e.target.value)}
                  placeholder="https://example.com 或 https://example.com/feed.xml"
                  className="flex-1 rounded-lg border border-stone-300 bg-white px-3 py-2 text-sm outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-800"
                />
                <button
                  type="button"
                  disabled={!rawUrl.trim() || discovering}
                  onClick={handleDiscover}
                  className="inline-flex items-center gap-1.5 rounded-lg border border-stone-300 px-3 py-2 text-sm font-medium hover:bg-stone-100 disabled:opacity-50 dark:border-zinc-700 dark:hover:bg-zinc-800"
                >
                  {discovering ? <Loader2 className="h-4 w-4 animate-spin" /> : <Search className="h-4 w-4" />}
                  探测
                </button>
              </div>
            </div>

            {candidates.length > 0 && (
              <div className="space-y-1.5 rounded-xl border border-teal-200 bg-teal-50/50 p-3 dark:border-teal-900 dark:bg-teal-950/30">
                <p className="text-xs font-medium text-teal-800 dark:text-teal-300">探测到 {candidates.length} 个订阅源：</p>
                {candidates.map((c) => (
                  <label key={c.feed_url} className="flex cursor-pointer items-center gap-2 text-sm">
                    <input
                      type="radio"
                      name="discovered_feed"
                      checked={selectedUrl === c.feed_url}
                      onChange={() => {
                        setSelectedUrl(c.feed_url)
                        setTitle(c.title)
                        setSiteUrl(c.site_url)
                      }}
                    />
                    <span className="truncate font-medium">{c.title}</span>
                    <span className="truncate text-xs text-stone-500">{c.feed_url}</span>
                  </label>
                ))}
              </div>
            )}

            <div className="grid gap-3 sm:grid-cols-2">
              <div>
                <label className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">显示名称（可选）</label>
                <input
                  type="text"
                  value={title}
                  onChange={(e) => setTitle(e.target.value)}
                  placeholder="自动识别"
                  className="w-full rounded-lg border border-stone-300 bg-white px-3 py-2 text-sm outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-800"
                />
              </div>
              <div>
                <label className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">所属文件夹</label>
                <select
                  value={folderId}
                  onChange={(e) => setFolderId(e.target.value)}
                  className="w-full rounded-lg border border-stone-300 bg-white px-3 py-2 text-sm outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-800"
                >
                  <option value="">未分类</option>
                  {folders.map((f) => (
                    <option key={f.id} value={f.id}>
                      {f.name}
                    </option>
                  ))}
                </select>
              </div>
            </div>

            <div>
              <label className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">默认阅读模式</label>
              <select
                value={defaultView}
                onChange={(e) => setDefaultView(e.target.value as FeedDefaultView)}
                className="w-full rounded-lg border border-stone-300 bg-white px-3 py-2 text-sm outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-800"
              >
                <option value="global">跟随全局（当前：{READ_MODE_LABELS[globalDefaultReadMode]}）</option>
                <option value="feed">RSS 原文</option>
                <option value="fulltext">提取全文（打开时自动加载）</option>
                <option value="embed">内嵌网页</option>
              </select>
            </div>

            <div className="space-y-2 text-sm">
              <div className="flex flex-wrap gap-4">
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={autoFulltext}
                    onChange={(e) => setAutoFulltext(e.target.checked)}
                  />
                  <span>抓取新文章时后台预存网页全文</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input type="checkbox" checked={useProxy} onChange={(e) => setUseProxy(e.target.checked)} />
                  <span>通过全局代理抓取</span>
                </label>
              </div>
              {autoFulltext && (defaultView === 'feed' || (defaultView === 'global' && globalDefaultReadMode === 'feed')) && (
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:bg-amber-950/40 dark:text-amber-200">
                  <span>提示：当前默认阅读模式仍为「RSS 原文」，打开文章不会自动切到已存全文。</span>
                  <button
                    type="button"
                    onClick={() => setDefaultView('fulltext')}
                    className="shrink-0 font-medium text-teal-700 hover:underline dark:text-teal-300"
                  >
                    顺便设为提取全文
                  </button>
                </div>
              )}
            </div>

            <div className="flex justify-end gap-2 pt-2">
              <button
                type="button"
                disabled={submitting}
                onClick={onClose}
                className="rounded-lg px-4 py-2 text-sm text-stone-600 hover:bg-stone-100 disabled:opacity-50 dark:text-zinc-300 dark:hover:bg-zinc-800"
              >
                取消
              </button>
              <button
                type="submit"
                disabled={submitting}
                className="inline-flex items-center gap-1.5 rounded-lg bg-teal-600 px-4 py-2 text-sm font-medium text-white hover:bg-teal-700 disabled:opacity-50"
              >
                {submitting ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}
                确认订阅
              </button>
            </div>
          </form>
        ) : tab === 'clip' ? (
          <form onSubmit={handleClipSubmit} className="space-y-4 overflow-y-auto">
            <div>
              <label className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">
                网页链接（HTTP / HTTPS）
              </label>
              <input
                type="url"
                required
                autoFocus
                value={clipUrl}
                onChange={(e) => setClipUrl(e.target.value)}
                placeholder="https://example.com/article"
                className="w-full rounded-lg border border-stone-300 bg-white px-3 py-2 text-sm text-stone-900 placeholder:text-stone-400 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
              />
            </div>

            <div>
              <label className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">
                自定义标题（可选，留空自动提取）
              </label>
              <input
                type="text"
                value={clipTitle}
                onChange={(e) => setClipTitle(e.target.value)}
                placeholder="自动使用网页标题"
                className="w-full rounded-lg border border-stone-300 bg-white px-3 py-2 text-sm text-stone-900 placeholder:text-stone-400 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
              />
            </div>

            <div>
              <label className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">
                标签（可选，逗号分隔）
              </label>
              <input
                type="text"
                value={clipTagsInput}
                onChange={(e) => setClipTagsInput(e.target.value)}
                placeholder="例如：稍后精读, 技术"
                className="w-full rounded-lg border border-stone-300 bg-white px-3 py-2 text-sm text-stone-900 placeholder:text-stone-400 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
              />
            </div>

            <div className="space-y-2 rounded-xl border border-stone-200 bg-stone-50/70 p-3 text-xs text-stone-600 dark:border-zinc-800 dark:bg-zinc-950/50 dark:text-zinc-400">
              <label className="flex cursor-pointer items-center gap-2">
                <input
                  type="checkbox"
                  checked={clipUseProxy}
                  onChange={(e) => setClipUseProxy(e.target.checked)}
                />
                <span>使用代理抓取正文</span>
              </label>
              <label className="flex cursor-pointer items-center gap-2">
                <input
                  type="checkbox"
                  checked={clipForceRefresh}
                  onChange={(e) => setClipForceRefresh(e.target.checked)}
                />
                <span>如该链接已剪藏，重新抓取并覆盖正文</span>
              </label>
              <p className="pt-1 text-[11px] leading-relaxed text-stone-500 dark:text-zinc-500">
                剪藏文章会自动提取全文、后台本地化配图，并默认加入「稍后阅读」且设为永久珍藏（免自动清理 · 本地存图）。
              </p>
            </div>

            <div className="flex justify-end gap-2 pt-2">
              <button
                type="button"
                disabled={submitting}
                onClick={onClose}
                className="rounded-lg px-4 py-2 text-sm text-stone-600 hover:bg-stone-100 disabled:opacity-50 dark:text-zinc-300 dark:hover:bg-zinc-800"
              >
                取消
              </button>
              <button
                type="submit"
                disabled={submitting}
                className="inline-flex items-center gap-1.5 rounded-lg bg-teal-600 px-4 py-2 text-sm font-medium text-white hover:bg-teal-700 disabled:opacity-50"
              >
                {submitting ? <Loader2 className="h-4 w-4 animate-spin" /> : <Globe className="h-4 w-4" />}
                立即剪藏
              </button>
            </div>
          </form>
        ) : isPreviewMode && opmlPreview ? (
          <div className="flex min-h-0 flex-1 flex-col gap-3">
            {/* Summary header */}
            <div className="shrink-0 rounded-xl border border-stone-200 bg-stone-50/80 px-3.5 py-2.5 text-xs dark:border-zinc-800 dark:bg-zinc-800/50">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="min-w-0">
                  <span className="font-semibold text-stone-800 dark:text-zinc-100">{opmlFileName || 'OPML 预览'}</span>
                  <span className="ml-2 text-stone-500 dark:text-zinc-400">
                    共解析 {opmlPreview.summary.total} 个订阅源
                    {opmlPreview.summary.duplicate_in_file_count > 0 && `（已去重 ${opmlPreview.summary.duplicate_in_file_count} 个）`}
                    {opmlPreview.summary.invalid_count > 0 && `（忽略无效 ${opmlPreview.summary.invalid_count} 个）`}
                  </span>
                </div>
                <button
                  type="button"
                  disabled={confirmingImport}
                  onClick={() => {
                    setOpmlPreview(null)
                    setSelectedOpmlKeys({})
                    setError('')
                  }}
                  className="inline-flex shrink-0 items-center gap-1 text-teal-700 hover:underline disabled:opacity-50 dark:text-teal-300"
                >
                  <RotateCcw className="h-3 w-3" />
                  重新选文件
                </button>
              </div>
              <div className="mt-2 flex flex-wrap items-center gap-1.5">
                {(
                  [
                    { id: 'all', label: `全部 (${opmlPreview.summary.total})` },
                    { id: 'new', label: `新增 (${opmlPreview.summary.new_count})` },
                    { id: 'active', label: `已订阅 (${opmlPreview.summary.active_count})` },
                    { id: 'archived', label: `低噪中 (${opmlPreview.summary.archived_count})` },
                    { id: 'unsubscribed', label: `已退订 (${opmlPreview.summary.unsubscribed_count})` },
                  ] as Array<{ id: PreviewFilter; label: string }>
                ).map((pill) => (
                  <button
                    key={pill.id}
                    type="button"
                    onClick={() => setPreviewFilter(pill.id)}
                    className={`rounded-full px-2.5 py-0.5 text-[11px] font-medium transition ${
                      previewFilter === pill.id
                        ? 'bg-teal-600 text-white'
                        : 'bg-white text-stone-600 hover:bg-stone-200/70 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:bg-zinc-700'
                    }`}
                  >
                    {pill.label}
                  </button>
                ))}
              </div>
            </div>

            {/* Search & quick select bar */}
            <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 text-xs">
              <div className="flex min-w-[180px] flex-1 items-center gap-1.5 rounded-lg border border-stone-200 bg-white px-2.5 py-1.5 dark:border-zinc-700 dark:bg-zinc-800">
                <Search className="h-3.5 w-3.5 shrink-0 text-stone-400" />
                <input
                  type="text"
                  value={previewQuery}
                  onChange={(e) => setPreviewQuery(e.target.value)}
                  placeholder="按名称、文件夹或链接筛选…"
                  className="min-w-0 flex-1 bg-transparent outline-none"
                />
                {previewQuery && (
                  <button type="button" onClick={() => setPreviewQuery('')} aria-label="清空筛选" className="text-stone-400 hover:text-stone-600">
                    <X className="h-3 w-3" />
                  </button>
                )}
              </div>
              <div className="flex shrink-0 items-center gap-1.5">
                <button
                  type="button"
                  disabled={confirmingImport}
                  onClick={selectOnlyNew}
                  className="rounded-lg border border-stone-200 px-2 py-1 text-[11px] text-stone-600 hover:bg-stone-100 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
                >
                  仅选全部新增
                </button>
                <button
                  type="button"
                  disabled={confirmingImport}
                  onClick={selectAllVisibleImportable}
                  className="rounded-lg border border-stone-200 px-2 py-1 text-[11px] text-stone-600 hover:bg-stone-100 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
                >
                  {hasActivePreviewFilter ? '全选当前结果' : '全选可导入'}
                </button>
                <button
                  type="button"
                  disabled={confirmingImport}
                  onClick={clearVisibleSelection}
                  className="rounded-lg border border-stone-200 px-2 py-1 text-[11px] text-stone-600 hover:bg-stone-100 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
                >
                  {hasActivePreviewFilter ? '取消当前结果' : '清空'}
                </button>
              </div>
            </div>

            {/* Grouped feed checklist */}
            <div className="min-h-0 flex-1 space-y-2.5 overflow-y-auto pr-1 text-xs">
              {groupedPreview.length === 0 ? (
                <div className="py-10 text-center text-stone-400 dark:text-zinc-400">当前筛选条件下没有匹配的订阅源</div>
              ) : (
                groupedPreview.map(([groupName, groupItems]) => {
                  const collapsed = Boolean(collapsedPreviewFolders[groupName])
                  const selectable = groupItems.filter((i) => i.status !== 'active')
                  const checkedCount = selectable.filter((i) => Boolean(selectedOpmlKeys[i.canonical_url])).length
                  const allGroupChecked = selectable.length > 0 && checkedCount === selectable.length
                  return (
                    <div key={groupName} className="rounded-xl border border-stone-200 dark:border-zinc-800">
                      <div className="flex items-center justify-between gap-2 rounded-t-xl bg-stone-50/80 px-3 py-2 dark:bg-zinc-800/50">
                        <div className="flex min-w-0 items-center gap-2">
                          <input
                            type="checkbox"
                            disabled={selectable.length === 0 || confirmingImport}
                            checked={allGroupChecked}
                            ref={(el) => {
                              if (el) el.indeterminate = checkedCount > 0 && checkedCount < selectable.length
                            }}
                            onChange={() => toggleFolderSelection(groupItems)}
                            aria-label={`全选文件夹 ${groupName}`}
                          />
                          <button
                            type="button"
                            onClick={() =>
                              setCollapsedPreviewFolders((prev) => ({ ...prev, [groupName]: !prev[groupName] }))
                            }
                            className="flex min-w-0 items-center gap-1.5 font-medium text-stone-700 dark:text-zinc-200"
                          >
                            {collapsed ? <ChevronRight className="h-3.5 w-3.5 shrink-0" /> : <ChevronDown className="h-3.5 w-3.5 shrink-0" />}
                            <FolderIcon className="h-3.5 w-3.5 shrink-0 text-stone-400" />
                            <span className="truncate">{groupName}</span>
                          </button>
                        </div>
                        <span className="shrink-0 text-[11px] tabular-nums text-stone-500 dark:text-zinc-400">
                          {selectable.length === 0 ? '均已订阅' : `已选 ${checkedCount} / ${selectable.length}`}
                        </span>
                      </div>

                      {!collapsed && (
                        <div className="divide-y divide-stone-200/70 dark:divide-zinc-800">
                          {groupItems.map((item) => {
                            const isActive = item.status === 'active'
                            const checked = !isActive && Boolean(selectedOpmlKeys[item.canonical_url])
                            const badge = STATUS_BADGE[item.status]
                            return (
                              <label
                                key={item.canonical_url}
                                className={`flex items-start gap-2.5 px-3 py-2 transition ${
                                  isActive
                                    ? 'cursor-default bg-stone-50/50 opacity-70 dark:bg-zinc-900/70'
                                    : 'cursor-pointer hover:bg-stone-50 dark:hover:bg-zinc-800/50'
                                }`}
                              >
                                <input
                                  type="checkbox"
                                  disabled={isActive || confirmingImport}
                                  checked={checked}
                                  onChange={(ev) =>
                                    setSelectedOpmlKeys((prev) => ({ ...prev, [item.canonical_url]: ev.target.checked }))
                                  }
                                  className="mt-0.5 shrink-0"
                                />
                                <div className="min-w-0 flex-1">
                                  <div className="flex flex-wrap items-center gap-1.5">
                                    <span className="truncate font-medium text-stone-800 dark:text-zinc-100">
                                      {item.title || item.feed_url}
                                    </span>
                                    <span className={`rounded px-1.5 py-0.5 text-[10px] font-medium ${badge.className}`}>
                                      {badge.label}
                                    </span>
                                    {item.status === 'active' && item.existing_folder_name && (
                                      <span className="text-[10px] text-stone-400 dark:text-zinc-400">
                                        当前位于「{item.existing_folder_name}」
                                      </span>
                                    )}
                                    {item.status === 'archived' && checked && (
                                      <span className="text-[10px] text-teal-700 dark:text-teal-400">
                                        导入将移出低噪区恢复订阅
                                      </span>
                                    )}
                                    {item.status === 'unsubscribed' && (
                                      <span className="text-[10px] text-amber-700 dark:text-amber-400">
                                        {item.cleanup_mode === 'none' ? '保留历史文章' : '曾清理文章'}
                                      </span>
                                    )}
                                  </div>
                                  <div className="truncate text-[11px] text-stone-400 dark:text-zinc-400">{item.feed_url}</div>
                                </div>
                              </label>
                            )
                          })}
                        </div>
                      )}
                    </div>
                  )
                })
              )}
            </div>

            {/* Footer actions */}
            <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-t border-stone-200 pt-3 dark:border-zinc-800">
              <div className="text-xs text-stone-500 dark:text-zinc-400">
                <span>
                  已勾选 <strong className="text-stone-800 dark:text-zinc-100">{selectedImportItems.length}</strong> 个待导入订阅源
                </span>
                {selectedImportItems.length > MAX_OPML_IMPORT_BATCH && (
                  <span className="ml-2 text-red-600 dark:text-red-400">
                    单次上限 {MAX_OPML_IMPORT_BATCH} 个，请减少勾选项
                  </span>
                )}
              </div>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  disabled={confirmingImport}
                  onClick={onClose}
                  className="rounded-lg px-3.5 py-2 text-sm text-stone-600 hover:bg-stone-100 disabled:opacity-50 dark:text-zinc-300 dark:hover:bg-zinc-800"
                >
                  取消
                </button>
                <button
                  type="button"
                  disabled={
                    confirmingImport ||
                    selectedImportItems.length === 0 ||
                    selectedImportItems.length > MAX_OPML_IMPORT_BATCH
                  }
                  onClick={() => void handleConfirmImport()}
                  className="inline-flex items-center gap-1.5 rounded-lg bg-teal-600 px-4 py-2 text-sm font-medium text-white hover:bg-teal-700 disabled:opacity-50"
                >
                  {confirmingImport ? <Loader2 className="h-4 w-4 animate-spin" /> : <Check className="h-4 w-4" />}
                  确认导入已选 ({selectedImportItems.length})
                </button>
              </div>
            </div>
          </div>
        ) : (
          <div className="space-y-4 overflow-y-auto">
            <p className="text-sm text-stone-600 dark:text-zinc-400">
              支持上传从 FreshRSS、Inoreader、Feedly 等导出的标准 OPML（`.opml` / `.xml`）文件。上传后会先展示预览清单（标明新增 / 已订阅 / 低噪中 / 已退订），勾选确认后再导入。
            </p>
            <label
              onDragOver={(e) => {
                e.preventDefault()
                if (!submitting && !confirmingImport) setDragOverOpml(true)
              }}
              onDragLeave={() => setDragOverOpml(false)}
              onDrop={(e) => {
                e.preventDefault()
                setDragOverOpml(false)
                if (submitting || confirmingImport) return
                const file = e.dataTransfer.files?.[0]
                if (!file) return
                if (!/\.(opml|xml)$/i.test(file.name) && file.type && !file.type.includes('xml')) {
                  setError('请拖入 .opml 或 .xml 格式文件')
                  return
                }
                void previewOPMLFile(file)
              }}
              className={`flex flex-col items-center justify-center rounded-xl border-2 border-dashed p-8 text-center transition ${
                submitting || confirmingImport
                  ? 'cursor-not-allowed border-stone-200 opacity-60 dark:border-zinc-800'
                  : dragOverOpml
                    ? 'cursor-pointer border-teal-500 bg-teal-50/60 dark:bg-teal-950/30'
                    : 'cursor-pointer border-stone-300 hover:border-teal-500 dark:border-zinc-700'
              }`}
            >
              {submitting ? (
                <Loader2 className="mb-2 h-8 w-8 animate-spin text-teal-600" />
              ) : (
                <Upload className="mb-2 h-8 w-8 text-teal-600" />
              )}
              <span className="text-sm font-medium">
                {submitting ? '正在解析 OPML 清单…' : '点击选择或拖入 OPML 文件进行预览'}
              </span>
              <input
                type="file"
                accept=".opml,.xml"
                disabled={submitting || confirmingImport}
                onChange={handleOPMLUpload}
                className="hidden"
              />
            </label>
            {opmlResult && (
              <div className="rounded-lg bg-teal-50 px-3 py-2 text-sm text-teal-800 dark:bg-teal-950/50 dark:text-teal-200">
                {opmlResult}
              </div>
            )}
          </div>
        )}
      </div>
    </div>
  )
}
