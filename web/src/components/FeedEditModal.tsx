import { Filter, Trash2, X } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from '../api/client'
import type { Feed, FeedDefaultView, FeedMarginNotesMode, Folder, ReadMode } from '../types'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'
import { READ_MODE_LABELS } from '../utils/viewConfig'

interface Props {
  feed: Feed | null
  folders: Folder[]
  globalDefaultReadMode?: ReadMode
  onClose: () => void
  onUpdated: (updatedFeed?: Feed) => void
  onRequestUnsubscribe: (feed: Feed) => void
  onOpenArchiveRules?: (feed: Feed) => void
}

export function FeedEditModal({ feed, folders, globalDefaultReadMode = 'feed', onClose, onUpdated, onRequestUnsubscribe, onOpenArchiveRules }: Props) {
  const cardRef = useRef<HTMLDivElement | null>(null)
  useModalFocusTrap(cardRef, Boolean(feed))
  const [title, setTitle] = useState('')
  const [folderId, setFolderId] = useState('')
  const [defaultView, setDefaultView] = useState<FeedDefaultView>('global')
  const [marginNotesMode, setMarginNotesMode] = useState<FeedMarginNotesMode>('global')
  const [isPinned, setIsPinned] = useState(false)
  const [isArchived, setIsArchived] = useState(false)
  const [autoFulltext, setAutoFulltext] = useState(false)
  const [useProxy, setUseProxy] = useState(false)
  const [interval, setInterval] = useState(30)
  const [scraperSelector, setScraperSelector] = useState('')
  const [userAgent, setUserAgent] = useState('')
  const [requestCookie, setRequestCookie] = useState('')
  const [clearCookie, setClearCookie] = useState(false)
  const [showAdvanced, setShowAdvanced] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [backfilling, setBackfilling] = useState(false)
  const [backfillMsg, setBackfillMsg] = useState('')
  const [confirmDiscard, setConfirmDiscard] = useState(false)

  useEffect(() => {
    if (feed) {
      setTitle(feed.title)
      setFolderId(feed.folder_id ? String(feed.folder_id) : '')
      setDefaultView(feed.default_view || 'global')
      setMarginNotesMode(feed.margin_notes_mode || 'global')
      setIsPinned(Boolean(feed.is_pinned))
      setIsArchived(Boolean(feed.is_archived))
      setAutoFulltext(feed.auto_fulltext)
      setUseProxy(feed.use_proxy)
      setInterval(feed.refresh_interval_min || 30)
      setScraperSelector(feed.scraper_selector || '')
      setUserAgent(feed.user_agent || '')
      setRequestCookie('')
      setClearCookie(false)
      setShowAdvanced(Boolean(feed.scraper_selector || feed.user_agent || feed.has_cookie))
      setError('')
      setBackfillMsg('')
      setConfirmDiscard(false)
    }
  }, [feed])

  const isDirty = Boolean(
    feed &&
      (title !== feed.title ||
        folderId !== (feed.folder_id ? String(feed.folder_id) : '') ||
        defaultView !== (feed.default_view || 'global') ||
        marginNotesMode !== (feed.margin_notes_mode || 'global') ||
        isPinned !== Boolean(feed.is_pinned) ||
        isArchived !== Boolean(feed.is_archived) ||
        autoFulltext !== feed.auto_fulltext ||
        useProxy !== feed.use_proxy ||
        interval !== (feed.refresh_interval_min || 30) ||
        scraperSelector !== (feed.scraper_selector || '') ||
        userAgent !== (feed.user_agent || '') ||
        requestCookie.trim() !== '' ||
        clearCookie),
  )

  const requestClose = useCallback(() => {
    if (saving) return
    if (isDirty && !confirmDiscard) {
      setConfirmDiscard(true)
      return
    }
    setConfirmDiscard(false)
    onClose()
  }, [saving, isDirty, confirmDiscard, onClose])

  useEffect(() => {
    if (!feed) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing && !saving) {
        e.stopPropagation()
        e.stopImmediatePropagation()
        if (confirmDiscard) {
          setConfirmDiscard(false)
        } else {
          requestClose()
        }
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [feed, saving, confirmDiscard, requestClose])

  if (!feed) return null

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setError('')
    try {
      const updated = await api.updateFeed(feed.id, {
        title: title.trim() || feed.title,
        folder_id: folderId ? Number(folderId) : null,
        clear_folder: !folderId,
        default_view: defaultView,
        margin_notes_mode: marginNotesMode,
        is_pinned: isPinned && !isArchived,
        is_archived: isArchived,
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
      onUpdated(updated)
      onClose()
    } catch (err) {
      setError((err as Error).message || '保存订阅设置失败')
    } finally {
      setSaving(false)
    }
  }

  const handleUnsubscribeClick = () => {
    onClose()
    onRequestUnsubscribe(feed)
  }

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="编辑订阅源"
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !saving) requestClose()
      }}
    >
      <div
        ref={cardRef}
        className="max-h-[90vh] w-full max-w-md overflow-y-auto rounded-2xl border border-stone-200 bg-white p-6 shadow-xl dark:border-zinc-800 dark:bg-zinc-900"
      >
        <div className="mb-4 flex items-center justify-between">
          <h2 className="text-base font-semibold">编辑订阅源</h2>
          <button
            type="button"
            disabled={saving}
            onClick={requestClose}
            aria-label="关闭"
            className="rounded-lg p-1 text-stone-500 hover:bg-stone-100 disabled:opacity-50 dark:hover:bg-zinc-800"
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
                className="w-full rounded-lg border border-stone-300 px-3 py-2 outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-800"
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
                className="w-full rounded-lg border border-stone-300 px-3 py-2 outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-800"
              />
            </div>
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="mb-1 block text-xs text-stone-500">默认阅读模式</label>
              <select
                value={defaultView}
                onChange={(e) => setDefaultView(e.target.value as FeedDefaultView)}
                className="w-full rounded-lg border border-stone-300 px-3 py-2 outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-800"
              >
                <option value="global">跟随全局（当前：{READ_MODE_LABELS[globalDefaultReadMode]}）</option>
                <option value="feed">RSS 原文</option>
                <option value="fulltext">提取全文（打开时自动加载）</option>
                <option value="embed">内嵌网页</option>
              </select>
            </div>
            <div>
              <label className="mb-1 block text-xs text-stone-500">文章边注</label>
              <select
                value={marginNotesMode}
                onChange={(e) => setMarginNotesMode(e.target.value as FeedMarginNotesMode)}
                className="w-full rounded-lg border border-stone-300 px-3 py-2 outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-800"
              >
                <option value="global">跟随全局</option>
                <option value="on">始终开启</option>
                <option value="off">始终关闭</option>
              </select>
            </div>
          </div>

          <label className="flex cursor-pointer items-center gap-2 pt-1">
            <input
              type="checkbox"
              checked={isPinned}
              onChange={(e) => {
                const checked = e.target.checked
                setIsPinned(checked)
                if (checked) setIsArchived(false)
              }}
            />
            <span>特别关注（置顶到顶部专区）</span>
          </label>
          <label className="flex cursor-pointer items-center gap-2">
            <input
              type="checkbox"
              checked={isArchived}
              onChange={(e) => {
                const checked = e.target.checked
                setIsArchived(checked)
                if (checked) setIsPinned(false)
              }}
            />
            <span>归档此订阅源（继续收新，但不计入全部与未读）</span>
          </label>
          <label className="flex cursor-pointer items-center gap-2">
            <input type="checkbox" checked={autoFulltext} onChange={(e) => setAutoFulltext(e.target.checked)} />
            <span>抓取新文章时后台预存网页全文（离线归档推荐）</span>
          </label>
          <div className="flex flex-wrap items-center gap-2 pl-5 text-xs">
            <button
              type="button"
              disabled={saving || backfilling}
              onClick={async () => {
                setBackfilling(true)
                setBackfillMsg('')
                setError('')
                try {
                  const res = await api.backfillFeedFulltext(feed.id, 30)
                  if (res.already_running) {
                    setBackfillMsg('该订阅源已有全文补抓任务在后台运行')
                  } else if (res.queued > 0) {
                    setBackfillMsg(`已将最近 ${res.queued} 篇未读加入后台补抓队列`)
                  } else {
                    setBackfillMsg('当前未读文章均已有全文，无需补抓')
                  }
                } catch (err) {
                  setError((err as Error).message || '发起全文补抓失败')
                } finally {
                  setBackfilling(false)
                }
              }}
              className="rounded-lg border border-stone-300 px-2.5 py-1 font-medium text-stone-700 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
            >
              {backfilling ? '正在排队…' : '为最近 30 篇未读补抓全文'}
            </button>
            {backfillMsg && <span className="text-teal-700 dark:text-teal-300">{backfillMsg}</span>}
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
          <label className="flex cursor-pointer items-center gap-2">
            <input type="checkbox" checked={useProxy} onChange={(e) => setUseProxy(e.target.checked)} />
            <span>优先通过全局代理拉取此订阅源</span>
          </label>

          {onOpenArchiveRules && (
            <div className="flex items-center justify-between gap-2 rounded-xl border border-stone-200/80 bg-stone-50/70 px-3 py-2 text-xs dark:border-zinc-800 dark:bg-zinc-950/50">
              <div className="min-w-0">
                <div className="font-medium text-stone-700 dark:text-zinc-200">指定文章归档规则</div>
                <div className="text-[11px] text-stone-500 dark:text-zinc-400">
                  {(feed.archive_rules_count ?? 0) > 0
                    ? `已启用 ${feed.archive_rules_count} 条规则`
                    : '按关键词/正则/短文自动折叠低信息量文章'}
                  {(feed.archived_entry_count ?? 0) > 0 ? ` · 已归档 ${feed.archived_entry_count} 篇` : ''}
                </div>
              </div>
              <button
                type="button"
                disabled={saving}
                onClick={() => {
                  if (isDirty) {
                    setError('当前订阅设置尚未保存，请先点击右下角「保存」后再管理归档规则')
                    return
                  }
                  onClose()
                  onOpenArchiveRules(feed)
                }}
                className="inline-flex shrink-0 items-center gap-1 rounded-lg border border-stone-300 bg-white px-2.5 py-1 font-medium text-teal-700 hover:bg-teal-50 disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-900 dark:text-teal-300 dark:hover:bg-teal-950/40"
              >
                <Filter className="h-3.5 w-3.5" />
                管理规则…
              </button>
            </div>
          )}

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

          {confirmDiscard && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-900/60 dark:bg-amber-950/40 dark:text-amber-200">
              <span>有未保存的修改，确定放弃并关闭吗？</span>
              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  onClick={() => setConfirmDiscard(false)}
                  className="rounded-md border border-amber-300 bg-white px-2 py-1 font-medium text-amber-900 hover:bg-amber-100 dark:border-amber-800 dark:bg-zinc-900 dark:text-amber-200 dark:hover:bg-amber-950/60"
                >
                  继续编辑
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setConfirmDiscard(false)
                    onClose()
                  }}
                  className="rounded-md bg-red-600 px-2 py-1 font-medium text-white hover:bg-red-700"
                >
                  放弃更改
                </button>
              </div>
            </div>
          )}

          <div className="flex items-center justify-between pt-3">
            <button
              type="button"
              disabled={saving}
              onClick={handleUnsubscribeClick}
              className="inline-flex items-center gap-1 rounded-lg px-3 py-2 text-xs font-medium text-red-600 hover:bg-red-50 disabled:opacity-50 dark:text-red-400 dark:hover:bg-red-950/40"
            >
              <Trash2 className="h-4 w-4" />
              退订订阅…
            </button>
            <div className="flex gap-2">
              <button
                type="button"
                disabled={saving}
                onClick={requestClose}
                className="rounded-lg px-3 py-2 text-stone-600 hover:bg-stone-100 disabled:opacity-50 dark:text-zinc-300 dark:hover:bg-zinc-800"
              >
                取消
              </button>
              <button
                type="submit"
                disabled={saving}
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
