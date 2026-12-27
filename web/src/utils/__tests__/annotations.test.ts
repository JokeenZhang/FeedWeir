import { afterEach, describe, expect, it } from 'vitest'
import type { EntryAnnotation } from '../../types'
import { applyAnnotationsToDOM, clearAnnotationMarks } from '../annotations'
import { extractArticleToc } from '../articleToc'
import { extractFilenameFromContentDisposition } from '../clipboard'
import {
  clearClientLogs,
  clientLog,
  formatClientLogsText,
  formatRecentErrorsSummary,
  getClientLogs,
  redactClientText,
} from '../logger'
import { findActiveMentionQuery, formatEntryMention, parseMentionSegments } from '../mentions'
import { buildQRSvgMarkup, encodeQRMatrix } from '../qrcode'

function makeAnnotation(overrides: Partial<EntryAnnotation> = {}): EntryAnnotation {
  return {
    id: 1,
    user_id: 1,
    entry_id: 10,
    view_mode: 'feed',
    quote_text: 'SQLite WAL',
    prefix_context: '',
    suffix_context: '',
    color: 'yellow',
    note: '',
    created_at: '2026-12-20T00:00:00Z',
    updated_at: '2026-12-20T00:00:00Z',
    ...overrides,
  }
}

describe('annotations DOM anchoring', () => {
  it('applies highlights with prefix/suffix disambiguation and restores cleanly', () => {
    const root = document.createElement('div')
    root.innerHTML = '<p>First SQLite WAL mention.</p><p>Second SQLite WAL mode here.</p>'

    applyAnnotationsToDOM(root, [
      makeAnnotation({
        id: 7,
        quote_text: 'SQLite WAL',
        prefix_context: 'Second ',
        suffix_context: ' mode',
        color: 'green',
      }),
    ])
    const marks = root.querySelectorAll('mark.fw-hl[data-annotation-id="7"]')
    expect(marks.length).toBe(1)
    expect(marks[0].textContent).toBe('SQLite WAL')
    expect(marks[0].className).toContain('green')

    clearAnnotationMarks(root)
    expect(root.querySelectorAll('mark.fw-hl').length).toBe(0)
    expect(root.textContent).toBe('First SQLite WAL mention.Second SQLite WAL mode here.')
  })

  it('handles cross-element quotes cleanly', () => {
    const root = document.createElement('div')
    root.innerHTML = '<p>Hello <strong>world</strong> today</p>'
    applyAnnotationsToDOM(root, [makeAnnotation({ id: 2, quote_text: 'Hello world' })])
    const marks = Array.from(root.querySelectorAll('mark.fw-hl[data-annotation-id="2"]'))
    expect(marks.length).toBeGreaterThan(0)
    expect(marks.map((m) => m.textContent).join('')).toBe('Hello world')
  })
})

describe('mentions, clipboard, logger, and toc helpers', () => {
  afterEach(() => {
    clearClientLogs()
  })
  it('formats, parses, and detects active @mention queries', () => {
    const token = formatEntryMention(42, '深入 [SQLite] 架构')
    expect(token).toBe('[[entry:42|深入 （SQLite） 架构]]')
    expect(parseMentionSegments(`看下 ${token} 的说明`)).toEqual([
      { type: 'text', text: '看下 ' },
      { type: 'mention', entryId: 42, title: '深入 （SQLite） 架构' },
      { type: 'text', text: ' 的说明' },
    ])
    expect(findActiveMentionQuery('参考 @SQL', 7)).toEqual({ start: 3, end: 7, query: 'SQL' })
    expect(findActiveMentionQuery('email foo@bar', 13)).toBeNull()
  })

  it('extracts filenames from Content-Disposition headers', () => {
    expect(
      extractFilenameFromContentDisposition(
        `attachment; filename="fallback.md"; filename*=UTF-8''%E8%AE%AF%E5%A0%B0.md`,
        'def.md',
      ),
    ).toBe('讯堰.md')
    expect(extractFilenameFromContentDisposition(`attachment; filename="note.md"`, 'def.md')).toBe('note.md')
    expect(extractFilenameFromContentDisposition(null, 'def.md')).toBe('def.md')
  })

  it('redacts sensitive URLs, bearer tokens, cookies, and passwords from logs', () => {
    const raw =
      'GET https://user:pass@feed.example.com/private?token=SECRET123 Authorization: Bearer abc.def cookie: feedweir_session=xyz {"password":"pw"}'
    const out = redactClientText(raw)
    expect(out).not.toContain('SECRET123')
    expect(out).not.toContain('abc.def')
    expect(out).not.toContain('xyz')
    expect(out).not.toContain('"pw"')
    expect(out).toContain('https://feed.example.com')
    expect(out).toContain('[REDACTED]')
  })

  it('extracts heading TOC items with normalized depth and data-fw-toc-id', () => {
    const root = document.createElement('div')
    root.innerHTML = '<h2>一、概览</h2><h3>背景</h3><h2 aria-hidden="true">隐藏</h2><h4>细节</h4>'
    const toc = extractArticleToc(root)
    expect(toc).toEqual([
      { id: 'toc-0', text: '一、概览', level: 2, depth: 0 },
      { id: 'toc-1', text: '背景', level: 3, depth: 1 },
      { id: 'toc-2', text: '细节', level: 4, depth: 2 },
    ])
    expect(root.querySelector('h2')?.dataset.fwTocId).toBe('toc-0')
  })

  it('encodes QR matrices into SVG markup and rejects oversized inputs', () => {
    const matrix = encodeQRMatrix('https://rss.example.com/s/AbCd1234')
    expect(matrix).not.toBeNull()
    expect(matrix!.length).toBeGreaterThanOrEqual(21)
    expect(matrix!.length).toBe(matrix![0].length)
    const svg = buildQRSvgMarkup(matrix!)
    expect(svg.viewBoxSize).toBe(matrix!.length + 6)
    expect(svg.path).toContain('M')

    expect(encodeQRMatrix('x'.repeat(2000))).toBeNull()
  })

  it('records, formats, and summarizes redacted client logs', () => {
    clearClientLogs()
    expect(getClientLogs()).toHaveLength(0)

    clientLog.info('sync', 'bootstrap complete', 'req-1')
    clientLog.warn('api', 'GET https://user:pw@example.com/p?token=secret 429')
    clientLog.error('reader', 'boom Authorization: Bearer tok123')

    const entries = getClientLogs()
    expect(entries).toHaveLength(3)
    const text = formatClientLogsText('desktop line')
    expect(text).toContain('bootstrap complete')
    expect(text).toContain('desktop line')
    expect(text).not.toContain('secret')
    expect(text).not.toContain('tok123')

    const summary = formatRecentErrorsSummary(5)
    expect(summary).toContain('boom')
    expect(summary).not.toContain('tok123')
  })
})
