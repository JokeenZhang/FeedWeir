import { AlertTriangle, Archive, Shield, Trash2, X } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { api } from '../api/client'
import type { Feed, FeedCleanupMode } from '../types'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'

interface Props {
  feed: Feed | null
  onClose: () => void
  onCompleted: (feed: Feed, cleanup: FeedCleanupMode) => void
}

const CLEANUP_OPTIONS: Array<{
  mode: FeedCleanupMode
  title: string
  description: string
  danger?: boolean
  Icon: typeof Archive
}> = [
  {
    mode: 'none',
    title: '退订并保留全部历史数据（推荐）',
    description:
      '从侧边栏隐藏并停止定时抓取；全部历史文章与已存图片仍留在「全部订阅源」、搜索、标签与稍后阅读中，日后可在设置或重新导入 OPML 时一键无损恢复。',
    Icon: Archive,
  },
  {
    mode: 'unprotected',
    title: '删除普通文章，仅保留受保护内容',
    description:
      '删除该订阅源记录及未收藏的普通文章与独占图片；仅「稍后阅读」、带标签和「永久离线归档」的文章会被保留。',
    Icon: Shield,
  },
  {
    mode: 'all',
    title: '彻底删除该订阅源及全部文章（含收藏/标签）',
    description:
      '永久抹除该订阅源下的全部文章、正文与独占离线图片（包括已加入稍后阅读和已打标签的文章），不可恢复。',
    danger: true,
    Icon: AlertTriangle,
  },
]

export function UnsubscribeModal({ feed, onClose, onCompleted }: Props) {
  const [cleanup, setCleanup] = useState<FeedCleanupMode>('none')
  const [submitting, setSubmitting] = useState(false)
  const submittingRef = useRef(false)
  const cardRef = useRef<HTMLDivElement | null>(null)
  useModalFocusTrap(cardRef, Boolean(feed))
  const [error, setError] = useState('')

  useEffect(() => {
    if (feed) {
      setCleanup('none')
      submittingRef.current = false
      setSubmitting(false)
      setError('')
    }
  }, [feed])

  useEffect(() => {
    if (!feed) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing && !submitting) {
        e.stopPropagation()
        e.stopImmediatePropagation()
        onClose()
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [feed, submitting, onClose])

  if (!feed) return null

  const handleConfirm = async () => {
    if (submittingRef.current) return
    submittingRef.current = true
    setSubmitting(true)
    setError('')
    try {
      await api.deleteFeed(feed.id, cleanup)
      onCompleted(feed, cleanup)
      onClose()
    } catch (err) {
      setError((err as Error).message || '退订操作失败')
    } finally {
      submittingRef.current = false
      setSubmitting(false)
    }
  }

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={`退订订阅源 ${feed.title}`}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !submitting) onClose()
      }}
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-[1px]"
    >
      <div
        ref={cardRef}
        className="max-h-[90vh] w-full max-w-lg overflow-y-auto rounded-2xl border border-stone-200 bg-white p-6 shadow-2xl dark:border-zinc-800 dark:bg-zinc-900"
      >
        <div className="mb-3 flex items-start justify-between gap-3">
          <div className="min-w-0">
            <h2 className="text-base font-semibold text-stone-900 dark:text-zinc-100">
              退订「{feed.title}」
            </h2>
            <p className="mt-0.5 truncate text-xs text-stone-500 dark:text-zinc-400">{feed.feed_url}</p>
          </div>
          <button
            type="button"
            disabled={submitting}
            onClick={onClose}
            aria-label="关闭退订窗口"
            className="rounded-lg p-1 text-stone-400 hover:bg-stone-100 hover:text-stone-700 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        <p className="mb-3 text-xs text-stone-600 dark:text-zinc-400">
          请选择退订后如何处理该订阅源已抓取的历史文章与本地配图：
        </p>

        <div className="space-y-2.5 text-sm">
          {CLEANUP_OPTIONS.map(({ mode, title, description, danger, Icon }) => {
            const active = cleanup === mode
            return (
              <label
                key={mode}
                className={`flex cursor-pointer items-start gap-3 rounded-xl border p-3.5 transition ${
                  active
                    ? danger
                      ? 'border-red-500 bg-red-50/70 dark:border-red-500/70 dark:bg-red-950/30'
                      : 'border-teal-600 bg-teal-50/70 dark:border-teal-500 dark:bg-teal-950/30'
                    : 'border-stone-200 hover:bg-stone-50 dark:border-zinc-800 dark:hover:bg-zinc-800/50'
                }`}
              >
                <input
                  type="radio"
                  name="feed_cleanup_mode"
                  value={mode}
                  checked={active}
                  disabled={submitting}
                  onChange={() => setCleanup(mode)}
                  className="mt-1 accent-teal-600"
                />
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-1.5 font-medium text-stone-900 dark:text-zinc-100">
                    <Icon className={`h-4 w-4 shrink-0 ${danger ? 'text-red-500' : 'text-teal-600'}`} />
                    <span>{title}</span>
                  </div>
                  <p className="mt-1 text-xs leading-relaxed text-stone-500 dark:text-zinc-400">{description}</p>
                </div>
              </label>
            )
          })}
        </div>

        {error && (
          <div className="mt-3 rounded-lg bg-red-50 px-3 py-2 text-xs text-red-700 dark:bg-red-950/40 dark:text-red-300">
            {error}
          </div>
        )}

        <div className="mt-5 flex justify-end gap-2">
          <button
            type="button"
            disabled={submitting}
            onClick={onClose}
            className="rounded-xl px-4 py-2 text-sm text-stone-600 hover:bg-stone-100 disabled:opacity-50 dark:text-zinc-300 dark:hover:bg-zinc-800"
          >
            取消
          </button>
          <button
            type="button"
            disabled={submitting}
            onClick={() => void handleConfirm()}
            className={`inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-sm font-medium text-white disabled:opacity-50 ${
              cleanup === 'all' ? 'bg-red-600 hover:bg-red-700' : 'bg-teal-600 hover:bg-teal-700'
            }`}
          >
            <Trash2 className="h-4 w-4" />
            {submitting ? '处理中...' : cleanup === 'none' ? '确认退订（保留数据）' : cleanup === 'all' ? '确认彻底删除' : '确认退订并清理'}
          </button>
        </div>
      </div>
    </div>
  )
}
