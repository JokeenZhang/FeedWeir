import { Archive, Check, Eye, Filter, Loader2, Pencil, Play, Plus, ShieldAlert, Trash2, X } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from '../api/client'
import type {
  ArchiveRuleMatchField,
  ArchiveRuleMatchType,
  ArchiveRulePreviewResult,
  Feed,
  FeedArchiveRule,
} from '../types'
import { clientLog } from '../utils/logger'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'
import { formatRelativeTime } from '../utils/viewConfig'

interface Props {
  feed: Feed | null
  onClose: () => void
  onChanged: () => void
  onViewArchivedEntries?: (feed: Feed) => void
}

const MATCH_FIELD_LABELS: Record<ArchiveRuleMatchField, string> = {
  title: '标题',
  title_summary: '标题与摘要',
  content: '正文全文',
  author: '作者',
  url: '链接 URL',
}

const MATCH_TYPE_LABELS: Record<ArchiveRuleMatchType, string> = {
  keywords: '包含关键词',
  regex: '正则表达式',
}

interface RuleDraft {
  name: string
  match_field: ArchiveRuleMatchField
  match_type: ArchiveRuleMatchType
  pattern: string
  max_content_chars: string
  mark_read: boolean
  enabled: boolean
}

const EMPTY_DRAFT: RuleDraft = {
  name: '',
  match_field: 'title',
  match_type: 'keywords',
  pattern: '',
  max_content_chars: '',
  mark_read: true,
  enabled: true,
}

export function FeedArchiveRulesModal({ feed, onClose, onChanged, onViewArchivedEntries }: Props) {
  const cardRef = useRef<HTMLDivElement | null>(null)
  useModalFocusTrap(cardRef, Boolean(feed))

  const [rules, setRules] = useState<FeedArchiveRule[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const [editorOpen, setEditorOpen] = useState(false)
  const [editingRuleId, setEditingRuleId] = useState<number | null>(null)
  const [draft, setDraft] = useState<RuleDraft>(EMPTY_DRAFT)
  const [saving, setSaving] = useState(false)
  const [busyRuleId, setBusyRuleId] = useState<number | null>(null)
  const [confirmDeleteId, setConfirmDeleteId] = useState<number | null>(null)

  const [previewing, setPreviewing] = useState(false)
  const [previewScope, setPreviewScope] = useState<'draft' | 'all' | null>(null)
  const [previewResult, setPreviewResult] = useState<ArchiveRulePreviewResult | null>(null)

  const [confirmApply, setConfirmApply] = useState(false)
  const [applying, setApplying] = useState(false)
  const [lastAppliedCount, setLastAppliedCount] = useState<number | null>(null)
  const loadSeqRef = useRef(0)
  const feedId = feed?.id ?? null

  const loadRules = useCallback(async (targetFeedId: number) => {
    const seq = ++loadSeqRef.current
    setLoading(true)
    setError('')
    try {
      const res = await api.listFeedArchiveRules(targetFeedId)
      if (seq !== loadSeqRef.current) return
      setRules(res.rules || [])
    } catch (err) {
      if (seq !== loadSeqRef.current) return
      const msg = (err as Error)?.message || '加载低噪折叠规则失败'
      clientLog.warn('archive-rules', `list rules failed: ${msg}`)
      setError(msg)
    } finally {
      if (seq === loadSeqRef.current) {
        setLoading(false)
      }
    }
  }, [])

  useEffect(() => {
    if (!feedId) {
      loadSeqRef.current += 1
      return
    }
    setRules([])
    setError('')
    setNotice('')
    setEditorOpen(false)
    setEditingRuleId(null)
    setDraft(EMPTY_DRAFT)
    setConfirmDeleteId(null)
    setPreviewResult(null)
    setPreviewScope(null)
    setConfirmApply(false)
    setLastAppliedCount(null)
    void loadRules(feedId)
  }, [feedId, loadRules])

  useEffect(() => {
    if (!feed) return
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.isComposing || e.keyCode === 229) return
      if (e.key === 'Escape' && !saving && !applying) {
        e.preventDefault()
        e.stopPropagation()
        e.stopImmediatePropagation()
        if (confirmApply) {
          setConfirmApply(false)
        } else if (editorOpen) {
          setEditorOpen(false)
          setEditingRuleId(null)
        } else {
          onClose()
        }
      }
    }
    window.addEventListener('keydown', onKeyDown, true)
    return () => window.removeEventListener('keydown', onKeyDown, true)
  }, [feed, saving, applying, confirmApply, editorOpen, onClose])

  if (!feed) return null

  const enabledCount = rules.filter((r) => r.enabled).length

  const parseMaxChars = (raw: string): number | null => {
    const trimmed = raw.trim()
    if (!trimmed) return 0
    const num = Number(trimmed)
    if (!Number.isInteger(num) || num < 0 || num > 100000) return null
    return num
  }

  const openCreateForm = () => {
    setEditingRuleId(null)
    setDraft(EMPTY_DRAFT)
    setEditorOpen(true)
    setConfirmDeleteId(null)
    setError('')
    setNotice('')
  }

  const openEditForm = (rule: FeedArchiveRule) => {
    setEditingRuleId(rule.id)
    setDraft({
      name: rule.name,
      match_field: rule.match_field,
      match_type: rule.match_type,
      pattern: rule.pattern,
      max_content_chars: rule.max_content_chars > 0 ? String(rule.max_content_chars) : '',
      mark_read: rule.mark_read,
      enabled: rule.enabled,
    })
    setEditorOpen(true)
    setConfirmDeleteId(null)
    setError('')
    setNotice('')
  }

  const handleSaveRule = async (e: React.FormEvent) => {
    e.preventDefault()
    const maxChars = parseMaxChars(draft.max_content_chars)
    if (maxChars === null) {
      setError('短文字数上限须为 0 ~ 100000 之间的整数')
      return
    }
    if (!draft.pattern.trim() && maxChars === 0) {
      setError('请至少填写关键词/正则表达式，或设置短文字数上限')
      return
    }
    setSaving(true)
    setError('')
    setNotice('')
    try {
      if (editingRuleId !== null) {
        const updated = await api.updateFeedArchiveRule(feed.id, editingRuleId, {
          name: draft.name.trim(),
          match_field: draft.match_field,
          match_type: draft.match_type,
          pattern: draft.pattern.trim(),
          max_content_chars: maxChars,
          mark_read: draft.mark_read,
          enabled: draft.enabled,
        })
        setRules((prev) => prev.map((r) => (r.id === updated.id ? updated : r)))
        setNotice(`已更新规则「${updated.name}」`)
      } else {
        const created = await api.createFeedArchiveRule(feed.id, {
          name: draft.name.trim(),
          match_field: draft.match_field,
          match_type: draft.match_type,
          pattern: draft.pattern.trim(),
          max_content_chars: maxChars,
          mark_read: draft.mark_read,
          enabled: draft.enabled,
        })
        setRules((prev) => [...prev, created])
        setNotice(`已新增规则「${created.name}」`)
      }
      setEditorOpen(false)
      setEditingRuleId(null)
      setDraft(EMPTY_DRAFT)
      setPreviewResult(null)
      setPreviewScope(null)
      setConfirmApply(false)
      onChanged()
    } catch (err) {
      setError((err as Error)?.message || '保存低噪折叠规则失败')
    } finally {
      setSaving(false)
    }
  }

  const handleToggleRuleEnabled = async (rule: FeedArchiveRule) => {
    setBusyRuleId(rule.id)
    setError('')
    setNotice('')
    try {
      const updated = await api.updateFeedArchiveRule(feed.id, rule.id, { enabled: !rule.enabled })
      setRules((prev) => prev.map((r) => (r.id === updated.id ? updated : r)))
      setConfirmApply(false)
      onChanged()
    } catch (err) {
      setError((err as Error)?.message || '更新规则状态失败')
    } finally {
      setBusyRuleId(null)
    }
  }

  const handleDeleteRule = async (rule: FeedArchiveRule) => {
    setBusyRuleId(rule.id)
    setError('')
    setNotice('')
    try {
      await api.deleteFeedArchiveRule(feed.id, rule.id)
      setRules((prev) => prev.filter((r) => r.id !== rule.id))
      setConfirmDeleteId(null)
      if (editingRuleId === rule.id) {
        setEditorOpen(false)
        setEditingRuleId(null)
      }
      setConfirmApply(false)
      setNotice(`已删除规则「${rule.name}」`)
      onChanged()
    } catch (err) {
      setError((err as Error)?.message || '删除规则失败')
    } finally {
      setBusyRuleId(null)
    }
  }

  const handlePreviewDraft = async () => {
    const maxChars = parseMaxChars(draft.max_content_chars)
    if (maxChars === null) {
      setError('短文字数上限须为 0 ~ 100000 之间的整数')
      return
    }
    if (!draft.pattern.trim() && maxChars === 0) {
      setError('请先填写关键词/正则或短文字数条件再预览')
      return
    }
    setPreviewing(true)
    setError('')
    try {
      const res = await api.previewFeedArchiveRules(feed.id, {
        name: draft.name.trim(),
        match_field: draft.match_field,
        match_type: draft.match_type,
        pattern: draft.pattern.trim(),
        max_content_chars: maxChars,
        mark_read: draft.mark_read,
      })
      setPreviewScope('draft')
      setPreviewResult(res)
    } catch (err) {
      setError((err as Error)?.message || '预览命中失败')
    } finally {
      setPreviewing(false)
    }
  }

  const handlePreviewAllEnabled = async (openApplyConfirm = false) => {
    setPreviewing(true)
    setError('')
    setNotice('')
    try {
      const res = await api.previewFeedArchiveRules(feed.id)
      setPreviewScope('all')
      setPreviewResult(res)
      if (openApplyConfirm) {
        if (res.matched_count > 0) {
          setConfirmApply(true)
        } else {
          setConfirmApply(false)
          setNotice('当前已启用规则未命中任何历史未保护文章')
        }
      }
    } catch (err) {
      setError((err as Error)?.message || '预览命中失败')
    } finally {
      setPreviewing(false)
    }
  }

  const handleApplyRules = async () => {
    setApplying(true)
    setError('')
    setNotice('')
    try {
      const res = await api.applyFeedArchiveRules(feed.id)
      setConfirmApply(false)
      setPreviewResult(null)
      setPreviewScope(null)
      setLastAppliedCount(res.archived_count)
      setNotice(
        res.archived_count > 0
          ? `已按规则折叠 ${res.archived_count} 篇低信息量文章（受保护文章已自动跳过）`
          : '没有需要折叠的匹配文章',
      )
      onChanged()
    } catch (err) {
      setError((err as Error)?.message || '执行低噪折叠规则失败')
    } finally {
      setApplying(false)
    }
  }

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="低噪折叠规则"
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !saving && !applying) onClose()
      }}
    >
      <div
        ref={cardRef}
        className="flex max-h-[88vh] w-full max-w-2xl flex-col overflow-hidden rounded-2xl border border-stone-200 bg-white shadow-2xl dark:border-zinc-800 dark:bg-zinc-900"
      >
        {/* Header */}
        <div className="flex items-start justify-between gap-3 border-b border-stone-200 px-5 py-4 dark:border-zinc-800">
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <Filter className="h-4 w-4 shrink-0 text-teal-600 dark:text-teal-400" />
              <h2 className="text-base font-semibold text-stone-900 dark:text-zinc-100">低噪折叠规则</h2>
            </div>
            <p className="mt-0.5 truncate text-xs text-stone-500 dark:text-zinc-400">
              订阅源：{feed.title}
              {(feed.archived_entry_count ?? 0) > 0 && ` · 当前已折叠 ${feed.archived_entry_count} 篇`}
            </p>
          </div>
          <button
            type="button"
            disabled={saving || applying}
            onClick={onClose}
            aria-label="关闭"
            className="rounded-lg p-1 text-stone-500 hover:bg-stone-100 disabled:opacity-50 dark:hover:bg-zinc-800"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        {/* Body */}
        <div className="flex-1 space-y-4 overflow-y-auto px-5 py-4 text-sm">
          <div className="flex items-start gap-2 rounded-xl border border-stone-200/80 bg-stone-50/80 px-3 py-2.5 text-xs text-stone-600 dark:border-zinc-800 dark:bg-zinc-950/60 dark:text-zinc-400">
            <ShieldAlert className="mt-0.5 h-4 w-4 shrink-0 text-teal-600 dark:text-teal-400" />
            <p className="leading-relaxed">
              命中启用规则的新文章将在抓取时自动低噪折叠，不计入未读且跳过自动全文抓取；你随时可在该订阅源的「已折叠」标签或全局搜索中找回并恢复。
              已加入<strong className="font-medium text-stone-800 dark:text-zinc-200">稍后阅读、标签、划线批注、双链或永久珍藏</strong>的受保护文章绝不会被批量规则隐藏。
            </p>
          </div>

          {error && (
            <div className="rounded-xl border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700 dark:border-red-900/60 dark:bg-red-950/40 dark:text-red-300">
              {error}
            </div>
          )}

          {notice && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-teal-200 bg-teal-50/80 px-3 py-2 text-xs text-teal-800 dark:border-teal-900/60 dark:bg-teal-950/40 dark:text-teal-200">
              <span>{notice}</span>
              {lastAppliedCount !== null && lastAppliedCount > 0 && onViewArchivedEntries && (
                <button
                  type="button"
                  onClick={() => {
                    onClose()
                    onViewArchivedEntries(feed)
                  }}
                  className="shrink-0 font-medium text-teal-700 hover:underline dark:text-teal-300"
                >
                  查看已折叠文章 →
                </button>
              )}
            </div>
          )}

          {/* Rules List */}
          <div>
            <div className="mb-2 flex items-center justify-between">
              <span className="text-xs font-semibold text-stone-600 dark:text-zinc-300">
                已配置规则（{rules.length} 条，启用 {enabledCount} 条）
              </span>
              {!editorOpen && (
                <button
                  type="button"
                  onClick={openCreateForm}
                  disabled={rules.length >= 30}
                  className="inline-flex items-center gap-1 rounded-lg bg-teal-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-teal-700 disabled:opacity-50"
                >
                  <Plus className="h-3.5 w-3.5" />
                  新增规则
                </button>
              )}
            </div>

            {loading ? (
              <div className="flex items-center justify-center gap-2 py-8 text-xs text-stone-400">
                <Loader2 className="h-4 w-4 animate-spin" />
                正在加载规则…
              </div>
            ) : rules.length === 0 ? (
              <div className="rounded-xl border border-dashed border-stone-200 px-4 py-6 text-center text-xs text-stone-500 dark:border-zinc-800 dark:text-zinc-400">
                <p>当前订阅源还没有配置低噪折叠规则</p>
                <p className="mt-1 text-[11px] opacity-80">例如按标题关键词过滤「推广」「周报摘要」「打卡」，或折叠字数过少的短讯</p>
                {!editorOpen && (
                  <button
                    type="button"
                    onClick={openCreateForm}
                    className="mt-3 inline-flex items-center gap-1 rounded-lg border border-teal-300 bg-teal-50 px-3 py-1.5 text-xs font-medium text-teal-700 hover:bg-teal-100 dark:border-teal-800 dark:bg-teal-950/50 dark:text-teal-300"
                  >
                    <Plus className="h-3.5 w-3.5" />
                    创建第一条规则
                  </button>
                )}
              </div>
            ) : (
              <div className="space-y-2">
                {rules.map((rule) => {
                  const isBusy = busyRuleId === rule.id
                  const isDeleting = confirmDeleteId === rule.id
                  return (
                    <div
                      key={rule.id}
                      className={`rounded-xl border px-3 py-2.5 transition ${
                        rule.enabled
                          ? 'border-stone-200 bg-white dark:border-zinc-800 dark:bg-zinc-900'
                          : 'border-stone-200/70 bg-stone-50/70 opacity-70 dark:border-zinc-800/70 dark:bg-zinc-950/40'
                      }`}
                    >
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="truncate font-medium text-stone-900 dark:text-zinc-100">{rule.name}</span>
                            <span className="rounded bg-stone-100 px-1.5 py-0.5 text-[10px] font-medium text-stone-600 dark:bg-zinc-800 dark:text-zinc-300">
                              {MATCH_FIELD_LABELS[rule.match_field]} · {MATCH_TYPE_LABELS[rule.match_type]}
                            </span>
                            {rule.max_content_chars > 0 && (
                              <span className="rounded bg-amber-50 px-1.5 py-0.5 text-[10px] font-medium text-amber-800 dark:bg-amber-950/50 dark:text-amber-300">
                                少于 {rule.max_content_chars} 字
                              </span>
                            )}
                            {rule.mark_read && (
                              <span className="rounded bg-teal-50 px-1.5 py-0.5 text-[10px] font-medium text-teal-700 dark:bg-teal-950/50 dark:text-teal-300">
                                同时标已读
                              </span>
                            )}
                          </div>
                          {rule.pattern && (
                            <p className="mt-1 break-all font-mono text-[11px] text-stone-500 dark:text-zinc-400">
                              {rule.pattern}
                            </p>
                          )}
                        </div>
                        <div className="flex shrink-0 items-center gap-1">
                          <button
                            type="button"
                            disabled={isBusy}
                            onClick={() => void handleToggleRuleEnabled(rule)}
                            title={rule.enabled ? '点击停用此规则' : '点击启用此规则'}
                            className={`rounded-lg border px-2 py-1 text-[11px] font-medium transition disabled:opacity-50 ${
                              rule.enabled
                                ? 'border-teal-300 bg-teal-50 text-teal-700 hover:bg-teal-100 dark:border-teal-800 dark:bg-teal-950/50 dark:text-teal-300'
                                : 'border-stone-200 bg-white text-stone-500 hover:bg-stone-100 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-400'
                            }`}
                          >
                            {rule.enabled ? '已启用' : '已停用'}
                          </button>
                          <button
                            type="button"
                            disabled={isBusy}
                            onClick={() => openEditForm(rule)}
                            title="编辑规则"
                            aria-label={`编辑规则 ${rule.name}`}
                            className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 hover:text-stone-800 disabled:opacity-50 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
                          >
                            <Pencil className="h-3.5 w-3.5" />
                          </button>
                          {isDeleting ? (
                            <div className="flex items-center gap-1">
                              <button
                                type="button"
                                disabled={isBusy}
                                onClick={() => void handleDeleteRule(rule)}
                                className="rounded-lg bg-red-600 px-2 py-1 text-[11px] font-medium text-white hover:bg-red-700 disabled:opacity-50"
                              >
                                确认删除
                              </button>
                              <button
                                type="button"
                                disabled={isBusy}
                                onClick={() => setConfirmDeleteId(null)}
                                className="rounded-lg border border-stone-200 px-1.5 py-1 text-[11px] text-stone-600 hover:bg-stone-100 dark:border-zinc-700 dark:text-zinc-300"
                              >
                                取消
                              </button>
                            </div>
                          ) : (
                            <button
                              type="button"
                              disabled={isBusy}
                              onClick={() => setConfirmDeleteId(rule.id)}
                              title="删除规则"
                              aria-label={`删除规则 ${rule.name}`}
                              className="rounded-lg p-1.5 text-stone-400 hover:bg-red-50 hover:text-red-600 disabled:opacity-50 dark:hover:bg-red-950/40 dark:hover:text-red-400"
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </button>
                          )}
                        </div>
                      </div>
                    </div>
                  )
                })}
              </div>
            )}
          </div>

          {/* Create / Edit Rule Form */}
          {editorOpen && (
            <form
              onSubmit={handleSaveRule}
              className="space-y-3 rounded-xl border border-teal-200/80 bg-stone-50/80 p-4 dark:border-teal-900/60 dark:bg-zinc-950/60"
            >
              <div className="flex items-center justify-between">
                <h3 className="text-xs font-semibold text-stone-800 dark:text-zinc-200">
                  {editingRuleId !== null ? '编辑低噪折叠规则' : '新建低噪折叠规则'}
                </h3>
                <button
                  type="button"
                  disabled={saving}
                  onClick={() => {
                    setEditorOpen(false)
                    setEditingRuleId(null)
                  }}
                  className="text-xs text-stone-500 hover:text-stone-700 dark:text-zinc-400 dark:hover:text-zinc-200"
                >
                  取消
                </button>
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                <div>
                  <label className="mb-1 block text-xs text-stone-500 dark:text-zinc-400">规则名称（可选）</label>
                  <input
                    type="text"
                    value={draft.name}
                    onChange={(e) => setDraft((d) => ({ ...d, name: e.target.value }))}
                    placeholder="留空自动生成"
                    className="w-full rounded-lg border border-stone-300 bg-white px-2.5 py-1.5 text-xs outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-900"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500 dark:text-zinc-400">匹配范围</label>
                  <select
                    value={draft.match_field}
                    onChange={(e) => setDraft((d) => ({ ...d, match_field: e.target.value as ArchiveRuleMatchField }))}
                    className="w-full rounded-lg border border-stone-300 bg-white px-2.5 py-1.5 text-xs outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-900"
                  >
                    <option value="title">标题（默认）</option>
                    <option value="title_summary">标题与摘要</option>
                    <option value="content">正文全文</option>
                    <option value="author">作者</option>
                    <option value="url">链接 URL</option>
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500 dark:text-zinc-400">匹配方式</label>
                  <select
                    value={draft.match_type}
                    onChange={(e) => setDraft((d) => ({ ...d, match_type: e.target.value as ArchiveRuleMatchType }))}
                    className="w-full rounded-lg border border-stone-300 bg-white px-2.5 py-1.5 text-xs outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-900"
                  >
                    <option value="keywords">包含关键词（不区分大小写）</option>
                    <option value="regex">正则表达式（RE2）</option>
                  </select>
                </div>
              </div>

              <div>
                <label className="mb-1 block text-xs text-stone-500 dark:text-zinc-400">
                  {draft.match_type === 'keywords'
                    ? '关键词（支持逗号或换行分隔多个词，任一命中即匹配；仅按字数过滤时可留空）'
                    : '正则表达式（Go RE2 语法，如 (?i)^每日简讯|推广）'}
                </label>
                <textarea
                  rows={2}
                  value={draft.pattern}
                  onChange={(e) => setDraft((d) => ({ ...d, pattern: e.target.value }))}
                  placeholder={
                    draft.match_type === 'keywords'
                      ? '例如：广告, 推广, 限时优惠, 每日打卡'
                      : '例如：(?i)(sponsored|promo|每日签到)'
                  }
                  className="w-full rounded-lg border border-stone-300 bg-white px-2.5 py-1.5 font-mono text-xs outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-900"
                />
              </div>

              <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="flex items-center gap-2 text-xs text-stone-600 dark:text-zinc-300">
                  <span>可选辅助条件：正文/摘要少于</span>
                  <input
                    type="number"
                    min={0}
                    max={100000}
                    value={draft.max_content_chars}
                    onChange={(e) => setDraft((d) => ({ ...d, max_content_chars: e.target.value }))}
                    placeholder="不限"
                    className="w-20 rounded-lg border border-stone-300 bg-white px-2 py-1 text-xs outline-none focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-900"
                  />
                  <span>字</span>
                </div>
                <label className="flex cursor-pointer items-center gap-1.5 text-xs text-stone-700 dark:text-zinc-300">
                  <input
                    type="checkbox"
                    checked={draft.mark_read}
                    onChange={(e) => setDraft((d) => ({ ...d, mark_read: e.target.checked }))}
                  />
                  <span>命中后同时标记为已读</span>
                </label>
              </div>

              <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
                <button
                  type="button"
                  disabled={saving || previewing}
                  onClick={() => void handlePreviewDraft()}
                  className="inline-flex items-center gap-1 rounded-lg border border-stone-300 bg-white px-3 py-1.5 text-xs font-medium text-stone-700 hover:bg-stone-100 disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 dark:hover:bg-zinc-700"
                >
                  {previewing && previewScope === 'draft' ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Eye className="h-3.5 w-3.5" />
                  )}
                  预览命中
                </button>
                <button
                  type="submit"
                  disabled={saving}
                  className="inline-flex items-center gap-1 rounded-lg bg-teal-600 px-3.5 py-1.5 text-xs font-medium text-white hover:bg-teal-700 disabled:opacity-50"
                >
                  {saving ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Check className="h-3.5 w-3.5" />}
                  {editingRuleId !== null ? '保存修改' : '保存规则'}
                </button>
              </div>
            </form>
          )}

          {/* Live Preview Result */}
          {previewResult && (
            <div className="rounded-xl border border-stone-200 bg-stone-50/70 p-3.5 text-xs dark:border-zinc-800 dark:bg-zinc-950/60">
              <div className="mb-2 flex items-center justify-between gap-2">
                <span className="font-medium text-stone-800 dark:text-zinc-200">
                  {previewScope === 'draft' ? '当前草稿规则预览' : '全部启用规则预览'}：扫描 {previewResult.evaluated_count} 篇未保护文章，命中{' '}
                  <span className="font-semibold text-teal-700 dark:text-teal-300">{previewResult.matched_count}</span> 篇
                </span>
                <button
                  type="button"
                  onClick={() => {
                    setPreviewResult(null)
                    setPreviewScope(null)
                    setConfirmApply(false)
                  }}
                  className="text-stone-400 hover:text-stone-600 dark:hover:text-zinc-200"
                >
                  收起
                </button>
              </div>
              {previewResult.samples.length === 0 ? (
                <p className="text-stone-500 dark:text-zinc-400">当前条件下没有命中的历史未保护文章。</p>
              ) : (
                <ul className="max-h-44 space-y-1 overflow-y-auto divide-y divide-stone-200/60 dark:divide-zinc-800/60">
                  {previewResult.samples.map((s) => (
                    <li key={s.id} className="flex items-center justify-between gap-2 pt-1 first:pt-0">
                      <span className="truncate text-stone-700 dark:text-zinc-300">{s.title || '（无标题）'}</span>
                      <span className="shrink-0 text-[11px] text-stone-400 dark:text-zinc-500">
                        {formatRelativeTime(s.published_at)}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
              {previewResult.matched_count > previewResult.samples.length && (
                <p className="mt-1.5 text-[11px] text-stone-400 dark:text-zinc-500">
                  仅展示最新 {previewResult.samples.length} 条样本，实际共命中 {previewResult.matched_count} 篇。
                </p>
              )}
            </div>
          )}

          {/* Confirm Apply Existing */}
          {confirmApply && previewResult && previewScope === 'all' && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-amber-200 bg-amber-50 px-3.5 py-2.5 text-xs text-amber-900 dark:border-amber-900/60 dark:bg-amber-950/40 dark:text-amber-200">
              <span>
                确认立即将上述 <strong>{previewResult.matched_count}</strong> 篇历史文章低噪折叠吗？（可随时在「已折叠」标签恢复）
              </span>
              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  disabled={applying}
                  onClick={() => setConfirmApply(false)}
                  className="rounded-lg border border-amber-300 bg-white px-2.5 py-1 font-medium text-amber-900 hover:bg-amber-100 dark:border-amber-800 dark:bg-zinc-900 dark:text-amber-200"
                >
                  取消
                </button>
                <button
                  type="button"
                  disabled={applying}
                  onClick={() => void handleApplyRules()}
                  className="inline-flex items-center gap-1 rounded-lg bg-teal-600 px-3 py-1 font-medium text-white hover:bg-teal-700 disabled:opacity-50"
                >
                  {applying && <Loader2 className="h-3 w-3 animate-spin" />}
                  确认折叠 {previewResult.matched_count} 篇
                </button>
              </div>
            </div>
          )}
        </div>

        {/* Footer */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-stone-200 bg-stone-50/70 px-5 py-3 text-xs dark:border-zinc-800 dark:bg-zinc-900/90">
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              disabled={enabledCount === 0 || previewing || applying}
              onClick={() => void handlePreviewAllEnabled(false)}
              className="inline-flex items-center gap-1 rounded-lg border border-stone-300 bg-white px-2.5 py-1.5 font-medium text-stone-700 hover:bg-stone-100 disabled:opacity-45 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 dark:hover:bg-zinc-700"
            >
              {previewing && previewScope === 'all' ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Eye className="h-3.5 w-3.5" />
              )}
              预览启用规则
            </button>
            <button
              type="button"
              disabled={enabledCount === 0 || previewing || applying}
              onClick={() => void handlePreviewAllEnabled(true)}
              className="inline-flex items-center gap-1 rounded-lg bg-teal-600 px-3 py-1.5 font-medium text-white hover:bg-teal-700 disabled:opacity-45"
            >
              {applying ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Play className="h-3.5 w-3.5" />}
              立即对已有文章执行规则
            </button>
            {(feed.archived_entry_count ?? 0) > 0 && onViewArchivedEntries && (
              <button
                type="button"
                onClick={() => {
                  onClose()
                  onViewArchivedEntries(feed)
                }}
                className="inline-flex items-center gap-1 rounded-lg px-2 py-1.5 font-medium text-teal-700 hover:bg-teal-50 dark:text-teal-300 dark:hover:bg-teal-950/40"
              >
                <Archive className="h-3.5 w-3.5" />
                查看已折叠 ({feed.archived_entry_count})
              </button>
            )}
          </div>
          <button
            type="button"
            disabled={saving || applying}
            onClick={onClose}
            className="rounded-lg px-3 py-1.5 font-medium text-stone-600 hover:bg-stone-200/70 disabled:opacity-50 dark:text-zinc-300 dark:hover:bg-zinc-800"
          >
            完成
          </button>
        </div>
      </div>
    </div>
  )
}
