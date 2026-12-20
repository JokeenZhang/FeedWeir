import { Loader2, X } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'

export const TAG_COLOR_PALETTE = [
  '#0ea5e9',
  '#14b8a6',
  '#10b981',
  '#f59e0b',
  '#f97316',
  '#ef4444',
  '#ec4899',
  '#8b5cf6',
  '#6366f1',
  '#64748b',
] as const

export type ActionDialogConfig =
  | {
      kind: 'confirm'
      title: string
      description?: string
      confirmLabel?: string
      cancelLabel?: string
      danger?: boolean
      onConfirm: () => Promise<void> | void
    }
  | {
      kind: 'prompt'
      title: string
      description?: string
      label?: string
      placeholder?: string
      defaultValue?: string
      inputType?: 'text' | 'password'
      minLength?: number
      maxLength?: number
      confirmLabel?: string
      cancelLabel?: string
      onSubmit: (value: string) => Promise<void> | void
    }
  | {
      kind: 'tag'
      title: string
      defaultName?: string
      defaultColor?: string
      confirmLabel?: string
      cancelLabel?: string
      onSubmit: (name: string, color: string) => Promise<void> | void
    }

interface Props {
  config: ActionDialogConfig | null
  onClose: () => void
}

export function ActionDialog({ config, onClose }: Props) {
  const [textVal, setTextVal] = useState('')
  const [tagColor, setTagColor] = useState<string>(TAG_COLOR_PALETTE[0])
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState('')
  const submittingRef = useRef(false)
  const cardRef = useRef<HTMLDivElement | null>(null)
  useModalFocusTrap(cardRef, Boolean(config))

  useEffect(() => {
    if (!config) {
      submittingRef.current = false
      setSubmitting(false)
      setError('')
      return
    }
    submittingRef.current = false
    setSubmitting(false)
    setError('')
    if (config.kind === 'prompt') {
      setTextVal(config.defaultValue ?? '')
    } else if (config.kind === 'tag') {
      setTextVal(config.defaultName ?? '')
      setTagColor(config.defaultColor || TAG_COLOR_PALETTE[0])
    } else {
      setTextVal('')
    }
  }, [config])

  useEffect(() => {
    if (!config) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing) {
        e.stopPropagation()
        e.stopImmediatePropagation()
        if (!submittingRef.current) {
          onClose()
        }
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [config, onClose])

  if (!config) return null

  const handleConfirm = async () => {
    if (config.kind !== 'confirm' || submittingRef.current) return
    submittingRef.current = true
    setSubmitting(true)
    setError('')
    try {
      await config.onConfirm()
      onClose()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err) || '操作失败')
    } finally {
      submittingRef.current = false
      setSubmitting(false)
    }
  }

  const handleFormSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (submittingRef.current) return
    const trimmed = config.kind === 'prompt' && config.inputType === 'password' ? textVal : textVal.trim()
    if (!trimmed) {
      setError('请输入内容')
      return
    }
    if (config.kind === 'prompt') {
      if (config.minLength && trimmed.length < config.minLength) {
        setError(`长度不能少于 ${config.minLength} 个字符`)
        return
      }
      if (config.maxLength && trimmed.length > config.maxLength) {
        setError(`长度不能超过 ${config.maxLength} 个字符`)
        return
      }
    }
    submittingRef.current = true
    setSubmitting(true)
    setError('')
    try {
      if (config.kind === 'prompt') {
        await config.onSubmit(trimmed)
      } else if (config.kind === 'tag') {
        await config.onSubmit(trimmed, tagColor)
      }
      onClose()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err) || '操作失败')
    } finally {
      submittingRef.current = false
      setSubmitting(false)
    }
  }

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={config.title}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !submitting) {
          onClose()
        }
      }}
      className="fixed inset-0 z-[60] flex items-center justify-center bg-black/50 p-4 backdrop-blur-[1px]"
    >
      <div
        ref={cardRef}
        className="w-full max-w-md rounded-2xl border border-stone-200 bg-white p-5 shadow-2xl dark:border-zinc-800 dark:bg-zinc-900"
      >
        <div className="mb-3 flex items-center justify-between gap-2">
          <h2 className="text-base font-semibold text-stone-900 dark:text-zinc-100">{config.title}</h2>
          <button
            type="button"
            disabled={submitting}
            onClick={onClose}
            aria-label="关闭弹窗"
            className="rounded-lg p-1 text-stone-400 hover:bg-stone-100 hover:text-stone-700 disabled:opacity-50 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {config.kind === 'confirm' ? (
          <div className="space-y-4">
            {config.description && (
              <p className="text-sm leading-relaxed text-stone-600 dark:text-zinc-300">{config.description}</p>
            )}
            {error && (
              <div className="rounded-lg bg-red-50 px-3 py-2 text-xs text-red-700 dark:bg-red-950/40 dark:text-red-300">
                {error}
              </div>
            )}
            <div className="flex justify-end gap-2 pt-1">
              <button
                type="button"
                autoFocus={Boolean(config.danger)}
                disabled={submitting}
                onClick={onClose}
                className="rounded-xl border border-stone-200 px-3.5 py-2 text-xs font-medium text-stone-600 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
              >
                {config.cancelLabel ?? '取消'}
              </button>
              <button
                type="button"
                autoFocus={!config.danger}
                disabled={submitting}
                onClick={() => void handleConfirm()}
                className={`inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-medium text-white disabled:opacity-50 ${
                  config.danger ? 'bg-red-600 hover:bg-red-700' : 'bg-teal-600 hover:bg-teal-700'
                }`}
              >
                {submitting && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {config.confirmLabel ?? '确认'}
              </button>
            </div>
          </div>
        ) : (
          <form onSubmit={(e) => void handleFormSubmit(e)} className="space-y-4">
            {config.kind === 'prompt' && config.description && (
              <p className="text-xs leading-relaxed text-stone-500 dark:text-zinc-400">{config.description}</p>
            )}
            <div>
              {config.kind === 'prompt' && config.label && (
                <label className="mb-1.5 block text-xs font-medium text-stone-600 dark:text-zinc-400">
                  {config.label}
                </label>
              )}
              {config.kind === 'tag' && (
                <label className="mb-1.5 block text-xs font-medium text-stone-600 dark:text-zinc-400">
                  标签名称
                </label>
              )}
              <input
                type={config.kind === 'prompt' ? (config.inputType ?? 'text') : 'text'}
                value={textVal}
                onChange={(e) => setTextVal(e.target.value)}
                placeholder={config.kind === 'prompt' ? config.placeholder : '输入标签名称'}
                minLength={config.kind === 'prompt' ? config.minLength : undefined}
                maxLength={config.kind === 'prompt' ? config.maxLength : 40}
                autoFocus
                disabled={submitting}
                className="w-full rounded-xl border border-stone-300 bg-white px-3 py-2 text-sm text-stone-900 outline-none focus:border-teal-600 disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-100"
              />
            </div>

            {config.kind === 'tag' && (
              <div>
                <div className="mb-1.5 flex items-center justify-between text-xs font-medium text-stone-600 dark:text-zinc-400">
                  <span>标签颜色</span>
                  <span className="inline-flex items-center gap-1.5 font-mono text-[11px] text-stone-500">
                    <span className="h-2.5 w-2.5 rounded-full" style={{ backgroundColor: tagColor }} />
                    {tagColor}
                  </span>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  {TAG_COLOR_PALETTE.map((c) => {
                    const active = tagColor.toLowerCase() === c.toLowerCase()
                    return (
                      <button
                        key={c}
                        type="button"
                        data-theme-swatch="true"
                        onClick={() => setTagColor(c)}
                        title={c}
                        aria-label={`选择颜色 ${c}`}
                        aria-pressed={active}
                        style={{ backgroundColor: c }}
                        className={`h-6 w-6 rounded-full transition hover:scale-110 ${
                          active ? 'ring-2 ring-teal-600 ring-offset-2 dark:ring-offset-zinc-900' : 'opacity-80 hover:opacity-100'
                        }`}
                      />
                    )
                  })}
                </div>
              </div>
            )}

            {error && (
              <div className="rounded-lg bg-red-50 px-3 py-2 text-xs text-red-700 dark:bg-red-950/40 dark:text-red-300">
                {error}
              </div>
            )}

            <div className="flex justify-end gap-2 pt-1">
              <button
                type="button"
                disabled={submitting}
                onClick={onClose}
                className="rounded-xl border border-stone-200 px-3.5 py-2 text-xs font-medium text-stone-600 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
              >
                {config.cancelLabel ?? '取消'}
              </button>
              <button
                type="submit"
                disabled={submitting}
                className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-4 py-2 text-xs font-medium text-white hover:bg-teal-700 disabled:opacity-50"
              >
                {submitting && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {config.confirmLabel ?? '确定'}
              </button>
            </div>
          </form>
        )}
      </div>
    </div>
  )
}
