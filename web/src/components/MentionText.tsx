import { Link2 } from 'lucide-react'
import { Fragment, memo } from 'react'
import { parseMentionSegments } from '../utils/mentions'

interface Props {
  text: string
  onOpenEntry?: (entryId: number) => void
}

export const MentionText = memo(function MentionText({ text, onOpenEntry }: Props) {
  const segments = parseMentionSegments(text)
  if (segments.length === 0) return null

  return (
    <>
      {segments.map((seg, idx) => {
        if (seg.type === 'text') {
          return <Fragment key={idx}>{seg.text}</Fragment>
        }
        if (!onOpenEntry) {
          return (
            <span
              key={idx}
              className="mx-0.5 inline-flex max-w-full items-center gap-0.5 rounded bg-teal-50 px-1.5 py-0.5 align-baseline text-[11px] font-medium text-teal-700 dark:bg-teal-950/50 dark:text-teal-300"
            >
              <Link2 className="h-2.5 w-2.5 shrink-0" />
              <span className="truncate">{seg.title}</span>
            </span>
          )
        }
        return (
          <button
            key={idx}
            type="button"
            title={`打开引用文章：${seg.title}`}
            onClick={(e) => {
              e.stopPropagation()
              onOpenEntry(seg.entryId)
            }}
            className="mx-0.5 inline-flex max-w-full cursor-pointer items-center gap-0.5 rounded bg-teal-50 px-1.5 py-0.5 align-baseline text-left text-[11px] font-medium text-teal-700 transition hover:bg-teal-100 hover:underline dark:bg-teal-950/50 dark:text-teal-300 dark:hover:bg-teal-950/80"
          >
            <Link2 className="h-2.5 w-2.5 shrink-0" />
            <span className="truncate">{seg.title}</span>
          </button>
        )
      })}
    </>
  )
})
