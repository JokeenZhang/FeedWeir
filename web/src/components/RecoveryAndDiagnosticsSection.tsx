import {
  AlertCircle,
  Check,
  ChevronDown,
  ChevronUp,
  Copy,
  Download,
  FileArchive,
  Loader2,
  RefreshCw,
  Terminal,
  Trash2,
  WifiOff,
} from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from '../api/client'
import { downloadAuthenticatedFile, isDesktopApp, readDesktopLogs, saveTextFile } from '../platform/bridge'
import type {
  AdminLogsResponse,
  RecoveryFeedScope,
  RecoveryStatus,
  RecoveryWindow,
  ServerLogLevel,
} from '../types'
import { clearClientLogs, formatClientLogsText, formatRecentErrorsSummary, getClientLogs } from '../utils/logger'
import { formatBytes } from '../utils/viewConfig'

interface RecoveryCardProps {
  onFeedsChanged?: () => void
  onNotice: (kind: 'info' | 'error', message: string) => void
}

const PHASE_LABELS: Record<string, string> = {
  idle: '空闲',
  queued: '正在排队…',
  feeds: '第 1/3 步：正在重拉订阅源…',
  fulltext: '第 2/3 步：正在补抓缺失全文…',
  media: '第 3/3 步：正在补抓缺失图片…',
  done: '补拉完成',
  failed: '任务异常结束',
}

export function RecoveryAndDiagnosticsSection({
  isAdmin,
  onFeedsChanged,
  onNotice,
}: RecoveryCardProps & { isAdmin: boolean }) {
  // Unified recovery state
  const [windowVal, setWindowVal] = useState<RecoveryWindow>('24h')
  const [feedScope, setFeedScope] = useState<RecoveryFeedScope>('all')
  const [refreshFeeds, setRefreshFeeds] = useState(true)
  const [ignoreCache, setIgnoreCache] = useState(false)
  const [backfillMedia, setBackfillMedia] = useState(true)
  const [backfillFulltext, setBackfillFulltext] = useState(true)
  const [startingRecovery, setStartingRecovery] = useState(false)
  const [status, setStatus] = useState<RecoveryStatus | null>(null)
  const [showFailedFeeds, setShowFailedFeeds] = useState(false)
  const pollTimerRef = useRef<number | null>(null)
  const prevRunningRef = useRef(false)
  const onNoticeRef = useRef(onNotice)
  onNoticeRef.current = onNotice
  const onFeedsChangedRef = useRef(onFeedsChanged)
  onFeedsChangedRef.current = onFeedsChanged

  // Diagnostics & logging state
  const [clientLogCount, setClientLogCount] = useState(() => getClientLogs().length)
  const [copiedSummary, setCopiedSummary] = useState(false)
  const [exportingClient, setExportingClient] = useState(false)
  const [serverLogs, setServerLogs] = useState<AdminLogsResponse | null>(null)
  const [logsExpanded, setLogsExpanded] = useState(false)
  const [loadingServerLogs, setLoadingServerLogs] = useState(false)
  const [updatingLevel, setUpdatingLevel] = useState(false)
  const [revertMinutes, setRevertMinutes] = useState(0)

  const stopPolling = useCallback(() => {
    if (pollTimerRef.current !== null) {
      window.clearTimeout(pollTimerRef.current)
      pollTimerRef.current = null
    }
  }, [])

  const fetchRecoveryStatus = useCallback(async () => {
    try {
      const next = await api.getRecoveryStatus()
      setStatus(next)
      if (prevRunningRef.current && !next.running) {
        onFeedsChangedRef.current?.()
        if (next.phase === 'done') {
          onNoticeRef.current(
            'info',
            `统一补拉完成：刷新源 ${next.feeds_succeeded}/${next.feeds_total}（新增 ${next.new_entries} 篇），补抓全文 ${next.fulltext_succeeded} 篇，补回图片 ${next.media_images_downloaded} 张`,
          )
        } else if (next.last_error) {
          onNoticeRef.current('error', `统一补拉未完成：${next.last_error}`)
        }
      }
      prevRunningRef.current = next.running
      if (next.running) {
        stopPolling()
        pollTimerRef.current = window.setTimeout(() => void fetchRecoveryStatus(), 1200)
      }
    } catch {
      // ignore transient polling failure
    }
  }, [stopPolling])

  const loadServerLogs = useCallback(async () => {
    if (!isAdmin) return
    setLoadingServerLogs(true)
    try {
      const res = await api.getAdminLogs(200)
      setServerLogs(res)
    } catch (err) {
      onNoticeRef.current('error', err instanceof Error ? err.message : '加载服务端日志失败')
    } finally {
      setLoadingServerLogs(false)
    }
  }, [isAdmin])

  useEffect(() => {
    void fetchRecoveryStatus()
    if (isAdmin) {
      void loadServerLogs()
    }
    return () => stopPolling()
  }, [fetchRecoveryStatus, isAdmin, loadServerLogs, stopPolling])

  const handleStartRecovery = async () => {
    if (!refreshFeeds && !backfillMedia && !backfillFulltext) {
      onNotice('error', '请至少勾选一项补拉操作')
      return
    }
    setStartingRecovery(true)
    try {
      const res = await api.runRecovery({
        window: windowVal,
        feed_scope: feedScope,
        refresh_feeds: refreshFeeds,
        ignore_cache: ignoreCache,
        backfill_media: backfillMedia,
        backfill_fulltext: backfillFulltext,
      })
      setStatus(res.status)
      prevRunningRef.current = true
      stopPolling()
      pollTimerRef.current = window.setTimeout(() => void fetchRecoveryStatus(), 800)
      onNotice('info', res.already_running ? '已有补拉任务正在后台运行' : '已在后台启动统一补拉任务')
    } catch (err) {
      onNotice('error', err instanceof Error ? err.message : '启动补拉任务失败')
    } finally {
      setStartingRecovery(false)
    }
  }

  const handleExportClientLogs = async () => {
    setExportingClient(true)
    try {
      const desktopLogs = isDesktopApp() ? await readDesktopLogs(800) : ''
      const content = formatClientLogsText(desktopLogs)
      const ts = new Date().toISOString().replace(/[:.]/g, '-').slice(0, 19)
      const saved = await saveTextFile(`feedweir-client-logs-${ts}.log`, content)
      if (saved) {
        onNotice('info', '已导出客户端脱敏日志')
      }
      setClientLogCount(getClientLogs().length)
    } catch (err) {
      onNotice('error', err instanceof Error ? err.message : '导出客户端日志失败')
    } finally {
      setExportingClient(false)
    }
  }

  const handleCopySummary = async () => {
    const summary = formatRecentErrorsSummary(15)
    if (!summary) {
      onNotice('info', '当前会话暂无客户端错误或告警记录')
      return
    }
    try {
      await navigator.clipboard.writeText(summary)
      setCopiedSummary(true)
      window.setTimeout(() => setCopiedSummary(false), 1500)
      onNotice('info', '已复制近期错误摘要')
    } catch {
      onNotice('error', '复制失败，请手动导出日志文件')
    }
  }

  const handleClearClientLogs = () => {
    clearClientLogs()
    setClientLogCount(0)
    onNotice('info', '已清空当前会话前端日志缓冲')
  }

  const handleSetLogLevel = async (level: ServerLogLevel) => {
    setUpdatingLevel(true)
    try {
      const res = await api.setAdminLogLevel(level, level === 'debug' ? 30 : undefined)
      setRevertMinutes(res.revert_in_minutes)
      setServerLogs((cur) => (cur ? { ...cur, level: res.level } : cur))
      onNotice(
        'info',
        res.revert_in_minutes > 0
          ? `已切换至 ${res.level} 级别（${res.revert_in_minutes} 分钟后自动回退）`
          : `服务端日志级别已切换为 ${res.level}`,
      )
    } catch (err) {
      onNotice('error', err instanceof Error ? err.message : '切换日志级别失败')
    } finally {
      setUpdatingLevel(false)
    }
  }

  const [downloadingKey, setDownloadingKey] = useState('')
  const handleAdminDownload = async (
    e: React.MouseEvent<HTMLAnchorElement>,
    path: string,
    filename: string,
  ) => {
    if (!isDesktopApp()) return
    e.preventDefault()
    if (downloadingKey) return
    setDownloadingKey(filename)
    try {
      const saved = await downloadAuthenticatedFile(path, filename)
      if (saved) {
        onNotice('info', `已保存 ${filename}`)
      }
    } catch (err) {
      onNotice('error', err instanceof Error ? err.message : '下载失败')
    } finally {
      setDownloadingKey('')
    }
  }

  const isRunning = Boolean(status?.running)
  const hasHistory = Boolean(status && status.phase && status.phase !== 'idle')
  const totalLogBytes = (serverLogs?.files ?? []).reduce((sum, f) => sum + f.size_bytes, 0)

  return (
    <>
      {/* Unified Network Recovery Card */}
      <div className="space-y-4 rounded-2xl border border-stone-200 bg-white p-5 dark:border-zinc-800 dark:bg-zinc-900">
        <div>
          <h2 className="flex items-center gap-2 text-base font-semibold">
            <WifiOff className="h-4 w-4 text-teal-600" />
            网络恢复与统一补拉
          </h2>
          <p className="mt-0.5 text-xs text-stone-500 dark:text-zinc-400">
            家庭 Wi-Fi 波动、代理异常或 NAS 断网恢复后，可在这里一键重拉退避中的订阅源、补抓缺失全文与未本地化的文章配图（批量补图不会设为永久免清理）。
          </p>
        </div>

        <div className="grid gap-3 text-sm sm:grid-cols-2">
          <div>
            <label className="mb-1 block text-xs text-stone-500">补抓时间范围（全文与图片）</label>
            <select
              value={windowVal}
              onChange={(e) => setWindowVal(e.target.value as RecoveryWindow)}
              disabled={isRunning}
              className="w-full rounded-lg border border-stone-300 bg-white px-3 py-2 text-sm dark:border-zinc-700 dark:bg-zinc-800"
            >
              <option value="24h">最近 24 小时（推荐）</option>
              <option value="7d">最近 7 天</option>
              <option value="unread">全部未读文章</option>
            </select>
          </div>
          <div>
            <label className="mb-1 block text-xs text-stone-500">重拉订阅源范围</label>
            <select
              value={feedScope}
              onChange={(e) => setFeedScope(e.target.value as RecoveryFeedScope)}
              disabled={isRunning}
              className="w-full rounded-lg border border-stone-300 bg-white px-3 py-2 text-sm dark:border-zinc-700 dark:bg-zinc-800"
            >
              <option value="all">全部活跃订阅源（立即绕过退避）</option>
              <option value="failed">仅上次抓取失败的异常源</option>
            </select>
          </div>
        </div>

        <div className="grid gap-2 text-xs text-stone-700 sm:grid-cols-2 dark:text-zinc-300">
          <label className="flex cursor-pointer items-center gap-2">
            <input
              type="checkbox"
              checked={refreshFeeds}
              disabled={isRunning}
              onChange={(e) => setRefreshFeeds(e.target.checked)}
            />
            <span>重拉订阅源（清空失败退避）</span>
          </label>
          <label className="flex cursor-pointer items-center gap-2">
            <input
              type="checkbox"
              checked={ignoreCache}
              disabled={isRunning || !refreshFeeds}
              onChange={(e) => setIgnoreCache(e.target.checked)}
            />
            <span>忽略缓存强制抓取（跳过 ETag / 304）</span>
          </label>
          <label className="flex cursor-pointer items-center gap-2">
            <input
              type="checkbox"
              checked={backfillMedia}
              disabled={isRunning}
              onChange={(e) => setBackfillMedia(e.target.checked)}
            />
            <span>补抓缺失图片（保留原自动清理规则）</span>
          </label>
          <label className="flex cursor-pointer items-center gap-2">
            <input
              type="checkbox"
              checked={backfillFulltext}
              disabled={isRunning}
              onChange={(e) => setBackfillFulltext(e.target.checked)}
            />
            <span>补抓缺失全文（仅自动全文订阅源）</span>
          </label>
        </div>

        <div className="flex flex-wrap items-center gap-3">
          <button
            type="button"
            disabled={isRunning || startingRecovery}
            onClick={() => void handleStartRecovery()}
            className="inline-flex items-center gap-2 rounded-xl bg-teal-600 px-4 py-2 text-sm font-medium text-white hover:bg-teal-700 disabled:opacity-50"
          >
            {isRunning || startingRecovery ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : (
              <RefreshCw className="h-4 w-4" />
            )}
            {isRunning ? '正在后台补拉…' : '开始统一补拉'}
          </button>
          {hasHistory && status && (
            <span className="text-xs text-stone-500 dark:text-zinc-400">
              {PHASE_LABELS[status.phase] || status.phase}
            </span>
          )}
        </div>

        {hasHistory && status && (
          <div className="space-y-2 rounded-xl border border-stone-200 bg-stone-50/70 p-3.5 text-xs dark:border-zinc-800 dark:bg-zinc-950/60">
            <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-3">
              <div>
                订阅源：<span className="font-medium tabular-nums">{status.feeds_completed}/{status.feeds_total}</span>
                {status.new_entries > 0 && <span className="ml-1 text-teal-600 dark:text-teal-400">+{status.new_entries} 篇</span>}
                {status.feeds_failed > 0 && <span className="ml-1 text-amber-600 dark:text-amber-400">失败 {status.feeds_failed}</span>}
              </div>
              <div>
                全文补抓：<span className="font-medium tabular-nums">{status.fulltext_completed}/{status.fulltext_total}</span>
                <span className="ml-1 text-stone-500">成功 {status.fulltext_succeeded}</span>
              </div>
              <div>
                图片补抓：<span className="font-medium tabular-nums">{status.media_entries_completed}/{status.media_entries_total}</span> 篇
                <span className="ml-1 text-teal-600 dark:text-teal-400">已补 {status.media_images_downloaded} 张</span>
                {status.media_images_failed > 0 && <span className="ml-1 text-amber-600 dark:text-amber-400">失败 {status.media_images_failed}</span>}
              </div>
            </div>
            {status.last_error && (
              <div className="flex items-center gap-1.5 text-red-600 dark:text-red-400">
                <AlertCircle className="h-3.5 w-3.5 shrink-0" />
                <span className="break-words">{status.last_error}</span>
              </div>
            )}
            {status.failed_feeds && status.failed_feeds.length > 0 && (
              <div className="pt-1">
                <button
                  type="button"
                  onClick={() => setShowFailedFeeds((v) => !v)}
                  className="inline-flex items-center gap-1 font-medium text-amber-700 hover:underline dark:text-amber-400"
                >
                  {showFailedFeeds ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
                  查看失败订阅源明细（{status.failed_feeds.length}）
                </button>
                {showFailedFeeds && (
                  <ul className="mt-2 max-h-40 space-y-1 overflow-y-auto rounded-lg border border-amber-200/70 bg-white p-2 text-[11px] dark:border-amber-900/50 dark:bg-zinc-900">
                    {status.failed_feeds.map((ff) => (
                      <li key={ff.feed_id} className="break-words text-stone-600 dark:text-zinc-300">
                        <span className="font-medium text-stone-800 dark:text-zinc-100">{ff.title || `Feed #${ff.feed_id}`}</span>
                        ：{ff.error}
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            )}
          </div>
        )}
      </div>

      {/* Diagnostics & Logs Card */}
      <div className="space-y-4 rounded-2xl border border-stone-200 bg-white p-5 dark:border-zinc-800 dark:bg-zinc-900">
        <div>
          <h2 className="flex items-center gap-2 text-base font-semibold">
            <Terminal className="h-4 w-4 text-teal-600" />
            运行日志与问题诊断
          </h2>
          <p className="mt-0.5 text-xs text-stone-500 dark:text-zinc-400">
            日志已自动脱敏密码、Token、Cookie、查询参数与 URL 凭据（服务端另对请求来源 IP 末段脱敏）。反馈问题时可将客户端日志{isAdmin ? '或服务端诊断包' : ''}直接发给开发者。
          </p>
        </div>

        {/* Client logs (all users) */}
        <div className="flex flex-wrap items-center gap-2.5">
          <button
            type="button"
            disabled={exportingClient}
            onClick={() => void handleExportClientLogs()}
            className="inline-flex items-center gap-1.5 rounded-xl border border-stone-300 px-3.5 py-2 text-xs font-medium hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:hover:bg-zinc-800"
          >
            <Download className="h-3.5 w-3.5" />
            {exportingClient ? '正在导出…' : isDesktopApp() ? '导出客户端日志（含桌面宿主）' : '导出客户端日志 (.log)'}
          </button>
          <button
            type="button"
            onClick={() => void handleCopySummary()}
            className="inline-flex items-center gap-1.5 rounded-xl border border-stone-300 px-3.5 py-2 text-xs font-medium hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800"
          >
            {copiedSummary ? <Check className="h-3.5 w-3.5 text-teal-600" /> : <Copy className="h-3.5 w-3.5" />}
            {copiedSummary ? '已复制' : '复制近期错误摘要'}
          </button>
          <button
            type="button"
            onClick={handleClearClientLogs}
            className="inline-flex items-center gap-1.5 rounded-xl border border-stone-300 px-3.5 py-2 text-xs font-medium text-stone-600 hover:bg-stone-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
          >
            <Trash2 className="h-3.5 w-3.5" />
            清空前端缓冲（{clientLogCount}）
          </button>
        </div>

        {/* Admin Server Diagnostics */}
        {isAdmin && (
          <div className="space-y-3 border-t border-stone-200 pt-4 dark:border-zinc-800">
            <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
              <div className="font-medium text-stone-700 dark:text-zinc-200">
                服务端滚动日志与诊断包（管理员）
                {serverLogs && (
                  <span className="ml-2 font-normal text-stone-500">
                    {serverLogs.file_logging_enabled
                      ? `已落盘 ${serverLogs.files.length} 个文件 · ${formatBytes(totalLogBytes)}`
                      : '当前仅 stderr 输出'}
                  </span>
                )}
              </div>
              <div className="flex items-center gap-2">
                <span className="text-stone-500">运行时级别：</span>
                <select
                  value={serverLogs?.level ?? 'info'}
                  disabled={updatingLevel}
                  onChange={(e) => void handleSetLogLevel(e.target.value as ServerLogLevel)}
                  className="rounded-lg border border-stone-300 bg-white px-2 py-1 text-xs dark:border-zinc-700 dark:bg-zinc-800"
                >
                  <option value="debug">debug（排障，30m 自动回退）</option>
                  <option value="info">info（默认）</option>
                  <option value="warn">warn</option>
                  <option value="error">error</option>
                </select>
                {revertMinutes > 0 && serverLogs?.level === 'debug' && (
                  <span className="text-[11px] text-amber-600 dark:text-amber-400">
                    {revertMinutes}m 后回退
                  </span>
                )}
              </div>
            </div>

            <div className="flex flex-wrap gap-2.5">
              <a
                href="/api/admin/diagnostics/bundle"
                download="feedweir-diagnostics.zip"
                onClick={(e) => void handleAdminDownload(e, '/api/admin/diagnostics/bundle', 'feedweir-diagnostics.zip')}
                className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-3.5 py-2 text-xs font-medium text-white hover:bg-teal-700"
              >
                <FileArchive className="h-3.5 w-3.5" />
                一键下载完整诊断包 (.zip)
              </a>
              <a
                href="/api/admin/diagnostics/logs?lines=2000&download=1"
                download="feedweir-server.log"
                onClick={(e) =>
                  void handleAdminDownload(
                    e,
                    '/api/admin/diagnostics/logs?lines=2000&download=1',
                    'feedweir-server.log',
                  )
                }
                className="inline-flex items-center gap-1.5 rounded-xl border border-stone-300 px-3.5 py-2 text-xs font-medium hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800"
              >
                <Download className="h-3.5 w-3.5" />
                下载服务端日志 (.log)
              </a>
              <button
                type="button"
                onClick={() => {
                  const next = !logsExpanded
                  setLogsExpanded(next)
                  if (next) void loadServerLogs()
                }}
                className="inline-flex items-center gap-1.5 rounded-xl border border-stone-300 px-3.5 py-2 text-xs font-medium hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800"
              >
                {logsExpanded ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
                {logsExpanded ? '收起实时日志预览' : '预览最近服务端日志'}
              </button>
            </div>

            {logsExpanded && (
              <div className="space-y-2">
                <div className="flex items-center justify-between text-[11px] text-stone-500">
                  <span>
                    {serverLogs?.logs_dir ? `日志目录：${serverLogs.logs_dir}` : '未启用文件滚动日志'}
                    {serverLogs ? `（显示最近 ${serverLogs.lines.length} 行）` : ''}
                  </span>
                  <button
                    type="button"
                    disabled={loadingServerLogs}
                    onClick={() => void loadServerLogs()}
                    className="inline-flex items-center gap-1 rounded px-2 py-0.5 hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <RefreshCw className={`h-3 w-3 ${loadingServerLogs ? 'animate-spin' : ''}`} />
                    刷新
                  </button>
                </div>
                <pre className="max-h-72 overflow-auto rounded-xl border border-stone-200 bg-stone-950 p-3 font-mono text-[11px] leading-relaxed text-stone-200 dark:border-zinc-800">
                  {serverLogs?.lines.length
                    ? serverLogs.lines.join('\n')
                    : serverLogs?.file_logging_enabled
                      ? '（暂无日志记录）'
                      : '（当前未启用滚动文件落盘，可通过 docker logs feedweir 查看 stderr 输出）'}
                </pre>
              </div>
            )}
          </div>
        )}
      </div>
    </>
  )
}
