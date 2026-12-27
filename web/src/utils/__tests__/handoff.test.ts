import { beforeEach, describe, expect, it } from 'vitest'
import type { Entry, Feed } from '../../types'
import {
  buildShareEntryURL,
  buildShareFeedURL,
  buildShortFeedDeepLink,
  buildShortPostDeepLink,
  buildShortShareURL,
  getLocalDeviceIdentity,
  parseLocatorURL,
  parsePastedLocatorOrURL,
} from '../handoff'

const sampleFeed: Feed = {
  id: 5,
  public_id: 'f1234567890',
  folder_id: null,
  title: 'Example Blog',
  feed_url: 'https://example.com/feed.xml',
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
}

const sampleEntry: Entry = {
  id: 12,
  public_id: 'p1234567890',
  feed_id: 5,
  feed_title: 'Example Blog',
  feed_icon_url: '',
  feed_site_url: 'https://example.com',
  guid: 'g12',
  title: '   Hello   World   ' + 'A'.repeat(200),
  url: 'https://example.com/post-12',
  author: 'Alice',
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
}

describe('handoff utilities', () => {
  beforeEach(() => {
    window.localStorage.clear()
  })

  it('persists and reuses local device identity', () => {
    const first = getLocalDeviceIdentity()
    expect(first.deviceId).toMatch(/^fw-/)
    expect(first.deviceLabel.length).toBeGreaterThan(0)
    const second = getLocalDeviceIdentity()
    expect(second.deviceId).toBe(first.deviceId)
  })

  it('builds share entry and feed URLs with sanitization and clamping', () => {
    const httpURL = buildShareEntryURL('https://rss.local/', sampleEntry, sampleFeed, {
      pos: 130,
      quote: 'q'.repeat(200),
    })
    const u = new URL(httpURL)
    expect(u.origin).toBe('https://rss.local')
    expect(u.pathname).toBe('/open')
    expect(u.searchParams.get('entry')).toBe('p1234567890')
    expect(u.searchParams.get('u')).toBe('https://example.com/post-12')
    expect(u.searchParams.get('f')).toBe('https://example.com/feed.xml')
    expect(u.searchParams.get('pos')).toBe('100')
    expect((u.searchParams.get('t') || '').length).toBeLessThanOrEqual(120)
    expect((u.searchParams.get('quote') || '').length).toBeLessThanOrEqual(160)

    const virtualFeedURL = buildShareEntryURL(
      'https://rss.local',
      { ...sampleEntry, url: 'https://weixin.sogou.com/weixin?query=secret' },
      { ...sampleFeed, feed_url: 'feedweir://clipper' },
      { scheme: 'feedweir' },
    )
    expect(virtualFeedURL.startsWith('feedweir://open?')).toBe(true)
    expect(virtualFeedURL).not.toContain('sogou')
    expect(virtualFeedURL).not.toContain('clipper')

    const feedShare = buildShareFeedURL('https://rss.local', sampleFeed)
    expect(feedShare).toContain('type=feed')
    expect(feedShare).toContain('feed=f1234567890')

    expect(buildShortPostDeepLink('p1234567890', 35)).toBe('feedweir://post/p1234567890?p=35')
    expect(buildShortFeedDeepLink('f1234567890')).toBe('feedweir://feed/f1234567890')
    expect(buildShortShareURL('https://rss.local/', 'AbCd1234', 'http')).toBe('https://rss.local/s/AbCd1234')
    expect(buildShortShareURL('https://rss.local/', 'AbCd1234', 'feedweir')).toBe('feedweir://s/AbCd1234')
  })

  it('parses locators, short codes, deep links, and rejects unsafe schemes', () => {
    expect(parseLocatorURL('feedweir://s/AbCd1234')).toEqual({ type: 'entry', code: 'AbCd1234' })
    expect(parseLocatorURL('https://rss.local/s/XyZ98765')).toEqual({ type: 'entry', code: 'XyZ98765' })
    expect(parseLocatorURL('feedweir://post/p1234567890?p=55')).toMatchObject({
      type: 'entry',
      entryPublicId: 'p1234567890',
      pos: 55,
    })
    expect(parseLocatorURL('/open?type=feed&f=https%3A%2F%2Fexample.com%2Frss.xml')).toMatchObject({
      type: 'feed',
      feedUrl: 'https://example.com/rss.xml',
    })
    expect(parsePastedLocatorOrURL('https://blog.example.com/article-1')).toMatchObject({
      type: 'entry',
      articleUrl: 'https://blog.example.com/article-1',
    })
    expect(parseLocatorURL('javascript:alert(1)')).toBeNull()
    expect(parsePastedLocatorOrURL('javascript:alert(1)')).toBeNull()
  })
})
