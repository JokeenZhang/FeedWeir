import { BookmarkPlus, ExternalLink, Loader2, RefreshCw, Rss, X } from 'lucide-react'
import { useEffect, useRef } from 'react'
import { openExternalURL } from '../platform/bridge'
import type { LocateResult } from '../types'
import type { ParsedLocator } from '../utils/handoff'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'
import { safeExternalURL } from '../utils/viewConfig'

export interface LocateFallbackState {
  locator: ParsedLocator
  result: LocateResult
}

interface Props {
  state: LocateFallbackState | null
  busyAction: 'refresh' | 'subscribe' | 'clip' | null
  onClose: () => void
  onRefreshAndRetry: () => void
  onJumpToFeed: () => void
  onSubscribeFeed: () => void
  onClipArticle: () => void
}

export function LocateFallbackModal({
  state,
  busyAction,
  onClose,
  onRefreshAndRetry,
  onJumpToFeed,
  onSubscribeFeed,
  onClipArticle,
}: Props) {
  const dialogRef = useRef<HTMLDivElement | null>(null)
  useModalFocusTrap(dialogRef, Boolean(state))

  useEffect(() => {
    if (!state) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing && e.keyCode !== 229) {
        e.stopPropagation()
        e.stopImmediatePropagation()
        onClose()
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [state, onClose])

  if (!state) return null

  const { locator, result } = state
  const isFeedOnly = result.status === 'matched_feed_only' && Boolean(result.feed)
  const articleUrl = safeExternalURL(result.article_url || locator.articleUrl)
  const feedUrl = safeExternalURL(result.feed_url || locator.feedUrl)
  const displayTitle = locator.title || result.feed?.title || articleUrl || feedUrl || '未知条目'

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4 backdrop-blur-xs"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose()
      }}
    >
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-label={isFeedOnly ? '已订阅该源但暂未找到文章' : '未在当前订阅库找到该内容'}
        className="w-full max-w-md space-y-4 rounded-2xl border border-stone-200 bg-white p-5 shadow-2xl dark:border-zinc-700 dark:bg-zinc-900"
      >
        <div className="flex items-start justify-between gap-2">
          <div>
            <h2 className="text-sm font-semibold text-stone-900 dark:text-zinc-100">
              {isFeedOnly ? '已订阅该源，但库内暂无此文' : '未在你的订阅库中找到此内容'}
            </h2>
            <p className="mt-1 text-xs text-stone-500 dark:text-zinc-400">
              {isFeedOnly
                ? `匹配到你的订阅源「${result.feed?.title}」，可能尚未抓取到该文章或已按保留策略清理。`
                : '你可以一键订阅来源、将原文剪藏到「稍后阅读」，或直接在浏览器打开原文。'}
            </p>
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="关闭弹窗"
            className="rounded-lg p-1 text-stone-400 hover:bg-stone-100 hover:text-stone-700 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="space-y-1.5 rounded-xl border border-stone-200/80 bg-stone-50 px-3.5 py-2.5 text-xs dark:border-zinc-800 dark:bg-zinc-800/70">
          <div className="line-clamp-2 font-medium text-stone-900 dark:text-zinc-100">{displayTitle}</div>
          {articleUrl && (
            <div className="truncate font-mono text-[11px] text-stone-500 dark:text-zinc-400" title={articleUrl}>
              原文：{articleUrl}
            </div>
          )}
          {feedUrl && (
            <div className="truncate font-mono text-[11px] text-stone-500 dark:text-zinc-400" title={feedUrl}>
              订阅源：{feedUrl}
            </div>
          )}
        </div>

        <div className="flex flex-wrap justify-end gap-2">
          {isFeedOnly && (
            <>
              <button
                type="button"
                disabled={busyAction !== null}
                onClick={onJumpToFeed}
                className="inline-flex items-center gap-1.5 rounded-xl border border-stone-300 px-3 py-2 text-xs font-medium text-stone-700 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-200 dark:hover:bg-zinc-800"
              >
                <Rss className="h-3.5 w-3.5" />
                打开订阅源
              </button>
              <button
                type="button"
                disabled={busyAction !== null}
                onClick={onRefreshAndRetry}
                className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-3.5 py-2 text-xs font-medium text-white hover:bg-teal-700 disabled:opacity-50"
              >
                {busyAction === 'refresh' ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}
                刷新此源并重查
              </button>
            </>
          )}
          {!isFeedOnly && feedUrl && (
            <button
              type="button"
              disabled={busyAction !== null}
              onClick={onSubscribeFeed}
              className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-3.5 py-2 text-xs font-medium text-white hover:bg-teal-700 disabled:opacity-50"
            >
              {busyAction === 'subscribe' ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Rss className="h-3.5 w-3.5" />}
              一键订阅此源
            </button>
          )}
          {articleUrl && (
            <button
              type="button"
              disabled={busyAction !== null}
              onClick={onClipArticle}
              className="inline-flex items-center gap-1.5 rounded-xl border border-stone-300 px-3 py-2 text-xs font-medium text-stone-700 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-200 dark:hover:bg-zinc-800"
            >
              {busyAction === 'clip' ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <BookmarkPlus className="h-3.5 w-3.5" />}
              剪藏到稍后阅读
            </button>
          )}
          {articleUrl && (
            <button
              type="button"
              onClick={() => openExternalURL(articleUrl)}
              className="inline-flex items-center gap-1.5 rounded-xl border border-stone-200 px-3 py-2 text-xs font-medium text-stone-600 hover:bg-stone-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
            >
              <ExternalLink className="h-3.5 w-3.5" />
              打开原文
            </button>
          )}
        </div>
      </div>
    </div>
  )
}
