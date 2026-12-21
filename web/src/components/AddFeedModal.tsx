import { Loader2, Plus, Search, Upload, X } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { api } from '../api/client'
import type { Feed, FeedDefaultView, Folder, ReadMode, UnsubscribedCandidate } from '../types'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'
import { READ_MODE_LABELS } from '../utils/viewConfig'

interface Props {
  open: boolean
  initialTab?: 'feed' | 'opml'
  folders: Folder[]
  globalDefaultReadMode?: ReadMode
  onClose: () => void
  onAdded: (opts?: { createdFeed?: Feed; isOpml?: boolean; shouldPollRefresh?: boolean }) => void
}

export function AddFeedModal({ open, initialTab = 'feed', folders, globalDefaultReadMode = 'feed', onClose, onAdded }: Props) {
  const cardRef = useRef<HTMLDivElement | null>(null)
  useModalFocusTrap(cardRef, open)
  const [tab, setTab] = useState<'feed' | 'opml'>(initialTab)

  useEffect(() => {
    if (open) {
      setTab(initialTab)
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
      setUnsubCandidates([])
      setSelectedUnsub({})
      setResubscribing(false)
      setDragOverOpml(false)
    }
  }, [open, initialTab])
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
  const [unsubCandidates, setUnsubCandidates] = useState<UnsubscribedCandidate[]>([])
  const [selectedUnsub, setSelectedUnsub] = useState<Record<string, boolean>>({})
  const [resubscribing, setResubscribing] = useState(false)

  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing && !submitting && !resubscribing) {
        e.stopPropagation()
        e.stopImmediatePropagation()
        onClose()
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [open, submitting, resubscribing, onClose])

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

  const importOPMLFile = async (file: File) => {
    setError('')
    setOpmlResult('')
    setUnsubCandidates([])
    setSelectedUnsub({})
    setSubmitting(true)
    try {
      const res = await api.importOPML(file, true)
      const deferred = res.unsubscribed_candidates ?? []
      const restoredPart = res.restored_feeds && res.restored_feeds > 0 ? `、恢复已退订 ${res.restored_feeds} 个` : ''
      const deferredPart = deferred.length > 0 ? `；另有 ${deferred.length} 个曾退订源待确认` : ''
      setOpmlResult(
        `导入完成：新增 ${res.imported_feeds} 个订阅源${restoredPart}、${res.created_folders} 个文件夹（跳过重复 ${res.skipped_feeds} 个）${deferredPart}。`,
      )
      if (deferred.length > 0) {
        setUnsubCandidates(deferred)
      }
      onAdded({ isOpml: true, shouldPollRefresh: Boolean(res.new_feed_ids?.length) })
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
      await importOPMLFile(file)
    } finally {
      inputEl.value = ''
    }
  }

  const selectedCandidateItems = unsubCandidates.filter((c) => Boolean(selectedUnsub[c.feed_url]))
  const allCandidatesSelected =
    unsubCandidates.length > 0 && unsubCandidates.every((c) => Boolean(selectedUnsub[c.feed_url]))

  const handleToggleAllCandidates = () => {
    if (allCandidatesSelected) {
      setSelectedUnsub({})
      return
    }
    const next: Record<string, boolean> = {}
    for (const c of unsubCandidates) {
      next[c.feed_url] = true
    }
    setSelectedUnsub(next)
  }

  const handleConfirmResubscribe = async () => {
    if (selectedCandidateItems.length === 0) return
    setError('')
    setResubscribing(true)
    try {
      const res = await api.batchResubscribeFeeds(selectedCandidateItems)
      setUnsubCandidates([])
      setSelectedUnsub({})
      setOpmlResult(
        `已重新订阅 ${res.imported_feeds + res.restored_feeds} 个曾退订源（新建 ${res.imported_feeds}、恢复 ${res.restored_feeds}），后台已开始抓取。`,
      )
      onAdded({ isOpml: true, shouldPollRefresh: Boolean(res.feed_ids?.length) })
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setResubscribing(false)
    }
  }

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={tab === 'feed' ? '添加订阅源' : '导入 OPML'}
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !submitting && !resubscribing) onClose()
      }}
    >
      <div
        ref={cardRef}
        className="max-h-[90vh] w-full max-w-lg overflow-y-auto rounded-2xl border border-stone-200 bg-white p-6 shadow-xl dark:border-zinc-800 dark:bg-zinc-900"
      >
        <div className="mb-4 flex items-center justify-between">
          <div className="flex gap-2">
            <button
              type="button"
              onClick={() => setTab('feed')}
              className={`rounded-lg px-3 py-1.5 text-sm font-medium ${
                tab === 'feed'
                  ? 'bg-teal-600 text-white'
                  : 'text-stone-600 hover:bg-stone-100 dark:text-zinc-300 dark:hover:bg-zinc-800'
              }`}
            >
              添加订阅源
            </button>
            <button
              type="button"
              onClick={() => setTab('opml')}
              className={`rounded-lg px-3 py-1.5 text-sm font-medium ${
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
            disabled={submitting || resubscribing}
            onClick={onClose}
            aria-label="关闭"
            className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 disabled:opacity-50 dark:hover:bg-zinc-800"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        {error && (
          <div className="mb-3 rounded-lg bg-red-50 px-3 py-2 text-sm text-red-700 dark:bg-red-950/40 dark:text-red-300">
            {error}
          </div>
        )}

        {tab === 'feed' ? (
          <form onSubmit={handleSubmit} className="space-y-4">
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
        ) : (
          <div className="space-y-4">
            <p className="text-sm text-stone-600 dark:text-zinc-400">
              支持导入从 FreshRSS、Inoreader、Feedly 等导出的标准 OPML（`.opml` / `.xml`）文件，自动还原文件夹结构并去重。
            </p>
            <label
              onDragOver={(e) => {
                e.preventDefault()
                if (!submitting && !resubscribing) setDragOverOpml(true)
              }}
              onDragLeave={() => setDragOverOpml(false)}
              onDrop={(e) => {
                e.preventDefault()
                setDragOverOpml(false)
                if (submitting || resubscribing) return
                const file = e.dataTransfer.files?.[0]
                if (!file) return
                if (!/\.(opml|xml)$/i.test(file.name) && file.type && !file.type.includes('xml')) {
                  setError('请拖入 .opml 或 .xml 格式文件')
                  return
                }
                void importOPMLFile(file)
              }}
              className={`flex flex-col items-center justify-center rounded-xl border-2 border-dashed p-8 text-center transition ${
                submitting || resubscribing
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
                {submitting ? '正在导入 OPML…' : '点击选择或拖入 OPML 文件上传'}
              </span>
              <input
                type="file"
                accept=".opml,.xml"
                disabled={submitting || resubscribing}
                onChange={handleOPMLUpload}
                className="hidden"
              />
            </label>
            {opmlResult && (
              <div className="rounded-lg bg-teal-50 px-3 py-2 text-sm text-teal-800 dark:bg-teal-950/50 dark:text-teal-200">
                {opmlResult}
              </div>
            )}
            {unsubCandidates.length > 0 && (
              <div className="space-y-2.5 rounded-xl border border-amber-200 bg-amber-50/70 p-3 text-xs dark:border-amber-900/60 dark:bg-amber-950/30">
                <div className="flex items-center justify-between gap-2">
                  <span className="font-semibold text-amber-900 dark:text-amber-200">
                    发现 {unsubCandidates.length} 个曾退订过的订阅源，是否重新订阅？
                  </span>
                  <button
                    type="button"
                    disabled={resubscribing}
                    onClick={handleToggleAllCandidates}
                    className="shrink-0 font-medium text-teal-700 hover:underline dark:text-teal-300"
                  >
                    {allCandidatesSelected ? '取消全选' : '全选'}
                  </button>
                </div>
                <div className="max-h-48 space-y-1.5 overflow-y-auto pr-1">
                  {unsubCandidates.map((c) => (
                    <label
                      key={c.feed_url}
                      className="flex cursor-pointer items-start gap-2 rounded-lg bg-white/80 px-2.5 py-2 dark:bg-zinc-900/80"
                    >
                      <input
                        type="checkbox"
                        className="mt-0.5 shrink-0"
                        checked={Boolean(selectedUnsub[c.feed_url])}
                        onChange={(ev) =>
                          setSelectedUnsub((prev) => ({ ...prev, [c.feed_url]: ev.target.checked }))
                        }
                      />
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="truncate font-medium text-stone-800 dark:text-zinc-100">
                            {c.title || c.feed_url}
                          </span>
                          {c.folder_name && (
                            <span className="rounded bg-stone-100 px-1.5 py-0.5 text-[10px] text-stone-600 dark:bg-zinc-800 dark:text-zinc-400">
                              {c.folder_name}
                            </span>
                          )}
                          <span className="rounded bg-amber-100 px-1.5 py-0.5 text-[10px] text-amber-800 dark:bg-amber-900/60 dark:text-amber-300">
                            {c.cleanup_mode === 'none' ? '保留历史文章' : '曾清理文章'}
                          </span>
                        </div>
                        <div className="truncate text-[11px] text-stone-500 dark:text-zinc-400">{c.feed_url}</div>
                      </div>
                    </label>
                  ))}
                </div>
                <div className="flex items-center justify-end gap-2 pt-1">
                  <button
                    type="button"
                    disabled={resubscribing}
                    onClick={() => {
                      setUnsubCandidates([])
                      setSelectedUnsub({})
                    }}
                    className="rounded-lg border border-stone-300 bg-white px-3 py-1.5 font-medium text-stone-600 hover:bg-stone-50 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:bg-zinc-800"
                  >
                    跳过（保持退订）
                  </button>
                  <button
                    type="button"
                    disabled={resubscribing || selectedCandidateItems.length === 0}
                    onClick={() => void handleConfirmResubscribe()}
                    className="inline-flex items-center gap-1 rounded-lg bg-teal-600 px-3 py-1.5 font-medium text-white hover:bg-teal-700 disabled:opacity-50"
                  >
                    {resubscribing && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                    重新订阅已选 ({selectedCandidateItems.length})
                  </button>
                </div>
              </div>
            )}
          </div>
        )}
      </div>
    </div>
  )
}
