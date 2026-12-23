export interface TocItem {
  id: string
  text: string
  level: number
  depth: number
}

const HEADING_SELECTOR = 'h1, h2, h3, h4'

/**
 * Extracts normalized heading entries from rendered article prose without mutating text nodes,
 * so character-offset annotation anchoring remains completely unaffected.
 */
export function extractArticleToc(container: HTMLElement | null): TocItem[] {
  if (!container) return []
  const headings = Array.from(container.querySelectorAll<HTMLElement>(HEADING_SELECTOR))
  const raw: Array<{ el: HTMLElement; text: string; level: number }> = []

  for (const el of headings) {
    delete el.dataset.fwTocId
    if (el.hidden || el.getAttribute('aria-hidden') === 'true') continue
    const text = (el.textContent || '').replace(/\s+/g, ' ').trim()
    if (!text) continue
    const level = Number(el.tagName.slice(1))
    if (!Number.isInteger(level) || level < 1 || level > 4) continue
    raw.push({ el, text, level })
  }

  if (raw.length === 0) return []
  const minLevel = raw.reduce((min, item) => Math.min(min, item.level), raw[0].level)

  return raw.map((item, idx) => {
    const id = `toc-${idx}`
    item.el.dataset.fwTocId = id
    return {
      id,
      text: item.text,
      level: item.level,
      depth: Math.min(3, Math.max(0, item.level - minLevel)),
    }
  })
}

/**
 * Computes which TOC heading is currently active for the scroll container's reading position.
 */
export function findActiveTocId(
  container: HTMLElement | null,
  scrollEl: HTMLElement | null,
  items: TocItem[],
  topOffset = 28,
): string | null {
  if (!container || !scrollEl || items.length === 0) return null

  const maxScroll = scrollEl.scrollHeight - scrollEl.clientHeight
  const scrollRect = scrollEl.getBoundingClientRect()
  const threshold = scrollRect.top + topOffset
  let activeId: string | null = null
  for (const item of items) {
    const el = container.querySelector<HTMLElement>(`[data-fw-toc-id="${item.id}"]`)
    if (!el) continue
    if (el.getBoundingClientRect().top <= threshold) {
      activeId = item.id
    } else {
      break
    }
  }
  if (maxScroll > 16 && scrollEl.scrollTop >= maxScroll - 8) {
    const lastEl = container.querySelector<HTMLElement>(`[data-fw-toc-id="${items[items.length - 1].id}"]`)
    if (lastEl && lastEl.getBoundingClientRect().top <= scrollRect.bottom) {
      return items[items.length - 1].id
    }
  }
  return activeId ?? items[0].id
}
