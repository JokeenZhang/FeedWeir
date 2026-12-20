import { Bug, Check, Copy, Download, ExternalLink, HelpCircle, Lightbulb, MessageSquarePlus, X } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { isDesktopApp, openExternalURL, readDesktopLogs, saveTextFile } from '../platform/bridge'
import { formatClientLogsText, formatRecentErrorsSummary } from '../utils/logger'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'

interface Props {
  open: boolean
  onClose: () => void
  theme?: string
}

type FeedbackKind = 'bug' | 'enhancement' | 'question'

const GITHUB_REPO_URL = 'https://github.com/JokeenZhang/FeedWeir'

const KIND_OPTIONS: Array<{
  id: FeedbackKind
  label: string
  hint: string
  placeholder: string
  bodyTemplate: string
  Icon: typeof Bug
}> = [
  {
    id: 'bug',
    label: '问题反馈',
    hint: 'Bug 或异常行为',
    placeholder: '例如：切换订阅源时列表出现短暂卡顿',
    bodyTemplate: '### 问题描述\n请描述遇到的问题与复现步骤：\n\n### 期望行为\n',
    Icon: Bug,
  },
  {
    id: 'enhancement',
    label: '功能建议',
    hint: '体验优化或新特性',
    placeholder: '例如：希望增加自定义阅读主题预设',
    bodyTemplate: '### 希望改进或新增的功能\n\n### 使用场景\n',
    Icon: Lightbulb,
  },
  {
    id: 'question',
    label: '使用咨询',
    hint: '部署、同步或用法疑问',
    placeholder: '例如：关于多客户端同步冲突的疑问',
    bodyTemplate: '### 咨询内容\n',
    Icon: HelpCircle,
  },
]

export function FeedbackModal({ open, onClose, theme = 'auto' }: Props) {
  const cardRef = useRef<HTMLDivElement | null>(null)
  useModalFocusTrap(cardRef, open)
  const [kind, setKind] = useState<FeedbackKind>('bug')
  const [title, setTitle] = useState('')
  const [desc, setDesc] = useState('')
  const [includeEnv, setIncludeEnv] = useState(true)
  const [includeErrors, setIncludeErrors] = useState(true)
  const [copiedEnv, setCopiedEnv] = useState(false)
  const [exportingLogs, setExportingLogs] = useState(false)
  const [confirmDiscard, setConfirmDiscard] = useState(false)

  useEffect(() => {
    if (!open) setConfirmDiscard(false)
  }, [open])

  const isDirty = Boolean(title.trim() || desc.trim())
  const requestClose = useCallback(() => {
    if (isDirty && !confirmDiscard) {
      setConfirmDiscard(true)
      return
    }
    setConfirmDiscard(false)
    onClose()
  }, [isDirty, confirmDiscard, onClose])

  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing) {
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
  }, [open, confirmDiscard, requestClose])

  const envInfo = useMemo(() => {
    if (!open || typeof window === 'undefined' || typeof navigator === 'undefined') {
      return ''
    }
    const clientMode = isDesktopApp() ? 'Desktop (Tauri)' : 'Web PWA'
    const viewport = `${window.innerWidth}x${window.innerHeight}`
    const ua = navigator.userAgent
    return [
      `- 运行环境: ${clientMode}`,
      `- 外观主题: ${theme}`,
      `- 视口尺寸: ${viewport}`,
      `- User-Agent: ${ua}`,
    ].join('\n')
  }, [theme, open])

  const recentErrorsSummary = useMemo(() => (open ? formatRecentErrorsSummary(10) : ''), [open])

  if (!open) return null

  const activeKindMeta = KIND_OPTIONS.find((item) => item.id === kind) ?? KIND_OPTIONS[0]

  const buildIssueURL = () => {
    const params = new URLSearchParams()
    params.set('labels', kind)
    if (title.trim()) {
      params.set('title', title.trim())
    }
    const parts: string[] = []
    if (desc.trim()) {
      parts.push('### 问题描述 / 建议内容\n' + desc.trim())
    } else {
      parts.push(activeKindMeta.bodyTemplate)
    }
    if (includeEnv && envInfo) {
      parts.push('### 运行环境（已脱敏）\n' + envInfo)
    }
    if (includeErrors && recentErrorsSummary) {
      parts.push('### 近期客户端错误摘要（已脱敏）\n' + recentErrorsSummary)
    }
    params.set('body', parts.join('\n\n'))
    return `${GITHUB_REPO_URL}/issues/new?${params.toString()}`
  }

  const handleExportLogs = async () => {
    setExportingLogs(true)
    try {
      const desktopLogs = isDesktopApp() ? await readDesktopLogs(500) : ''
      const content = formatClientLogsText(desktopLogs)
      const ts = new Date().toISOString().replace(/[:.]/g, '-').slice(0, 19)
      await saveTextFile(`feedweir-client-logs-${ts}.log`, content)
    } finally {
      setExportingLogs(false)
    }
  }

  const handleCopyEnv = async () => {
    if (!envInfo) return
    try {
      await navigator.clipboard.writeText(envInfo)
      setCopiedEnv(true)
      setTimeout(() => setCopiedEnv(false), 1500)
    } catch {
      // ignore clipboard errors
    }
  }

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    openExternalURL(buildIssueURL())
    setTitle('')
    setDesc('')
    onClose()
  }

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="反馈与建议"
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-[1px]"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) requestClose()
      }}
    >
      <div
        ref={cardRef}
        className="max-h-[90vh] w-full max-w-lg overflow-y-auto rounded-2xl border border-stone-200 bg-white p-6 shadow-xl dark:border-zinc-800 dark:bg-zinc-900"
      >
        <div className="mb-4 flex items-center justify-between">
          <div className="flex items-center gap-2">
            <MessageSquarePlus className="h-5 w-5 text-teal-600 dark:text-teal-400" />
            <h2 className="text-base font-semibold">反馈与建议</h2>
          </div>
          <button
            type="button"
            onClick={requestClose}
            aria-label="关闭反馈弹窗"
            className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 dark:hover:bg-zinc-800"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        <form onSubmit={handleSubmit} className="space-y-4 text-sm">
          <div>
            <div className="mb-1.5 text-xs font-medium text-stone-500 dark:text-zinc-400">反馈类型</div>
            <div className="grid grid-cols-3 gap-2">
              {KIND_OPTIONS.map(({ id, label, hint, Icon }) => (
                <button
                  key={id}
                  type="button"
                  onClick={() => setKind(id)}
                  className={`flex flex-col items-start rounded-xl border p-2.5 text-left transition ${
                    kind === id
                      ? 'border-teal-600 bg-teal-50/80 text-teal-800 dark:border-teal-500 dark:bg-teal-950/40 dark:text-teal-200'
                      : 'border-stone-200 hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800/70'
                  }`}
                >
                  <Icon className="mb-1 h-4 w-4" />
                  <span className="text-xs font-semibold">{label}</span>
                  <span className="mt-0.5 text-[11px] opacity-75">{hint}</span>
                </button>
              ))}
            </div>
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-stone-500 dark:text-zinc-400">
              标题（可选，将自动预填到 GitHub Issue）
            </label>
            <input
              type="text"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder={activeKindMeta.placeholder}
              className="w-full rounded-lg border border-stone-300 bg-white px-3 py-2 text-sm outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-800"
            />
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-stone-500 dark:text-zinc-400">
              详细说明（可选）
            </label>
            <textarea
              rows={4}
              value={desc}
              onChange={(e) => setDesc(e.target.value)}
              placeholder="描述复现步骤、预期效果或你的建议…"
              className="w-full rounded-lg border border-stone-300 bg-white px-3 py-2 text-sm outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-800"
            />
          </div>

          <div className="rounded-xl border border-stone-200 bg-stone-50/70 p-3 dark:border-zinc-800 dark:bg-zinc-950/60">
            <div className="flex items-center justify-between gap-2">
              <label className="flex cursor-pointer items-center gap-2 text-xs font-medium text-stone-700 dark:text-zinc-300">
                <input
                  type="checkbox"
                  checked={includeEnv}
                  onChange={(e) => setIncludeEnv(e.target.checked)}
                />
                <span>附带脱敏环境信息（不含账号、密码或服务器地址）</span>
              </label>
              <button
                type="button"
                onClick={() => void handleCopyEnv()}
                className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-[11px] text-stone-500 hover:bg-stone-200/70 dark:text-zinc-400 dark:hover:bg-zinc-800"
              >
                {copiedEnv ? <Check className="h-3 w-3 text-teal-600" /> : <Copy className="h-3 w-3" />}
                {copiedEnv ? '已复制' : '复制'}
              </button>
            </div>
            {includeEnv && envInfo && (
              <pre className="mt-2 overflow-x-auto whitespace-pre-wrap break-all text-[11px] leading-relaxed text-stone-500 dark:text-zinc-400">
                {envInfo}
              </pre>
            )}
            <div className="mt-2.5 flex flex-wrap items-center justify-between gap-2 border-t border-stone-200/80 pt-2.5 dark:border-zinc-800">
              {recentErrorsSummary ? (
                <label className="flex cursor-pointer items-center gap-2 text-xs text-stone-600 dark:text-zinc-300">
                  <input
                    type="checkbox"
                    checked={includeErrors}
                    onChange={(e) => setIncludeErrors(e.target.checked)}
                  />
                  <span>附带近期脱敏错误摘要</span>
                </label>
              ) : (
                <span className="text-[11px] text-stone-400">当前会话暂无前端报错记录</span>
              )}
              <button
                type="button"
                disabled={exportingLogs}
                onClick={() => void handleExportLogs()}
                className="inline-flex items-center gap-1 rounded-md border border-stone-300 bg-white px-2.5 py-1 text-[11px] font-medium text-stone-700 hover:bg-stone-100 disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:bg-zinc-800"
              >
                <Download className="h-3 w-3" />
                {exportingLogs ? '正在导出…' : '导出客户端日志'}
              </button>
            </div>
          </div>

          {confirmDiscard && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-900/60 dark:bg-amber-950/40 dark:text-amber-200">
              <span>已输入反馈内容，确定放弃并关闭吗？</span>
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
                    setTitle('')
                    setDesc('')
                    onClose()
                  }}
                  className="rounded-md bg-red-600 px-2 py-1 font-medium text-white hover:bg-red-700"
                >
                  放弃并关闭
                </button>
              </div>
            </div>
          )}

          <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
            <button
              type="button"
              onClick={() => openExternalURL(`${GITHUB_REPO_URL}/issues`)}
              className="inline-flex items-center gap-1 text-xs text-stone-500 hover:text-teal-600 hover:underline dark:text-zinc-400 dark:hover:text-teal-400"
            >
              <ExternalLink className="h-3.5 w-3.5" />
              查看已有 Issues
            </button>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={requestClose}
                className="rounded-lg px-3.5 py-2 text-stone-600 hover:bg-stone-100 dark:text-zinc-300 dark:hover:bg-zinc-800"
              >
                取消
              </button>
              <button
                type="submit"
                className="inline-flex items-center gap-1.5 rounded-lg bg-teal-600 px-4 py-2 font-medium text-white hover:bg-teal-700"
              >
                <ExternalLink className="h-4 w-4" />
                前往 GitHub 提交 Issue
              </button>
            </div>
          </div>
        </form>
      </div>
    </div>
  )
}
