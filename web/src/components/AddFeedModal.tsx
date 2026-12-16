import { Loader2, Plus, Search, Upload, X } from 'lucide-react'
import { useEffect, useState } from 'react'
import { api } from '../api/client'
import type { Folder } from '../types'

interface Props {
  open: boolean
  initialTab?: 'feed' | 'opml'
  folders: Folder[]
  onClose: () => void
  onAdded: (opts?: { isOpml?: boolean }) => void
}

export function AddFeedModal({ open, initialTab = 'feed', folders, onClose, onAdded }: Props) {
  const [tab, setTab] = useState<'feed' | 'opml'>(initialTab)

  useEffect(() => {
    if (open) {
      setTab(initialTab)
      setError('')
      setOpmlResult('')
    }
  }, [open, initialTab])
  const [rawUrl, setRawUrl] = useState('')
  const [useProxy, setUseProxy] = useState(false)
  const [discovering, setDiscovering] = useState(false)
  const [candidates, setCandidates] = useState<Array<{ title: string; feed_url: string; site_url: string }>>([])
  const [selectedUrl, setSelectedUrl] = useState('')
  const [title, setTitle] = useState('')
  const [siteUrl, setSiteUrl] = useState('')
  const [folderId, setFolderId] = useState<string>('')
  const [autoFulltext, setAutoFulltext] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState('')
  const [opmlResult, setOpmlResult] = useState('')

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
      await api.createFeed({
        feed_url: feedUrl,
        title: title.trim() || undefined,
        site_url: siteUrl.trim() || undefined,
        folder_id: folderId ? Number(folderId) : null,
        auto_fulltext: autoFulltext,
        use_proxy: useProxy,
      })
      setRawUrl('')
      setCandidates([])
      setSelectedUrl('')
      setTitle('')
      onAdded()
      onClose()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setSubmitting(false)
    }
  }

  const handleOPMLUpload = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0]
    if (!file) return
    setError('')
    setSubmitting(true)
    try {
      const res = await api.importOPML(file)
      const restoredPart = res.restored_feeds && res.restored_feeds > 0 ? `、恢复已退订 ${res.restored_feeds} 个` : ''
      setOpmlResult(
        `导入完成：新增 ${res.imported_feeds} 个订阅源${restoredPart}、${res.created_folders} 个文件夹（跳过重复 ${res.skipped_feeds} 个），后台已开始并发抓取。`,
      )
      onAdded({ isOpml: true })
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4" onClick={onClose}>
      <div
        className="w-full max-w-lg rounded-2xl border border-stone-200 bg-white p-6 shadow-xl dark:border-zinc-800 dark:bg-zinc-900"
        onClick={(e) => e.stopPropagation()}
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
            onClick={onClose}
            className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 dark:hover:bg-zinc-800"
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

            <div className="flex flex-wrap gap-4 text-sm">
              <label className="flex cursor-pointer items-center gap-2">
                <input
                  type="checkbox"
                  checked={autoFulltext}
                  onChange={(e) => setAutoFulltext(e.target.checked)}
                />
                <span>抓取新文章时自动存网页全文</span>
              </label>
              <label className="flex cursor-pointer items-center gap-2">
                <input type="checkbox" checked={useProxy} onChange={(e) => setUseProxy(e.target.checked)} />
                <span>通过全局代理抓取</span>
              </label>
            </div>

            <div className="flex justify-end gap-2 pt-2">
              <button
                type="button"
                onClick={onClose}
                className="rounded-lg px-4 py-2 text-sm text-stone-600 hover:bg-stone-100 dark:text-zinc-300 dark:hover:bg-zinc-800"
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
            <label className="flex cursor-pointer flex-col items-center justify-center rounded-xl border-2 border-dashed border-stone-300 p-8 text-center hover:border-teal-500 dark:border-zinc-700">
              <Upload className="mb-2 h-8 w-8 text-teal-600" />
              <span className="text-sm font-medium">点击选择 OPML 文件上传</span>
              <input type="file" accept=".opml,.xml" onChange={handleOPMLUpload} className="hidden" />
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
