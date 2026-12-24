import type { Entry, Feed, ScopeState } from '../types'
import { type ParsedLocator, parseLocatorURL } from './handoff'

export interface ParsedRoute {
  pageMode: 'reader' | 'settings'
  scope?: ScopeState
  entryId?: number
  entryPublicId?: string
  feedPublicId?: string
  locator?: ParsedLocator
}

function parseScopeFromParams(sp: URLSearchParams): ScopeState | undefined {
  const scope = sp.get('scope')
  if (!scope) return undefined
  const target = Number(sp.get('target') || '0')
  switch (scope) {
    case 'feed':
      return target > 0 ? { scope: 'feed', targetId: target, label: '订阅源' } : undefined
    case 'folder':
      return target > 0 ? { scope: 'folder', targetId: target, label: '文件夹' } : undefined
    case 'tag':
      return target > 0 ? { scope: 'tag', targetId: target, label: '标签' } : undefined
    case 'pinned':
      return { scope: 'pinned', targetId: 0, label: '特别关注' }
    case 'today':
      return { scope: 'today', targetId: 0, label: '今日' }
    case 'history':
      return { scope: 'history', targetId: 0, label: '最近阅读' }
    case 'archived':
      return { scope: 'archived', targetId: 0, label: '低噪订阅' }
    case 'read_later':
      return { scope: 'read_later', targetId: 0, label: '稍后阅读' }
    case 'annotations':
      return { scope: 'annotations', targetId: 0, label: '划线与笔记' }
    case 'all':
      return { scope: 'all', targetId: 0, label: '全部订阅源' }
    default:
      return undefined
  }
}

export function parseAppURL(pathname: string, search: string): ParsedRoute {
  const cleanPath = pathname.replace(/\/+$/, '') || '/'
  if (cleanPath === '/settings') {
    return { pageMode: 'settings' }
  }

  if (cleanPath === '/open') {
    const locator = parseLocatorURL(`/open${search}`)
    return { pageMode: 'reader', locator: locator ?? undefined }
  }

  const shortMatch = cleanPath.match(/^\/s\/([0-9A-Za-z]{6,16})$/)
  if (shortMatch) {
    return { pageMode: 'reader', locator: { type: 'entry', code: shortMatch[1] } }
  }

  const sp = new URLSearchParams(search)
  const postPublicMatch = cleanPath.match(/^\/post\/(p[0-9A-Za-z]{10})$/)
  if (postPublicMatch) {
    const entryPublicId = postPublicMatch[1]
    const rawPos = sp.get('p') || sp.get('pos')
    if (rawPos && rawPos.trim() !== '') {
      const parsedPos = Number(rawPos)
      if (Number.isFinite(parsedPos) && parsedPos > 0) {
        return {
          pageMode: 'reader',
          locator: {
            type: 'entry',
            entryPublicId,
            pos: Math.max(0, Math.min(100, Math.round(parsedPos))),
          },
        }
      }
    }
    return { pageMode: 'reader', entryPublicId }
  }

  const postMatch = cleanPath.match(/^\/post\/(\d+)$/)
  if (postMatch) {
    const id = Number(postMatch[1])
    if (id > 0) {
      const rawPos = sp.get('p') || sp.get('pos')
      if (rawPos && rawPos.trim() !== '') {
        const parsedPos = Number(rawPos)
        if (Number.isFinite(parsedPos) && parsedPos > 0) {
          return {
            pageMode: 'reader',
            locator: {
              type: 'entry',
              entryId: id,
              pos: Math.max(0, Math.min(100, Math.round(parsedPos))),
            },
          }
        }
      }
      return { pageMode: 'reader', entryId: id }
    }
  }

  const queryScope = parseScopeFromParams(sp)
  const queryEntry = sp.get('entry')
  if (queryEntry && /^\d+$/.test(queryEntry)) {
    const id = Number(queryEntry)
    if (id > 0) {
      return { pageMode: 'reader', scope: queryScope, entryId: id }
    }
  }

  const entryMatch = cleanPath.match(/^\/entries\/(\d+)$/)
  if (entryMatch) {
    const id = Number(entryMatch[1])
    if (id > 0) {
      return { pageMode: 'reader', scope: queryScope, entryId: id }
    }
  }

  const feedPublicMatch = cleanPath.match(/^\/feeds\/(f[0-9A-Za-z]{10})$/)
  if (feedPublicMatch) {
    return { pageMode: 'reader', feedPublicId: feedPublicMatch[1] }
  }

  const feedMatch = cleanPath.match(/^\/feeds\/(\d+)$/)
  if (feedMatch) {
    const id = Number(feedMatch[1])
    if (id > 0) {
      return { pageMode: 'reader', scope: { scope: 'feed', targetId: id, label: '订阅源' } }
    }
  }

  const folderMatch = cleanPath.match(/^\/folders\/(\d+)$/)
  if (folderMatch) {
    const id = Number(folderMatch[1])
    if (id > 0) {
      return { pageMode: 'reader', scope: { scope: 'folder', targetId: id, label: '文件夹' } }
    }
  }

  const tagMatch = cleanPath.match(/^\/tags\/(\d+)$/)
  if (tagMatch) {
    const id = Number(tagMatch[1])
    if (id > 0) {
      return { pageMode: 'reader', scope: { scope: 'tag', targetId: id, label: '标签' } }
    }
  }

  if (cleanPath === '/today') {
    return { pageMode: 'reader', scope: { scope: 'today', targetId: 0, label: '今日' } }
  }

  if (cleanPath === '/history') {
    return { pageMode: 'reader', scope: { scope: 'history', targetId: 0, label: '最近阅读' } }
  }

  if (cleanPath === '/pinned') {
    return { pageMode: 'reader', scope: { scope: 'pinned', targetId: 0, label: '特别关注' } }
  }

  if (cleanPath === '/archived') {
    return { pageMode: 'reader', scope: { scope: 'archived', targetId: 0, label: '低噪订阅' } }
  }

  if (cleanPath === '/read-later') {
    return { pageMode: 'reader', scope: { scope: 'read_later', targetId: 0, label: '稍后阅读' } }
  }

  if (cleanPath === '/annotations') {
    return { pageMode: 'reader', scope: { scope: 'annotations', targetId: 0, label: '划线与笔记' } }
  }

  return { pageMode: 'reader', scope: { scope: 'all', targetId: 0, label: '全部订阅源' } }
}

export function buildAppURL(
  pageMode: 'reader' | 'settings',
  scope: ScopeState,
  selectedEntry: Entry | null,
  feeds: Feed[],
): string {
  if (pageMode === 'settings') {
    return '/settings'
  }
  if (selectedEntry) {
    return `/post/${selectedEntry.public_id || selectedEntry.id}`
  }
  if (scope.scope === 'feed' && scope.targetId > 0) {
    const f = feeds.find((item) => item.id === scope.targetId)
    return `/feeds/${f?.public_id || scope.targetId}`
  }
  if (scope.scope === 'folder' && scope.targetId > 0) {
    return `/folders/${scope.targetId}`
  }
  if (scope.scope === 'tag' && scope.targetId > 0) {
    return `/tags/${scope.targetId}`
  }
  if (scope.scope === 'today') {
    return '/today'
  }
  if (scope.scope === 'history') {
    return '/history'
  }
  if (scope.scope === 'pinned') {
    return '/pinned'
  }
  if (scope.scope === 'archived') {
    return '/archived'
  }
  if (scope.scope === 'read_later') {
    return '/read-later'
  }
  if (scope.scope === 'annotations') {
    return '/annotations'
  }
  return '/'
}
