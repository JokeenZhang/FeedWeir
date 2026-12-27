import { isDesktopApp } from '../platform/bridge'
import type { Entry, Feed, ReadMode } from '../types'
import { isSearchProxyURL, safeExternalURL } from './viewConfig'

export interface ParsedLocator {
  type: 'entry' | 'feed'
  code?: string
  entryId?: number
  entryPublicId?: string
  feedId?: number
  feedPublicId?: string
  articleUrl?: string
  feedUrl?: string
  title?: string
  pos?: number
  quote?: string
}

export interface DeviceIdentity {
  deviceId: string
  deviceLabel: string
}

export interface ExtendedWorkspaceState {
  scope: 'all' | 'today' | 'history' | 'pinned' | 'archived' | 'read_later' | 'feed' | 'folder' | 'tag' | 'annotations'
  target_id: number
  entry_id: number
  updated_at: number
  scroll_ratio?: number
  read_mode?: ReadMode
  device_id?: string
  device_label?: string
  entry_title?: string
}

const DEVICE_ID_STORAGE_KEY = 'feedweir.device_id'

function generateDeviceId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return `fw-${crypto.randomUUID().replace(/-/g, '').slice(0, 16)}`
  }
  return `fw-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`
}

export function getLocalDeviceIdentity(): DeviceIdentity {
  let deviceId: string
  try {
    deviceId = (window.localStorage.getItem(DEVICE_ID_STORAGE_KEY) || '').trim()
    if (!deviceId || deviceId.length > 64) {
      deviceId = generateDeviceId()
      window.localStorage.setItem(DEVICE_ID_STORAGE_KEY, deviceId)
    }
  } catch {
    deviceId = generateDeviceId()
  }
  const ua = typeof navigator !== 'undefined' ? navigator.userAgent || '' : ''
  const plat = typeof navigator !== 'undefined' ? navigator.platform || '' : ''
  let deviceLabel = 'Web 浏览器'
  if (isDesktopApp()) {
    if (/mac/i.test(plat || ua)) {
      deviceLabel = 'Desktop (macOS)'
    } else if (/win/i.test(plat || ua)) {
      deviceLabel = 'Desktop (Windows)'
    } else {
      deviceLabel = 'Desktop 桌面端'
    }
  } else if (/iphone|ipad|ipod/i.test(ua)) {
    deviceLabel = 'iOS 浏览器'
  } else if (/android/i.test(ua)) {
    deviceLabel = 'Android 浏览器'
  } else if (/harmony|openharmony/i.test(ua)) {
    deviceLabel = 'HarmonyOS 浏览器'
  }
  return { deviceId, deviceLabel }
}

function safeHttpURL(raw: string | undefined): string {
  if (!raw) return ''
  const trimmed = raw.trim()
  if (!/^https?:\/\//i.test(trimmed)) return ''
  return safeExternalURL(trimmed)
}

function isVirtualFeedURL(raw: string | undefined): boolean {
  return Boolean(raw && /^feedweir:\/\//i.test(raw.trim()))
}

function trimText(raw: string | undefined, maxChars: number): string {
  if (!raw) return ''
  const compact = raw.replace(/\s+/g, ' ').trim()
  if (compact.length <= maxChars) return compact
  return compact.slice(0, maxChars)
}

function buildLocatorBase(scheme: 'http' | 'feedweir', origin: string): string {
  if (scheme === 'feedweir') {
    return 'feedweir://open'
  }
  const cleanOrigin = origin.replace(/\/+$/, '')
  return `${cleanOrigin}/open`
}

export function buildShareEntryURL(
  origin: string,
  entry: Entry,
  feed: Feed | null | undefined,
  opts?: {
    scheme?: 'http' | 'feedweir'
    pos?: number
    quote?: string
    includeTitle?: boolean
    includeEntryId?: boolean
  },
): string {
  const scheme = opts?.scheme ?? 'http'
  const params = new URLSearchParams()
  params.set('type', 'entry')
  if (opts?.includeEntryId !== false && (entry.public_id || entry.id > 0)) {
    params.set('entry', entry.public_id || String(entry.id))
  }
  const articleUrl = safeHttpURL(entry.url)
  if (articleUrl && !isSearchProxyURL(articleUrl)) {
    params.set('u', articleUrl)
  }
  const feedUrl = feed && !isVirtualFeedURL(feed.feed_url) ? safeHttpURL(feed.feed_url) : ''
  if (feedUrl) {
    params.set('f', feedUrl)
  }
  if (opts?.includeTitle !== false) {
    const title = trimText(entry.title, 120)
    if (title) params.set('t', title)
  }
  if (typeof opts?.pos === 'number' && Number.isFinite(opts.pos)) {
    const pct = Math.max(0, Math.min(100, Math.round(opts.pos)))
    if (pct > 0) params.set('pos', String(pct))
  }
  const quote = trimText(opts?.quote, 160)
  if (quote) {
    params.set('quote', quote)
  }
  return `${buildLocatorBase(scheme, origin)}?${params.toString()}`
}

export function buildShareFeedURL(
  origin: string,
  feed: Feed,
  opts?: {
    scheme?: 'http' | 'feedweir'
    includeTitle?: boolean
    includeFeedId?: boolean
  },
): string {
  const scheme = opts?.scheme ?? 'http'
  const params = new URLSearchParams()
  params.set('type', 'feed')
  if (opts?.includeFeedId !== false && (feed.public_id || feed.id > 0)) {
    params.set('feed', feed.public_id || String(feed.id))
  }
  const feedUrl = !isVirtualFeedURL(feed.feed_url) ? safeHttpURL(feed.feed_url) : ''
  if (feedUrl) {
    params.set('f', feedUrl)
  }
  if (opts?.includeTitle !== false) {
    const title = trimText(feed.title, 120)
    if (title) params.set('t', title)
  }
  return `${buildLocatorBase(scheme, origin)}?${params.toString()}`
}

function parsePositiveId(raw: string | null): number | undefined {
  if (!raw || !/^\d+$/.test(raw.trim())) return undefined
  const n = Number(raw.trim())
  return Number.isSafeInteger(n) && n > 0 ? n : undefined
}

function parseSearchParamsToLocator(sp: URLSearchParams): ParsedLocator | null {
  const rawType = (sp.get('type') || '').trim().toLowerCase()
  const rawEntry = (sp.get('entry') || sp.get('entry_id') || '').trim()
  const entryPublicId = /^p[0-9A-Za-z]{10}$/.test(rawEntry) ? rawEntry : undefined
  const entryId = entryPublicId ? undefined : parsePositiveId(rawEntry || null)
  const rawFeed = (sp.get('feed') || sp.get('feed_id') || '').trim()
  const feedPublicId = /^f[0-9A-Za-z]{10}$/.test(rawFeed) ? rawFeed : undefined
  const feedId = feedPublicId ? undefined : parsePositiveId(rawFeed || null)
  const articleUrl = safeHttpURL(sp.get('u') || sp.get('url') || undefined) || undefined
  const feedUrl = safeHttpURL(sp.get('f') || sp.get('feed_url') || undefined) || undefined
  const title = trimText(sp.get('t') || sp.get('title') || undefined, 160) || undefined
  const quote = trimText(sp.get('quote') || undefined, 200) || undefined
  let pos: number | undefined
  const rawPos = sp.get('pos')
  if (rawPos && rawPos.trim() !== '') {
    const parsedPos = Number(rawPos)
    if (Number.isFinite(parsedPos)) {
      pos = Math.max(0, Math.min(100, Math.round(parsedPos)))
    }
  }

  let type: 'entry' | 'feed' = 'entry'
  if (rawType === 'feed') {
    type = 'feed'
  } else if (rawType !== 'entry' && !entryId && !entryPublicId && !articleUrl && (feedId || feedPublicId || feedUrl)) {
    type = 'feed'
  }

  if (!entryId && !entryPublicId && !feedId && !feedPublicId && !articleUrl && !feedUrl) {
    return null
  }
  return {
    type,
    entryId,
    entryPublicId,
    feedId,
    feedPublicId,
    articleUrl,
    feedUrl,
    title,
    pos,
    quote,
  }
}

export function buildShortPostDeepLink(entryRef: number | string, pos?: number): string {
  const base = `feedweir://post/${entryRef}`
  if (typeof pos === 'number' && Number.isFinite(pos)) {
    const pct = Math.max(0, Math.min(100, Math.round(pos)))
    if (pct > 0) return `${base}?p=${pct}`
  }
  return base
}

export function buildShortFeedDeepLink(feedRef: number | string): string {
  return `feedweir://feed/${feedRef}`
}

export function buildShortShareURL(origin: string, code: string, scheme: 'http' | 'feedweir' = 'http'): string {
  if (scheme === 'feedweir') {
    return `feedweir://s/${code}`
  }
  const cleanOrigin = origin.replace(/\/+$/, '')
  return `${cleanOrigin}/s/${code}`
}

export function parseLocatorURL(raw: string): ParsedLocator | null {
  const trimmed = raw.trim()
  if (!trimmed || /[\r\n\0]/.test(trimmed)) return null

  const shortDeepMatch = trimmed.match(/^feedweir:\/\/s\/([0-9A-Za-z]{6,16})(?:[?#].*)?$/i)
  if (shortDeepMatch) {
    return { type: 'entry', code: shortDeepMatch[1] }
  }

  const postDeepMatch = trimmed.match(/^feedweir:\/\/post\/(p[0-9A-Za-z]{10}|\d+)(?:\?([^#]*))?(?:#.*)?$/i)
  if (postDeepMatch) {
    const rawRef = postDeepMatch[1]
    const isPub = /^p[0-9A-Za-z]{10}$/.test(rawRef)
    const entryId = isPub ? undefined : parsePositiveId(rawRef)
    if (!isPub && !entryId) return null
    let pos: number | undefined
    if (postDeepMatch[2]) {
      const sp = new URLSearchParams(postDeepMatch[2])
      const rawPos = sp.get('p') || sp.get('pos')
      if (rawPos && rawPos.trim() !== '') {
        const parsedPos = Number(rawPos)
        if (Number.isFinite(parsedPos)) {
          pos = Math.max(0, Math.min(100, Math.round(parsedPos)))
        }
      }
    }
    return isPub
      ? { type: 'entry', entryPublicId: rawRef, pos }
      : { type: 'entry', entryId, pos }
  }

  const feedDeepMatch = trimmed.match(/^feedweir:\/\/feed\/(f[0-9A-Za-z]{10}|\d+)(?:[?#].*)?$/i)
  if (feedDeepMatch) {
    const rawRef = feedDeepMatch[1]
    if (/^f[0-9A-Za-z]{10}$/.test(rawRef)) {
      return { type: 'feed', feedPublicId: rawRef }
    }
    const feedId = parsePositiveId(rawRef)
    return feedId ? { type: 'feed', feedId } : null
  }

  const relShortMatch = trimmed.match(/^\/s\/([0-9A-Za-z]{6,16})(?:[?#].*)?$/)
  if (relShortMatch) {
    return { type: 'entry', code: relShortMatch[1] }
  }

  const relFeedMatch = trimmed.match(/^\/feeds\/(f[0-9A-Za-z]{10}|\d+)(?:[?#].*)?$/)
  if (relFeedMatch) {
    const rawRef = relFeedMatch[1]
    if (/^f[0-9A-Za-z]{10}$/.test(rawRef)) {
      return { type: 'feed', feedPublicId: rawRef }
    }
    const feedId = parsePositiveId(rawRef)
    return feedId ? { type: 'feed', feedId } : null
  }

  const relPostMatch = trimmed.match(/^\/post\/(p[0-9A-Za-z]{10}|\d+)(?:\?([^#]*))?(?:#.*)?$/)
  if (relPostMatch) {
    const rawRef = relPostMatch[1]
    const isPub = /^p[0-9A-Za-z]{10}$/.test(rawRef)
    const entryId = isPub ? undefined : parsePositiveId(rawRef)
    if (!isPub && !entryId) return null
    let pos: number | undefined
    if (relPostMatch[2]) {
      const sp = new URLSearchParams(relPostMatch[2])
      const rawPos = sp.get('p') || sp.get('pos')
      if (rawPos && rawPos.trim() !== '') {
        const parsedPos = Number(rawPos)
        if (Number.isFinite(parsedPos)) {
          pos = Math.max(0, Math.min(100, Math.round(parsedPos)))
        }
      }
    }
    return isPub
      ? { type: 'entry', entryPublicId: rawRef, pos }
      : { type: 'entry', entryId, pos }
  }

  if (/^feedweir:\/\/open(?:\?|$)/i.test(trimmed)) {
    const qIdx = trimmed.indexOf('?')
    if (qIdx < 0) return null
    return parseSearchParamsToLocator(new URLSearchParams(trimmed.slice(qIdx + 1)))
  }

  if (trimmed.startsWith('/open?')) {
    return parseSearchParamsToLocator(new URLSearchParams(trimmed.slice('/open?'.length)))
  }

  if (/^https?:\/\//i.test(trimmed)) {
    try {
      const u = new URL(trimmed)
      const cleanPath = u.pathname.replace(/\/+$/, '')
      const httpShort = cleanPath.match(/^\/s\/([0-9A-Za-z]{6,16})$/)
      if (httpShort) {
        return { type: 'entry', code: httpShort[1] }
      }
      const httpPost = cleanPath.match(/^\/post\/(p[0-9A-Za-z]{10}|\d+)$/)
      if (httpPost) {
        const rawRef = httpPost[1]
        const isPub = /^p[0-9A-Za-z]{10}$/.test(rawRef)
        const entryId = isPub ? undefined : parsePositiveId(rawRef)
        if (!isPub && !entryId) return null
        const rawPos = u.searchParams.get('p') || u.searchParams.get('pos')
        let pos: number | undefined
        if (rawPos && rawPos.trim() !== '') {
          const parsedPos = Number(rawPos)
          if (Number.isFinite(parsedPos)) {
            pos = Math.max(0, Math.min(100, Math.round(parsedPos)))
          }
        }
        return isPub
          ? { type: 'entry', entryPublicId: rawRef, pos }
          : { type: 'entry', entryId, pos }
      }
      const httpFeed = cleanPath.match(/^\/feeds\/(f[0-9A-Za-z]{10}|\d+)$/)
      if (httpFeed) {
        const rawRef = httpFeed[1]
        if (/^f[0-9A-Za-z]{10}$/.test(rawRef)) {
          return { type: 'feed', feedPublicId: rawRef }
        }
        const feedId = parsePositiveId(rawRef)
        return feedId ? { type: 'feed', feedId } : null
      }
      if (cleanPath === '/open' && u.search) {
        return parseSearchParamsToLocator(new URLSearchParams(u.search))
      }
    } catch {
      return null
    }
  }
  return null
}

export function parsePastedLocatorOrURL(raw: string): ParsedLocator | null {
  const trimmed = raw.trim()
  if (!trimmed || /[\r\n\0]/.test(trimmed)) return null
  const locator = parseLocatorURL(trimmed)
  if (locator) return locator
  const httpUrl = safeHttpURL(trimmed)
  if (!httpUrl) return null
  return {
    type: 'entry',
    articleUrl: httpUrl,
  }
}
