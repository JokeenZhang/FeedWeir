import {
  Bell,
  Check,
  Filter,
  Loader2,
  Pencil,
  Play,
  Plus,
  Send,
  Trash2,
  X,
} from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../api/client'
import type {
  Feed,
  Folder,
  IngestRule,
  IngestRuleMatchField,
  IngestRuleMatchType,
  IngestRulePreviewResult,
  IngestRuleScopeType,
  IngestWebhookFormat,
  SettingsMap,
} from '../types'
import { clientLog } from '../utils/logger'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'
import { formatRelativeTime, isIMEComposing } from '../utils/viewConfig'

interface Props {
  open: boolean
  folders: Folder[]
  feeds: Feed[]
  settings?: SettingsMap
  metadataReady?: boolean
  crossFeedDedupSupported?: boolean
  onCommitSettings?: (patch: SettingsMap) => Promise<SettingsMap>
  onClose: () => void
  onChanged?: () => void
}

const MATCH_FIELD_LABELS: Record<IngestRuleMatchField, string> = {
  title: '标题',
  title_summary: '标题与摘要',
  content: '正文全文',
  author: '作者',
  url: '链接 URL',
}

const MATCH_TYPE_LABELS: Record<IngestRuleMatchType, string> = {
  contains: '包含关键词',
  exclude: '排除关键词',
  regex: '正则表达式',
}

const WEBHOOK_FORMAT_LABELS: Record<IngestWebhookFormat, string> = {
  json: '通用 JSON',
  feishu: '飞书机器人',
  bark: 'Bark 推送',
  telegram: 'Telegram 消息',
}

interface DraftState {
  name: string
  scope_type: IngestRuleScopeType
  scope_id: number
  priority: string
  match_field: IngestRuleMatchField
  match_type: IngestRuleMatchType
  pattern: string
  action_drop: boolean
  action_mark_read: boolean
  action_archive: boolean
  action_read_later: boolean
  action_pin_media: boolean
  tags_input: string
  webhook_url: string
  clear_webhook: boolean
  webhook_format: IngestWebhookFormat
  stop_on_match: boolean
  enabled: boolean
}

const EMPTY_DRAFT: DraftState = {
  name: '',
  scope_type: 'global',
  scope_id: 0,
  priority: '0',
  match_field: 'title',
  match_type: 'contains',
  pattern: '',
  action_drop: false,
  action_mark_read: true,
  action_archive: false,
  action_read_later: false,
  action_pin_media: false,
  tags_input: '',
  webhook_url: '',
  clear_webhook: false,
  webhook_format: 'json',
  stop_on_match: false,
  enabled: true,
}

function splitTags(raw: string): string[] {
  return raw
    .split(/[,，]+/)
    .map((t) => t.trim())
    .filter(Boolean)
}

export function IngestRulesModal({
  open,
  folders,
  feeds,
  settings,
  metadataReady = false,
  crossFeedDedupSupported = false,
  onCommitSettings,
  onClose,
  onChanged,
}: Props) {
  const cardRef = useRef<HTMLDivElement | null>(null)
  useModalFocusTrap(cardRef, open)

  const [rules, setRules] = useState<IngestRule[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const [editorOpen, setEditorOpen] = useState(false)
  const [editingRule, setEditingRule] = useState<IngestRule | null>(null)
  const [draft, setDraft] = useState<DraftState>(EMPTY_DRAFT)
  const [saving, setSaving] = useState(false)
  const [savingDedup, setSavingDedup] = useState(false)
  const [busyId, setBusyId] = useState<number | null>(null)
  const [testingId, setTestingId] = useState<number | null>(null)
  const [confirmDeleteId, setConfirmDeleteId] = useState<number | null>(null)

  const [previewing, setPreviewing] = useState(false)
  const [previewResult, setPreviewResult] = useState<IngestRulePreviewResult | null>(null)

  const loadSeqRef = useRef(0)
  const mountedRef = useRef(true)
  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  const dedupEnabled = settings?.cross_feed_dedup_enabled === 'true'
  const dedupReason = !metadataReady
    ? '正在同步服务端能力…'
    : !crossFeedDedupSupported || !onCommitSettings
      ? '需升级服务端后可用'
      : savingDedup
        ? '保存中…'
        : ''
  const dedupDisabled = Boolean(savingDedup || !metadataReady || !crossFeedDedupSupported || !onCommitSettings)
  const modalBusy = Boolean(saving || savingDedup || busyId || testingId)

  const folderMap = useMemo(() => new Map(folders.map((f) => [f.id, f.name])), [folders])
  const feedMap = useMemo(() => new Map(feeds.map((f) => [f.id, f.title])), [feeds])
  const realFeeds = useMemo(() => feeds.filter((f) => !f.feed_url.startsWith('feedweir://')), [feeds])

  const loadRules = useCallback(async () => {
    const seq = ++loadSeqRef.current
    setLoading(true)
    setError('')
    try {
      const res = await api.listIngestRules()
      if (seq !== loadSeqRef.current) return
      setRules(res.rules || [])
    } catch (err) {
      if (seq !== loadSeqRef.current) return
      const msg = (err as Error)?.message || '加载入库规则失败'
      clientLog.warn('ingest-rules', `list rules failed: ${msg}`)
      setError(msg)
    } finally {
      if (seq === loadSeqRef.current) setLoading(false)
    }
  }, [])

  useEffect(() => {
    if (!open) {
      loadSeqRef.current += 1
      setEditorOpen(false)
      setEditingRule(null)
      setPreviewResult(null)
      setConfirmDeleteId(null)
      setError('')
      setNotice('')
      return
    }
    void loadRules()
  }, [open, loadRules])

  useEffect(() => {
    if (!open) return
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !isIMEComposing(e) && !modalBusy) {
        e.preventDefault()
        if (editorOpen) {
          setEditorOpen(false)
          setEditingRule(null)
        } else {
          onClose()
        }
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [open, editorOpen, modalBusy, onClose])

  const handleToggleDedup = async (next: boolean) => {
    if (dedupDisabled || !onCommitSettings) return
    setSavingDedup(true)
    setError('')
    setNotice('')
    try {
      await onCommitSettings({ cross_feed_dedup_enabled: next ? 'true' : 'false' })
      if (!mountedRef.current) return
      setNotice(next ? '已开启跨源重复文章自动去重' : '已关闭跨源重复文章自动去重')
    } catch (err) {
      const msg = (err as Error)?.message || '保存跨源去重设置失败'
      clientLog.warn('ingest-rules', `update cross_feed_dedup_enabled failed: ${msg}`)
      if (mountedRef.current) setError(msg)
    } finally {
      if (mountedRef.current) setSavingDedup(false)
    }
  }

  const openCreate = () => {
    setEditingRule(null)
    setDraft(EMPTY_DRAFT)
    setPreviewResult(null)
    setError('')
    setNotice('')
    setEditorOpen(true)
  }

  const openEdit = (rule: IngestRule) => {
    setEditingRule(rule)
    setDraft({
      name: rule.name,
      scope_type: rule.scope_type,
      scope_id: rule.scope_id,
      priority: String(rule.priority),
      match_field: rule.match_field,
      match_type: rule.match_type,
      pattern: rule.pattern,
      action_drop: rule.action_drop,
      action_mark_read: rule.action_mark_read,
      action_archive: rule.action_archive,
      action_read_later: rule.action_read_later,
      action_pin_media: rule.action_pin_media,
      tags_input: (rule.action_tags || []).join(', '),
      webhook_url: '',
      clear_webhook: false,
      webhook_format: rule.webhook_format,
      stop_on_match: rule.stop_on_match,
      enabled: rule.enabled,
    })
    setPreviewResult(null)
    setError('')
    setNotice('')
    setEditorOpen(true)
  }

  const handlePreview = async () => {
    if (!draft.pattern.trim()) {
      setError('请先填写匹配关键词或正则表达式')
      return
    }
    if (draft.scope_type !== 'global' && draft.scope_id <= 0) {
      setError('请先选择目标文件夹或订阅源')
      return
    }
    setPreviewing(true)
    setError('')
    try {
      const res = await api.previewIngestRule({
        scope_type: draft.scope_type,
        scope_id: draft.scope_type === 'global' ? 0 : draft.scope_id,
        match_field: draft.match_field,
        match_type: draft.match_type,
        pattern: draft.pattern.trim(),
      })
      setPreviewResult(res)
    } catch (err) {
      setError((err as Error)?.message || '试跑预览失败')
    } finally {
      setPreviewing(false)
    }
  }

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!draft.pattern.trim()) {
      setError('请填写匹配关键词或正则表达式')
      return
    }
    if (draft.scope_type !== 'global' && draft.scope_id <= 0) {
      setError('请选择目标文件夹或订阅源')
      return
    }
    const tags = splitTags(draft.tags_input)
    const priorityNum = Number.parseInt(draft.priority, 10)
    const hasWebhookAfterSave =
      Boolean(draft.webhook_url.trim()) ||
      (Boolean(editingRule?.has_webhook) && !draft.clear_webhook)
    if (
      !draft.action_drop &&
      !draft.action_mark_read &&
      !draft.action_archive &&
      !draft.action_read_later &&
      !draft.action_pin_media &&
      tags.length === 0 &&
      !hasWebhookAfterSave
    ) {
      setError('请至少启用一个执行动作')
      return
    }

    setSaving(true)
    setError('')
    setNotice('')
    try {
      const payload = {
        name: draft.name.trim(),
        scope_type: draft.scope_type,
        scope_id: draft.scope_type === 'global' ? 0 : draft.scope_id,
        priority: Number.isFinite(priorityNum) ? priorityNum : 0,
        match_field: draft.match_field,
        match_type: draft.match_type,
        pattern: draft.pattern.trim(),
        action_drop: draft.action_drop,
        action_mark_read: draft.action_mark_read,
        action_archive: draft.action_read_later || draft.action_pin_media ? false : draft.action_archive,
        action_read_later: draft.action_read_later,
        action_pin_media: draft.action_pin_media,
        action_tags: tags,
        webhook_url: draft.webhook_url.trim() || undefined,
        clear_webhook: draft.clear_webhook,
        webhook_format: draft.webhook_format,
        stop_on_match: draft.stop_on_match,
        enabled: draft.enabled,
      }
      if (editingRule) {
        const updated = await api.updateIngestRule(editingRule.id, payload)
        setRules((prev) => prev.map((r) => (r.id === updated.id ? updated : r)))
        setNotice(`已更新规则「${updated.name || updated.pattern}」`)
      } else {
        const created = await api.createIngestRule(payload)
        setRules((prev) => [...prev, created])
        setNotice(`已创建规则「${created.name || created.pattern}」`)
      }
      setEditorOpen(false)
      setEditingRule(null)
      setDraft(EMPTY_DRAFT)
      setPreviewResult(null)
      onChanged?.()
    } catch (err) {
      setError((err as Error)?.message || '保存入库规则失败')
    } finally {
      setSaving(false)
    }
  }

  const handleToggleEnabled = async (rule: IngestRule) => {
    setBusyId(rule.id)
    setError('')
    setNotice('')
    try {
      const updated = await api.updateIngestRule(rule.id, { enabled: !rule.enabled })
      setRules((prev) => prev.map((r) => (r.id === updated.id ? updated : r)))
      onChanged?.()
    } catch (err) {
      setError((err as Error)?.message || '更新规则状态失败')
    } finally {
      setBusyId(null)
    }
  }

  const handleDelete = async (rule: IngestRule) => {
    setBusyId(rule.id)
    setError('')
    setNotice('')
    try {
      await api.deleteIngestRule(rule.id)
      setRules((prev) => prev.filter((r) => r.id !== rule.id))
      setConfirmDeleteId(null)
      if (editingRule?.id === rule.id) {
        setEditorOpen(false)
        setEditingRule(null)
      }
      setNotice(`已删除规则「${rule.name || rule.pattern}」`)
      onChanged?.()
    } catch (err) {
      setError((err as Error)?.message || '删除规则失败')
    } finally {
      setBusyId(null)
    }
  }

  const handleTestWebhook = async (rule: IngestRule) => {
    setTestingId(rule.id)
    setError('')
    setNotice('')
    try {
      await api.testIngestRuleWebhook(rule.id)
      setNotice(`规则「${rule.name || rule.pattern}」测试 Webhook 已成功投递`)
    } catch (err) {
      setError((err as Error)?.message || '测试 Webhook 投递失败')
    } finally {
      setTestingId(null)
    }
  }

  if (!open) return null

  const scopeBadgeText = (rule: IngestRule): string => {
    if (rule.scope_type === 'folder') {
      return `文件夹：${folderMap.get(rule.scope_id) || `#${rule.scope_id}`}`
    }
    if (rule.scope_type === 'feed') {
      return `订阅源：${feedMap.get(rule.scope_id) || `#${rule.scope_id}`}`
    }
    return '全局'
  }

  const actionChips = (rule: IngestRule): string[] => {
    const out: string[] = []
    if (rule.action_drop) out.push('直接丢弃')
    if (rule.action_mark_read) out.push('标为已读')
    if (rule.action_archive) out.push('自动低噪折叠')
    if (rule.action_read_later) out.push('稍后阅读')
    if (rule.action_pin_media) out.push('永久保护')
    if (rule.action_tags?.length) out.push(`标签: ${rule.action_tags.join('/')}`)
    if (rule.has_webhook) out.push(`Webhook (${WEBHOOK_FORMAT_LABELS[rule.webhook_format]})`)
    return out
  }

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="入库规则引擎"
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !modalBusy) onClose()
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
              <Filter className="h-4 w-4 shrink-0 text-teal-600 dark:text-teal-400" />
              <h2 className="text-base font-semibold text-stone-900 dark:text-zinc-100">入库规则引擎</h2>
            </div>
            <p className="mt-0.5 text-xs text-stone-500 dark:text-zinc-400">
              新文章抓取入库时按优先级自动匹配（全局 / 文件夹 / 单源），支持过滤丢弃、标已读、打标签、稍后阅读与 Webhook 推送。
            </p>
          </div>
          <button
            type="button"
            disabled={modalBusy}
            onClick={onClose}
            aria-label="关闭"
            className="rounded-lg p-1 text-stone-500 hover:bg-stone-100 disabled:opacity-50 dark:hover:bg-zinc-800"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        {/* Pinned banners */}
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
        <div className="flex-1 space-y-4 overflow-y-auto px-5 py-4 text-sm">
          {editorOpen ? (
            <form onSubmit={handleSave} className="space-y-4">
              <div className="flex items-center justify-between">
                <h3 className="text-sm font-semibold text-stone-900 dark:text-zinc-100">
                  {editingRule ? '编辑入库规则' : '新建入库规则'}
                </h3>
                <button
                  type="button"
                  disabled={saving}
                  onClick={() => {
                    setEditorOpen(false)
                    setEditingRule(null)
                    setPreviewResult(null)
                  }}
                  className="text-xs text-stone-500 hover:text-stone-800 dark:text-zinc-400 dark:hover:text-zinc-200"
                >
                  返回列表
                </button>
              </div>

              <div className="grid gap-3 sm:grid-cols-3">
                <label className="block sm:col-span-2">
                  <span className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">规则名称（可选）</span>
                  <input
                    type="text"
                    value={draft.name}
                    onChange={(e) => setDraft((d) => ({ ...d, name: e.target.value }))}
                    placeholder="例如：过滤赞助软文 / 重要发布推送"
                    className="w-full rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
                  />
                </label>
                <label className="block">
                  <span className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">优先级（小者先执行）</span>
                  <input
                    type="number"
                    value={draft.priority}
                    onChange={(e) => setDraft((d) => ({ ...d, priority: e.target.value }))}
                    className="w-full rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
                  />
                </label>
              </div>

              <div className="grid gap-3 sm:grid-cols-2">
                <label className="block">
                  <span className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">作用范围</span>
                  <select
                    value={draft.scope_type}
                    onChange={(e) =>
                      setDraft((d) => ({
                        ...d,
                        scope_type: e.target.value as IngestRuleScopeType,
                        scope_id: 0,
                      }))
                    }
                    className="w-full rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
                  >
                    <option value="global">全局（全部订阅源）</option>
                    <option value="folder">指定文件夹</option>
                    <option value="feed">指定单个订阅源</option>
                  </select>
                </label>
                {draft.scope_type === 'folder' && (
                  <label className="block">
                    <span className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">目标文件夹</span>
                    <select
                      value={draft.scope_id}
                      onChange={(e) => setDraft((d) => ({ ...d, scope_id: Number(e.target.value) }))}
                      className="w-full rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
                    >
                      <option value={0}>请选择文件夹</option>
                      {folders.map((f) => (
                        <option key={f.id} value={f.id}>
                          {f.name}
                        </option>
                      ))}
                    </select>
                  </label>
                )}
                {draft.scope_type === 'feed' && (
                  <label className="block">
                    <span className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">目标订阅源</span>
                    <select
                      value={draft.scope_id}
                      onChange={(e) => setDraft((d) => ({ ...d, scope_id: Number(e.target.value) }))}
                      className="w-full rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
                    >
                      <option value={0}>请选择订阅源</option>
                      {realFeeds.map((f) => (
                        <option key={f.id} value={f.id}>
                          {f.title}
                        </option>
                      ))}
                    </select>
                  </label>
                )}
              </div>

              <div className="grid gap-3 sm:grid-cols-2">
                <label className="block">
                  <span className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">匹配字段</span>
                  <select
                    value={draft.match_field}
                    onChange={(e) => setDraft((d) => ({ ...d, match_field: e.target.value as IngestRuleMatchField }))}
                    className="w-full rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
                  >
                    {(Object.keys(MATCH_FIELD_LABELS) as IngestRuleMatchField[]).map((k) => (
                      <option key={k} value={k}>
                        {MATCH_FIELD_LABELS[k]}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="block">
                  <span className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">匹配方式</span>
                  <select
                    value={draft.match_type}
                    onChange={(e) => setDraft((d) => ({ ...d, match_type: e.target.value as IngestRuleMatchType }))}
                    className="w-full rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
                  >
                    {(Object.keys(MATCH_TYPE_LABELS) as IngestRuleMatchType[]).map((k) => (
                      <option key={k} value={k}>
                        {MATCH_TYPE_LABELS[k]}
                      </option>
                    ))}
                  </select>
                </label>
              </div>

              <div className="space-y-2">
                <label className="block">
                  <span className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">
                    {draft.match_type === 'regex' ? '正则表达式（RE2，默认忽略大小写）' : '关键词（逗号或换行分隔）'}
                  </span>
                  <textarea
                    rows={2}
                    required
                    value={draft.pattern}
                    onChange={(e) => setDraft((d) => ({ ...d, pattern: e.target.value }))}
                    placeholder={draft.match_type === 'regex' ? '(广告|推广|赞助)' : '广告, 推广, Sponsored'}
                    className="w-full rounded-lg border border-stone-200 bg-white px-3 py-2 text-xs text-stone-900 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
                  />
                </label>
                <div className="flex items-center justify-between gap-2">
                  <button
                    type="button"
                    disabled={previewing}
                    onClick={() => void handlePreview()}
                    className="inline-flex items-center gap-1 rounded-lg border border-stone-200 bg-white px-2.5 py-1 text-xs text-stone-700 hover:bg-stone-100 disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:bg-zinc-800"
                  >
                    {previewing ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Play className="h-3.5 w-3.5" />}
                    用最近文章试跑预览（不写库）
                  </button>
                  {previewResult && (
                    <span className="text-xs text-teal-700 dark:text-teal-300">
                      命中 {previewResult.matched_count} / {previewResult.evaluated_count} 篇
                    </span>
                  )}
                </div>
                {previewResult && previewResult.samples.length > 0 && (
                  <div className="max-h-32 space-y-1 overflow-y-auto rounded-lg border border-stone-200 bg-stone-50/70 p-2 text-[11px] dark:border-zinc-800 dark:bg-zinc-950/60">
                    {previewResult.samples.map((s) => (
                      <div key={s.id} className="truncate text-stone-700 dark:text-zinc-300">
                        <span className="mr-1.5 text-stone-400">[{s.feed_title}]</span>
                        {s.title}
                      </div>
                    ))}
                  </div>
                )}
              </div>

              <div className="space-y-3 rounded-xl border border-stone-200 bg-stone-50/60 p-3.5 dark:border-zinc-800 dark:bg-zinc-950/40">
                <div className="text-xs font-semibold text-stone-700 dark:text-zinc-300">命中后执行动作</div>
                <div className="flex flex-wrap gap-x-4 gap-y-2 text-xs text-stone-700 dark:text-zinc-300">
                  <label className="flex cursor-pointer items-center gap-1.5">
                    <input
                      type="checkbox"
                      checked={draft.action_drop}
                      onChange={(e) => setDraft((d) => ({ ...d, action_drop: e.target.checked }))}
                    />
                    <span className="text-red-600 dark:text-red-400">直接丢弃（不入库）</span>
                  </label>
                  <label className="flex cursor-pointer items-center gap-1.5">
                    <input
                      type="checkbox"
                      disabled={draft.action_drop}
                      checked={draft.action_mark_read}
                      onChange={(e) => setDraft((d) => ({ ...d, action_mark_read: e.target.checked }))}
                    />
                    <span>自动标为已读</span>
                  </label>
                  <label className="flex cursor-pointer items-center gap-1.5">
                    <input
                      type="checkbox"
                      disabled={draft.action_drop || draft.action_read_later || draft.action_pin_media}
                      checked={draft.action_archive && !draft.action_read_later && !draft.action_pin_media}
                      onChange={(e) => setDraft((d) => ({ ...d, action_archive: e.target.checked }))}
                    />
                    <span>自动低噪折叠</span>
                  </label>
                  <label className="flex cursor-pointer items-center gap-1.5">
                    <input
                      type="checkbox"
                      disabled={draft.action_drop}
                      checked={draft.action_read_later}
                      onChange={(e) =>
                        setDraft((d) => ({
                          ...d,
                          action_read_later: e.target.checked,
                          action_archive: e.target.checked ? false : d.action_archive,
                        }))
                      }
                    />
                    <span>加入稍后阅读</span>
                  </label>
                  <label className="flex cursor-pointer items-center gap-1.5">
                    <input
                      type="checkbox"
                      disabled={draft.action_drop}
                      checked={draft.action_pin_media}
                      onChange={(e) =>
                        setDraft((d) => ({
                          ...d,
                          action_pin_media: e.target.checked,
                          action_archive: e.target.checked ? false : d.action_archive,
                        }))
                      }
                    />
                    <span>永久珍藏</span>
                  </label>
                </div>

                {!draft.action_drop && (
                  <>
                    <label className="block">
                      <span className="mb-1 block text-xs text-stone-600 dark:text-zinc-400">自动打标签（可选，逗号分隔）</span>
                      <input
                        type="text"
                        value={draft.tags_input}
                        onChange={(e) => setDraft((d) => ({ ...d, tags_input: e.target.value }))}
                        placeholder="例如：精选, 必看"
                        className="w-full rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
                      />
                    </label>

                    <div className="grid gap-3 sm:grid-cols-3">
                      <label className="block sm:col-span-2">
                        <span className="mb-1 flex items-center gap-1 text-xs text-stone-600 dark:text-zinc-400">
                          <Bell className="h-3.5 w-3.5" />
                          Webhook 地址（可选，服务端脱敏保存）
                        </span>
                        <input
                          type="url"
                          disabled={draft.clear_webhook}
                          value={draft.webhook_url}
                          onChange={(e) => setDraft((d) => ({ ...d, webhook_url: e.target.value }))}
                          placeholder={
                            editingRule?.has_webhook
                              ? `已配置 (${editingRule.webhook_host || '已保存'})，留空保持不变`
                              : 'https://open.feishu.cn/open-apis/bot/v2/hook/...'
                          }
                          className="w-full rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 focus:border-teal-500 focus:outline-none disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
                        />
                      </label>
                      <label className="block">
                        <span className="mb-1 block text-xs text-stone-600 dark:text-zinc-400">推送格式</span>
                        <select
                          value={draft.webhook_format}
                          onChange={(e) => setDraft((d) => ({ ...d, webhook_format: e.target.value as IngestWebhookFormat }))}
                          className="w-full rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
                        >
                          {(Object.keys(WEBHOOK_FORMAT_LABELS) as IngestWebhookFormat[]).map((k) => (
                            <option key={k} value={k}>
                              {WEBHOOK_FORMAT_LABELS[k]}
                            </option>
                          ))}
                        </select>
                      </label>
                    </div>
                    {editingRule?.has_webhook && (
                      <label className="flex cursor-pointer items-center gap-1.5 text-xs text-stone-600 dark:text-zinc-400">
                        <input
                          type="checkbox"
                          checked={draft.clear_webhook}
                          onChange={(e) => setDraft((d) => ({ ...d, clear_webhook: e.target.checked, webhook_url: '' }))}
                        />
                        <span>清除已保存的 Webhook 地址</span>
                      </label>
                    )}
                  </>
                )}

                <div className="flex flex-wrap gap-4 border-t border-stone-200/70 pt-2 text-xs text-stone-600 dark:border-zinc-800 dark:text-zinc-400">
                  <label className="flex cursor-pointer items-center gap-1.5">
                    <input
                      type="checkbox"
                      checked={draft.stop_on_match}
                      onChange={(e) => setDraft((d) => ({ ...d, stop_on_match: e.target.checked }))}
                    />
                    <span>命中后停止执行后续规则</span>
                  </label>
                  <label className="flex cursor-pointer items-center gap-1.5">
                    <input
                      type="checkbox"
                      checked={draft.enabled}
                      onChange={(e) => setDraft((d) => ({ ...d, enabled: e.target.checked }))}
                    />
                    <span>启用此规则</span>
                  </label>
                </div>
              </div>

              <div className="flex justify-end gap-2">
                <button
                  type="button"
                  disabled={saving}
                  onClick={() => {
                    setEditorOpen(false)
                    setEditingRule(null)
                    setPreviewResult(null)
                  }}
                  className="rounded-lg px-4 py-2 text-xs text-stone-600 hover:bg-stone-100 disabled:opacity-50 dark:text-zinc-300 dark:hover:bg-zinc-800"
                >
                  取消
                </button>
                <button
                  type="submit"
                  disabled={saving}
                  className="inline-flex items-center gap-1.5 rounded-lg bg-teal-600 px-4 py-2 text-xs font-medium text-white hover:bg-teal-700 disabled:opacity-50"
                >
                  {saving ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Check className="h-3.5 w-3.5" />}
                  {editingRule ? '保存修改' : '创建规则'}
                </button>
              </div>
            </form>
          ) : (
            <div className="space-y-3">
              {/* Built-in cross-feed strict URL deduplication toggle */}
              <div className="rounded-xl border border-stone-200 bg-stone-50/70 p-3.5 dark:border-zinc-800 dark:bg-zinc-950/60">
                <div className="flex items-start justify-between gap-3">
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-xs font-semibold text-stone-900 dark:text-zinc-100">
                        跨源重复文章自动去重
                      </span>
                      {savingDedup && (
                        <span className="inline-flex items-center gap-1 text-[11px] text-stone-500 dark:text-zinc-400">
                          <Loader2 className="h-3 w-3 animate-spin" />
                          保存中…
                        </span>
                      )}
                    </div>
                    <p
                      id="cross-feed-dedup-desc"
                      className="mt-1 text-[11px] leading-relaxed text-stone-500 dark:text-zinc-400"
                    >
                      仅比对 7 天内常规订阅源（不含低噪订阅与已折叠文章）的新入库条目，按去除追踪参数后的规范链接严格匹配。命中后仅自动标为已读并保留在列表（开启「只显示未读」时会隐藏，关闭筛选仍可查看）；不折叠、不删除、不回填存量历史。命中「稍后阅读 / 永久珍藏 / 标签」规则的文章会被跳过；若自定义了短于未读的已读保留天数，无保护重复文章将按已读周期清理。
                    </p>
                    {dedupReason && !savingDedup && (
                      <p
                        id="cross-feed-dedup-reason"
                        className="mt-1 text-[11px] leading-snug text-stone-500 dark:text-zinc-400"
                      >
                        {dedupReason}
                      </p>
                    )}
                  </div>
                  <label
                    className={`inline-flex min-h-[36px] min-w-[36px] shrink-0 items-center justify-center rounded-lg ${
                      dedupDisabled ? 'cursor-not-allowed opacity-60' : 'cursor-pointer hover:bg-stone-100 dark:hover:bg-zinc-800'
                    }`}
                    title={dedupReason || (dedupEnabled ? '关闭跨源重复文章自动去重' : '开启跨源重复文章自动去重')}
                  >
                    <input
                      type="checkbox"
                      checked={dedupEnabled}
                      disabled={dedupDisabled}
                      aria-label="跨源重复文章自动去重"
                      aria-describedby={
                        dedupReason && !savingDedup
                          ? 'cross-feed-dedup-desc cross-feed-dedup-reason'
                          : 'cross-feed-dedup-desc'
                      }
                      onChange={(e) => void handleToggleDedup(e.target.checked)}
                      className="h-4 w-4 accent-teal-600 disabled:cursor-not-allowed"
                    />
                  </label>
                </div>
              </div>

              <div className="flex items-center justify-between gap-2">
                <span className="text-xs text-stone-500 dark:text-zinc-400">共 {rules.length} 条入库规则</span>
                <button
                  type="button"
                  disabled={savingDedup}
                  onClick={openCreate}
                  className="inline-flex items-center gap-1 rounded-lg bg-teal-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-teal-700 disabled:cursor-not-allowed disabled:opacity-50"
                >
                  <Plus className="h-3.5 w-3.5" />
                  新建规则
                </button>
              </div>

              {loading ? (
                <div className="flex items-center justify-center gap-2 py-12 text-xs text-stone-500">
                  <Loader2 className="h-4 w-4 animate-spin" />
                  加载中…
                </div>
              ) : rules.length === 0 ? (
                <div className="rounded-xl border border-dashed border-stone-300 py-12 text-center text-xs text-stone-500 dark:border-zinc-700 dark:text-zinc-400">
                  还没有入库规则。你可以创建规则自动过滤噪音、打标签或推送重要更新到飞书 / Bark / Telegram。
                </div>
              ) : (
                <div className="space-y-2.5">
                  {rules.map((rule) => {
                    const rowBusy = busyId === rule.id
                    const testing = testingId === rule.id
                    const chips = actionChips(rule)
                    return (
                      <div
                        key={rule.id}
                        className={`rounded-xl border p-3.5 transition-colors ${
                          rule.enabled
                            ? 'border-stone-200 bg-white dark:border-zinc-800 dark:bg-zinc-900/70'
                            : 'border-stone-200/70 bg-stone-50/70 opacity-75 dark:border-zinc-800/70 dark:bg-zinc-950/40'
                        }`}
                      >
                        <div className="flex flex-wrap items-start justify-between gap-2">
                          <div className="min-w-0 flex-1 space-y-1.5">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="text-sm font-medium text-stone-900 dark:text-zinc-100">
                                {rule.name || rule.pattern}
                              </span>
                              <span className="rounded bg-stone-100 px-1.5 py-0.5 text-[10px] text-stone-600 dark:bg-zinc-800 dark:text-zinc-400">
                                {scopeBadgeText(rule)}
                              </span>
                              <span className="text-[10px] text-stone-400">优先级 {rule.priority}</span>
                              {rule.stop_on_match && (
                                <span className="rounded bg-amber-100 px-1.5 py-0.5 text-[10px] text-amber-800 dark:bg-amber-950/60 dark:text-amber-300">
                                  命中即停
                                </span>
                              )}
                            </div>
                            <div className="text-xs text-stone-600 dark:text-zinc-400">
                              当「{MATCH_FIELD_LABELS[rule.match_field]}」{MATCH_TYPE_LABELS[rule.match_type]}：
                              <code className="ml-1 rounded bg-stone-100 px-1.5 py-0.5 text-[11px] text-stone-800 dark:bg-zinc-800 dark:text-zinc-200">
                                {rule.pattern}
                              </code>
                            </div>
                            <div className="flex flex-wrap items-center gap-1.5">
                              {chips.map((c) => (
                                <span
                                  key={c}
                                  className="rounded-full bg-teal-50 px-2 py-0.5 text-[10px] font-medium text-teal-700 dark:bg-teal-950/50 dark:text-teal-300"
                                >
                                  {c}
                                </span>
                              ))}
                              <span className="ml-1 text-[10px] text-stone-400">
                                命中 {rule.hit_count} 次
                                {rule.last_hit_at ? ` · 最近 ${formatRelativeTime(rule.last_hit_at)}` : ''}
                              </span>
                            </div>
                          </div>
                          <div className="flex shrink-0 items-center gap-1.5">
                            <button
                              type="button"
                              disabled={rowBusy}
                              onClick={() => void handleToggleEnabled(rule)}
                              className={`rounded-lg border px-2 py-1 text-[11px] font-medium disabled:opacity-50 ${
                                rule.enabled
                                  ? 'border-teal-200 text-teal-700 hover:bg-teal-50 dark:border-teal-900 dark:text-teal-300 dark:hover:bg-teal-950/40'
                                  : 'border-stone-200 text-stone-500 hover:bg-stone-100 dark:border-zinc-700 dark:text-zinc-400'
                              }`}
                            >
                              {rule.enabled ? '已启用' : '已停用'}
                            </button>
                            {rule.has_webhook && (
                              <button
                                type="button"
                                disabled={testing}
                                onClick={() => void handleTestWebhook(rule)}
                                title="发送测试 Webhook"
                                className="inline-flex items-center gap-1 rounded-lg border border-stone-200 px-2 py-1 text-[11px] text-stone-700 hover:bg-stone-100 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
                              >
                                {testing ? <Loader2 className="h-3 w-3 animate-spin" /> : <Send className="h-3 w-3" />}
                                测试
                              </button>
                            )}
                            <button
                              type="button"
                              onClick={() => openEdit(rule)}
                              aria-label="编辑规则"
                              className="rounded-lg border border-stone-200 p-1 text-stone-600 hover:bg-stone-100 dark:border-zinc-700 dark:text-zinc-400 dark:hover:bg-zinc-800"
                            >
                              <Pencil className="h-3.5 w-3.5" />
                            </button>
                            {confirmDeleteId === rule.id ? (
                              <button
                                type="button"
                                disabled={rowBusy}
                                onClick={() => void handleDelete(rule)}
                                className="rounded-lg bg-red-600 px-2 py-1 text-[11px] font-medium text-white hover:bg-red-700 disabled:opacity-50"
                              >
                                确认删除
                              </button>
                            ) : (
                              <button
                                type="button"
                                onClick={() => setConfirmDeleteId(rule.id)}
                                aria-label="删除规则"
                                className="rounded-lg border border-red-200 p-1 text-red-600 hover:bg-red-50 dark:border-red-900/60 dark:text-red-400 dark:hover:bg-red-950/40"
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
          )}
        </div>
      </div>
    </div>
  )
}
