import { Link2, Loader2 } from 'lucide-react'
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { api } from '../api/client'
import type { Entry } from '../types'
import { clientLog } from '../utils/logger'
import { type ActiveMentionQuery, findActiveMentionQuery, formatEntryMention } from '../utils/mentions'
import { formatRelativeTime } from '../utils/viewConfig'

interface Props {
  value: string
  onChange: (next: string) => void
  currentEntryId?: number
  placeholder?: string
  rows?: number
  autoFocus?: boolean
  disabled?: boolean
  className?: string
}

interface DropdownCoords {
  left: number
  width: number
  top?: number
  bottom?: number
}

export function MentionTextarea({
  value,
  onChange,
  currentEntryId,
  placeholder,
  rows = 3,
  autoFocus,
  disabled,
  className = '',
}: Props) {
  const textareaRef = useRef<HTMLTextAreaElement | null>(null)
  const dropdownRef = useRef<HTMLDivElement | null>(null)
  const reqSeqRef = useRef(0)
  const [mentionQuery, setMentionQuery] = useState<ActiveMentionQuery | null>(null)
  const [dismissedAt, setDismissedAt] = useState<number | null>(null)
  const [results, setResults] = useState<Entry[]>([])
  const [searchError, setSearchError] = useState('')
  const [loading, setLoading] = useState(false)
  const [activeIndex, setActiveIndex] = useState(0)
  const [coords, setCoords] = useState<DropdownCoords | null>(null)

  const isOpen = Boolean(mentionQuery && dismissedAt !== mentionQuery.start)

  const syncQueryFromElement = useCallback((el: HTMLTextAreaElement | null, nextText?: string) => {
    if (!el) return
    const text = nextText ?? el.value
    const caret = el.selectionStart ?? text.length
    const detected = findActiveMentionQuery(text, caret)
    setMentionQuery(detected)
    if (!detected) {
      setDismissedAt(null)
    } else {
      setDismissedAt((prev) => (prev !== null && prev !== detected.start ? null : prev))
    }
  }, [])

  const updateDropdownPosition = useCallback(() => {
    const el = textareaRef.current
    if (!el) return
    const rect = el.getBoundingClientRect()
    const viewportW = window.innerWidth
    const viewportH = window.innerHeight
    const width = Math.max(220, Math.min(rect.width, viewportW - 24))
    const left = Math.max(12, Math.min(rect.left, viewportW - width - 12))
    const spaceBelow = viewportH - rect.bottom
    const spaceAbove = rect.top
    if (spaceBelow < 240 && spaceAbove > spaceBelow) {
      setCoords({ left, width, bottom: viewportH - rect.top + 4 })
    } else {
      setCoords({ left, width, top: rect.bottom + 4 })
    }
  }, [])

  useLayoutEffect(() => {
    if (!isOpen) {
      setCoords(null)
      return
    }
    updateDropdownPosition()
    window.addEventListener('resize', updateDropdownPosition)
    window.addEventListener('scroll', updateDropdownPosition, true)
    return () => {
      window.removeEventListener('resize', updateDropdownPosition)
      window.removeEventListener('scroll', updateDropdownPosition, true)
    }
  }, [isOpen, updateDropdownPosition])

  // Close mention popup on Escape (even if focus moved off textarea) or outside pointerdown.
  useEffect(() => {
    if (!isOpen || !mentionQuery) return
    const dismissStart = mentionQuery.start
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing && e.keyCode !== 229) {
        e.preventDefault()
        e.stopPropagation()
        e.stopImmediatePropagation()
        setDismissedAt(dismissStart)
      }
    }
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null
      if (!target) return
      if (textareaRef.current?.contains(target) || dropdownRef.current?.contains(target)) {
        return
      }
      setDismissedAt(dismissStart)
    }
    window.addEventListener('keydown', onKeyDown, true)
    window.addEventListener('pointerdown', onPointerDown, true)
    return () => {
      window.removeEventListener('keydown', onKeyDown, true)
      window.removeEventListener('pointerdown', onPointerDown, true)
    }
  }, [isOpen, mentionQuery?.start])

  useEffect(() => {
    if (!isOpen || !mentionQuery) {
      reqSeqRef.current += 1
      setResults([])
      setSearchError('')
      setLoading(false)
      return
    }
    const seq = ++reqSeqRef.current
    const q = mentionQuery.query.trim()
    setLoading(true)
    setSearchError('')
    const timer = window.setTimeout(() => {
      void api
        .listEntries({
          scope: 'all',
          include_archived: true,
          q: q || undefined,
          limit: 8,
          omit_content: true,
        })
        .then((res) => {
          if (seq !== reqSeqRef.current) return
          const filtered = (res.entries || []).filter((item) => item.id !== currentEntryId)
          setResults(filtered)
          setSearchError('')
          setActiveIndex(0)
        })
        .catch((err) => {
          if (seq !== reqSeqRef.current) return
          const msg = (err as Error)?.message || '搜索候选文章失败'
          clientLog.warn('mention', `mention candidate search failed: ${msg}`)
          setResults([])
          setSearchError(msg)
        })
        .finally(() => {
          if (seq === reqSeqRef.current) {
            setLoading(false)
          }
        })
    }, 160)

    return () => {
      window.clearTimeout(timer)
      reqSeqRef.current += 1
    }
  }, [isOpen, mentionQuery?.query, currentEntryId])

  const insertMention = useCallback(
    (target: Entry) => {
      if (!mentionQuery) return
      const token = `${formatEntryMention(target.id, target.title)} `
      const nextValue = value.slice(0, mentionQuery.start) + token + value.slice(mentionQuery.end)
      const nextCaret = mentionQuery.start + token.length
      onChange(nextValue)
      setMentionQuery(null)
      setDismissedAt(null)
      setResults([])
      window.requestAnimationFrame(() => {
        const el = textareaRef.current
        if (!el) return
        el.focus()
        el.setSelectionRange(nextCaret, nextCaret)
      })
    },
    [mentionQuery, value, onChange],
  )

  const handleKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (!isOpen || !mentionQuery) return
    // Respect IME composition state so Chinese/Japanese Enter/Escape commits candidates instead of inserting an entry.
    if (e.nativeEvent.isComposing || e.keyCode === 229) return
    if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      setDismissedAt(mentionQuery.start)
      return
    }
    if (results.length === 0) return
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setActiveIndex((idx) => (idx + 1) % results.length)
      return
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault()
      setActiveIndex((idx) => (idx - 1 + results.length) % results.length)
      return
    }
    if (e.key === 'Enter' || e.key === 'Tab') {
      e.preventDefault()
      const chosen = results[activeIndex] ?? results[0]
      if (chosen) {
        insertMention(chosen)
      }
    }
  }

  const dropdownEl =
    isOpen && coords ? (
      <div
        ref={dropdownRef}
        data-fw-mention-open="1"
        role="listbox"
        aria-label="引用文章候选列表"
        style={{
          left: `${coords.left}px`,
          width: `${coords.width}px`,
          ...(coords.top !== undefined ? { top: `${coords.top}px` } : {}),
          ...(coords.bottom !== undefined ? { bottom: `${coords.bottom}px` } : {}),
        }}
        className="fixed z-[60] max-h-56 overflow-y-auto rounded-xl border border-stone-200 bg-white p-1 shadow-xl dark:border-zinc-700 dark:bg-zinc-900"
      >
        <div className="flex items-center justify-between px-2 py-1 text-[10px] text-stone-400 dark:text-zinc-400">
          <span className="inline-flex items-center gap-1">
            <Link2 className="h-3 w-3 text-teal-600 dark:text-teal-400" />
            引用文章{mentionQuery?.query.trim() ? `：${mentionQuery.query.trim()}` : '（最近文章）'}
          </span>
          <span>↑↓ 选择 · Enter 插入</span>
        </div>
        {loading ? (
          <div className="flex items-center justify-center gap-1.5 py-4 text-xs text-stone-400 dark:text-zinc-400">
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
            搜索文章…
          </div>
        ) : searchError ? (
          <div className="px-2 py-3 text-center text-xs text-red-600 dark:text-red-400">{searchError}</div>
        ) : results.length === 0 ? (
          <div className="px-2 py-3 text-center text-xs text-stone-400 dark:text-zinc-400">未找到匹配的文章</div>
        ) : (
          results.map((item, idx) => {
            const selected = idx === activeIndex
            return (
              <button
                key={item.id}
                type="button"
                role="option"
                aria-selected={selected}
                onMouseDown={(e) => {
                  e.preventDefault()
                  insertMention(item)
                }}
                onMouseEnter={() => setActiveIndex(idx)}
                className={`flex w-full flex-col rounded-lg px-2 py-1.5 text-left transition ${
                  selected
                    ? 'bg-teal-50 text-teal-900 dark:bg-teal-950/60 dark:text-teal-200'
                    : 'text-stone-700 hover:bg-stone-50 dark:text-zinc-200 dark:hover:bg-zinc-800'
                }`}
              >
                <span className="line-clamp-1 text-xs font-medium">{item.title || '（无标题）'}</span>
                <span className="mt-0.5 flex items-center gap-1.5 text-[10px] text-stone-400 dark:text-zinc-400">
                  <span className="truncate">{item.feed_title || '未知来源'}</span>
                  <span>·</span>
                  <span className="shrink-0">{formatRelativeTime(item.published_at)}</span>
                </span>
              </button>
            )
          })
        )}
      </div>
    ) : null

  return (
    <div className="relative">
      <textarea
        ref={textareaRef}
        rows={rows}
        value={value}
        autoFocus={autoFocus}
        disabled={disabled}
        placeholder={placeholder}
        onChange={(e) => {
          const next = e.target.value
          onChange(next)
          syncQueryFromElement(e.currentTarget, next)
        }}
        onClick={(e) => syncQueryFromElement(e.currentTarget)}
        onKeyUp={(e) => {
          if (e.nativeEvent.isComposing || e.keyCode === 229) return
          if (e.key === 'ArrowDown' || e.key === 'ArrowUp' || e.key === 'Enter' || e.key === 'Escape' || e.key === 'Tab') {
            return
          }
          syncQueryFromElement(e.currentTarget)
        }}
        onKeyDown={handleKeyDown}
        className={className}
      />

      {dropdownEl && typeof document !== 'undefined' ? createPortal(dropdownEl, document.body) : null}
    </div>
  )
}
