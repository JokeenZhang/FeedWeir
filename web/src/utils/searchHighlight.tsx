import type { ReactNode } from 'react'

function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

export function extractSearchTokens(rawQuery: string): string[] {
  const trimmed = rawQuery.trim()
  if (!trimmed) return []
  const seen = new Set<string>()
  const tokens: string[] = []
  for (const part of trimmed.split(/\s+/)) {
    const clean = part.trim()
    if (!clean) continue
    const key = clean.toLowerCase()
    if (seen.has(key)) continue
    seen.add(key)
    tokens.push(clean)
    if (tokens.length >= 5) break
  }
  // Match longer tokens first so compound queries highlight cleanly.
  return tokens.sort((a, b) => b.length - a.length)
}

export function renderHighlightedText(text: string, rawQuery: string): ReactNode {
  if (!text) return text
  const tokens = extractSearchTokens(rawQuery)
  if (tokens.length === 0) return text
  const re = new RegExp(`(${tokens.map(escapeRegExp).join('|')})`, 'gi')
  const parts = text.split(re)
  if (parts.length <= 1) return text
  return parts.map((part, idx) =>
    idx % 2 === 1 ? (
      <mark key={idx} className="fw-search-hl-inline">
        {part}
      </mark>
    ) : (
      part
    ),
  )
}

const MAX_PROSE_SEARCH_HITS = 200

export function clearSearchHighlights(root: HTMLElement): void {
  const marks = root.querySelectorAll<HTMLElement>('mark.fw-search-hl')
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

/**
 * Highlights all case-insensitive occurrences of search query tokens inside prose text nodes.
 * Uses dedicated `mark.fw-search-hl` elements so annotation `mark.fw-hl` wrappers stay intact.
 */
export function applySearchHighlightsToDOM(root: HTMLElement, rawQuery: string): HTMLElement[] {
  clearSearchHighlights(root)
  const tokens = extractSearchTokens(rawQuery)
  if (tokens.length === 0) return []

  const re = new RegExp(tokens.map(escapeRegExp).join('|'), 'gi')
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
  const textNodes: Text[] = []
  let cur: Node | null
  while ((cur = walker.nextNode())) {
    const parent = cur.parentElement
    if (!parent) continue
    if (parent.closest('script, style, noscript, button, input, textarea, select, mark.fw-search-hl')) {
      continue
    }
    if (cur.nodeValue && cur.nodeValue.trim() !== '') {
      textNodes.push(cur as Text)
    }
  }

  const hits: HTMLElement[] = []
  for (const node of textNodes) {
    if (hits.length >= MAX_PROSE_SEARCH_HITS) break
    const text = node.nodeValue ?? ''
    re.lastIndex = 0
    let match: RegExpExecArray | null
    const ranges: Array<[number, number]> = []
    while ((match = re.exec(text)) !== null) {
      if (match[0].length === 0) {
        re.lastIndex += 1
        continue
      }
      ranges.push([match.index, match.index + match[0].length])
      if (hits.length + ranges.length >= MAX_PROSE_SEARCH_HITS) break
    }
    if (ranges.length === 0) continue

    const parent = node.parentNode
    if (!parent) continue
    const frag = document.createDocumentFragment()
    let cursor = 0
    for (const [start, end] of ranges) {
      if (start > cursor) {
        frag.appendChild(document.createTextNode(text.slice(cursor, start)))
      }
      const mark = document.createElement('mark')
      mark.className = 'fw-search-hl'
      mark.dataset.searchHit = String(hits.length)
      mark.textContent = text.slice(start, end)
      frag.appendChild(mark)
      hits.push(mark)
      cursor = end
    }
    if (cursor < text.length) {
      frag.appendChild(document.createTextNode(text.slice(cursor)))
    }
    parent.replaceChild(frag, node)
  }

  return hits
}
