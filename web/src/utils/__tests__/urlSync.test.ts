import { describe, expect, it } from 'vitest'
import type { Entry, Feed } from '../../types'
import { buildAppURL, parseAppURL } from '../urlSync'

const feedFixture = (id: number, publicId?: string): Feed => ({
  id,
  public_id: publicId,
  folder_id: null,
  title: 'F',
  feed_url: 'https://example.com/rss',
  site_url: '',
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
})

const entryFixture = (id: number, publicId?: string): Entry => ({
  id,
  public_id: publicId,
  feed_id: 1,
  feed_title: 'F',
  feed_icon_url: '',
  feed_site_url: '',
  guid: 'g',
  title: 'T',
  url: '',
  author: '',
  summary: '',
  content_html: '',
  fulltext_html: '',
  has_fulltext: false,
  thumbnail_url: '',
  enclosure_url: '',
  enclosure_type: '',
  enclosure_length: 0,
  published_at: '',
  is_read: false,
  is_read_later: false,
  is_media_archived: false,
  is_archived: false,
  created_at: '',
  tags: [],
})

describe('urlSync', () => {
  it('parses all supported routes and locator variants', () => {
    expect(parseAppURL('/settings', '')).toEqual({ pageMode: 'settings' })
    expect(parseAppURL('/s/AbCd1234', '')).toEqual({
      pageMode: 'reader',
      locator: { type: 'entry', code: 'AbCd1234' },
    })
    expect(parseAppURL('/open', '?type=entry&u=https%3A%2F%2Fexample.com%2Fa&pos=42')).toMatchObject({
      pageMode: 'reader',
      locator: { type: 'entry', articleUrl: 'https://example.com/a', pos: 42 },
    })
    expect(parseAppURL('/post/p1234567890', '?p=125')).toEqual({
      pageMode: 'reader',
      locator: { type: 'entry', entryPublicId: 'p1234567890', pos: 100 },
    })
    expect(parseAppURL('/post/p1234567890', '')).toEqual({
      pageMode: 'reader',
      entryPublicId: 'p1234567890',
    })
    expect(parseAppURL('/post/42', '?pos=30')).toEqual({
      pageMode: 'reader',
      locator: { type: 'entry', entryId: 42, pos: 30 },
    })
    expect(parseAppURL('/entries/7', '?scope=tag&target=3')).toEqual({
      pageMode: 'reader',
      scope: { scope: 'tag', targetId: 3, label: '标签' },
      entryId: 7,
    })
    expect(parseAppURL('/feeds/f1234567890', '')).toEqual({
      pageMode: 'reader',
      feedPublicId: 'f1234567890',
    })
    expect(parseAppURL('/feeds/9', '')).toEqual({
      pageMode: 'reader',
      scope: { scope: 'feed', targetId: 9, label: '订阅源' },
    })
    expect(parseAppURL('/folders/4', '')).toEqual({
      pageMode: 'reader',
      scope: { scope: 'folder', targetId: 4, label: '文件夹' },
    })
    expect(parseAppURL('/tags/6', '')).toEqual({
      pageMode: 'reader',
      scope: { scope: 'tag', targetId: 6, label: '标签' },
    })
    expect(parseAppURL('/today', '').scope?.scope).toBe('today')
    expect(parseAppURL('/history', '').scope?.scope).toBe('history')
    expect(parseAppURL('/pinned', '').scope?.scope).toBe('pinned')
    expect(parseAppURL('/archived', '').scope?.scope).toBe('archived')
    expect(parseAppURL('/read-later', '').scope?.scope).toBe('read_later')
    expect(parseAppURL('/annotations', '').scope?.scope).toBe('annotations')
    expect(parseAppURL('/unknown-path', '').scope?.scope).toBe('all')
    expect(parseAppURL('/', '?entry=88&scope=today')).toEqual({
      pageMode: 'reader',
      scope: { scope: 'today', targetId: 0, label: '今日' },
      entryId: 88,
    })
  })

  it('builds canonical URLs preferring public_id when present', () => {
    const feeds = [feedFixture(1, 'f0123456789'), feedFixture(2)]
    expect(buildAppURL('settings', { scope: 'all', targetId: 0, label: '' }, null, feeds)).toBe('/settings')
    expect(buildAppURL('reader', { scope: 'all', targetId: 0, label: '' }, entryFixture(9, 'p0123456789'), feeds)).toBe(
      '/post/p0123456789',
    )
    expect(buildAppURL('reader', { scope: 'all', targetId: 0, label: '' }, entryFixture(9), feeds)).toBe('/post/9')
    expect(buildAppURL('reader', { scope: 'feed', targetId: 1, label: '' }, null, feeds)).toBe('/feeds/f0123456789')
    expect(buildAppURL('reader', { scope: 'feed', targetId: 2, label: '' }, null, feeds)).toBe('/feeds/2')
    expect(buildAppURL('reader', { scope: 'folder', targetId: 3, label: '' }, null, feeds)).toBe('/folders/3')
    expect(buildAppURL('reader', { scope: 'tag', targetId: 5, label: '' }, null, feeds)).toBe('/tags/5')
    expect(buildAppURL('reader', { scope: 'today', targetId: 0, label: '' }, null, feeds)).toBe('/today')
    expect(buildAppURL('reader', { scope: 'history', targetId: 0, label: '' }, null, feeds)).toBe('/history')
    expect(buildAppURL('reader', { scope: 'pinned', targetId: 0, label: '' }, null, feeds)).toBe('/pinned')
    expect(buildAppURL('reader', { scope: 'archived', targetId: 0, label: '' }, null, feeds)).toBe('/archived')
    expect(buildAppURL('reader', { scope: 'read_later', targetId: 0, label: '' }, null, feeds)).toBe('/read-later')
    expect(buildAppURL('reader', { scope: 'annotations', targetId: 0, label: '' }, null, feeds)).toBe('/annotations')
    expect(buildAppURL('reader', { scope: 'all', targetId: 0, label: '' }, null, feeds)).toBe('/')
  })
})
