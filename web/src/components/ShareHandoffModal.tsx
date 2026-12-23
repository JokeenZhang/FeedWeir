import { Check, Copy, ExternalLink, Link2, QrCode, Search, Share2, Smartphone, X } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../api/client'
import { isDesktopApp, openDeepLinkURL } from '../platform/bridge'
import type { Entry, Feed } from '../types'
import {
  buildShareEntryURL,
  buildShareFeedURL,
  buildShortFeedDeepLink,
  buildShortPostDeepLink,
  buildShortShareURL,
  type ParsedLocator,
  parsePastedLocatorOrURL,
} from '../utils/handoff'
import { buildQRSvgMarkup, encodeQRMatrix } from '../utils/qrcode'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'

export type ShareHandoffModalState =
  | { mode: 'share-entry'; entry: Entry; feed: Feed | null; initialPos: number; initialQuote: string }
  | { mode: 'share-feed'; feed: Feed }
  | { mode: 'locate-input'; initialText?: string }
  | null

interface Props {
  state: ShareHandoffModalState
  shareOrigin: string
  onClose: () => void
  onLocateSubmit: (locator: ParsedLocator) => void
  onNotifyInfo?: (msg: string) => void
}

function QRCodePreview({ value }: { value: string }) {
  const rendered = useMemo(() => {
    const matrix = encodeQRMatrix(value)
    if (!matrix) return null
    return buildQRSvgMarkup(matrix, 3)
  }, [value])

  if (!rendered) {
    return (
      <div className="flex h-36 w-36 flex-col items-center justify-center rounded-xl border border-dashed border-stone-300 bg-stone-50 px-3 text-center text-[11px] text-stone-500 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-400">
        <QrCode className="mb-1.5 h-5 w-5 opacity-50" />
        <span>链接较长，请取消勾选标题/摘录或直接复制链接</span>
      </div>
    )
  }

  return (
    <div className="inline-flex rounded-xl border border-stone-200 bg-white p-2 shadow-xs">
      <svg
        viewBox={`0 0 ${rendered.viewBoxSize} ${rendered.viewBoxSize}`}
        className="h-36 w-36 shrink-0"
        shapeRendering="crispEdges"
        role="img"
        aria-label="跨端接续二维码"
      >
        <rect width={rendered.viewBoxSize} height={rendered.viewBoxSize} fill="#ffffff" />
        <path d={rendered.path} fill="#000000" />
      </svg>
    </div>
  )
}

export function ShareHandoffModal({ state, shareOrigin, onClose, onLocateSubmit, onNotifyInfo }: Props) {
  const dialogRef = useRef<HTMLDivElement | null>(null)
  const [includeProgress, setIncludeProgress] = useState(true)
  const [includeQuote, setIncludeQuote] = useState(false)
  const [quoteText, setQuoteText] = useState('')
  const [qrMode, setQrMode] = useState<'deep' | 'http'>('deep')
  const [copiedKey, setCopiedKey] = useState<string | null>(null)
  const [locateInput, setLocateInput] = useState('')
  const [locateErr, setLocateErr] = useState('')
  const [shortCode, setShortCode] = useState<string | null>(null)
  const [shortCodeLoading, setShortCodeLoading] = useState(false)
  const shortCodeCacheRef = useRef<Map<string, string>>(new Map())
  const copiedTimerRef = useRef<number | null>(null)

  useModalFocusTrap(dialogRef, Boolean(state))

  useEffect(() => {
    if (!state) return
    setCopiedKey(null)
    setLocateErr('')
    if (state.mode === 'share-entry') {
      setIncludeProgress(state.initialPos > 0)
      const q = state.initialQuote.trim()
      setQuoteText(q)
      setIncludeQuote(Boolean(q))
      setQrMode('http')
    } else if (state.mode === 'share-feed') {
      setQrMode('http')
    } else if (state.mode === 'locate-input') {
      setLocateInput(state.initialText || '')
    }
  }, [state])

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

  useEffect(() => {
    return () => {
      if (copiedTimerRef.current !== null) {
        window.clearTimeout(copiedTimerRef.current)
      }
    }
  }, [])

  const effectiveOrigin = shareOrigin || (typeof window !== 'undefined' ? window.location.origin : '')

  const shareReqKey = useMemo(() => {
    if (!state || state.mode === 'locate-input') return ''
    if (state.mode === 'share-feed') {
      return `feed:${state.feed.id}`
    }
    const posVal = includeProgress ? Math.max(0, Math.min(100, Math.round(state.initialPos))) : 0
    const qVal = includeQuote ? quoteText.trim() : ''
    return `entry:${state.entry.id}:${posVal}:${qVal}`
  }, [state, includeProgress, includeQuote, quoteText])

  useEffect(() => {
    if (!state || state.mode === 'locate-input' || !shareReqKey) {
      setShortCode(null)
      setShortCodeLoading(false)
      return
    }
    const cached = shortCodeCacheRef.current.get(shareReqKey)
    if (cached) {
      setShortCode(cached)
      setShortCodeLoading(false)
      return
    }
    let cancelled = false
    setShortCode(null)
    setShortCodeLoading(true)
    const timer = window.setTimeout(() => {
      const payload =
        state.mode === 'share-feed'
          ? { type: 'feed' as const, feed_id: state.feed.id }
          : {
              type: 'entry' as const,
              entry_id: state.entry.id,
              pos: includeProgress ? Math.max(0, Math.min(100, Math.round(state.initialPos))) : 0,
              quote: includeQuote ? quoteText.trim() : '',
            }
      void api
        .createShareLink(payload)
        .then((res) => {
          if (cancelled) return
          if (res?.code) {
            shortCodeCacheRef.current.set(shareReqKey, res.code)
            setShortCode(res.code)
          }
        })
        .catch((err) => {
          if (!cancelled) {
            console.warn('create share link failed, using compact fallback URL', err)
          }
        })
        .finally(() => {
          if (!cancelled) setShortCodeLoading(false)
        })
    }, 180)
    return () => {
      cancelled = true
      window.clearTimeout(timer)
    }
  }, [state, shareReqKey, includeProgress, includeQuote, quoteText])

  const { httpUrl, deepUrl, qrUrl, originalUrl } = useMemo(() => {
    if (!state || state.mode === 'locate-input') {
      return { httpUrl: '', deepUrl: '', qrUrl: '', originalUrl: '' }
    }
    if (state.mode === 'share-feed') {
      const fallbackHttp = buildShareFeedURL(effectiveOrigin, state.feed, { scheme: 'http', includeTitle: false })
      const shortHttp = shortCode ? buildShortShareURL(effectiveOrigin, shortCode, 'http') : fallbackHttp
      const shortDeep = buildShortFeedDeepLink(state.feed.public_id || state.feed.id)
      const orig = /^https?:\/\//i.test(state.feed.feed_url || '') ? state.feed.feed_url : ''
      return {
        httpUrl: shortHttp,
        deepUrl: shortDeep,
        qrUrl: qrMode === 'deep' ? shortDeep : shortHttp,
        originalUrl: orig,
      }
    }
    const posVal = includeProgress ? state.initialPos : undefined
    const qVal = includeQuote ? quoteText.trim() : ''
    const fallbackHttp = buildShareEntryURL(effectiveOrigin, state.entry, state.feed, {
      scheme: 'http',
      pos: posVal,
      quote: qVal || undefined,
      includeTitle: false,
    })
    const fallbackDeep = buildShareEntryURL(effectiveOrigin, state.entry, state.feed, {
      scheme: 'feedweir',
      pos: posVal,
      quote: qVal || undefined,
      includeTitle: false,
    })
    const shortHttp = shortCode ? buildShortShareURL(effectiveOrigin, shortCode, 'http') : fallbackHttp
    const shortDeep = qVal
      ? (shortCode ? buildShortShareURL(effectiveOrigin, shortCode, 'feedweir') : fallbackDeep)
      : buildShortPostDeepLink(state.entry.public_id || state.entry.id, posVal)
    const orig = /^https?:\/\//i.test(state.entry.url || '') ? state.entry.url : ''
    return {
      httpUrl: shortHttp,
      deepUrl: shortDeep,
      qrUrl: qrMode === 'deep' ? shortDeep : shortHttp,
      originalUrl: orig,
    }
  }, [state, effectiveOrigin, includeProgress, includeQuote, quoteText, qrMode, shortCode])

  if (!state) return null

  const copyText = (key: string, text: string, label: string) => {
    const markCopied = () => {
      setCopiedKey(key)
      onNotifyInfo?.(`已复制${label}`)
      if (copiedTimerRef.current !== null) {
        window.clearTimeout(copiedTimerRef.current)
      }
      copiedTimerRef.current = window.setTimeout(() => {
        copiedTimerRef.current = null
        setCopiedKey(null)
      }, 1600)
    }
    const fallbackExecCopy = (): boolean => {
      try {
        const ta = document.createElement('textarea')
        ta.value = text
        ta.setAttribute('readonly', '')
        ta.style.position = 'fixed'
        ta.style.top = '-9999px'
        ta.style.opacity = '0'
        document.body.appendChild(ta)
        ta.select()
        const ok = document.execCommand('copy')
        document.body.removeChild(ta)
        return ok
      } catch (err) {
        console.warn('fallback clipboard copy failed', err)
        return false
      }
    }
    const p = navigator.clipboard?.writeText(text)
    if (!p) {
      if (fallbackExecCopy()) {
        markCopied()
      } else {
        onNotifyInfo?.(`复制${label}失败，请手动选中链接复制`)
      }
      return
    }
    void p
      .then(markCopied)
      .catch((err) => {
        console.warn('clipboard copy failed', err)
        if (fallbackExecCopy()) {
          markCopied()
        } else {
          onNotifyInfo?.(`复制${label}失败，请手动选中链接复制`)
        }
      })
  }

  const handleSubmitLocate = (e: React.FormEvent) => {
    e.preventDefault()
    const parsed = parsePastedLocatorOrURL(locateInput)
    if (!parsed) {
      setLocateErr('请输入有效的 FeedWeir 分享链接、feedweir://open 深链或 http(s) 文章/订阅源地址')
      return
    }
    setLocateErr('')
    onClose()
    onLocateSubmit(parsed)
  }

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
        aria-label={
          state.mode === 'locate-input'
            ? '通过链接定位'
            : state.mode === 'share-feed'
              ? '分享与定位订阅源'
              : '分享与跨端接续'
        }
        className="w-full max-w-lg rounded-2xl border border-stone-200 bg-white p-5 shadow-2xl dark:border-zinc-700 dark:bg-zinc-900"
      >
        <div className="mb-4 flex items-center justify-between gap-2">
          <div className="flex items-center gap-2 text-sm font-semibold text-stone-900 dark:text-zinc-100">
            {state.mode === 'locate-input' ? (
              <Search className="h-4 w-4 text-teal-600 dark:text-teal-400" />
            ) : (
              <Share2 className="h-4 w-4 text-teal-600 dark:text-teal-400" />
            )}
            <span>
              {state.mode === 'locate-input'
                ? '通过链接定位文章或订阅源'
                : state.mode === 'share-feed'
                  ? '分享与定位订阅源'
                  : '分享与跨端接续'}
            </span>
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

        {state.mode === 'locate-input' ? (
          <form onSubmit={handleSubmitLocate} className="space-y-3">
            <p className="text-xs leading-relaxed text-stone-500 dark:text-zinc-400">
              粘贴短链（<code className="font-mono">/s/...</code>）、文章链接（<code className="font-mono">/post/...</code>）、客户端深链（<code className="font-mono">feedweir://...</code>）或任意原文 URL。系统仅在你自己的订阅库中匹配定位。
            </p>
            <input
              type="text"
              autoFocus
              value={locateInput}
              onChange={(e) => {
                setLocateInput(e.target.value)
                if (locateErr) setLocateErr('')
              }}
              placeholder="粘贴分享链接或文章/订阅源网址…"
              className="w-full rounded-xl border border-stone-300 bg-white px-3 py-2 text-sm outline-none focus:border-teal-600 dark:border-zinc-700 dark:bg-zinc-800"
            />
            {locateErr && (
              <p className="text-xs text-red-600 dark:text-red-400">{locateErr}</p>
            )}
            <div className="flex justify-end gap-2 pt-1">
              <button
                type="button"
                onClick={onClose}
                className="rounded-xl border border-stone-200 px-3.5 py-2 text-xs font-medium text-stone-600 hover:bg-stone-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
              >
                取消
              </button>
              <button
                type="submit"
                className="rounded-xl bg-teal-600 px-4 py-2 text-xs font-medium text-white hover:bg-teal-700"
              >
                定位打开
              </button>
            </div>
          </form>
        ) : (
          <div className="space-y-4">
            <div className="rounded-xl border border-stone-200/80 bg-stone-50 px-3.5 py-2.5 dark:border-zinc-800 dark:bg-zinc-800/70">
              <div className="line-clamp-2 text-xs font-semibold text-stone-900 dark:text-zinc-100">
                {state.mode === 'share-feed' ? state.feed.title : state.entry.title}
              </div>
              <div className="mt-1 truncate text-[11px] text-stone-500 dark:text-zinc-400">
                对方打开链接后仅在其本人订阅库中按规范链接匹配，不会泄露你的私有数据或批注。
              </div>
            </div>

            {state.mode === 'share-entry' && (
              <div className="space-y-2">
                <label className="flex cursor-pointer items-center gap-2 text-xs text-stone-700 dark:text-zinc-300">
                  <input
                    type="checkbox"
                    checked={includeProgress}
                    onChange={(e) => setIncludeProgress(e.target.checked)}
                    className="h-3.5 w-3.5 accent-teal-600"
                  />
                  <span>附带当前阅读进度（{Math.max(0, Math.min(100, Math.round(state.initialPos)))}%）</span>
                </label>
                <div className="space-y-1.5">
                  <label className="flex cursor-pointer items-center gap-2 text-xs text-stone-700 dark:text-zinc-300">
                    <input
                      type="checkbox"
                      checked={includeQuote}
                      onChange={(e) => setIncludeQuote(e.target.checked)}
                      className="h-3.5 w-3.5 accent-teal-600"
                    />
                    <span>附带摘录句段（打开时自动定位高亮）</span>
                  </label>
                  {includeQuote && (
                    <input
                      type="text"
                      value={quoteText}
                      maxLength={160}
                      onChange={(e) => setQuoteText(e.target.value)}
                      placeholder="输入或粘贴要定位的原文摘录（最多 160 字）"
                      className="w-full rounded-lg border border-stone-300 bg-white px-2.5 py-1.5 text-xs outline-none focus:border-teal-600 dark:border-zinc-700 dark:bg-zinc-800"
                    />
                  )}
                </div>
              </div>
            )}

            {/* Cross-device QR handoff */}
            <div className="flex flex-col items-center gap-3 rounded-xl border border-stone-200 p-3 sm:flex-row sm:items-start dark:border-zinc-800">
              <QRCodePreview value={qrUrl} />
              <div className="min-w-0 flex-1 space-y-2 text-xs">
                <div className="flex items-center gap-1.5 font-medium text-stone-800 dark:text-zinc-200">
                  <Smartphone className="h-3.5 w-3.5 text-teal-600 dark:text-teal-400" />
                  <span>扫码接续阅读</span>
                </div>
                <div
                  role="group"
                  aria-label="二维码链接类型"
                  className="inline-flex rounded-lg border border-stone-200 bg-stone-100/80 p-0.5 text-[11px] dark:border-zinc-700 dark:bg-zinc-800"
                >
                  <button
                    type="button"
                    aria-pressed={qrMode === 'deep'}
                    onClick={() => setQrMode('deep')}
                    className={`rounded-md px-2 py-0.5 font-medium transition ${
                      qrMode === 'deep'
                        ? 'bg-white text-teal-700 shadow-xs dark:bg-zinc-900 dark:text-teal-300'
                        : 'text-stone-500 dark:text-zinc-400'
                    }`}
                  >
                    客户端深链
                  </button>
                  <button
                    type="button"
                    aria-pressed={qrMode === 'http'}
                    onClick={() => setQrMode('http')}
                    className={`rounded-md px-2 py-0.5 font-medium transition ${
                      qrMode === 'http'
                        ? 'bg-white text-teal-700 shadow-xs dark:bg-zinc-900 dark:text-teal-300'
                        : 'text-stone-500 dark:text-zinc-400'
                    }`}
                  >
                    HTTP 通用链接
                  </button>
                </div>
                <p className="text-[11px] leading-relaxed text-stone-500 dark:text-zinc-400">
                  {qrMode === 'deep'
                    ? (state.mode === 'share-entry' && !quoteText.trim()
                        ? '极简深链仅限本人同账号跨端接续；发给他人请切换为 HTTP 短链。'
                        : '鸿蒙/移动端扫码直接唤起 FeedWeir 客户端定位打开。')
                    : '适合浏览器打开、跨用户站内分享或微信/思源笔记保存。'}
                </p>
                {!isDesktopApp() && (
                  <button
                    type="button"
                    onClick={() => openDeepLinkURL(deepUrl)}
                    className="inline-flex items-center gap-1.5 rounded-lg bg-teal-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-teal-700"
                  >
                    <ExternalLink className="h-3.5 w-3.5" />
                    在桌面客户端打开
                  </button>
                )}
              </div>
            </div>

            {/* Copyable links */}
            <div className="space-y-2">
              <div className="flex items-center gap-2 rounded-xl border border-stone-200 bg-stone-50 px-3 py-2 dark:border-zinc-800 dark:bg-zinc-800/70">
                <Link2 className="h-3.5 w-3.5 shrink-0 text-stone-400" />
                <span className="min-w-0 flex-1 truncate font-mono text-[11px] text-stone-700 dark:text-zinc-300" title={httpUrl}>
                  {shortCodeLoading && !shortCode ? '正在生成短链…' : httpUrl}
                </span>
                <button
                  type="button"
                  disabled={shortCodeLoading && !shortCode}
                  onClick={() => copyText('http', httpUrl, shortCode ? '短分享链接' : '通用分享链接')}
                  className="inline-flex shrink-0 items-center gap-1 rounded-lg bg-teal-600 px-2.5 py-1 text-[11px] font-medium text-white hover:bg-teal-700 disabled:cursor-not-allowed disabled:opacity-60"
                >
                  {copiedKey === 'http' ? <Check className="h-3 w-3" /> : <Copy className="h-3 w-3" />}
                  {copiedKey === 'http' ? '已复制' : (shortCodeLoading && !shortCode ? '生成中…' : (shortCode ? '复制短链' : '复制通用链接'))}
                </button>
              </div>
              <div className="flex items-center gap-2 rounded-xl border border-stone-200 bg-stone-50 px-3 py-2 dark:border-zinc-800 dark:bg-zinc-800/70">
                <Smartphone className="h-3.5 w-3.5 shrink-0 text-stone-400" />
                <span className="min-w-0 flex-1 truncate font-mono text-[11px] text-stone-700 dark:text-zinc-300" title={deepUrl}>
                  {deepUrl}
                </span>
                <button
                  type="button"
                  onClick={() => copyText('deep', deepUrl, '客户端深链')}
                  className="inline-flex shrink-0 items-center gap-1 rounded-lg border border-stone-300 bg-white px-2.5 py-1 text-[11px] font-medium text-stone-700 hover:bg-stone-100 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:bg-zinc-800"
                >
                  {copiedKey === 'deep' ? <Check className="h-3 w-3 text-teal-600" /> : <Copy className="h-3 w-3" />}
                  {copiedKey === 'deep' ? '已复制' : '复制深链'}
                </button>
              </div>
              {originalUrl && (
                <div className="flex items-center justify-end pt-0.5">
                  <button
                    type="button"
                    onClick={() => copyText('orig', originalUrl, '原文链接（跨实例可用）')}
                    className="inline-flex items-center gap-1 text-[11px] text-stone-500 hover:text-teal-700 dark:text-zinc-400 dark:hover:text-teal-300"
                  >
                    {copiedKey === 'orig' ? <Check className="h-3 w-3 text-teal-600" /> : <Copy className="h-3 w-3" />}
                    {copiedKey === 'orig' ? '已复制原文链接' : '复制原文链接（跨实例分享兜底）'}
                  </button>
                </div>
              )}
            </div>
          </div>
        )}
      </div>
    </div>
  )
}
