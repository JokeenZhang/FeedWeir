import { Copy, Loader2, MessageSquareText, Trash2, X } from 'lucide-react'
import type { MutableRefObject, RefObject } from 'react'
import type { AnnotationColor, Entry, EntryAnnotation } from '../../types'
import { ANNOTATION_COLORS, type SelectionAnchor } from '../../utils/annotations'
import { AnnotationHoverPopup, type PopupAnchorRect } from '../AnnotationHoverPopup'
import { MentionTextarea } from '../MentionTextarea'
import { AnnotationCommentsSection, type ReaderSidePanelTab } from '../ReaderSidePanel'

export interface ReaderHoverPopupState {
  annotationId: number
  anchorRect: PopupAnchorRect
  touch: boolean
}

export interface ReaderNoteModalState {
  mode: 'create' | 'edit'
  annotationId?: number
  viewMode: 'feed' | 'fulltext'
  quote_text: string
  prefix_context: string
  suffix_context: string
  color: AnnotationColor
  note: string
}

export interface ReaderAnnotationLayerProps {
  entry: Entry
  annotations: EntryAnnotation[]
  visibleAnnotations: EntryAnnotation[]
  hoverPopup: ReaderHoverPopupState | null
  selectionAnchor: SelectionAnchor | null
  noteModal: ReaderNoteModalState | null
  noteModalRef: RefObject<HTMLFormElement | null>
  savingAnnotation: boolean
  annotationErr: string
  confirmDeleteNoteId: number | null
  hoverLeaveTimerRef: MutableRefObject<number | null>
  flushCommentEditRef: MutableRefObject<(() => Promise<boolean>) | null>
  clearHoverTimers: () => void
  scheduleCloseHoverPopup: () => void
  setHoverPopup: (v: ReaderHoverPopupState | null) => void
  setSelectionAnchor: (v: SelectionAnchor | null) => void
  setNoteModal: (v: ReaderNoteModalState | null | ((prev: ReaderNoteModalState | null) => ReaderNoteModalState | null)) => void
  setConfirmDeleteNoteId: (v: number | null) => void
  flashActiveAnnotation: (id: number) => void
  updateSidePanelTab: (tab: ReaderSidePanelTab | null, opts?: { autoPinOnWide?: boolean }) => void
  openEditModalForAnnotation: (ann: EntryAnnotation) => void
  handleCreateQuickHighlight: (color: AnnotationColor, openNoteAfter?: boolean) => Promise<void>
  handleQuickChangeAnnotationColor: (annId: number, color: AnnotationColor) => Promise<void>
  handleSaveNoteModal: (e: React.FormEvent) => Promise<void>
  handleDeleteAnnotation: (id: number) => Promise<void>
  handleAddAnnotationComment: (annId: number, content: string) => Promise<boolean>
  handleUpdateAnnotationComment: (annId: number, commentId: number, content: string) => Promise<boolean>
  handleDeleteAnnotationComment: (annId: number, commentId: number) => Promise<void>
  onOpenLinkedEntry?: (entryId: number) => void
}

export function ReaderAnnotationLayer({
  entry,
  annotations,
  visibleAnnotations,
  hoverPopup,
  selectionAnchor,
  noteModal,
  noteModalRef,
  savingAnnotation,
  annotationErr,
  confirmDeleteNoteId,
  hoverLeaveTimerRef,
  flushCommentEditRef,
  clearHoverTimers,
  scheduleCloseHoverPopup,
  setHoverPopup,
  setSelectionAnchor,
  setNoteModal,
  setConfirmDeleteNoteId,
  flashActiveAnnotation,
  updateSidePanelTab,
  openEditModalForAnnotation,
  handleCreateQuickHighlight,
  handleQuickChangeAnnotationColor,
  handleSaveNoteModal,
  handleDeleteAnnotation,
  handleAddAnnotationComment,
  handleUpdateAnnotationComment,
  handleDeleteAnnotationComment,
  onOpenLinkedEntry,
}: ReaderAnnotationLayerProps) {
  return (
    <>
      {/* Annotation Hover / Tap Preview Popup */}
      {hoverPopup && !noteModal && !selectionAnchor && (() => {
        const popupAnn = visibleAnnotations.find((a) => a.id === hoverPopup.annotationId)
        if (!popupAnn) return null
        return (
          <AnnotationHoverPopup
            annotation={popupAnn}
            anchorRect={hoverPopup.anchorRect}
            saving={savingAnnotation}
            isTouchTriggered={hoverPopup.touch}
            onMouseEnter={() => {
              if (hoverLeaveTimerRef.current !== null) {
                window.clearTimeout(hoverLeaveTimerRef.current)
                hoverLeaveTimerRef.current = null
              }
            }}
            onMouseLeave={scheduleCloseHoverPopup}
            onClose={() => setHoverPopup(null)}
            onChangeColor={(annId, color) => void handleQuickChangeAnnotationColor(annId, color)}
            onOpenEdit={openEditModalForAnnotation}
            onLocateInSidebar={(ann) => {
              clearHoverTimers()
              setHoverPopup(null)
              flashActiveAnnotation(ann.id)
              updateSidePanelTab('annotations')
            }}
            onDelete={(annId) => void handleDeleteAnnotation(annId)}
            onOpenLinkedEntry={(targetId) => {
              clearHoverTimers()
              setHoverPopup(null)
              onOpenLinkedEntry?.(targetId)
            }}
          />
        )
      })()}

      {/* Floating Selection Toolbar */}
      {selectionAnchor && !noteModal && (
        <div
          style={{
            top: `${
              selectionAnchor.rect.top < 96
                ? Math.min(window.innerHeight - 52, selectionAnchor.rect.bottom + 8)
                : Math.max(54, selectionAnchor.rect.top - 46)
            }px`,
            left: `${Math.max(16, Math.min(window.innerWidth - 260, selectionAnchor.rect.left + selectionAnchor.rect.width / 2 - 115))}px`,
          }}
          onMouseDown={(e) => e.preventDefault()}
          className="fixed z-40 flex items-center gap-1.5 rounded-full border border-stone-200 bg-white px-2.5 py-1.5 shadow-xl dark:border-zinc-700 dark:bg-zinc-900"
        >
          {ANNOTATION_COLORS.map((c) => (
            <button
              key={c.id}
              type="button"
              disabled={savingAnnotation}
              onClick={() => void handleCreateQuickHighlight(c.id, false)}
              title={`高亮：${c.label}`}
              className={`h-5 w-5 rounded-full ${c.dotClass} ring-2 ring-transparent transition hover:scale-110 hover:ring-stone-400 disabled:opacity-50`}
            />
          ))}
          <div className="mx-0.5 h-4 w-px bg-stone-200 dark:bg-zinc-700" />
          <button
            type="button"
            onClick={() => void handleCreateQuickHighlight('yellow', true)}
            className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium text-stone-700 hover:bg-stone-100 dark:text-zinc-200 dark:hover:bg-zinc-800"
          >
            <MessageSquareText className="h-3.5 w-3.5 text-teal-600" />
            写笔记
          </button>
          <button
            type="button"
            onClick={() => {
              void navigator.clipboard?.writeText(selectionAnchor.quote_text).catch(() => {})
              setSelectionAnchor(null)
              window.getSelection()?.removeAllRanges()
            }}
            className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs text-stone-600 hover:bg-stone-100 dark:text-zinc-300 dark:hover:bg-zinc-800"
          >
            <Copy className="h-3.5 w-3.5" />
            复制
          </button>
        </div>
      )}

      {/* Annotation Note Editor Modal */}
      {noteModal && (() => {
        const modalAnn =
          noteModal.mode === 'edit' && noteModal.annotationId
            ? annotations.find((a) => a.id === noteModal.annotationId) ?? null
            : null
        return (
          <div
            role="dialog"
            aria-modal="true"
            aria-label="编辑划线与笔记"
            className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-xs"
            onMouseDown={(e) => {
              if (e.target === e.currentTarget && !savingAnnotation) setNoteModal(null)
            }}
          >
            <form
              ref={noteModalRef}
              onSubmit={(e) => void handleSaveNoteModal(e)}
              className="flex max-h-[88vh] w-full max-w-md flex-col space-y-3 overflow-y-auto rounded-2xl border border-stone-200 bg-white p-5 shadow-2xl dark:border-zinc-800 dark:bg-zinc-900"
            >
              <div className="flex items-center justify-between">
                <h3 className="text-sm font-semibold">{noteModal.mode === 'create' ? '添加划线笔记' : '编辑划线与笔记'}</h3>
                <button
                  type="button"
                  disabled={savingAnnotation}
                  aria-label="关闭"
                  onClick={() => {
                    if (!savingAnnotation) setNoteModal(null)
                  }}
                  className="rounded-lg p-1 text-stone-400 hover:bg-stone-100 disabled:opacity-50 dark:hover:bg-zinc-800"
                >
                  <X className="h-4 w-4" />
                </button>
              </div>
              <blockquote className="max-h-28 overflow-y-auto rounded-lg border-l-2 border-amber-400 bg-stone-50 p-2.5 text-xs text-stone-700 dark:bg-zinc-800/70 dark:text-zinc-300">
                {noteModal.quote_text}
              </blockquote>
              <div className="flex items-center gap-2">
                <span className="text-xs text-stone-500">颜色：</span>
                {ANNOTATION_COLORS.map((c) => (
                  <button
                    key={c.id}
                    type="button"
                    onClick={() => setNoteModal((prev) => (prev ? { ...prev, color: c.id } : prev))}
                    title={c.label}
                    className={`h-5 w-5 rounded-full ${c.dotClass} ${
                      noteModal.color === c.id ? 'ring-2 ring-teal-600 ring-offset-2 dark:ring-offset-zinc-900' : 'opacity-70 hover:opacity-100'
                    }`}
                  />
                ))}
              </div>
              {modalAnn && (
                <AnnotationCommentsSection
                  ann={modalAnn}
                  currentEntryId={entry.id}
                  saving={savingAnnotation}
                  showInlineAdd={false}
                  flushEditRef={flushCommentEditRef}
                  onAddComment={handleAddAnnotationComment}
                  onUpdateComment={handleUpdateAnnotationComment}
                  onDeleteComment={handleDeleteAnnotationComment}
                  onOpenLinkedEntry={(targetId: number) => {
                    setNoteModal(null)
                    onOpenLinkedEntry?.(targetId)
                  }}
                />
              )}
              <div>
                <MentionTextarea
                  rows={modalAnn ? 3 : 4}
                  value={noteModal.note}
                  onChange={(next) => setNoteModal((prev) => (prev ? { ...prev, note: next } : prev))}
                  currentEntryId={entry.id}
                  placeholder={modalAnn ? '追加一条新笔记（输入 @ 可引用其他文章，留空仅保存颜色）…' : '输入阅读笔记或想法（输入 @ 可引用其他文章，可留空仅保留划线）…'}
                  autoFocus
                  className="w-full rounded-xl border border-stone-300 px-3 py-2 text-sm focus:border-teal-600 focus:outline-none dark:border-zinc-700 dark:bg-zinc-800"
                />
              </div>
              {annotationErr && (
                <div className="rounded-lg bg-red-50 px-3 py-1.5 text-xs text-red-600 dark:bg-red-950/40 dark:text-red-400">
                  {annotationErr}
                </div>
              )}
              <div className="flex items-center justify-between gap-2 pt-1">
                {noteModal.mode === 'edit' && noteModal.annotationId ? (
                  confirmDeleteNoteId === noteModal.annotationId ? (
                    <div className="inline-flex items-center gap-1.5">
                      <button
                        type="button"
                        disabled={savingAnnotation}
                        onClick={() => {
                          setConfirmDeleteNoteId(null)
                          void handleDeleteAnnotation(noteModal.annotationId!)
                        }}
                        className="rounded-lg bg-red-600 px-2.5 py-1.5 text-xs font-medium text-white hover:bg-red-700 disabled:opacity-50"
                      >
                        确认删除
                      </button>
                      <button
                        type="button"
                        disabled={savingAnnotation}
                        onClick={() => setConfirmDeleteNoteId(null)}
                        className="rounded-lg border border-stone-200 px-2 py-1.5 text-xs text-stone-600 hover:bg-stone-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
                      >
                        取消
                      </button>
                    </div>
                  ) : (
                    <button
                      type="button"
                      disabled={savingAnnotation}
                      onClick={() => setConfirmDeleteNoteId(noteModal.annotationId!)}
                      className="inline-flex items-center gap-1 rounded-lg border border-red-200 px-3 py-1.5 text-xs font-medium text-red-600 hover:bg-red-50 disabled:opacity-50 dark:border-red-900/60 dark:text-red-400 dark:hover:bg-red-950/40"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                      删除
                    </button>
                  )
                ) : (
                  <span />
                )}
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    disabled={savingAnnotation}
                    onClick={() => {
                      if (!savingAnnotation) setNoteModal(null)
                    }}
                    className="rounded-lg border border-stone-200 px-3 py-1.5 text-xs font-medium text-stone-600 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
                  >
                    取消
                  </button>
                  <button
                    type="submit"
                    disabled={savingAnnotation}
                    className="inline-flex items-center gap-1 rounded-lg bg-teal-600 px-3.5 py-1.5 text-xs font-medium text-white hover:bg-teal-700 disabled:opacity-50"
                  >
                    {savingAnnotation && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                    {modalAnn && noteModal.note.trim() ? '追加并保存' : '保存'}
                  </button>
                </div>
              </div>
            </form>
          </div>
        )
      })()}
    </>
  )
}
