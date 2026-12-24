import {
  Activity,
  AlertTriangle,
  Archive,
  ArchiveRestore,
  CheckCircle2,
  Clock,
  Loader2,
  RefreshCw,
  Rss,
  Search,
  Trash2,
  TrendingDown,
  X,
} from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../api/client'
import type { FeedHealthItem, FeedHealthReport } from '../types'
import { clientLog } from '../utils/logger'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'
import { formatRelativeTime, isIMEComposing, proxyImageURL } from '../utils/viewConfig'

interface Props {
  open: boolean
  onClose: () => void
  onSelectFeed: (feedId: number) => void
  onRequestUnsubscribe: (feedId: number) => void
  onFeedsChanged: () => void
  showFeedIcons?: boolean
}

type FilterTab = 'issues' | 'error' | 'stale' | 'low_signal' | 'all'

const WINDOW_OPTIONS = [30, 90, 180] as const

function formatPercent(rate: number): string {
  return `${Math.round(rate * 100)}%`
}

function hasIssue(item: FeedHealthItem): boolean {
  return item.status_flags.length > 0
}

export function FeedHealthModal({
  open,
  onClose,
  onSelectFeed,
  onRequestUnsubscribe,
  onFeedsChanged,
  showFeedIcons = true,
}: Props) {
  const cardRef = useRef<HTMLDivElement | null>(null)
  useModalFocusTrap(cardRef, open)

  const [windowDays, setWindowDays] = useState<number>(90)
  const [includeArchived, setIncludeArchived] = useState(false)
  const [filterTab, setFilterTab] = useState<FilterTab>('issues')
  const [search, setSearch] = useState('')
  const [report, setReport] = useState<FeedHealthReport | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [busyKey, setBusyKey] = useState<string | null>(null)

  const loadSeqRef = useRef(0)
  const initialTabPickedRef = useRef(false)

  const loadReport = useCallback(
    async (opts?: { silent?: boolean }) => {
      const seq = ++loadSeqRef.current
      if (!opts?.silent) setLoading(true)
      setError('')
      try {
        const res = await api.getFeedHealth({
          window_days: windowDays,
          include_archived: includeArchived,
        })
        if (seq !== loadSeqRef.current) return
        setReport(res)
        if (!initialTabPickedRef.current) {
          initialTabPickedRef.current = true
          const anyIssue = res.items.some(hasIssue)
          setFilterTab(anyIssue ? 'issues' : 'all')
        }
      } catch (err) {
        if (seq !== loadSeqRef.current) return
        const msg = (err as Error)?.message || '加载订阅源健康度报告失败'
        clientLog.warn('feed-health', `load report failed: ${msg}`)
        setError(msg)
      } finally {
        if (seq === loadSeqRef.current) {
          setLoading(false)
        }
      }
    },
    [windowDays, includeArchived],
  )

  useEffect(() => {
    if (!open) {
      loadSeqRef.current += 1
      initialTabPickedRef.current = false
      setNotice('')
      setError('')
      return
    }
    void loadReport()
  }, [open, loadReport])

  useEffect(() => {
    if (!open) return
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !isIMEComposing(e) && !busyKey) {
        e.preventDefault()
        onClose()
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [open, busyKey, onClose])

  const counts = useMemo(() => {
    const items = report?.items ?? []
    let issues = 0
    let errorCount = 0
    let staleCount = 0
    let lowSignalCount = 0
    for (const item of items) {
      if (item.status_flags.length > 0) issues++
      if (item.status_flags.includes('error')) errorCount++
      if (item.status_flags.includes('stale')) staleCount++
      if (item.status_flags.includes('low_signal')) lowSignalCount++
    }
    return {
      issues,
      error: errorCount,
      stale: staleCount,
      low_signal: lowSignalCount,
      all: items.length,
    }
  }, [report])

  const filteredItems = useMemo(() => {
    const items = report?.items ?? []
    const q = search.trim().toLowerCase()
    return items.filter((item) => {
      if (filterTab === 'issues' && item.status_flags.length === 0) return false
      if (filterTab === 'error' && !item.status_flags.includes('error')) return false
      if (filterTab === 'stale' && !item.status_flags.includes('stale')) return false
      if (filterTab === 'low_signal' && !item.status_flags.includes('low_signal')) return false
      if (q) {
        const hay = `${item.title} ${item.folder_name} ${item.feed_url}`.toLowerCase()
        if (!hay.includes(q)) return false
      }
      return true
    })
  }, [report, filterTab, search])

  const handleRetryFeed = async (item: FeedHealthItem) => {
    const key = `retry:${item.feed_id}`
    setBusyKey(key)
    setError('')
    setNotice('')
    try {
      const res = await api.refreshFeed(item.feed_id)
      setNotice(
        res.feed.error_count > 0
          ? `「${item.title}」抓取仍失败：${res.feed.last_error || '请检查源地址或代理'}`
          : `「${item.title}」抓取成功，新增 ${res.inserted} 篇文章`,
      )
      onFeedsChanged()
      await loadReport({ silent: true })
    } catch (err) {
      const msg = (err as Error)?.message || `重试抓取「${item.title}」失败`
      clientLog.warn('feed-health', `retry feed ${item.feed_id} failed: ${msg}`)
      setError(msg)
      // Server persists error_count/last_error even on HTTP 502 responses, so refresh report and sidebar state.
      onFeedsChanged()
      await loadReport({ silent: true })
    } finally {
      setBusyKey(null)
    }
  }

  const handleToggleArchive = async (item: FeedHealthItem) => {
    const key = `archive:${item.feed_id}`
    setBusyKey(key)
    setError('')
    setNotice('')
    const nextArchived = !item.is_archived
    try {
      await api.updateFeed(item.feed_id, { is_archived: nextArchived })
      setNotice(nextArchived ? `已将「${item.title}」移入低噪区` : `已将「${item.title}」移出低噪区`)
      onFeedsChanged()
      await loadReport({ silent: true })
    } catch (err) {
      setError((err as Error)?.message || `更新「${item.title}」低噪状态失败`)
    } finally {
      setBusyKey(null)
    }
  }

  if (!open) return null

  const tabs: Array<{ id: FilterTab; label: string; count: number }> = [
    { id: 'issues', label: '全部异常', count: counts.issues },
    { id: 'error', label: '抓取失败', count: counts.error },
    { id: 'stale', label: '长期停更', count: counts.stale },
    { id: 'low_signal', label: '低信噪比', count: counts.low_signal },
    { id: 'all', label: '全部订阅源', count: counts.all },
  ]

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="订阅源健康度体检"
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !busyKey) onClose()
      }}
    >
      <div
        ref={cardRef}
        className="flex max-h-[88vh] w-full max-w-3xl flex-col overflow-hidden rounded-2xl border border-stone-200 bg-white shadow-2xl dark:border-zinc-800 dark:bg-zinc-900"
      >
        {/* Header */}
        <div className="flex items-start justify-between gap-3 border-b border-stone-200 px-5 py-4 dark:border-zinc-800">
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <Activity className="h-4 w-4 shrink-0 text-teal-600 dark:text-teal-400" />
              <h2 className="text-base font-semibold text-stone-900 dark:text-zinc-100">订阅源健康度体检</h2>
            </div>
            <p className="mt-0.5 text-xs text-stone-500 dark:text-zinc-400">
              {report
                ? `共检查 ${report.summary.total_feeds} 个订阅源 · 健康 ${report.summary.healthy_count} · 抓取失败 ${report.summary.error_count} · 长期停更 ${report.summary.stale_count} · 低信噪比 ${report.summary.low_signal_count}`
                : '排查抓取报错、长期停更与低信噪比订阅源'}
            </p>
          </div>
          <button
            type="button"
            disabled={Boolean(busyKey)}
            onClick={onClose}
            aria-label="关闭"
            className="rounded-lg p-1 text-stone-500 hover:bg-stone-100 disabled:opacity-50 dark:hover:bg-zinc-800"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        {/* Controls */}
        <div className="space-y-3 border-b border-stone-200/80 bg-stone-50/60 px-5 py-3 dark:border-zinc-800 dark:bg-zinc-950/40">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <label className="flex items-center gap-1.5 text-xs text-stone-600 dark:text-zinc-400">
                <span>统计窗口</span>
                <select
                  value={windowDays}
                  disabled={Boolean(busyKey)}
                  onChange={(e) => setWindowDays(Number(e.target.value))}
                  className="rounded-lg border border-stone-200 bg-white px-2 py-1 text-xs text-stone-800 focus:border-teal-500 focus:outline-none disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200"
                >
                  {WINDOW_OPTIONS.map((days) => (
                    <option key={days} value={days}>
                      近 {days} 天
                    </option>
                  ))}
                </select>
              </label>
              <label className="flex cursor-pointer items-center gap-1.5 text-xs text-stone-600 dark:text-zinc-400">
                <input
                  type="checkbox"
                  checked={includeArchived}
                  disabled={Boolean(busyKey)}
                  onChange={(e) => setIncludeArchived(e.target.checked)}
                />
                <span>包含低噪订阅源</span>
              </label>
            </div>
            <div className="flex items-center gap-2">
              <div className="relative">
                <Search className="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-stone-400" />
                <input
                  type="text"
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  placeholder="筛选名称 / 文件夹 / URL"
                  className="w-44 rounded-lg border border-stone-200 bg-white py-1 pl-7 pr-2 text-xs text-stone-800 placeholder:text-stone-400 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200"
                />
              </div>
              <button
                type="button"
                disabled={loading || Boolean(busyKey)}
                onClick={() => void loadReport()}
                className="inline-flex items-center gap-1 rounded-lg border border-stone-200 bg-white px-2.5 py-1 text-xs text-stone-700 hover:bg-stone-100 disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:bg-zinc-800"
              >
                <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} />
                刷新
              </button>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            {tabs.map((tab) => {
              const active = filterTab === tab.id
              return (
                <button
                  key={tab.id}
                  type="button"
                  onClick={() => setFilterTab(tab.id)}
                  className={`inline-flex items-center gap-1.5 rounded-full px-3 py-1 text-xs font-medium transition-colors ${
                    active
                      ? 'bg-teal-600 text-white dark:bg-teal-500 dark:text-zinc-950'
                      : 'bg-white text-stone-600 ring-1 ring-stone-200 hover:bg-stone-100 dark:bg-zinc-900 dark:text-zinc-300 dark:ring-zinc-700 dark:hover:bg-zinc-800'
                  }`}
                >
                  <span>{tab.label}</span>
                  <span
                    className={`rounded-full px-1.5 py-0.5 text-[10px] leading-none ${
                      active
                        ? 'bg-white/20 text-white dark:bg-zinc-950/20 dark:text-zinc-950'
                        : 'bg-stone-100 text-stone-500 dark:bg-zinc-800 dark:text-zinc-400'
                    }`}
                  >
                    {tab.count}
                  </span>
                </button>
              )
            })}
          </div>
        </div>

        {/* Pinned status banners stay visible when scrolling long feed lists */}
        {(error || notice) && (
          <div className="space-y-2 border-b border-stone-200/70 px-5 py-2.5 dark:border-zinc-800">
            {error && (
              <div className="rounded-xl border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700 dark:border-red-900/60 dark:bg-red-950/40 dark:text-red-300">
                {error}
              </div>
            )}
            {notice && (
              <div className="rounded-xl border border-teal-200 bg-teal-50/80 px-3 py-2 text-xs text-teal-800 dark:border-teal-900/60 dark:bg-teal-950/40 dark:text-teal-200">
                {notice}
              </div>
            )}
          </div>
        )}

        {/* Body */}
        <div className="flex-1 space-y-3 overflow-y-auto px-5 py-4">
          {loading && !report ? (
            <div className="flex items-center justify-center gap-2 py-16 text-xs text-stone-500 dark:text-zinc-400">
              <Loader2 className="h-4 w-4 animate-spin" />
              正在分析订阅源健康状态…
            </div>
          ) : filteredItems.length === 0 ? (
            <div className="flex flex-col items-center justify-center py-14 text-center">
              <CheckCircle2 className="h-9 w-9 text-teal-500/80" />
              <p className="mt-2.5 text-sm font-medium text-stone-800 dark:text-zinc-200">
                {search.trim()
                  ? '没有匹配的订阅源'
                  : filterTab === 'issues'
                    ? '当前所有订阅源均运行健康'
                    : '该分类下暂无订阅源'}
              </p>
              <p className="mt-1 text-xs text-stone-500 dark:text-zinc-400">
                {filterTab === 'issues' && !search.trim()
                  ? '可以切换到「全部订阅源」查看各源的发文与阅读统计。'
                  : '可尝试调整统计窗口或筛选条件。'}
              </p>
            </div>
          ) : (
            <div className="space-y-2.5">
              {filteredItems.map((item) => {
                const retryBusy = busyKey === `retry:${item.feed_id}`
                const archiveBusy = busyKey === `archive:${item.feed_id}`
                const rowBusy = Boolean(busyKey)
                const latestLabel = item.latest_entry_at
                  ? formatRelativeTime(item.latest_entry_at)
                  : '尚无文章'
                return (
                  <div
                    key={item.feed_id}
                    className="rounded-xl border border-stone-200 bg-white p-3.5 transition-colors hover:border-stone-300 dark:border-zinc-800 dark:bg-zinc-900/70 dark:hover:border-zinc-700"
                  >
                    <div className="flex flex-wrap items-start justify-between gap-2">
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <button
                            type="button"
                            onClick={() => {
                              onClose()
                              onSelectFeed(item.feed_id)
                            }}
                            className="inline-flex min-w-0 max-w-full items-center gap-1.5 text-left text-sm font-medium text-stone-900 hover:text-teal-700 hover:underline dark:text-zinc-100 dark:hover:text-teal-400"
                          >
                            {showFeedIcons && item.icon_url ? (
                              <img
                                src={proxyImageURL(item.icon_url, item.site_url || item.feed_url)}
                                alt=""
                                className="h-4 w-4 shrink-0 rounded object-cover"
                              />
                            ) : (
                              <Rss className="h-3.5 w-3.5 shrink-0 text-stone-400" />
                            )}
                            <span className="truncate">{item.title}</span>
                          </button>
                          {item.folder_name && (
                            <span className="rounded bg-stone-100 px-1.5 py-0.5 text-[10px] text-stone-600 dark:bg-zinc-800 dark:text-zinc-400">
                              {item.folder_name}
                            </span>
                          )}
                          {item.is_archived && (
                            <span className="rounded-full bg-stone-200/80 px-2 py-0.5 text-[10px] font-medium text-stone-700 dark:bg-zinc-700 dark:text-zinc-300">
                              低噪源
                            </span>
                          )}
                          {item.status_flags.includes('error') && (
                            <span className="inline-flex items-center gap-1 rounded-full bg-red-100 px-2 py-0.5 text-[10px] font-medium text-red-700 dark:bg-red-950/60 dark:text-red-300">
                              <AlertTriangle className="h-3 w-3" />
                              报错 {item.error_count} 次
                            </span>
                          )}
                          {item.status_flags.includes('stale') && (
                            <span className="inline-flex items-center gap-1 rounded-full bg-amber-100 px-2 py-0.5 text-[10px] font-medium text-amber-800 dark:bg-amber-950/60 dark:text-amber-300">
                              <Clock className="h-3 w-3" />
                              {item.days_since_latest != null ? `停更 ${item.days_since_latest} 天` : '长期无内容'}
                            </span>
                          )}
                          {item.status_flags.includes('low_signal') && (
                            <span className="inline-flex items-center gap-1 rounded-full bg-sky-100 px-2 py-0.5 text-[10px] font-medium text-sky-800 dark:bg-sky-950/60 dark:text-sky-300">
                              <TrendingDown className="h-3 w-3" />
                              低信噪比
                            </span>
                          )}
                          {item.status_flags.length === 0 && !item.is_archived && (
                            <span className="rounded-full bg-teal-50 px-2 py-0.5 text-[10px] font-medium text-teal-700 dark:bg-teal-950/50 dark:text-teal-300">
                              健康
                            </span>
                          )}
                        </div>

                        {item.last_error && (
                          <p className="mt-1.5 line-clamp-2 rounded-lg bg-red-50/70 px-2 py-1 text-[11px] text-red-700 dark:bg-red-950/30 dark:text-red-300">
                            {item.last_error}
                          </p>
                        )}

                        <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-stone-500 dark:text-zinc-400">
                          <span>
                            近 {report?.window_days ?? windowDays} 天发文 {item.window_entries} 篇
                          </span>
                          <span>已读率 {formatPercent(item.read_rate)}</span>
                          {item.tracked_entries > 0 && item.open_rate != null && (
                            <span>
                              打开率 {formatPercent(item.open_rate)}（{item.tracked_opened_entries}/{item.tracked_entries}）
                            </span>
                          )}
                          {item.protected_entries > 0 && (
                            <span>收藏/批注 {item.protected_entries} 篇</span>
                          )}
                          <span>最新文章：{latestLabel}</span>
                        </div>
                      </div>

                      <div className="flex shrink-0 items-center gap-1.5">
                        <button
                          type="button"
                          disabled={rowBusy}
                          onClick={() => void handleRetryFeed(item)}
                          className="inline-flex items-center gap-1 rounded-lg border border-stone-200 bg-white px-2.5 py-1 text-[11px] font-medium text-stone-700 hover:bg-stone-100 disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:bg-zinc-800"
                        >
                          {retryBusy ? (
                            <Loader2 className="h-3 w-3 animate-spin" />
                          ) : (
                            <RefreshCw className="h-3 w-3" />
                          )}
                          重试
                        </button>
                        <button
                          type="button"
                          disabled={rowBusy}
                          onClick={() => void handleToggleArchive(item)}
                          className="inline-flex items-center gap-1 rounded-lg border border-stone-200 bg-white px-2.5 py-1 text-[11px] font-medium text-stone-700 hover:bg-stone-100 disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:bg-zinc-800"
                        >
                          {archiveBusy ? (
                            <Loader2 className="h-3 w-3 animate-spin" />
                          ) : item.is_archived ? (
                            <ArchiveRestore className="h-3 w-3" />
                          ) : (
                            <Archive className="h-3 w-3" />
                          )}
                          {item.is_archived ? '移出低噪区' : '移入低噪区'}
                        </button>
                        <button
                          type="button"
                          disabled={rowBusy}
                          onClick={() => {
                            onClose()
                            onRequestUnsubscribe(item.feed_id)
                          }}
                          className="inline-flex items-center gap-1 rounded-lg border border-red-200 bg-white px-2.5 py-1 text-[11px] font-medium text-red-600 hover:bg-red-50 disabled:opacity-50 dark:border-red-900/60 dark:bg-zinc-900 dark:text-red-400 dark:hover:bg-red-950/40"
                        >
                          <Trash2 className="h-3 w-3" />
                          退订
                        </button>
                      </div>
                    </div>
                  </div>
                )
              })}
            </div>
          )}
        </div>

        {/* Footer */}
        <div className="flex items-center justify-between gap-2 border-t border-stone-200 bg-stone-50/60 px-5 py-2.5 text-[11px] text-stone-500 dark:border-zinc-800 dark:bg-zinc-950/40 dark:text-zinc-400">
          <span>
            低信噪比判定：近 {report?.window_days ?? windowDays} 天发文 ≥ 10 篇、无收藏/批注/双链且已读率 &lt; 10%（或打开率 &lt; 5%）。
          </span>
          <span className="shrink-0">
            停更阈值：{report?.stale_days ?? 180} 天
          </span>
        </div>
      </div>
    </div>
  )
}
