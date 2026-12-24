import DOMPurify from 'dompurify'
import { isRelativeMediaPath, resolveMediaURL } from '../platform/bridge'
import type { Entry, Feed, FeedDefaultView, FeedMarginNotesMode, ReadMode, ScopeState, SettingsMap, ViewConfig } from '../types'

export const DEFAULT_VIEW_CONFIG: ViewConfig = {
  layout: 'magazine',
  sort_asc: false,
  mark_read_on_scroll: false,
  show_thumbnail: true,
  summary_lines: 2,
  open_in_new_tab: false,
  only_unread: false,
}

export function parseJSONSafe<T>(raw: string | undefined, fallback: T): T {
  if (!raw) return fallback
  try {
    return JSON.parse(raw) as T
  } catch {
    return fallback
  }
}

export function resolveViewConfig(
  settings: SettingsMap,
  scope: ScopeState,
  isMobile: boolean,
): { config: ViewConfig; isCustomFeed: boolean; deviceKey: 'desktop' | 'mobile' } {
  const deviceKey = isMobile ? 'mobile' : 'desktop'
  const globalKey = isMobile ? 'view_mobile_global' : 'view_desktop_global'
  const globalCfg: ViewConfig = {
    ...DEFAULT_VIEW_CONFIG,
    ...parseJSONSafe<Partial<ViewConfig>>(settings[globalKey], {}),
    layout: 'magazine',
  }

  if (scope.scope === 'feed' && scope.targetId > 0) {
    const overrides = parseJSONSafe<Record<string, Partial<ViewConfig>>>(settings.view_feed_overrides, {})
    const overrideKey = `${deviceKey}:${scope.targetId}`
    if (overrides[overrideKey]) {
      return {
        config: { ...globalCfg, ...overrides[overrideKey], layout: 'magazine' },
        isCustomFeed: true,
        deviceKey,
      }
    }
  }
  return { config: globalCfg, isCustomFeed: false, deviceKey }
}

export function isSearchProxyURL(rawURL: string | undefined): boolean {
  return Boolean(rawURL && /^https?:\/\/weixin\.sogou\.com\/weixin\b/i.test(rawURL))
}

export function safeEmbedURL(rawURL: string | undefined): string {
  if (!rawURL) return ''
  const trimmed = rawURL.trim()
  if (!/^https?:\/\//i.test(trimmed)) return ''
  try {
    const u = new URL(trimmed)
    if ((u.protocol === 'http:' || u.protocol === 'https:') && u.origin !== window.location.origin && !isSearchProxyURL(u.toString())) {
      return u.toString()
    }
  } catch {
    // invalid url
  }
  return ''
}

export const READ_MODE_LABELS: Record<ReadMode, string> = {
  feed: 'RSS 原文',
  fulltext: '提取全文',
  embed: '内嵌网页',
}

export const FEED_DEFAULT_VIEW_LABELS: Record<FeedDefaultView, string> = {
  global: '跟随全局',
  feed: 'RSS 原文',
  fulltext: '提取全文',
  embed: '内嵌网页',
}

export const FEED_MARGIN_NOTES_LABELS: Record<FeedMarginNotesMode, string> = {
  global: '跟随全局',
  on: '开启',
  off: '关闭',
}

export type AnnotationMarkStyle = 'underline' | 'highlight' | 'wavy'
export type AnnotationDisplayMode = 'popup' | 'sidebar'

export const ANNOTATION_MARK_STYLE_LABELS: Record<AnnotationMarkStyle, string> = {
  underline: '下划线',
  highlight: '荧光高亮',
  wavy: '波浪线',
}

export const ANNOTATION_DISPLAY_MODE_LABELS: Record<AnnotationDisplayMode, string> = {
  popup: '悬停气泡',
  sidebar: '侧栏边注',
}

export function getAnnotationMarkStyle(settings: SettingsMap): AnnotationMarkStyle {
  const raw = settings.annotation_mark_style
  if (raw === 'highlight' || raw === 'wavy') return raw
  return 'underline'
}

export function getAnnotationDisplayMode(settings: SettingsMap): AnnotationDisplayMode {
  return settings.annotation_display_mode === 'sidebar' ? 'sidebar' : 'popup'
}

export function isReaderTocEnabled(settings: SettingsMap): boolean {
  return settings.reader_toc_enabled !== 'false'
}

export function isMarginNotesEnabled(feed: Feed | null | undefined, settings: SettingsMap): boolean {
  const mode = feed?.margin_notes_mode || 'global'
  if (mode === 'on') return true
  if (mode === 'off') return false
  return getAnnotationDisplayMode(settings) === 'sidebar'
}

export function getEffectiveFeedReadMode(feed: Feed | null | undefined, globalDefaultReadMode: ReadMode): ReadMode {
  const dv = feed?.default_view || 'global'
  return dv === 'global' ? globalDefaultReadMode : dv
}

export function normalizeReadMode(raw: string | undefined): ReadMode {
  if (raw === 'fulltext' || raw === 'embed') {
    return raw
  }
  return 'feed'
}

export function resolveArticleReadMode(
  entry: Entry,
  feeds: Feed[],
  settings: SettingsMap,
): { mode: ReadMode; autoFetchFulltext: boolean } {
  const feed = feeds.find((f) => f.id === entry.feed_id)
  const feedDefault = feed?.default_view || 'global'
  const globalMode = normalizeReadMode(settings.default_read_mode)
  const effective = feedDefault === 'global' ? globalMode : feedDefault
  const hasSavedFulltext = Boolean(entry.has_fulltext && entry.fulltext_html.trim())
  const hasFetchableURL = Boolean(safeExternalURL(entry.url) && !isSearchProxyURL(entry.url))

  if (effective === 'embed') {
    if (safeEmbedURL(entry.url)) {
      return { mode: 'embed', autoFetchFulltext: false }
    }
    return { mode: hasSavedFulltext ? 'fulltext' : 'feed', autoFetchFulltext: false }
  }

  if (effective === 'fulltext') {
    if (hasSavedFulltext) {
      return { mode: 'fulltext', autoFetchFulltext: false }
    }
    if (hasFetchableURL) {
      return { mode: 'fulltext', autoFetchFulltext: true }
    }
    return { mode: 'feed', autoFetchFulltext: false }
  }

  // effective === 'feed' (including global default 'feed' or per-feed override 'feed')
  return { mode: 'feed', autoFetchFulltext: false }
}

export function proxyImageURL(rawURL: string, referer?: string, thumb = false): string {
  const trimmed = rawURL.trim()
  if (!trimmed) return ''
  if (trimmed.startsWith('/api/media/asset/') || trimmed.startsWith('/api/media/proxy?')) {
    if (!thumb) {
      return resolveMediaURL(trimmed)
    }
    const sep = trimmed.includes('?') ? '&' : '?'
    return resolveMediaURL(`${trimmed}${sep}thumb=1`)
  }
  if (/^https?:\/\//i.test(trimmed)) {
    const params = new URLSearchParams({ url: trimmed })
    if (referer) params.set('ref', referer)
    if (thumb) params.set('thumb', '1')
    return resolveMediaURL(`/api/media/proxy?${params.toString()}`)
  }
  return ''
}

export function safeExternalURL(rawURL: string | undefined): string {
  if (!rawURL) return ''
  try {
    const u = new URL(rawURL, window.location.origin)
    if (u.protocol === 'http:' || u.protocol === 'https:') {
      return u.toString()
    }
  } catch {
    // invalid url
  }
  return ''
}

export function splitSrcsetCandidates(raw: string): string[] {
  const parts: string[] = []
  let start = 0
  let seenSpaceInCand = false
  for (let i = 0; i < raw.length; i += 1) {
    const ch = raw[i]
    if (/\s/.test(ch)) {
      if (raw.slice(start, i).trim()) {
        seenSpaceInCand = true
      }
      continue
    }
    if (ch !== ',') continue
    const nextChar = raw[i + 1] || ''
    const rest = raw.slice(i + 1).trimStart()
    const looksLikeNewURL = /^(?:https?:\/\/|\/\/|data:|javascript:)/i.test(rest)
    if (seenSpaceInCand || /\s/.test(nextChar) || looksLikeNewURL) {
      const seg = raw.slice(start, i).trim()
      if (seg) parts.push(seg)
      start = i + 1
      seenSpaceInCand = false
    }
  }
  const tail = raw.slice(start).trim()
  if (tail) parts.push(tail)
  return parts
}

export function proxySrcset(srcset: string, referer: string): string {
  return splitSrcsetCandidates(srcset)
    .map((part) => {
      const tokens = part.split(/\s+/)
      const rawUrl = (tokens[0] || '').trim()
      if (/^https?:\/\//i.test(rawUrl)) {
        tokens[0] = proxyImageURL(rawUrl, referer)
        return tokens.join(' ')
      }
      if (isRelativeMediaPath(rawUrl)) {
        tokens[0] = resolveMediaURL(rawUrl)
        return tokens.join(' ')
      }
      return ''
    })
    .filter(Boolean)
    .join(', ')
}

const ALLOWED_READER_URI_RE =
  /^(?:#|(?:https?|mailto):|\/api\/media\/asset\/|\/api\/media\/proxy\?|feedweir-media:\/\/localhost\/api\/media\/|http:\/\/feedweir-media\.localhost\/api\/media\/)/i

const SAFE_CODE_CLASS_TOKEN_RE = /^(?:(?:language|lang|hljs)-[A-Za-z0-9_+-]+|hljs)$/i

export function rewriteContentImages(html: string, referer: string, lazyLoad: boolean): string {
  if (!html) return ''
  try {
    const frag = DOMPurify.sanitize(html, {
      RETURN_DOM_FRAGMENT: true,
      ADD_ATTR: ['data-orig-src', 'srcset', 'sizes', 'media', 'loading', 'poster'],
      ALLOWED_URI_REGEXP: ALLOWED_READER_URI_RE,
    })
    if (!frag) return ''
    // Defense-in-depth for already-ingested entries: strip untrusted class tokens so RSS HTML cannot reuse app Tailwind utilities.
    frag.querySelectorAll('[class]').forEach((el) => {
      const tag = el.tagName
      if (tag === 'CODE' || tag === 'PRE' || tag === 'SPAN') {
        const kept = (el.getAttribute('class') || '')
          .split(/\s+/)
          .filter((tok) => SAFE_CODE_CLASS_TOKEN_RE.test(tok))
        if (kept.length > 0) {
          el.setAttribute('class', kept.join(' '))
        } else {
          el.removeAttribute('class')
        }
      } else {
        el.removeAttribute('class')
      }
    })
    frag.querySelectorAll('a[href]').forEach((a) => {
      const rawHref = (a.getAttribute('href') || '').trim()
      // Keep in-page anchors and mailto links from forcing a new browser tab.
      if (rawHref.startsWith('#') || /^mailto:/i.test(rawHref)) {
        a.removeAttribute('target')
        return
      }
      if (/^https?:\/\//i.test(rawHref)) {
        a.setAttribute('target', '_blank')
        const relTokens = new Set(
          (a.getAttribute('rel') || '')
            .split(/\s+/)
            .map((t) => t.trim().toLowerCase())
            .filter(Boolean),
        )
        relTokens.add('noopener')
        relTokens.add('noreferrer')
        a.setAttribute('rel', Array.from(relTokens).join(' '))
      }
    })
    const imgs = frag.querySelectorAll('img')
    imgs.forEach((img) => {
      const src = (img.getAttribute('src') || img.getAttribute('data-src') || '').trim()
      if (/^https?:\/\//i.test(src)) {
        img.setAttribute('data-orig-src', src)
        img.setAttribute('src', proxyImageURL(src, referer))
      } else if (isRelativeMediaPath(src)) {
        img.setAttribute('src', resolveMediaURL(src))
      }
      const srcset = img.getAttribute('srcset')
      if (srcset) {
        const proxied = proxySrcset(srcset, referer)
        if (proxied) {
          img.setAttribute('srcset', proxied)
        } else {
          img.removeAttribute('srcset')
        }
      }
      if (lazyLoad) {
        img.setAttribute('loading', 'lazy')
      }
      img.setAttribute('decoding', 'async')
    })
    frag.querySelectorAll('picture source').forEach((srcEl) => {
      const src = (srcEl.getAttribute('src') || '').trim()
      if (src) {
        if (/^https?:\/\//i.test(src)) {
          srcEl.setAttribute('src', proxyImageURL(src, referer))
        } else if (isRelativeMediaPath(src)) {
          srcEl.setAttribute('src', resolveMediaURL(src))
        } else {
          srcEl.removeAttribute('src')
        }
      }
      const srcset = srcEl.getAttribute('srcset')
      if (srcset) {
        const proxied = proxySrcset(srcset, referer)
        if (proxied) {
          srcEl.setAttribute('srcset', proxied)
        } else {
          srcEl.removeAttribute('srcset')
        }
      }
    })
    frag.querySelectorAll('video[poster]').forEach((vid) => {
      const poster = (vid.getAttribute('poster') || '').trim()
      if (/^https?:\/\//i.test(poster)) {
        vid.setAttribute('poster', proxyImageURL(poster, referer))
      } else if (isRelativeMediaPath(poster)) {
        vid.setAttribute('poster', resolveMediaURL(poster))
      } else {
        vid.removeAttribute('poster')
      }
    })
    frag.querySelectorAll('table').forEach((table) => {
      if (table.parentElement?.classList.contains('feedweir-table-wrap')) return
      const wrap = document.createElement('div')
      wrap.className = 'feedweir-table-wrap'
      table.parentNode?.insertBefore(wrap, table)
      wrap.appendChild(table)
    })
    const wrapper = document.createElement('div')
    wrapper.appendChild(frag)
    return wrapper.innerHTML
  } catch {
    return ''
  }
}

export function serializeStartPage(scope: ScopeState): string {
  if (scope.scope === 'pinned') return 'pinned'
  if (scope.scope === 'read_later') return 'read_later'
  if ((scope.scope === 'feed' || scope.scope === 'folder' || scope.scope === 'tag') && scope.targetId > 0) {
    return `${scope.scope}:${scope.targetId}`
  }
  return 'all'
}

export function parseStartPage(raw: string | undefined): ScopeState {
  const v = (raw || '').trim()
  if (v === 'last') {
    return { scope: 'all', targetId: 0, label: '全部订阅源' }
  }
  if (v === 'pinned') {
    return { scope: 'pinned', targetId: 0, label: '特别关注' }
  }
  if (v === 'read_later') {
    return { scope: 'read_later', targetId: 0, label: '稍后阅读' }
  }
  const m = v.match(/^(feed|folder|tag):(\d+)$/)
  if (m) {
    const id = Number(m[2])
    if (id > 0) {
      const kind = m[1] as 'feed' | 'folder' | 'tag'
      const label = kind === 'feed' ? '订阅源' : kind === 'folder' ? '文件夹' : '标签'
      return { scope: kind, targetId: id, label }
    }
  }
  return { scope: 'all', targetId: 0, label: '全部订阅源' }
}

export function formatRelativeTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const diffSec = Math.floor((Date.now() - d.getTime()) / 1000)
  if (diffSec < 60) return '刚刚'
  const diffMin = Math.floor(diffSec / 60)
  if (diffMin < 60) return `${diffMin}m`
  const diffHour = Math.floor(diffMin / 60)
  if (diffHour < 24) return `${diffHour}h`
  const diffDay = Math.floor(diffHour / 24)
  if (diffDay < 30) return `${diffDay}d`
  return d.toLocaleDateString('zh-CN')
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB']
  let i = 0
  let v = bytes
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`
}

export function shouldApplyOnlyUnread(
  scopeType: ScopeState['scope'],
  feedArchivedOnly: boolean,
  useGlobalListSearch: boolean,
): boolean {
  return (
    !useGlobalListSearch &&
    !(scopeType === 'feed' && feedArchivedOnly) &&
    scopeType !== 'read_later' &&
    scopeType !== 'tag'
  )
}

export function isIMEComposing(
  e: KeyboardEvent | { nativeEvent?: KeyboardEvent; isComposing?: boolean; keyCode?: number },
): boolean {
  const native = 'nativeEvent' in e && e.nativeEvent ? e.nativeEvent : (e as KeyboardEvent)
  return Boolean(native.isComposing || (e as KeyboardEvent).isComposing || native.keyCode === 229 || e.keyCode === 229)
}
