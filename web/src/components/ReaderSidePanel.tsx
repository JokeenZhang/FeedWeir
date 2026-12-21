import { Highlighter, ListTree, Pin, PinOff, Plus, Trash2, X } from 'lucide-react'
import { memo, useEffect, useMemo, useRef, useState } from 'react'
import type { Entry, EntryAnnotation } from '../types'
import { ANNOTATION_COLORS } from '../utils/annotations'
import type { TocItem } from '../utils/articleToc'
import { formatRelativeTime } from '../utils/viewConfig'

export type ReaderSidePanelTab = 'toc' | 'annotations'

export function AnnotationCommentsSection({
  ann,
  saving,
  showInlineAdd,
  flushEditRef,
  onAddComment,
  onUpdateComment,
  onDeleteComment,
}: {
  ann: EntryAnnotation
  saving: boolean
  showInlineAdd: boolean
  flushEditRef?: React.MutableRefObject<(() => Promise<boolean>) | null>
  onAddComment: (annId: number, content: string) => Promise<boolean>
  onUpdateComment: (annId: number, commentId: number, content: string) => Promise<boolean>
  onDeleteComment: (annId: number, commentId: number) => Promise<void>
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
              <textarea
                rows={2}
                value={editDraft}
                onChange={(e) => setEditDraft(e.target.value)}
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
              <div className="whitespace-pre-wrap leading-relaxed">{c.content}</div>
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
            <textarea
              rows={2}
              value={addDraft}
              onChange={(e) => setAddDraft(e.target.value)}
              placeholder="追加新笔记…"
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
  otherModeAnnotationsCount: number
  otherModeKey: 'feed' | 'fulltext'
  savingAnnotation: boolean
  canPinPanel: boolean
  isPanelPinned: boolean
  onSelectTab: (tab: ReaderSidePanelTab) => void
  onSelectTocItem: (item: TocItem) => void
  onRetryLoad: () => void
  onSwitchOtherMode: () => void
  onTogglePin: () => void
  onClose: () => void
  onJump: (ann: EntryAnnotation) => void
  onOpenEdit: (ann: EntryAnnotation) => void
  onDelete: (annId: number) => void
  onAddComment: (annId: number, content: string) => Promise<boolean>
  onUpdateComment: (annId: number, commentId: number, content: string) => Promise<boolean>
  onDeleteComment: (annId: number, commentId: number) => Promise<void>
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
  otherModeAnnotationsCount,
  otherModeKey,
  savingAnnotation,
  canPinPanel,
  isPanelPinned,
  onSelectTab,
  onSelectTocItem,
  onRetryLoad,
  onSwitchOtherMode,
  onTogglePin,
  onClose,
  onJump,
  onOpenEdit,
  onDelete,
  onAddComment,
  onUpdateComment,
  onDeleteComment,
}: ReaderSidePanelProps) {
  const [confirmDeleteId, setConfirmDeleteId] = useState<number | null>(null)
  const tocListRef = useRef<HTMLDivElement | null>(null)
  const notesListRef = useRef<HTMLDivElement | null>(null)

  const effectiveTab: ReaderSidePanelTab = tocEnabled ? activeTab : 'annotations'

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
              {annotations.length > 0 && (
                <span className="text-[10px] tabular-nums opacity-75">({annotations.length})</span>
              )}
            </button>
          </div>
        ) : (
          <div className="flex items-center gap-1.5 pl-1 text-sm font-semibold">
            <Highlighter className="h-4 w-4 text-amber-500" />
            划线与笔记 ({annotations.length})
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
                    saving={savingAnnotation}
                    showInlineAdd
                    onAddComment={onAddComment}
                    onUpdateComment={onUpdateComment}
                    onDeleteComment={onDeleteComment}
                  />
                </div>
              )
            })
          )}
        </div>
      )}
    </>
  )
})
