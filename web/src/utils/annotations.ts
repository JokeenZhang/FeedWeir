import type { AnnotationColor, EntryAnnotation } from '../types'

export interface SelectionAnchor {
  quote_text: string
  prefix_context: string
  suffix_context: string
  rect: {
    top: number
    bottom: number
    left: number
    width: number
  }
}

interface TextSegment {
  node: Text
  start: number
  end: number
}

interface TextIndex {
  rawText: string
  segments: TextSegment[]
  nonWsText: string | null
  nonWsToRaw: number[] | null
}

function isSkippableElement(node: Node | null): boolean {
  if (!node) return true
  const el = node.nodeType === Node.ELEMENT_NODE ? (node as HTMLElement) : node.parentElement
  if (!el) return false
  return Boolean(el.closest('script, style, noscript, button, input, textarea, select'))
}

function buildTextIndex(root: HTMLElement): TextIndex {
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
  const segments: TextSegment[] = []
  const chunks: string[] = []
  let len = 0
  let cur: Node | null
  while ((cur = walker.nextNode())) {
    if (isSkippableElement(cur)) continue
    const tNode = cur as Text
    const val = tNode.nodeValue ?? ''
    if (!val) continue
    const start = len
    chunks.push(val)
    len += val.length
    segments.push({ node: tNode, start, end: len })
  }

  return { rawText: chunks.join(''), segments, nonWsText: null, nonWsToRaw: null }
}

function ensureCompactIndex(index: TextIndex): { nonWsText: string; nonWsToRaw: number[] } {
  if (index.nonWsText !== null && index.nonWsToRaw !== null) {
    return { nonWsText: index.nonWsText, nonWsToRaw: index.nonWsToRaw }
  }
  const chars: string[] = []
  const nonWsToRaw: number[] = []
  for (let i = 0; i < index.rawText.length; i += 1) {
    const ch = index.rawText[i]
    if (!/\s/.test(ch)) {
      chars.push(ch)
      nonWsToRaw.push(i)
    }
  }
  index.nonWsText = chars.join('')
  index.nonWsToRaw = nonWsToRaw
  return { nonWsText: index.nonWsText, nonWsToRaw }
}

function computeSelectionRawRange(range: Range, index: TextIndex): { start: number; end: number } | null {
  let rawStart = -1
  let rawEnd = -1

  for (const seg of index.segments) {
    if (!range.intersectsNode(seg.node)) continue

    let segLocalStart = 0
    if (seg.node === range.startContainer) {
      segLocalStart = Math.max(0, Math.min(seg.node.length, range.startOffset))
    } else if (range.comparePoint(seg.node, 0) !== 0) {
      continue
    }

    let segLocalEnd = seg.node.length
    if (seg.node === range.endContainer) {
      segLocalEnd = Math.max(0, Math.min(seg.node.length, range.endOffset))
    } else if (range.comparePoint(seg.node, seg.node.length) > 0) {
      continue
    }

    const s = seg.start + segLocalStart
    const e = seg.start + segLocalEnd
    if (e <= s) continue

    if (rawStart === -1 || s < rawStart) rawStart = s
    if (e > rawEnd) rawEnd = e
  }

  if (rawStart < 0 || rawEnd <= rawStart) return null
  while (rawStart < rawEnd && /\s/.test(index.rawText[rawStart])) {
    rawStart += 1
  }
  while (rawEnd > rawStart && /\s/.test(index.rawText[rawEnd - 1])) {
    rawEnd -= 1
  }
  return rawEnd > rawStart ? { start: rawStart, end: rawEnd } : null
}

/**
 * Extracts a quote and exact raw surrounding context for the current selection strictly inside root.
 * Supports single-paragraph as well as cross-paragraph / cross-<br> selections.
 */
export function captureSelectionAnchor(root: HTMLElement, selection: Selection | null): SelectionAnchor | null {
  if (!selection || selection.rangeCount === 0 || selection.isCollapsed) return null
  const range = selection.getRangeAt(0)
  if (!root.contains(range.commonAncestorContainer)) return null
  const quote = selection.toString().replace(/\r\n/g, '\n').trim()
  if (!quote || quote.length > 4000) return null

  const index = buildTextIndex(root)
  const rawSpan = computeSelectionRawRange(range, index)
  let anchorStart = rawSpan?.start ?? -1
  let anchorEnd = rawSpan?.end ?? -1

  if (anchorStart < 0) {
    const compactQuote = quote.replace(/\s+/g, '')
    if (!compactQuote) return null
    const compact = ensureCompactIndex(index)
    const compactHit = findBestMatch(compact.nonWsText, compactQuote, '', '', [])
    if (!compactHit) return null
    anchorStart = compact.nonWsToRaw[compactHit.start]
    anchorEnd = compact.nonWsToRaw[compactHit.end - 1] + 1
  }

  const prefix = index.rawText.slice(Math.max(0, anchorStart - 40), anchorStart)
  const suffix = index.rawText.slice(anchorEnd, Math.min(index.rawText.length, anchorEnd + 40))
  const rect = range.getBoundingClientRect()
  if (rect.width === 0 && rect.height === 0) return null

  return {
    quote_text: quote,
    prefix_context: prefix,
    suffix_context: suffix,
    rect: {
      top: rect.top,
      bottom: rect.bottom,
      left: rect.left,
      width: rect.width,
    },
  }
}

export function clearAnnotationMarks(root: HTMLElement): void {
  const marks = root.querySelectorAll('mark.fw-hl[data-annotation-id]')
  if (marks.length === 0) return
  const parents = new Set<Node>()
  marks.forEach((mark) => {
    const parent = mark.parentNode
    if (!parent) return
    parents.add(parent)
    while (mark.firstChild) {
      parent.insertBefore(mark.firstChild, mark)
    }
    parent.removeChild(mark)
  })
  parents.forEach((p) => p.normalize())
}

function findBestMatch(
  haystack: string,
  quote: string,
  prefix: string,
  suffix: string,
  usedRanges: Array<[number, number]>,
  mapToRaw?: (start: number, end: number) => [number, number],
): { start: number; end: number } | null {
  if (!quote || !haystack || quote.length > haystack.length) return null
  const isOverlapping = (rawStart: number, rawEnd: number) =>
    usedRanges.some(([us, ue]) => Math.max(rawStart, us) < Math.min(rawEnd, ue))

  let best: { start: number; end: number; score: number } | null = null
  let fromIndex = 0
  while (fromIndex <= haystack.length - quote.length) {
    const idx = haystack.indexOf(quote, fromIndex)
    if (idx === -1) break
    const end = idx + quote.length
    const [rawS, rawE] = mapToRaw ? mapToRaw(idx, end) : [idx, end]
    if (!isOverlapping(rawS, rawE)) {
      let score = 0
      if (prefix) {
        const candPrefix = haystack.slice(Math.max(0, idx - prefix.length), idx)
        if (candPrefix === prefix) {
          score += 100
        } else if (candPrefix.endsWith(prefix.slice(-12))) {
          score += 40
        }
      }
      if (suffix) {
        const candSuffix = haystack.slice(end, Math.min(haystack.length, end + suffix.length))
        if (candSuffix === suffix) {
          score += 100
        } else if (candSuffix.startsWith(suffix.slice(0, 12))) {
          score += 40
        }
      }
      if (!best || score > best.score) {
        best = { start: rawS, end: rawE, score }
      }
    }
    fromIndex = idx + 1
  }
  return best ? { start: best.start, end: best.end } : null
}

/**
 * Re-renders highlight <mark> elements inside root for the given visible annotations without breaking HTML structure.
 * Supports both exact intra-block matches and whitespace-stripped cross-block (<p>/<br>) matches.
 */
export function applyAnnotationsToDOM(
  root: HTMLElement,
  annotations: EntryAnnotation[],
  options?: { suppressNativeTitle?: boolean },
): void {
  clearAnnotationMarks(root)
  if (annotations.length === 0) return

  const index = buildTextIndex(root)
  if (!index.rawText || index.segments.length === 0) return

  const matches: Array<{ ann: EntryAnnotation; start: number; end: number }> = []
  const usedRawRanges: Array<[number, number]> = []

  for (const ann of annotations) {
    let match = findBestMatch(index.rawText, ann.quote_text, ann.prefix_context, ann.suffix_context, usedRawRanges)
    if (!match) {
      const compactQuote = ann.quote_text.replace(/\s+/g, '')
      if (compactQuote) {
        const compact = ensureCompactIndex(index)
        const compactPrefix = ann.prefix_context.replace(/\s+/g, '')
        const compactSuffix = ann.suffix_context.replace(/\s+/g, '')
        match = findBestMatch(
          compact.nonWsText,
          compactQuote,
          compactPrefix,
          compactSuffix,
          usedRawRanges,
          (cStart, cEnd) => [compact.nonWsToRaw[cStart], compact.nonWsToRaw[cEnd - 1] + 1],
        )
      }
    }
    if (match) {
      usedRawRanges.push([match.start, match.end])
      matches.push({ ann, start: match.start, end: match.end })
    }
  }

  // Apply from back to front so earlier text node offsets remain valid while splitting!
  matches.sort((a, b) => b.start - a.start)
  const suppressTitle = Boolean(options?.suppressNativeTitle)
  for (const m of matches) {
    const hasNote = Boolean((m.ann.comments && m.ann.comments.length > 0) || m.ann.note?.trim())
    wrapRangeInSegments(index.segments, m.start, m.end, m.ann.id, m.ann.color, hasNote, suppressTitle)
  }
}

function wrapRangeInSegments(
  segments: TextSegment[],
  rangeStart: number,
  rangeEnd: number,
  annotationId: number,
  color: AnnotationColor,
  hasNote: boolean,
  suppressTitle: boolean,
): void {
  let markedTail = false
  for (let i = segments.length - 1; i >= 0; i -= 1) {
    const seg = segments[i]
    if (seg.end <= rangeStart || seg.start >= rangeEnd) continue
    if (!seg.node.parentNode) continue

    const localStart = Math.max(0, rangeStart - seg.start)
    const localEnd = Math.min(seg.node.length, rangeEnd - seg.start)
    if (localStart >= localEnd) continue

    let targetNode = seg.node
    if (localEnd < targetNode.length) {
      targetNode.splitText(localEnd)
    }
    if (localStart > 0) {
      targetNode = targetNode.splitText(localStart)
    }

    const mark = document.createElement('mark')
    mark.className = `fw-hl fw-hl-${color}`
    mark.dataset.annotationId = String(annotationId)
    mark.dataset.hasNote = hasNote ? '1' : '0'
    if (!markedTail) {
      mark.dataset.annTail = '1'
      markedTail = true
    }
    if (!suppressTitle) {
      mark.title = '点击查看/编辑划线与笔记'
    }
    const parent = targetNode.parentNode
    if (!parent) continue
    parent.replaceChild(mark, targetNode)
    mark.appendChild(targetNode)
  }
}

export const ANNOTATION_COLORS: Array<{ id: AnnotationColor; label: string; dotClass: string }> = [
  { id: 'yellow', label: '琥珀黄', dotClass: 'bg-amber-400' },
  { id: 'green', label: '青草绿', dotClass: 'bg-emerald-400' },
  { id: 'blue', label: '晴空蓝', dotClass: 'bg-sky-400' },
  { id: 'pink', label: '珊瑚粉', dotClass: 'bg-rose-400' },
]
