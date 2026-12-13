import { Trash2, X } from 'lucide-react'
import { useEffect, useState } from 'react'
import { api } from '../api/client'
import type { Feed, FeedDefaultView, Folder, ReadMode } from '../types'

interface Props {
  feed: Feed | null
  folders: Folder[]
  globalDefaultReadMode?: ReadMode
  onClose: () => void
  onUpdated: (deleted?: boolean) => void
}

const READ_MODE_LABELS: Record<ReadMode, string> = {
  feed: '订阅源文本',
  fulltext: '自动加载网页全文',
  embed: '内嵌源网页',
}

export function FeedEditModal({ feed, folders, globalDefaultReadMode = 'feed', onClose, onUpdated }: Props) {
  const [title, setTitle] = useState('')
  const [folderId, setFolderId] = useState('')
  const [defaultView, setDefaultView] = useState<FeedDefaultView>('global')
  const [isPinned, setIsPinned] = useState(false)
  const [autoFulltext, setAutoFulltext] = useState(false)
  const [useProxy, setUseProxy] = useState(false)
  const [interval, setInterval] = useState(30)
  const [scraperSelector, setScraperSelector] = useState('')
  const [userAgent, setUserAgent] = useState('')
  const [requestCookie, setRequestCookie] = useState('')
  const [clearCookie, setClearCookie] = useState(false)
  const [showAdvanced, setShowAdvanced] = useState(false)
  const [saving, setSaving] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    if (feed) {
      setTitle(feed.title)
      setFolderId(feed.folder_id ? String(feed.folder_id) : '')
      setDefaultView(feed.default_view || 'global')
      setIsPinned(Boolean(feed.is_pinned))
      setAutoFulltext(feed.auto_fulltext)
      setUseProxy(feed.use_proxy)
      setInterval(feed.refresh_interval_min || 30)
      setScraperSelector(feed.scraper_selector || '')
      setUserAgent(feed.user_agent || '')
      setRequestCookie('')
      setClearCookie(false)
      setShowAdvanced(Boolean(feed.scraper_selector || feed.user_agent || feed.has_cookie))
      setError('')
    }
  }, [feed])

  if (!feed) return null

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setError('')
    try {
      await api.updateFeed(feed.id, {
        title: title.trim() || feed.title,
        folder_id: folderId ? Number(folderId) : null,
        clear_folder: !folderId,
        default_view: defaultView,
        is_pinned: isPinned,
        auto_fulltext: autoFulltext,
        use_proxy: useProxy,
        refresh_interval_min: interval,
        scraper_selector: scraperSelector.trim(),
        user_agent: userAgent.trim(),
        ...(clearCookie
          ? { clear_cookie: true }
          : requestCookie.trim()
            ? { request_cookie: requestCookie.trim() }
            : {}),
      })
      onUpdated()
      onClose()
    } catch (err) {
      setError((err as Error).message || '保存订阅设置失败')
    } finally {
      setSaving(false)
    }
  }

  const handleDelete = async () => {
    if (
      !window.confirm(
        `确定取消订阅「${feed.title}」吗？\n\n未收藏的普通文章将被清理，但「稍后阅读」、带标签、已存全文或离线归档图片的文章会永久保留。`,
      )
    ) {
      return
    }
    setDeleting(true)
    setError('')
    try {
      await api.deleteFeed(feed.id)
      onUpdated(true)
      onClose()
    } catch (err) {
      setError((err as Error).message || '取消订阅失败')
    } finally {
      setDeleting(false)
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4" onClick={onClose}>
      <div
        className="max-h-[90vh] w-full max-w-md overflow-y-auto rounded-2xl border border-stone-200 bg-white p-6 shadow-xl dark:border-zinc-800 dark:bg-zinc-900"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="mb-4 flex items-center justify-between">
          <h2 className="text-base font-semibold">编辑订阅源</h2>
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg p-1 text-stone-500 hover:bg-stone-100 dark:hover:bg-zinc-800"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        <form onSubmit={handleSave} className="space-y-3.5 text-sm">
          <div>
            <label className="mb-1 block text-xs text-stone-500">订阅名称</label>
            <input
              type="text"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              className="w-full rounded-lg border border-stone-300 px-3 py-2 outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-800"
            />
          </div>
          <div>
            <label className="mb-1 block text-xs text-stone-500">Feed URL</label>
            <input
              type="text"
              readOnly
              value={feed.feed_url}
              className="w-full rounded-lg border border-stone-200 bg-stone-50 px-3 py-1.5 text-xs text-stone-500 dark:border-zinc-800 dark:bg-zinc-950"
            />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="mb-1 block text-xs text-stone-500">分类文件夹</label>
              <select
                value={folderId}
                onChange={(e) => setFolderId(e.target.value)}
                className="w-full rounded-lg border border-stone-300 px-3 py-2 outline-none dark:border-zinc-700 dark:bg-zinc-800"
              >
                <option value="">未分类</option>
                {folders.map((f) => (
                  <option key={f.id} value={f.id}>
                    {f.name}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label className="mb-1 block text-xs text-stone-500">刷新间隔（分钟）</label>
              <input
                type="number"
                min={5}
                max={1440}
                value={interval}
                onChange={(e) => setInterval(Number(e.target.value))}
                className="w-full rounded-lg border border-stone-300 px-3 py-2 outline-none dark:border-zinc-700 dark:bg-zinc-800"
              />
            </div>
          </div>

          <div>
            <label className="mb-1 block text-xs text-stone-500">缺省视图（阅读模式）</label>
            <select
              value={defaultView}
              onChange={(e) => setDefaultView(e.target.value as FeedDefaultView)}
              className="w-full rounded-lg border border-stone-300 px-3 py-2 outline-none dark:border-zinc-700 dark:bg-zinc-800"
            >
              <option value="global">使用全局设置（当前：{READ_MODE_LABELS[globalDefaultReadMode]}）</option>
              <option value="feed">订阅源文本</option>
              <option value="fulltext">网页全文（打开时自动加载）</option>
              <option value="embed">内嵌网页</option>
            </select>
          </div>

          <label className="flex cursor-pointer items-center gap-2 pt-1">
            <input type="checkbox" checked={isPinned} onChange={(e) => setIsPinned(e.target.checked)} />
            <span>置顶此订阅源</span>
          </label>
          <label className="flex cursor-pointer items-center gap-2">
            <input type="checkbox" checked={autoFulltext} onChange={(e) => setAutoFulltext(e.target.checked)} />
            <span>抓取新文章时后台预存网页全文（离线归档推荐）</span>
          </label>
          <label className="flex cursor-pointer items-center gap-2">
            <input type="checkbox" checked={useProxy} onChange={(e) => setUseProxy(e.target.checked)} />
            <span>优先通过全局代理拉取此订阅源</span>
          </label>

          <div className="border-t border-stone-100 pt-2 dark:border-zinc-800">
            <button
              type="button"
              onClick={() => setShowAdvanced((v) => !v)}
              className="text-xs font-medium text-teal-700 hover:underline dark:text-teal-400"
            >
              {showAdvanced ? '▾ 收起高级抓取规则（CSS 选择器 / UA / Cookie）' : '▸ 展开高级抓取规则（CSS 选择器 / UA / Cookie）'}
            </button>
            {showAdvanced && (
              <div className="mt-2.5 space-y-2.5 rounded-xl bg-stone-50 p-3 text-xs dark:bg-zinc-950/60">
                <div>
                  <label className="mb-1 block text-stone-500">正文 CSS 选择器（优先于自动提取）</label>
                  <input
                    type="text"
                    value={scraperSelector}
                    onChange={(e) => setScraperSelector(e.target.value)}
                    placeholder="如 article.post-content, #article-body"
                    className="w-full rounded-lg border border-stone-300 bg-white px-2.5 py-1.5 font-mono text-xs outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-900"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-stone-500">自定义 User-Agent</label>
                  <input
                    type="text"
                    value={userAgent}
                    onChange={(e) => setUserAgent(e.target.value)}
                    placeholder="留空使用默认 User-Agent"
                    className="w-full rounded-lg border border-stone-300 bg-white px-2.5 py-1.5 text-xs outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-900"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-stone-500">
                    自定义 Cookie（仅发送给源站点，绝不明文导出）
                  </label>
                  <input
                    type="password"
                    value={requestCookie}
                    disabled={clearCookie}
                    onChange={(e) => setRequestCookie(e.target.value)}
                    placeholder={feed.has_cookie ? '已配置 Cookie（留空保持不变）' : 'name=value; token=xxx'}
                    className="w-full rounded-lg border border-stone-300 bg-white px-2.5 py-1.5 text-xs outline-none focus:border-teal-500 disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-900"
                  />
                  {feed.has_cookie && (
                    <label className="mt-1.5 flex cursor-pointer items-center gap-1.5 text-stone-500">
                      <input
                        type="checkbox"
                        checked={clearCookie}
                        onChange={(e) => setClearCookie(e.target.checked)}
                      />
                      <span>清除已保存的 Cookie</span>
                    </label>
                  )}
                </div>
              </div>
            )}
          </div>

          {feed.last_error && (
            <div className="rounded-lg bg-amber-50 p-2.5 text-xs text-amber-800 dark:bg-amber-950/40 dark:text-amber-300">
              <div>最近抓取错误：{feed.last_error}</div>
              {feed.error_count > 0 && feed.next_fetch_at && (
                <div className="mt-1 text-[11px] opacity-90">
                  已连续失败 {feed.error_count} 次 · 退避至 {new Date(feed.next_fetch_at).toLocaleString('zh-CN')} 自动重试（手动刷新或保存可立即重试）
                </div>
              )}
            </div>
          )}

          {error && (
            <div className="rounded-lg bg-red-50 p-2.5 text-xs text-red-700 dark:bg-red-950/40 dark:text-red-300">
              {error}
            </div>
          )}

          <div className="flex items-center justify-between pt-3">
            <button
              type="button"
              disabled={saving || deleting}
              onClick={handleDelete}
              className="inline-flex items-center gap-1 rounded-lg px-3 py-2 text-xs font-medium text-red-600 hover:bg-red-50 disabled:opacity-50 dark:text-red-400 dark:hover:bg-red-950/40"
            >
              <Trash2 className="h-4 w-4" />
              {deleting ? '删除中...' : '删除订阅'}
            </button>
            <div className="flex gap-2">
              <button
                type="button"
                onClick={onClose}
                className="rounded-lg px-3 py-2 text-stone-600 hover:bg-stone-100 dark:text-zinc-300 dark:hover:bg-zinc-800"
              >
                取消
              </button>
              <button
                type="submit"
                disabled={saving || deleting}
                className="rounded-lg bg-teal-600 px-4 py-2 font-medium text-white hover:bg-teal-700 disabled:opacity-50"
              >
                {saving ? '保存中...' : '保存'}
              </button>
            </div>
          </div>
        </form>
      </div>
    </div>
  )
}
