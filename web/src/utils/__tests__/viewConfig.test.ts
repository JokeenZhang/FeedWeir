import { describe, expect, it } from 'vitest'
import type { Entry, Feed, SettingsMap } from '../../types'
import {
  DEFAULT_VIEW_CONFIG,
  estimateReadingStats,
  formatBytes,
  formatRelativeTime,
  getAnnotationDisplayMode,
  getAnnotationMarkStyle,
  getEffectiveFeedReadMode,
  isIMEComposing,
  isMarginNotesEnabled,
  isReaderTocEnabled,
  isSearchProxyURL,
  normalizeReadMode,
  normalizeViewLayout,
  parseJSONSafe,
  parseReaderToolbarPins,
  parseStartPage,
  proxyImageURL,
  proxySrcset,
  resolveArticleReadMode,
  resolveViewConfig,
  rewriteContentImages,
  safeEmbedURL,
  safeExternalURL,
  serializeStartPage,
  shouldApplyOnlyUnread,
  splitSrcsetCandidates,
} from '../viewConfig'

function makeEntry(overrides: Partial<Entry> = {}): Entry {
  return {
    id: 1,
    feed_id: 10,
    feed_title: 'Test Feed',
    feed_icon_url: '',
    feed_site_url: 'https://example.com',
    guid: 'g1',
    title: 'Sample',
    url: 'https://example.com/post-1',
    author: 'Author',
    summary: 'Summary',
    content_html: '<p>Hello</p>',
    fulltext_html: '',
    has_fulltext: false,
    thumbnail_url: '',
    enclosure_url: '',
    enclosure_type: '',
    enclosure_length: 0,
    published_at: '2026-12-20T00:00:00Z',
    is_read: false,
    is_read_later: false,
    is_media_archived: false,
    is_archived: false,
    created_at: '2026-12-20T00:00:00Z',
    tags: [],
    ...overrides,
  }
}

function makeFeed(overrides: Partial<Feed> = {}): Feed {
  return {
    id: 10,
    folder_id: null,
    title: 'Test Feed',
    feed_url: 'https://example.com/rss.xml',
    site_url: 'https://example.com',
    description: '',
    icon_url: '',
    auto_fulltext: false,
    use_proxy: false,
    default_view: 'global',
    margin_notes_mode: 'global',
    is_pinned: false,
    refresh_interval_min: 30,
    last_error: '',
    error_count: 0,
    scraper_selector: '',
    last_fetched_at: null,
    created_at: '2026-12-20T00:00:00Z',
    updated_at: '2026-12-20T00:00:00Z',
    unread_count: 0,
    ...overrides,
  }
}

describe('viewConfig helpers', () => {
  it('parseJSONSafe returns fallback on missing or malformed JSON', () => {
    expect(parseJSONSafe(undefined, { a: 1 })).toEqual({ a: 1 })
    expect(parseJSONSafe('{bad', [1, 2])).toEqual([1, 2])
    expect(parseJSONSafe('{"ok":true}', { ok: false })).toEqual({ ok: true })
  })

  it('normalizeViewLayout maps legacy columns to grid', () => {
    expect(normalizeViewLayout('list')).toBe('list')
    expect(normalizeViewLayout('columns')).toBe('grid')
    expect(normalizeViewLayout('grid')).toBe('grid')
    expect(normalizeViewLayout('unknown')).toBe('magazine')
  })

  it('resolveViewConfig separates desktop/mobile and global/feed overrides', () => {
    const settings: SettingsMap = {
      view_desktop_global: JSON.stringify({ layout: 'columns', summary_lines: 3 }),
      view_mobile_global: JSON.stringify({ layout: 'list', show_thumbnail: false }),
      view_feed_overrides: JSON.stringify({
        'desktop:10': { layout: 'list', only_unread: true },
      }),
    }
    const desktopAll = resolveViewConfig(settings, { scope: 'all', targetId: 0, label: '全部' }, false)
    expect(desktopAll.isCustomFeed).toBe(false)
    expect(desktopAll.deviceKey).toBe('desktop')
    expect(desktopAll.config.layout).toBe('grid')
    expect(desktopAll.config.summary_lines).toBe(3)

    const desktopFeed = resolveViewConfig(settings, { scope: 'feed', targetId: 10, label: 'Feed' }, false)
    expect(desktopFeed.isCustomFeed).toBe(true)
    expect(desktopFeed.config.layout).toBe('list')
    expect(desktopFeed.config.only_unread).toBe(true)

    const mobileFeed = resolveViewConfig(settings, { scope: 'feed', targetId: 10, label: 'Feed' }, true)
    expect(mobileFeed.isCustomFeed).toBe(false)
    expect(mobileFeed.config.layout).toBe('list')
    expect(mobileFeed.config.show_thumbnail).toBe(false)

    expect(resolveViewConfig({}, { scope: 'all', targetId: 0, label: '全部' }, false).config).toEqual(DEFAULT_VIEW_CONFIG)
  })

  it('validates external, search proxy, and embed URLs safely', () => {
    expect(isSearchProxyURL('https://weixin.sogou.com/weixin?query=abc')).toBe(true)
    expect(isSearchProxyURL('https://example.com/article')).toBe(false)

    expect(safeExternalURL('https://example.com/a')).toBe('https://example.com/a')
    expect(safeExternalURL('http://example.com/a')).toBe('http://example.com/a')
    expect(safeExternalURL('javascript:alert(1)')).toBe('')
    expect(safeExternalURL('data:text/html,<script>alert(1)</script>')).toBe('')
    expect(safeExternalURL('')).toBe('')

    expect(safeEmbedURL('https://remote.example.com/post')).toBe('https://remote.example.com/post')
    expect(safeEmbedURL(`${window.location.origin}/local`)).toBe('')
    expect(safeEmbedURL('https://weixin.sogou.com/weixin?query=x')).toBe('')
    expect(safeEmbedURL('ftp://example.com/file')).toBe('')
  })

  it('resolves annotation, toc, margin notes, and reading modes', () => {
    expect(getAnnotationMarkStyle({})).toBe('underline')
    expect(getAnnotationMarkStyle({ annotation_mark_style: 'highlight' })).toBe('highlight')
    expect(getAnnotationMarkStyle({ annotation_mark_style: 'wavy' })).toBe('wavy')

    expect(getAnnotationDisplayMode({})).toBe('popup')
    expect(getAnnotationDisplayMode({ annotation_display_mode: 'sidebar' })).toBe('sidebar')

    expect(isReaderTocEnabled({})).toBe(true)
    expect(isReaderTocEnabled({ reader_toc_enabled: 'false' })).toBe(false)

    expect(isMarginNotesEnabled(makeFeed({ margin_notes_mode: 'on' }), {})).toBe(true)
    expect(isMarginNotesEnabled(makeFeed({ margin_notes_mode: 'off' }), { annotation_display_mode: 'sidebar' })).toBe(false)
    expect(isMarginNotesEnabled(makeFeed({ margin_notes_mode: 'global' }), { annotation_display_mode: 'sidebar' })).toBe(true)

    expect(normalizeReadMode('fulltext')).toBe('fulltext')
    expect(normalizeReadMode('embed')).toBe('embed')
    expect(normalizeReadMode('other')).toBe('feed')
    expect(getEffectiveFeedReadMode(makeFeed({ default_view: 'embed' }), 'feed')).toBe('embed')
    expect(getEffectiveFeedReadMode(makeFeed({ default_view: 'global' }), 'fulltext')).toBe('fulltext')

    expect(resolveArticleReadMode(makeEntry(), [makeFeed({ default_view: 'embed' })], {})).toEqual({
      mode: 'embed',
      autoFetchFulltext: false,
    })
    expect(
      resolveArticleReadMode(makeEntry(), [makeFeed({ default_view: 'fulltext' })], {}),
    ).toEqual({
      mode: 'fulltext',
      autoFetchFulltext: true,
    })
    expect(
      resolveArticleReadMode(
        makeEntry({ has_fulltext: true, fulltext_html: '<p>Saved</p>' }),
        [makeFeed({ default_view: 'fulltext' })],
        {},
      ),
    ).toEqual({
      mode: 'fulltext',
      autoFetchFulltext: false,
    })
    // Embed falls back to feed (autoFetchFulltext: false) when URL is missing or blocked proxy.
    expect(
      resolveArticleReadMode(makeEntry({ url: '' }), [makeFeed({ default_view: 'embed' })], {}),
    ).toEqual({
      mode: 'feed',
      autoFetchFulltext: false,
    })
    expect(
      resolveArticleReadMode(
        makeEntry({ url: 'https://weixin.sogou.com/weixin?query=abc' }),
        [makeFeed({ default_view: 'embed' })],
        {},
      ),
    ).toEqual({
      mode: 'feed',
      autoFetchFulltext: false,
    })
  })

  it('proxies external images and srcset while leaving local assets untouched', () => {
    expect(proxyImageURL('/api/media/asset/feed-1/' + 'a'.repeat(64) + '.png')).toBe(
      '/api/media/asset/feed-1/' + 'a'.repeat(64) + '.png',
    )
    const proxied = proxyImageURL('https://cdn.example.com/pic.jpg', 'https://example.com', true)
    expect(proxied).toContain('/api/media/proxy?')
    expect(proxied).toContain('thumb=1')
    expect(proxied).toContain('ref=')

    expect(splitSrcsetCandidates('https://a.com/1,2.jpg 1x, https://b.com/3.jpg 2x')).toEqual([
      'https://a.com/1,2.jpg 1x',
      'https://b.com/3.jpg 2x',
    ])
    const ps = proxySrcset('https://a.com/1.jpg 1x, https://b.com/2.jpg 2x', 'https://example.com')
    expect(ps).toContain('/api/media/proxy?')
    expect(ps).toContain('1x')
    expect(ps).toContain('2x')

    const rewritten = rewriteContentImages(
      '<p><img src="https://cdn.example.com/x.png" onerror="alert(1)"><a href="javascript:evil()">bad</a></p>',
      'https://example.com/post',
      true,
    )
    expect(rewritten).toContain('/api/media/proxy?')
    expect(rewritten).toContain('loading="lazy"')
    expect(rewritten).not.toContain('onerror')
    expect(rewritten).not.toContain('javascript:')

    const localAsset = `/api/media/asset/feed-1/${'b'.repeat(64)}.png`
    const pictureHTML = rewriteContentImages(
      `<picture><source srcset="https://cdn.example.com/a.webp 1x, https://cdn.example.com/b.webp 2x"><img src="${localAsset}"></picture>`,
      'https://example.com/post',
      true,
    )
    expect(pictureHTML).toContain(localAsset)
    expect(pictureHTML).toContain('/api/media/proxy?')

    const lazyHTML = rewriteContentImages(
      '<p><img data-src="https://cdn.example.com/lazy.png"></p>',
      'https://example.com/post',
      false,
    )
    expect(lazyHTML).toContain('/api/media/proxy?')
    expect(lazyHTML).toContain('lazy.png')
  })

  it('serializes and parses start pages, formatting, pins, and reading stats', () => {
    const scopes = [
      { scope: 'all', targetId: 0, label: '全部订阅源' },
      { scope: 'today', targetId: 0, label: '今日' },
      { scope: 'history', targetId: 0, label: '最近阅读' },
      { scope: 'pinned', targetId: 0, label: '特别关注' },
      { scope: 'read_later', targetId: 0, label: '稍后阅读' },
      { scope: 'feed', targetId: 12, label: '订阅源' },
      { scope: 'folder', targetId: 3, label: '文件夹' },
      { scope: 'tag', targetId: 9, label: '标签' },
    ] as const
    for (const s of scopes) {
      const ser = serializeStartPage(s)
      expect(parseStartPage(ser).scope).toBe(s.scope)
      expect(parseStartPage(ser).targetId).toBe(s.targetId)
    }
    expect(parseStartPage('invalid').scope).toBe('all')

    expect(formatBytes(0)).toBe('0 B')
    expect(formatBytes(1024)).toBe('1.0 KB')
    expect(formatBytes(2 * 1024 * 1024)).toBe('2.0 MB')
    expect(formatRelativeTime(new Date().toISOString())).toMatch(/刚刚|分钟前/)

    expect(shouldApplyOnlyUnread('all', false, false)).toBe(true)
    expect(shouldApplyOnlyUnread('read_later', false, false)).toBe(false)
    expect(shouldApplyOnlyUnread('history', false, false)).toBe(false)
    expect(shouldApplyOnlyUnread('tag', false, false)).toBe(false)
    expect(shouldApplyOnlyUnread('feed', true, false)).toBe(false)
    expect(shouldApplyOnlyUnread('all', false, true)).toBe(false)

    expect(isIMEComposing({ isComposing: true, keyCode: 13 })).toBe(true)
    expect(isIMEComposing({ isComposing: false, keyCode: 229 })).toBe(true)
    expect(isIMEComposing({ isComposing: false, keyCode: 13 })).toBe(false)

    expect(parseReaderToolbarPins(undefined)).toEqual(['archive_media'])
    expect(parseReaderToolbarPins(JSON.stringify(['tts', 'share', 'invalid', 'tts', 'siyuan', 'fullscreen']))).toEqual([
      'tts',
      'share',
      'siyuan',
    ])
    expect(parseReaderToolbarPins('[]')).toEqual([])

    const cnStats = estimateReadingStats('<p>' + '中文测试内容'.repeat(100) + '</p>')
    expect(cnStats.chars).toBe(600)
    expect(cnStats.minutes).toBeGreaterThanOrEqual(1)
    const enStats = estimateReadingStats('<p>' + 'word '.repeat(400) + '</p>')
    expect(enStats.minutes).toBeGreaterThanOrEqual(1)
  })
})
