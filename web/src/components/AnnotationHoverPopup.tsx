import { MessageSquareText, PanelRightOpen, Pencil, Trash2, X } from 'lucide-react'
import { memo, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { AnnotationColor, EntryAnnotation } from '../types'
import { ANNOTATION_COLORS } from '../utils/annotations'
import { formatRelativeTime } from '../utils/viewConfig'
import { MentionText } from './MentionText'

export interface PopupAnchorRect {
  top: number
  bottom: number
  left: number
  width: number
}

interface Props {
  annotation: EntryAnnotation
  anchorRect: PopupAnchorRect
  saving: boolean
  isTouchTriggered?: boolean
  onMouseEnter: () => void
  onMouseLeave: () => void
  onClose: () => void
  onChangeColor: (annId: number, color: AnnotationColor) => void
  onOpenEdit: (ann: EntryAnnotation) => void
  onLocateInSidebar: (ann: EntryAnnotation) => void
  onDelete: (annId: number) => void
  onOpenLinkedEntry?: (entryId: number) => void
}

const POPUP_GAP = 8
const VIEWPORT_MARGIN = 12
const TOP_SAFE_BOUND = 56

export const AnnotationHoverPopup = memo(function AnnotationHoverPopup({
  annotation,
  anchorRect,
  saving,
  isTouchTriggered = false,
  onMouseEnter,
  onMouseLeave,
  onClose,
  onChangeColor,
  onOpenEdit,
  onLocateInSidebar,
  onDelete,
  onOpenLinkedEntry,
}: Props) {
  const cardRef = useRef<HTMLDivElement | null>(null)
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [pos, setPos] = useState<{ top: number; left: number; ready: boolean }>({
    top: anchorRect.bottom + POPUP_GAP,
    left: anchorRect.left,
    ready: false,
  })

  useEffect(() => {
    setConfirmDelete(false)
  }, [annotation.id])

  useLayoutEffect(() => {
    const el = cardRef.current
    const winW = typeof window !== 'undefined' ? window.innerWidth : 1200
    const winH = typeof window !== 'undefined' ? window.innerHeight : 800
    const cardW = el ? el.offsetWidth : 304
    const cardH = el ? el.offsetHeight : 180

    const centerX = anchorRect.left + anchorRect.width / 2
    const left = Math.max(VIEWPORT_MARGIN, Math.min(winW - cardW - VIEWPORT_MARGIN, Math.round(centerX - cardW / 2)))

    const belowTop = anchorRect.bottom + POPUP_GAP
    const aboveTop = anchorRect.top - cardH - POPUP_GAP
    let top = belowTop
    if (belowTop + cardH > winH - VIEWPORT_MARGIN && aboveTop >= TOP_SAFE_BOUND) {
      top = aboveTop
    } else if (belowTop + cardH > winH - VIEWPORT_MARGIN) {
      top = Math.max(TOP_SAFE_BOUND, winH - cardH - VIEWPORT_MARGIN)
    }

    setPos({ top: Math.round(top), left, ready: true })
  }, [anchorRect.top, anchorRect.bottom, anchorRect.left, anchorRect.width, annotation.id, annotation.comments?.length, annotation.note])

  const comments = useMemo(() => {
    if (annotation.comments && annotation.comments.length > 0) return annotation.comments
    if (annotation.note && annotation.note.trim()) {
      return [
        {
          id: 0,
          user_id: annotation.user_id,
          annotation_id: annotation.id,
          content: annotation.note,
          created_at: annotation.created_at,
          updated_at: annotation.updated_at,
        },
      ]
    }
    return []
  }, [annotation])

  return (
    <div
      ref={cardRef}
      data-fw-hover-popup="1"
      role="dialog"
      aria-label="批注笔记预览"
      onMouseEnter={onMouseEnter}
      onMouseLeave={onMouseLeave}
      onClick={(e) => e.stopPropagation()}
      style={{
        top: `${pos.top}px`,
        left: `${pos.left}px`,
        opacity: pos.ready ? 1 : 0,
      }}
      className="fixed z-40 w-[304px] max-w-[calc(100vw-24px)] rounded-2xl border border-stone-200 bg-white p-3 text-xs shadow-2xl transition-opacity duration-100 dark:border-zinc-700 dark:bg-zinc-900"
    >
      {/* Top bar: color switcher + timestamp + actions */}
      <div className="mb-2 flex items-center justify-between gap-2">
        <div className="flex items-center gap-1.5">
          {ANNOTATION_COLORS.map((c) => (
            <button
              key={c.id}
              type="button"
              disabled={saving}
              onClick={() => onChangeColor(annotation.id, c.id)}
              title={`切换颜色：${c.label}`}
              aria-label={`切换批注颜色为${c.label}`}
              className={`h-3.5 w-3.5 rounded-full ${c.dotClass} transition ${
                annotation.color === c.id
                  ? 'ring-2 ring-stone-500 ring-offset-1 dark:ring-zinc-300 dark:ring-offset-zinc-900'
                  : 'opacity-55 hover:scale-110 hover:opacity-100'
              }`}
            />
          ))}
          <span className="ml-1 text-[10px] text-stone-400 dark:text-zinc-500">
            {formatRelativeTime(annotation.updated_at)}
          </span>
        </div>
        <div className="flex items-center gap-0.5">
          <button
            type="button"
            onClick={() => onLocateInSidebar(annotation)}
            title="在右侧批注栏查看"
            aria-label="在右侧批注栏查看"
            className="rounded-md p-1 text-stone-400 hover:bg-stone-100 hover:text-stone-700 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
          >
            <PanelRightOpen className="h-3.5 w-3.5" />
          </button>
          {isTouchTriggered && (
            <button
              type="button"
              onClick={onClose}
              title="关闭"
              aria-label="关闭批注预览"
              className="rounded-md p-1 text-stone-400 hover:bg-stone-100 hover:text-stone-700 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          )}
        </div>
      </div>

      {/* Note / comments body */}
      {comments.length > 0 ? (
        <div className="max-h-52 space-y-1.5 overflow-y-auto pr-0.5">
          {comments.map((c) => (
            <div
              key={c.id || 'legacy'}
              className="rounded-xl bg-stone-50 px-2.5 py-2 leading-relaxed text-stone-800 dark:bg-zinc-800/80 dark:text-zinc-200"
            >
              <div className="select-text whitespace-pre-wrap break-words">
                <MentionText text={c.content} onOpenEntry={onOpenLinkedEntry} />
              </div>
              {comments.length > 1 && (
                <div className="mt-1 text-[10px] text-stone-400 dark:text-zinc-500">
                  {formatRelativeTime(c.created_at)}
                </div>
              )}
            </div>
          ))}
        </div>
      ) : (
        <div className="rounded-xl border border-dashed border-stone-200 bg-stone-50/70 px-2.5 py-2 text-stone-500 dark:border-zinc-800 dark:bg-zinc-800/50 dark:text-zinc-400">
          <div className="line-clamp-2 text-[11px] italic">“{annotation.quote_text}”</div>
          <div className="mt-1 text-[10px] text-stone-400 dark:text-zinc-500">暂无笔记，点击下方添加想法</div>
        </div>
      )}

      {/* Footer actions */}
      <div className="mt-2.5 flex items-center justify-between gap-2 border-t border-stone-100 pt-2 dark:border-zinc-800">
        {confirmDelete ? (
          <div className="inline-flex items-center gap-1">
            <button
              type="button"
              disabled={saving}
              onClick={() => {
                setConfirmDelete(false)
                onDelete(annotation.id)
              }}
              className="rounded-lg bg-red-600 px-2 py-1 text-[11px] font-medium text-white hover:bg-red-700 disabled:opacity-50"
            >
              确认删除
            </button>
            <button
              type="button"
              disabled={saving}
              onClick={() => setConfirmDelete(false)}
              className="rounded-lg border border-stone-200 px-2 py-1 text-[11px] text-stone-600 hover:bg-stone-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
            >
              取消
            </button>
          </div>
        ) : (
          <button
            type="button"
            disabled={saving}
            onClick={() => setConfirmDelete(true)}
            className="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-[11px] text-stone-500 hover:bg-red-50 hover:text-red-600 disabled:opacity-50 dark:text-zinc-400 dark:hover:bg-red-950/30 dark:hover:text-red-400"
          >
            <Trash2 className="h-3 w-3" />
            删除
          </button>
        )}

        <button
          type="button"
          onClick={() => onOpenEdit(annotation)}
          className="inline-flex items-center gap-1 rounded-lg bg-teal-600 px-2.5 py-1 text-[11px] font-medium text-white hover:bg-teal-700"
        >
          {comments.length > 0 ? <Pencil className="h-3 w-3" /> : <MessageSquareText className="h-3 w-3" />}
          {comments.length > 0 ? '编辑 / 追记' : '写笔记'}
        </button>
      </div>
    </div>
  )
})
