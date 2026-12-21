export const ENTRY_MENTION_TOKEN_RE = /\[\[entry:(\d+)\|([^\]]+)\]\]/g

export type MentionSegment =
  | { type: 'text'; text: string }
  | { type: 'mention'; entryId: number; title: string }

export interface ActiveMentionQuery {
  start: number
  end: number
  query: string
}

export function formatEntryMention(entryId: number, title: string): string {
  const cleaned = title
    .replace(/[\r\n\t]+/g, ' ')
    .replace(/\[/g, '（')
    .replace(/\]/g, '）')
    .replace(/\s+/g, ' ')
    .trim()
  const truncated = cleaned.length > 60 ? `${cleaned.slice(0, 60)}…` : cleaned
  const safeTitle = truncated || `文章 #${entryId}`
  return `[[entry:${entryId}|${safeTitle}]]`
}

export function parseMentionSegments(text: string): MentionSegment[] {
  if (!text || !text.includes('[[entry:')) {
    return text ? [{ type: 'text', text }] : []
  }
  const segments: MentionSegment[] = []
  let lastIndex = 0
  ENTRY_MENTION_TOKEN_RE.lastIndex = 0
  let match: RegExpExecArray | null
  while ((match = ENTRY_MENTION_TOKEN_RE.exec(text)) !== null) {
    if (match.index > lastIndex) {
      segments.push({ type: 'text', text: text.slice(lastIndex, match.index) })
    }
    const entryId = Number(match[1])
    const title = match[2]
    if (Number.isInteger(entryId) && entryId > 0) {
      segments.push({ type: 'mention', entryId, title })
    } else {
      segments.push({ type: 'text', text: match[0] })
    }
    lastIndex = match.index + match[0].length
  }
  if (lastIndex < text.length) {
    segments.push({ type: 'text', text: text.slice(lastIndex) })
  }
  return segments
}

export function findActiveMentionQuery(text: string, caretPos: number): ActiveMentionQuery | null {
  if (caretPos <= 0 || caretPos > text.length) return null
  const lookbackLimit = Math.max(0, caretPos - 48)
  for (let i = caretPos - 1; i >= lookbackLimit; i--) {
    const ch = text[i]
    if (ch === '\n' || ch === '\r' || ch === '\t' || ch === '[' || ch === ']') {
      return null
    }
    if (ch === '@') {
      // Ignore email-like tokens such as foo@bar.
      if (i > 0 && /[A-Za-z0-9._+-]/.test(text[i - 1])) {
        return null
      }
      const query = text.slice(i + 1, caretPos)
      // Avoid matching across multiple spaces after an unrelated '@'.
      if (query.startsWith(' ')) {
        return null
      }
      return {
        start: i,
        end: caretPos,
        query,
      }
    }
  }
  return null
}
