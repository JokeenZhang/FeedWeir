import { ArrowDownLeft, ArrowUpRight, Check, ChevronDown, ChevronRight, Copy, Highlighter, Link2, ListTree, Loader2, Pin, PinOff, Plus, RefreshCw, Search, Sparkles, Trash2, X } from 'lucide-react'
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../api/client'
import type { Entry, EntryAnnotation, EntryLinksResult, SimilarEntry } from '../types'
import { ANNOTATION_COLORS } from '../utils/annotations'
import type { TocItem } from '../utils/articleToc'
import { clientLog } from '../utils/logger'
import { formatRelativeTime } from '../utils/viewConfig'
import { MentionText } from './MentionText'
import { MentionTextarea } from './MentionTextarea'

export type ReaderSidePanelTab = 'toc' | 'annotations'

export function AnnotationCommentsSection({
  ann,
  currentEntryId,
  saving,
  showInlineAdd,
  flushEditRef,
  onAddComment,
  onUpdateComment,
  onDeleteComment,
  onOpenLinkedEntry,
}: {
  ann: EntryAnnotation
  currentEntryId?: number
  saving: boolean
  showInlineAdd: boolean
  flushEditRef?: React.MutableRefObject<(() => Promise<boolean>) | null>
  onAddComment: (annId: number, content: string) => Promise<boolean>
  onUpdateComment: (annId: number, commentId: number, content: string) => Promise<boolean>
  onDeleteComment: (annId: number, commentId: number) => Promise<void>
  onOpenLinkedEntry?: (entryId: number) => void
}) {
  const [editingId, setEditingId] = useState<number | null>(null)
  const [editDraft, setEditDraft] = useState('')
  const [adding, setAdding] = useState(false)
  const [addDraft, setAddDraft] = useState('')

  useEffect(() => {
    if (!flushEditRef) return
    flushEditRef.current = async () => {
      if (editingId && editDraft.trim()) {
        const ok = await onUpdateComment(ann.id, editingId, editDraft)
        if (ok) {
          setEditingId(null)
          setEditDraft('')
        }
        return ok
      }
      return true
    }
    return () => {
      flushEditRef.current = null
    }
  }, [flushEditRef, editingId, editDraft, ann.id, onUpdateComment])

  const comments = useMemo(() => {
    if (ann.comments && ann.comments.length > 0) return ann.comments
    if (ann.note) {
      return [
        {
          id: 0,
          user_id: ann.user_id,
          annotation_id: ann.id,
          content: ann.note,
          created_at: ann.created_at,
          updated_at: ann.updated_at,
        },
      ]
    }
    return []
  }, [ann])

  return (
    <div className="mt-1.5 space-y-1.5">
      {comments.map((c) => (
        <div key={c.id || 'legacy'} className="rounded-lg bg-stone-50 px-2.5 py-1.5 text-xs text-stone-700 dark:bg-zinc-800/70 dark:text-zinc-300">
          {editingId === c.id && c.id > 0 ? (
            <div className="space-y-1.5">
              <MentionTextarea
                rows={2}
                value={editDraft}
                onChange={setEditDraft}
                currentEntryId={currentEntryId ?? ann.entry_id}
                placeholder="编辑笔记（输入 @ 可引用其他文章）…"
                className="w-full rounded-lg border border-stone-300 bg-white px-2 py-1 text-xs focus:border-teal-600 focus:outline-none dark:border-zinc-700 dark:bg-zinc-900"
              />
              <div className="flex justify-end gap-1.5">
                <button
                  type="button"
                  onClick={() => {
                    setEditingId(null)
                    setEditDraft('')
                  }}
                  className="rounded px-2 py-0.5 text-[11px] text-stone-500 hover:bg-stone-200/70 dark:hover:bg-zinc-700"
                >
                  取消
                </button>
                <button
                  type="button"
                  disabled={saving || !editDraft.trim()}
                  onClick={async () => {
                    const ok = await onUpdateComment(ann.id, c.id, editDraft)
                    if (ok) {
                      setEditingId(null)
                      setEditDraft('')
                    }
                  }}
                  className="rounded bg-teal-600 px-2 py-0.5 text-[11px] font-medium text-white hover:bg-teal-700 disabled:opacity-50"
                >
                  保存
                </button>
              </div>
            </div>
          ) : (
            <>
              <div className="whitespace-pre-wrap leading-relaxed">
                <MentionText text={c.content} onOpenEntry={onOpenLinkedEntry} />
              </div>
              <div className="mt-1 flex items-center justify-between gap-2 text-[10px] text-stone-400 dark:text-zinc-500">
                <span>{formatRelativeTime(c.created_at)}</span>
                {c.id > 0 && (
                  <div className="flex items-center gap-1.5">
                    <button
                      type="button"
                      disabled={saving}
                      onClick={() => {
                        setEditingId(c.id)
                        setEditDraft(c.content)
                      }}
                      className="hover:text-stone-700 dark:hover:text-zinc-200"
                    >
                      编辑
                    </button>
                    <button
                      type="button"
                      disabled={saving}
                      onClick={() => void onDeleteComment(ann.id, c.id)}
                      className="hover:text-red-600 dark:hover:text-red-400"
                    >
                      删除
                    </button>
                  </div>
                )}
              </div>
            </>
          )}
        </div>
      ))}
      {showInlineAdd && (
        adding ? (
          <div className="space-y-1.5 rounded-lg border border-stone-200 bg-stone-50/70 p-2 dark:border-zinc-700 dark:bg-zinc-800/50">
            <MentionTextarea
              rows={2}
              value={addDraft}
              onChange={setAddDraft}
              currentEntryId={currentEntryId ?? ann.entry_id}
              placeholder="追加新笔记（输入 @ 可引用其他文章）…"
              className="w-full rounded-lg border border-stone-300 bg-white px-2 py-1 text-xs focus:border-teal-600 focus:outline-none dark:border-zinc-700 dark:bg-zinc-900"
            />
            <div className="flex justify-end gap-1.5">
              <button
                type="button"
                onClick={() => {
                  setAdding(false)
                  setAddDraft('')
                }}
                className="rounded px-2 py-0.5 text-[11px] text-stone-500 hover:bg-stone-200/70 dark:hover:bg-zinc-700"
              >
                取消
              </button>
              <button
                type="button"
                disabled={saving || !addDraft.trim()}
                onClick={async () => {
                  const ok = await onAddComment(ann.id, addDraft)
                  if (ok) {
                    setAdding(false)
                    setAddDraft('')
                  }
                }}
                className="rounded bg-teal-600 px-2 py-0.5 text-[11px] font-medium text-white hover:bg-teal-700 disabled:opacity-50"
              >
                追加
              </button>
            </div>
          </div>
        ) : (
          <button
            type="button"
            disabled={saving}
            onClick={() => setAdding(true)}
            className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] text-teal-700 hover:bg-teal-50 dark:text-teal-400 dark:hover:bg-teal-950/40"
          >
            <Plus className="h-3 w-3" />
            追加笔记
          </button>
        )
      )}
    </div>
  )
}

interface ReaderSidePanelProps {
  activeTab: ReaderSidePanelTab
  tocEnabled: boolean
  tocItems: TocItem[]
  activeTocId: string | null
  activeAnnotationId: number | null
  entry: Entry
  annotations: EntryAnnotation[]
  annotationsLoadErr: string
  entryLinks: EntryLinksResult
  linksLoadErr: string
  savingLink: boolean
  vectorAvailable?: boolean
  otherModeAnnotationsCount: number
  otherModeKey: 'feed' | 'fulltext'
  savingAnnotation: boolean
  canPinPanel: boolean
  isPanelPinned: boolean
  onSelectTab: (tab: ReaderSidePanelTab) => void
  onSelectTocItem: (item: TocItem) => void
  onRetryLoad: () => void
  onRetryLinks: () => void
  onSwitchOtherMode: () => void
  onTogglePin: () => void
  onClose: () => void
  onJump: (ann: EntryAnnotation) => void
  onOpenEdit: (ann: EntryAnnotation) => void
  onDelete: (annId: number) => void
  onAddComment: (annId: number, content: string) => Promise<boolean>
  onUpdateComment: (annId: number, commentId: number, content: string) => Promise<boolean>
  onDeleteComment: (annId: number, commentId: number) => Promise<void>
  onCreateLink: (targetEntryId: number, note: string) => Promise<boolean>
  onDeleteLink: (linkId: number) => Promise<void>
  onOpenLinkedEntry?: (entryId: number) => void
  markdownExportState?: { disabled: boolean; reason: string }
  onCopyHighlightsMarkdown?: () => Promise<boolean>
}

export const ReaderSidePanelBody = memo(function ReaderSidePanelBody({
  activeTab,
  tocEnabled,
  tocItems,
  activeTocId,
  activeAnnotationId,
  entry,
  annotations,
  annotationsLoadErr,
  entryLinks,
  linksLoadErr,
  savingLink,
  vectorAvailable = false,
  otherModeAnnotationsCount,
  otherModeKey,
  savingAnnotation,
  canPinPanel,
  isPanelPinned,
  onSelectTab,
  onSelectTocItem,
  onRetryLoad,
  onRetryLinks,
  onSwitchOtherMode,
  onTogglePin,
  onClose,
  onJump,
  onOpenEdit,
  onDelete,
  onAddComment,
  onUpdateComment,
  onDeleteComment,
  onCreateLink,
  onDeleteLink,
  onOpenLinkedEntry,
  markdownExportState,
  onCopyHighlightsMarkdown,
}: ReaderSidePanelProps) {
  const [confirmDeleteId, setConfirmDeleteId] = useState<number | null>(null)
  const [copyingHighlights, setCopyingHighlights] = useState(false)
  const [copiedHighlights, setCopiedHighlights] = useState(false)
  const copiedHighlightsTimerRef = useRef<number | null>(null)
  const copyHighlightsGenRef = useRef(0)
  const panelMountedRef = useRef(true)
  useEffect(() => {
    copyHighlightsGenRef.current += 1
    setCopyingHighlights(false)
    setCopiedHighlights(false)
    if (copiedHighlightsTimerRef.current !== null) {
      window.clearTimeout(copiedHighlightsTimerRef.current)
      copiedHighlightsTimerRef.current = null
    }
  }, [entry.id])
  useEffect(() => {
    panelMountedRef.current = true
    return () => {
      panelMountedRef.current = false
      copyHighlightsGenRef.current += 1
      if (copiedHighlightsTimerRef.current !== null) {
        window.clearTimeout(copiedHighlightsTimerRef.current)
      }
    }
  }, [])
  const [linksExpanded, setLinksExpanded] = useState(true)
  const [linkPickerOpen, setLinkPickerOpen] = useState(false)
  const [linkQuery, setLinkQuery] = useState('')
  const [linkNote, setLinkNote] = useState('')
  const [linkCandidates, setLinkCandidates] = useState<Entry[]>([])
  const [linkSearchErr, setLinkSearchErr] = useState('')
  const [searchingLinks, setSearchingLinks] = useState(false)
  const linkSearchSeqRef = useRef(0)
  const [similarExpanded, setSimilarExpanded] = useState(false)
  const [similarEntries, setSimilarEntries] = useState<SimilarEntry[]>([])
  const [similarLoadedEntryId, setSimilarLoadedEntryId] = useState<number | null>(null)
  const similarLoadedEntryIdRef = useRef<number | null>(null)
  const [loadingSimilar, setLoadingSimilar] = useState(false)
  const [similarErr, setSimilarErr] = useState('')
  const similarReqSeqRef = useRef(0)
  const tocListRef = useRef<HTMLDivElement | null>(null)
  const notesListRef = useRef<HTMLDivElement | null>(null)

  const linksTotal = entryLinks.outgoing.length + entryLinks.incoming.length
  const manualLinkedTargetIds = useMemo(() => {
    const set = new Set<number>()
    for (const l of entryLinks.outgoing) {
      if (l.relation_type === 'manual') {
        set.add(l.peer_entry_id)
      }
    }
    return set
  }, [entryLinks.outgoing])

  useEffect(() => {
    setLinkPickerOpen(false)
    setLinkQuery('')
    setLinkNote('')
    setLinkCandidates([])
    setLinkSearchErr('')
    similarReqSeqRef.current += 1
    similarLoadedEntryIdRef.current = null
    setSimilarEntries([])
    setSimilarLoadedEntryId(null)
    setSimilarErr('')
    setLoadingSimilar(false)
  }, [entry.id])

  const loadSimilarForEntry = useCallback(async (targetId: number) => {
    const seq = ++similarReqSeqRef.current
    similarLoadedEntryIdRef.current = targetId
    setLoadingSimilar(true)
    setSimilarErr('')
    try {
      const res = await api.listSimilarEntries(targetId, 6)
      if (seq !== similarReqSeqRef.current) return
      setSimilarEntries(res.entries || [])
      setSimilarLoadedEntryId(targetId)
    } catch (err) {
      if (seq !== similarReqSeqRef.current) return
      similarLoadedEntryIdRef.current = null
      setSimilarErr((err as Error).message || '加载相似文章失败')
    } finally {
      if (seq === similarReqSeqRef.current) {
        setLoadingSimilar(false)
      }
    }
  }, [])

  const effectiveTab: ReaderSidePanelTab = tocEnabled ? activeTab : 'annotations'
  useEffect(() => {
    if (!vectorAvailable || effectiveTab !== 'annotations' || !similarExpanded) return
    if (similarLoadedEntryIdRef.current === entry.id) return
    void loadSimilarForEntry(entry.id)
  }, [vectorAvailable, effectiveTab, similarExpanded, entry.id, loadSimilarForEntry])

  useEffect(() => {
    if (!linkPickerOpen) {
      linkSearchSeqRef.current += 1
      setLinkCandidates([])
      setLinkSearchErr('')
      setSearchingLinks(false)
      return
    }
    const seq = ++linkSearchSeqRef.current
    setSearchingLinks(true)
    setLinkSearchErr('')
    const timer = window.setTimeout(() => {
      void api
        .listEntries({
          scope: 'all',
          include_archived: true,
          q: linkQuery.trim() || undefined,
          limit: 8,
          omit_content: true,
        })
        .then((res) => {
          if (seq !== linkSearchSeqRef.current) return
          setLinkCandidates((res.entries || []).filter((item) => item.id !== entry.id))
          setLinkSearchErr('')
        })
        .catch((err) => {
          if (seq !== linkSearchSeqRef.current) return
          const msg = (err as Error)?.message || '搜索候选文章失败'
          clientLog.warn('links', `link candidate search failed: ${msg}`)
          setLinkCandidates([])
          setLinkSearchErr(msg)
        })
        .finally(() => {
          if (seq === linkSearchSeqRef.current) {
            setSearchingLinks(false)
          }
        })
    }, 180)
    return () => {
      window.clearTimeout(timer)
      linkSearchSeqRef.current += 1
    }
  }, [linkPickerOpen, linkQuery, entry.id])

  // Close inline link picker on Escape from anywhere (including note input or unfocused picker) without leaking to reader/fullscreen.
  useEffect(() => {
    if (!linkPickerOpen) return
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing && e.keyCode !== 229) {
        e.preventDefault()
        e.stopPropagation()
        e.stopImmediatePropagation()
        setLinkPickerOpen(false)
      }
    }
    window.addEventListener('keydown', onKeyDown, true)
    return () => window.removeEventListener('keydown', onKeyDown, true)
  }, [linkPickerOpen])

  useEffect(() => {
    if (effectiveTab !== 'toc' || !activeTocId || !tocListRef.current) return
    const activeBtn = tocListRef.current.querySelector<HTMLElement>(`[data-toc-btn="${activeTocId}"]`)
    activeBtn?.scrollIntoView({ block: 'nearest' })
  }, [effectiveTab, activeTocId])

  useEffect(() => {
    if (effectiveTab !== 'annotations' || !activeAnnotationId || !notesListRef.current) return
    const activeCard = notesListRef.current.querySelector<HTMLElement>(`[data-note-card="${activeAnnotationId}"]`)
    activeCard?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
  }, [effectiveTab, activeAnnotationId])

  return (
    <>
      {/* Unified mutually-exclusive header */}
      <div className="flex items-center justify-between gap-2 border-b border-stone-200 px-3 py-2 dark:border-zinc-800">
        {tocEnabled ? (
          <div
            role="tablist"
            aria-label="目录与批注切换"
            className="inline-flex min-w-0 items-center rounded-lg border border-stone-200 bg-stone-100/70 p-0.5 dark:border-zinc-700 dark:bg-zinc-800/80"
          >
            <button
              type="button"
              role="tab"
              aria-selected={effectiveTab === 'toc'}
              onClick={() => onSelectTab('toc')}
              className={`inline-flex items-center gap-1 rounded-md px-2.5 py-1 text-xs font-medium transition ${
                effectiveTab === 'toc'
                  ? 'bg-white text-teal-700 shadow-xs dark:bg-zinc-900 dark:text-teal-300'
                  : 'text-stone-600 hover:text-stone-900 dark:text-zinc-300 dark:hover:text-zinc-100'
              }`}
            >
              <ListTree className="h-3.5 w-3.5 shrink-0" />
              <span>目录</span>
              {tocItems.length > 0 && (
                <span className="text-[10px] tabular-nums opacity-75">({tocItems.length})</span>
              )}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={effectiveTab === 'annotations'}
              onClick={() => onSelectTab('annotations')}
              className={`inline-flex items-center gap-1 rounded-md px-2.5 py-1 text-xs font-medium transition ${
                effectiveTab === 'annotations'
                  ? 'bg-white text-teal-700 shadow-xs dark:bg-zinc-900 dark:text-teal-300'
                  : 'text-stone-600 hover:text-stone-900 dark:text-zinc-300 dark:hover:text-zinc-100'
              }`}
            >
              <Highlighter className="h-3.5 w-3.5 shrink-0" />
              <span>批注</span>
              {(annotations.length > 0 || linksTotal > 0) && (
                <span className="text-[10px] tabular-nums opacity-75">
                  ({annotations.length + linksTotal})
                </span>
              )}
            </button>
          </div>
        ) : (
          <div className="flex items-center gap-1.5 pl-1 text-sm font-semibold">
            <Highlighter className="h-4 w-4 text-amber-500" />
            划线与笔记 ({annotations.length + linksTotal})
          </div>
        )}

        <div className="flex shrink-0 items-center gap-1">
          {canPinPanel && (
            <button
              type="button"
              onClick={onTogglePin}
              title={isPanelPinned ? '取消固定（改为浮层）' : '固定到右侧分栏'}
              className={`rounded-lg p-1 hover:bg-stone-100 dark:hover:bg-zinc-800 ${
                isPanelPinned ? 'text-teal-600 dark:text-teal-400' : 'text-stone-400'
              }`}
              aria-label={isPanelPinned ? '取消固定右侧栏' : '固定右侧栏'}
            >
              {isPanelPinned ? <PinOff className="h-4 w-4" /> : <Pin className="h-4 w-4" />}
            </button>
          )}
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg p-1 text-stone-400 hover:bg-stone-100 dark:hover:bg-zinc-800"
            aria-label="关闭侧栏"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
      </div>

      {/* Body: TOC or Annotations (strictly mutually exclusive) */}
      {effectiveTab === 'toc' ? (
        <div ref={tocListRef} role="tabpanel" aria-label="文章目录" className="flex-1 overflow-y-auto p-3 text-xs">
          {tocItems.length === 0 ? (
            <div className="flex flex-col items-center justify-center py-12 text-center text-stone-400 dark:text-zinc-500">
              <ListTree className="mb-2 h-7 w-7 opacity-40" />
              <p className="font-medium text-stone-500 dark:text-zinc-400">本文未检测到章节标题</p>
              <p className="mt-1 text-[11px]">支持从正文 H1–H4 标题自动生成导航目录</p>
            </div>
          ) : (
            <nav aria-label="章节导航" className="space-y-0.5">
              {tocItems.map((item) => {
                const isActive = activeTocId === item.id
                return (
                  <button
                    key={item.id}
                    type="button"
                    data-toc-btn={item.id}
                    onClick={() => onSelectTocItem(item)}
                    style={{ paddingLeft: `${10 + item.depth * 12}px` }}
                    className={`group relative flex w-full items-start rounded-lg py-1.5 pr-2.5 text-left transition ${
                      isActive
                        ? 'fw-entry-selected font-medium text-teal-800 dark:text-teal-300'
                        : 'text-stone-600 hover:bg-stone-100 hover:text-stone-900 dark:text-zinc-300 dark:hover:bg-zinc-800/70 dark:hover:text-zinc-100'
                    }`}
                  >
                    {item.depth > 0 && (
                      <span
                        aria-hidden="true"
                        style={{ left: `${4 + (item.depth - 1) * 12}px` }}
                        className="absolute bottom-1 top-1 w-px bg-stone-200/80 dark:bg-zinc-800"
                      />
                    )}
                    <span className={`line-clamp-2 leading-snug ${item.depth === 0 ? 'text-[12.5px]' : 'text-xs'}`}>
                      {item.text}
                    </span>
                  </button>
                )
              })}
            </nav>
          )}
        </div>
      ) : (
        <div ref={notesListRef} role="tabpanel" aria-label="划线与笔记" className="flex-1 space-y-2.5 overflow-y-auto p-3 text-xs">
          {annotationsLoadErr && (
            <div className="flex items-center justify-between gap-2 rounded-xl border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700 dark:border-red-900/50 dark:bg-red-950/30 dark:text-red-300">
              <span className="truncate">{annotationsLoadErr}</span>
              <button type="button" onClick={onRetryLoad} className="shrink-0 font-medium underline">
                重试
              </button>
            </div>
          )}
          {otherModeAnnotationsCount > 0 && (
            <button
              type="button"
              onClick={onSwitchOtherMode}
              className="flex w-full items-center justify-between gap-2 rounded-xl border border-amber-200 bg-amber-50/80 px-3 py-2 text-left text-[11px] font-medium text-amber-800 hover:bg-amber-100/80 dark:border-amber-900/60 dark:bg-amber-950/40 dark:text-amber-300 dark:hover:bg-amber-950/70"
            >
              <span>另一视图（{otherModeKey === 'fulltext' ? '提取全文' : 'RSS原文'}）有 {otherModeAnnotationsCount} 条划线</span>
              <span className="shrink-0 underline">切换</span>
            </button>
          )}
          {effectiveTab === 'annotations' && annotations.length > 0 && onCopyHighlightsMarkdown && (
            <div>
              <div className="flex items-center justify-between gap-2">
                <span className="text-[11px] text-stone-500 dark:text-zinc-400">
                  含本文全部视图的划线与笔记
                </span>
                <button
                  type="button"
                  disabled={copyingHighlights || Boolean(markdownExportState?.disabled)}
                  title={
                    markdownExportState?.disabled
                      ? markdownExportState.reason
                      : '复制本文全部视图的划线与笔记（Markdown）'
                  }
                  onClick={async () => {
                    if (copyingHighlights || markdownExportState?.disabled) return
                    const gen = ++copyHighlightsGenRef.current
                    setCopyingHighlights(true)
                    try {
                      const ok = await onCopyHighlightsMarkdown()
                      if (!panelMountedRef.current || copyHighlightsGenRef.current !== gen) return
                      if (ok) {
                        setCopiedHighlights(true)
                        if (copiedHighlightsTimerRef.current !== null) {
                          window.clearTimeout(copiedHighlightsTimerRef.current)
                        }
                        copiedHighlightsTimerRef.current = window.setTimeout(() => {
                          copiedHighlightsTimerRef.current = null
                          if (panelMountedRef.current && copyHighlightsGenRef.current === gen) {
                            setCopiedHighlights(false)
                          }
                        }, 1500)
                      }
                    } finally {
                      if (panelMountedRef.current && copyHighlightsGenRef.current === gen) {
                        setCopyingHighlights(false)
                      }
                    }
                  }}
                  className="inline-flex min-h-[30px] shrink-0 items-center gap-1 rounded-lg border border-stone-200 bg-stone-50 px-2 py-1 text-[11px] font-medium text-stone-700 hover:border-teal-300 hover:bg-teal-50 hover:text-teal-700 disabled:cursor-not-allowed disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-800/80 dark:text-zinc-200 dark:hover:border-teal-700 dark:hover:bg-teal-950/40 dark:hover:text-teal-300"
                >
                  {copyingHighlights ? (
                    <Loader2 className="h-3 w-3 animate-spin" />
                  ) : copiedHighlights ? (
                    <Check className="h-3 w-3 text-teal-600 dark:text-teal-400" />
                  ) : (
                    <Copy className="h-3 w-3" />
                  )}
                  {copiedHighlights ? '已复制' : `复制批注 (${annotations.length})`}
                </button>
              </div>
              {markdownExportState?.disabled && markdownExportState.reason && (
                <p className="mt-1 text-[11px] leading-snug text-stone-500 dark:text-zinc-400">
                  {markdownExportState.reason}
                </p>
              )}
            </div>
          )}
          {annotations.length === 0 ? (
            <div className="py-10 text-center text-stone-400 dark:text-zinc-500">
              <p>暂无划线或笔记。</p>
              <p className="mt-1">在正文中选中任意文字即可划线或写想法。</p>
            </div>
          ) : (
            annotations.map((ann) => {
              const isActive = activeAnnotationId === ann.id
              return (
                <div
                  key={`${entry.id}-${ann.id}`}
                  data-note-card={ann.id}
                  className={`rounded-xl border p-2.5 transition ${
                    isActive
                      ? 'border-teal-600 ring-1 ring-teal-500/35 dark:border-teal-400'
                      : 'border-stone-200 hover:border-teal-500/60 dark:border-zinc-800'
                  }`}
                >
                  <div className="mb-1 flex items-center justify-between gap-2">
                    <span className="inline-flex items-center gap-1.5 text-[11px] text-stone-500 dark:text-zinc-400">
                      <span
                        className={`h-2 w-2 rounded-full ${
                          ANNOTATION_COLORS.find((c) => c.id === ann.color)?.dotClass ?? 'bg-amber-400'
                        }`}
                      />
                      {ann.view_mode === 'fulltext' ? '提取全文' : 'RSS原文'}
                    </span>
                    <div className="flex items-center gap-1">
                      <button
                        type="button"
                        onClick={() => onOpenEdit(ann)}
                        className="rounded px-1.5 py-0.5 text-[11px] text-stone-500 hover:bg-stone-100 dark:hover:bg-zinc-800"
                      >
                        颜色/追记
                      </button>
                      {confirmDeleteId === ann.id ? (
                        <div className="inline-flex items-center gap-1">
                          <button
                            type="button"
                            disabled={savingAnnotation}
                            onClick={() => {
                              setConfirmDeleteId(null)
                              onDelete(ann.id)
                            }}
                            className="rounded bg-red-600 px-1.5 py-0.5 text-[10px] font-medium text-white hover:bg-red-700 disabled:opacity-50"
                          >
                            确认删除
                          </button>
                          <button
                            type="button"
                            disabled={savingAnnotation}
                            onClick={() => setConfirmDeleteId(null)}
                            className="rounded border border-stone-200 px-1 py-0.5 text-[10px] text-stone-500 hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800"
                          >
                            取消
                          </button>
                        </div>
                      ) : (
                        <button
                          type="button"
                          disabled={savingAnnotation}
                          onClick={() => setConfirmDeleteId(ann.id)}
                          className="rounded p-1 text-stone-400 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-950/30"
                          title="删除划线"
                          aria-label="删除划线"
                        >
                          <Trash2 className="h-3 w-3" />
                        </button>
                      )}
                    </div>
                  </div>
                  <button type="button" onClick={() => onJump(ann)} className="block w-full text-left">
                    <blockquote className="line-clamp-3 border-l-2 border-amber-400 pl-2 text-stone-800 dark:text-zinc-200">
                      {ann.quote_text}
                    </blockquote>
                  </button>
                  <AnnotationCommentsSection
                    ann={ann}
                    currentEntryId={entry.id}
                    saving={savingAnnotation}
                    showInlineAdd
                    onAddComment={onAddComment}
                    onUpdateComment={onUpdateComment}
                    onDeleteComment={onDeleteComment}
                    onOpenLinkedEntry={onOpenLinkedEntry}
                  />
                </div>
              )
            })
          )}

          {/* Collapsible Article Links (Outgoing + Incoming Backlinks) */}
          <div className="mt-3 border-t border-stone-200 pt-3 dark:border-zinc-800">
            <div className="flex items-center justify-between gap-2">
              <button
                type="button"
                onClick={() => setLinksExpanded((v) => !v)}
                className="inline-flex min-w-0 items-center gap-1.5 text-xs font-semibold text-stone-700 hover:text-stone-900 dark:text-zinc-200 dark:hover:text-zinc-100"
              >
                {linksExpanded ? <ChevronDown className="h-3.5 w-3.5 shrink-0 text-stone-400" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0 text-stone-400" />}
                <Link2 className="h-3.5 w-3.5 shrink-0 text-teal-600 dark:text-teal-400" />
                <span>文章关联</span>
                {linksTotal > 0 && (
                  <span className="rounded-full bg-teal-50 px-1.5 py-0.5 text-[10px] font-medium tabular-nums text-teal-700 dark:bg-teal-950/50 dark:text-teal-300">
                    {linksTotal}
                  </span>
                )}
              </button>
              <button
                type="button"
                disabled={savingLink}
                onClick={() => {
                  setLinksExpanded(true)
                  setLinkPickerOpen((v) => !v)
                }}
                className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium text-teal-700 hover:bg-teal-50 disabled:opacity-50 dark:text-teal-400 dark:hover:bg-teal-950/40"
              >
                <Plus className="h-3 w-3" />
                {linkPickerOpen ? '收起' : '关联'}
              </button>
            </div>

            {linksExpanded && (
              <div className="mt-2 space-y-2">
                {linksLoadErr && (
                  <div className="flex items-center justify-between gap-2 rounded-lg border border-red-200 bg-red-50 px-2.5 py-1.5 text-[11px] text-red-700 dark:border-red-900/50 dark:bg-red-950/30 dark:text-red-300">
                    <span className="truncate">{linksLoadErr}</span>
                    <button type="button" onClick={onRetryLinks} className="shrink-0 font-medium underline">
                      重试
                    </button>
                  </div>
                )}

                {linkPickerOpen && (
                  <div
                    data-fw-link-picker-open="1"
                    className="space-y-1.5 rounded-xl border border-stone-200 bg-stone-50 p-2 dark:border-zinc-700 dark:bg-zinc-800/70"
                  >
                    <div className="flex items-center gap-1.5 rounded-lg border border-stone-300 bg-white px-2 py-1 dark:border-zinc-700 dark:bg-zinc-900">
                      <Search className="h-3 w-3 shrink-0 text-stone-400 dark:text-zinc-400" />
                      <input
                        type="text"
                        value={linkQuery}
                        onChange={(e) => setLinkQuery(e.target.value)}
                        placeholder="搜索要关联的文章标题…"
                        autoFocus
                        className="w-full bg-transparent text-xs outline-none"
                      />
                      {linkQuery && (
                        <button
                          type="button"
                          onClick={() => setLinkQuery('')}
                          aria-label="清空搜索"
                          className="text-stone-400 hover:text-stone-600 dark:text-zinc-400 dark:hover:text-zinc-200"
                        >
                          <X className="h-3 w-3" />
                        </button>
                      )}
                    </div>
                    <input
                      type="text"
                      value={linkNote}
                      onChange={(e) => setLinkNote(e.target.value)}
                      placeholder="关联说明（可选，例如：前置背景 / 反方观点）"
                      className="w-full rounded-lg border border-stone-200 bg-white px-2 py-1 text-[11px] focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-900"
                    />
                    <div className="max-h-44 space-y-1 overflow-y-auto">
                      {searchingLinks ? (
                        <div className="flex items-center justify-center gap-1.5 py-3 text-[11px] text-stone-400 dark:text-zinc-400">
                          <Loader2 className="h-3 w-3 animate-spin" />
                          搜索文章…
                        </div>
                      ) : linkSearchErr ? (
                        <div className="px-2 py-2.5 text-center text-[11px] text-red-600 dark:text-red-400">{linkSearchErr}</div>
                      ) : linkCandidates.length === 0 ? (
                        <div className="py-2.5 text-center text-[11px] text-stone-400 dark:text-zinc-400">未找到可关联文章</div>
                      ) : (
                        linkCandidates.map((cand) => {
                          const alreadyLinked = manualLinkedTargetIds.has(cand.id)
                          return (
                            <button
                              key={cand.id}
                              type="button"
                              disabled={savingLink}
                              onClick={async () => {
                                const ok = await onCreateLink(cand.id, linkNote)
                                if (ok) {
                                  setLinkNote('')
                                  setLinkPickerOpen(false)
                                }
                              }}
                              className="flex w-full items-center justify-between gap-2 rounded-lg bg-white px-2 py-1.5 text-left hover:bg-teal-50 disabled:opacity-50 dark:bg-zinc-900 dark:hover:bg-teal-950/40"
                            >
                              <div className="min-w-0 flex-1">
                                <div className="line-clamp-1 text-[11px] font-medium text-stone-800 dark:text-zinc-200">
                                  {cand.title || '（无标题）'}
                                </div>
                                <div className="truncate text-[10px] text-stone-400 dark:text-zinc-400">
                                  {cand.feed_title || '未知来源'} · {formatRelativeTime(cand.published_at)}
                                </div>
                              </div>
                              <span className="shrink-0 rounded bg-teal-50 px-1.5 py-0.5 text-[10px] font-medium text-teal-700 dark:bg-teal-950/50 dark:text-teal-300">
                                {alreadyLinked ? '更新' : '关联'}
                              </span>
                            </button>
                          )
                        })
                      )}
                    </div>
                  </div>
                )}

                {linksTotal === 0 && !linkPickerOpen ? (
                  <p className="py-2 text-center text-[11px] text-stone-400 dark:text-zinc-400">
                    暂无关联文章，点击右上「关联」或在笔记中输入 @ 引用其他文章
                  </p>
                ) : (
                  <div className="space-y-2.5">
                    {entryLinks.outgoing.length > 0 && (
                      <div className="space-y-1.5">
                        <div className="flex items-center gap-1 text-[11px] font-medium text-stone-500 dark:text-zinc-400">
                          <ArrowUpRight className="h-3 w-3 text-teal-600 dark:text-teal-400" />
                          <span>出链 · 关联的文章 ({entryLinks.outgoing.length})</span>
                        </div>
                        {entryLinks.outgoing.map((link) => (
                          <div
                            key={`out-${link.id}`}
                            className="rounded-xl border border-stone-200 bg-stone-50 p-2 transition hover:border-teal-500/70 dark:border-zinc-800 dark:bg-zinc-800/70"
                          >
                            <div className="flex items-start justify-between gap-1.5">
                              <button
                                type="button"
                                onClick={() => onOpenLinkedEntry?.(link.peer_entry_id)}
                                className="min-w-0 flex-1 text-left"
                              >
                                <div className="line-clamp-2 text-xs font-medium text-stone-800 hover:text-teal-700 hover:underline dark:text-zinc-200 dark:hover:text-teal-300">
                                  {link.peer_title || `文章 #${link.peer_entry_id}`}
                                </div>
                                <div className="mt-0.5 flex items-center gap-1.5 text-[10px] text-stone-400 dark:text-zinc-400">
                                  <span className="truncate">{link.peer_feed_title || '未知来源'}</span>
                                  <span>·</span>
                                  <span className="shrink-0 rounded bg-stone-100 px-1 py-0.5 text-[9px] text-stone-600 dark:bg-zinc-700 dark:text-zinc-300">
                                    {link.relation_type === 'mention' ? '@ 引用' : '手动'}
                                  </span>
                                </div>
                              </button>
                              {link.relation_type === 'manual' && (
                                <button
                                  type="button"
                                  disabled={savingLink}
                                  onClick={() => void onDeleteLink(link.id)}
                                  title="取消手动关联"
                                  aria-label="取消手动关联"
                                  className="shrink-0 rounded p-1 text-stone-400 hover:bg-red-50 hover:text-red-600 disabled:opacity-40 dark:hover:bg-red-950/30 dark:hover:text-red-400"
                                >
                                  <Trash2 className="h-3 w-3" />
                                </button>
                              )}
                            </div>
                            {link.note && (
                              <div className="mt-1.5 rounded-lg bg-white px-2 py-1 text-[11px] leading-relaxed text-stone-600 dark:bg-zinc-900 dark:text-zinc-300">
                                <MentionText text={link.note} onOpenEntry={onOpenLinkedEntry} />
                              </div>
                            )}
                          </div>
                        ))}
                      </div>
                    )}

                    {entryLinks.incoming.length > 0 && (
                      <div className="space-y-1.5">
                        <div className="flex items-center gap-1 text-[11px] font-medium text-stone-500 dark:text-zinc-400">
                          <ArrowDownLeft className="h-3 w-3 text-amber-600 dark:text-amber-400" />
                          <span>反向链接 · 引用了本文 ({entryLinks.incoming.length})</span>
                        </div>
                        {entryLinks.incoming.map((link) => (
                          <div
                            key={`in-${link.id}`}
                            className="rounded-xl border border-stone-200 bg-stone-50 p-2 transition hover:border-teal-500/70 dark:border-zinc-800 dark:bg-zinc-800/70"
                          >
                            <button
                              type="button"
                              onClick={() => onOpenLinkedEntry?.(link.peer_entry_id)}
                              className="block w-full text-left"
                            >
                              <div className="line-clamp-2 text-xs font-medium text-stone-800 hover:text-teal-700 hover:underline dark:text-zinc-200 dark:hover:text-teal-300">
                                {link.peer_title || `文章 #${link.peer_entry_id}`}
                              </div>
                              <div className="mt-0.5 flex items-center gap-1.5 text-[10px] text-stone-400 dark:text-zinc-400">
                                <span className="truncate">{link.peer_feed_title || '未知来源'}</span>
                                <span>·</span>
                                <span className="shrink-0 rounded bg-stone-100 px-1 py-0.5 text-[9px] text-stone-600 dark:bg-zinc-700 dark:text-zinc-300">
                                  {link.relation_type === 'mention' ? '@ 引用' : '手动'}
                                </span>
                              </div>
                            </button>
                            {link.note && (
                              <div className="mt-1.5 rounded-lg bg-white px-2 py-1 text-[11px] leading-relaxed text-stone-600 dark:bg-zinc-900 dark:text-zinc-300">
                                <MentionText text={link.note} onOpenEntry={onOpenLinkedEntry} />
                              </div>
                            )}
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                )}
              </div>
            )}
          </div>

          {/* Collapsible Vector Similar Entries Recommendation (lazy-loaded on expand) */}
          {vectorAvailable && (
            <div className="mt-3 border-t border-stone-200 pt-3 dark:border-zinc-800">
              <div className="flex items-center justify-between gap-2">
                <button
                  type="button"
                  onClick={() => setSimilarExpanded((v) => !v)}
                  className="inline-flex min-w-0 items-center gap-1.5 text-xs font-semibold text-stone-700 hover:text-stone-900 dark:text-zinc-200 dark:hover:text-zinc-100"
                >
                  {similarExpanded ? (
                    <ChevronDown className="h-3.5 w-3.5 shrink-0 text-stone-400 dark:text-zinc-400" />
                  ) : (
                    <ChevronRight className="h-3.5 w-3.5 shrink-0 text-stone-400 dark:text-zinc-400" />
                  )}
                  <Sparkles className="h-3.5 w-3.5 shrink-0 text-teal-600 dark:text-teal-400" />
                  <span>相似文章推荐</span>
                  {similarLoadedEntryId === entry.id && similarEntries.length > 0 && (
                    <span className="rounded-full bg-teal-50 px-1.5 py-0.5 text-[10px] font-medium tabular-nums text-teal-700 dark:bg-teal-950/50 dark:text-teal-300">
                      {similarEntries.length}
                    </span>
                  )}
                </button>
                {similarExpanded && (
                  <button
                    type="button"
                    disabled={loadingSimilar}
                    onClick={() => void loadSimilarForEntry(entry.id)}
                    title="重新计算相似文章"
                    aria-label="重新计算相似文章"
                    className="rounded p-1 text-stone-400 hover:bg-stone-100 hover:text-stone-700 disabled:opacity-40 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
                  >
                    <RefreshCw className={`h-3 w-3 ${loadingSimilar ? 'animate-spin' : ''}`} />
                  </button>
                )}
              </div>

              {similarExpanded && (
                <div className="mt-2 space-y-1.5">
                  {similarErr && (
                    <div className="flex items-center justify-between gap-2 rounded-lg border border-red-200 bg-red-50 px-2.5 py-1.5 text-[11px] text-red-700 dark:border-red-900/50 dark:bg-red-950/30 dark:text-red-300">
                      <span className="truncate">{similarErr}</span>
                      <button type="button" onClick={() => void loadSimilarForEntry(entry.id)} className="shrink-0 font-medium underline">
                        重试
                      </button>
                    </div>
                  )}
                  {loadingSimilar ? (
                    <div className="flex items-center justify-center gap-1.5 py-4 text-[11px] text-stone-400 dark:text-zinc-400">
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      计算语义相似度…
                    </div>
                  ) : similarEntries.length === 0 && !similarErr ? (
                    <p className="py-2 text-center text-[11px] text-stone-400 dark:text-zinc-400">
                      暂无高相似度文章（可在「设置 → AI 与 MCP」补齐更多文章向量）
                    </p>
                  ) : (
                    similarEntries.map((sim) => {
                      const alreadyLinked = manualLinkedTargetIds.has(sim.id)
                      return (
                        <div
                          key={`sim-${sim.id}`}
                          className="rounded-xl border border-stone-200 bg-stone-50 p-2 transition hover:border-teal-500/70 dark:border-zinc-800 dark:bg-zinc-800/70"
                        >
                          <div className="flex items-start justify-between gap-1.5">
                            <button
                              type="button"
                              onClick={() => onOpenLinkedEntry?.(sim.id)}
                              className="min-w-0 flex-1 text-left"
                            >
                              <div className="line-clamp-2 text-xs font-medium text-stone-800 hover:text-teal-700 hover:underline dark:text-zinc-200 dark:hover:text-teal-300">
                                {sim.title || `文章 #${sim.id}`}
                              </div>
                              <div className="mt-0.5 flex items-center gap-1.5 text-[10px] text-stone-400 dark:text-zinc-400">
                                <span className="truncate">{sim.feed_title || '未知来源'}</span>
                                <span>·</span>
                                <span className="shrink-0 font-medium tabular-nums text-teal-700 dark:text-teal-300">
                                  {Math.round(sim.score * 100)}%
                                </span>
                              </div>
                            </button>
                            <button
                              type="button"
                              disabled={savingLink || alreadyLinked}
                              onClick={() => void onCreateLink(sim.id, '相似文章推荐')}
                              className="shrink-0 rounded bg-teal-50 px-1.5 py-0.5 text-[10px] font-medium text-teal-700 hover:bg-teal-100 disabled:opacity-50 dark:bg-teal-950/50 dark:text-teal-300 dark:hover:bg-teal-950/80"
                            >
                              {alreadyLinked ? '已关联' : '+ 关联'}
                            </button>
                          </div>
                        </div>
                      )
                    })
                  )}
                </div>
              )}
            </div>
          )}
        </div>
      )}
    </>
  )
})
