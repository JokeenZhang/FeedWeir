import type { Entry, Feed, ScopeState } from '../types'

export interface ParsedRoute {
  pageMode: 'reader' | 'settings'
  scope?: ScopeState
  entryId?: number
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
    case 'archived':
      return { scope: 'archived', targetId: 0, label: '归档订阅' }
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

  const sp = new URLSearchParams(search)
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

  if (cleanPath === '/pinned') {
    return { pageMode: 'reader', scope: { scope: 'pinned', targetId: 0, label: '特别关注' } }
  }

  if (cleanPath === '/archived') {
    return { pageMode: 'reader', scope: { scope: 'archived', targetId: 0, label: '归档订阅' } }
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
    let qs = ''
    if (scope.scope === 'feed' || scope.scope === 'folder' || scope.scope === 'tag') {
      if (scope.targetId > 0) {
        qs = `?scope=${scope.scope}&target=${scope.targetId}`
      }
    } else if (scope.scope === 'pinned' || scope.scope === 'archived' || scope.scope === 'read_later' || scope.scope === 'annotations') {
      qs = `?scope=${scope.scope}`
    }
    const base = `/entries/${selectedEntry.id}${qs}`
    return selectedEntry.url ? `${base}#${selectedEntry.url}` : base
  }
  if (scope.scope === 'feed' && scope.targetId > 0) {
    const f = feeds.find((item) => item.id === scope.targetId)
    return f?.feed_url ? `/feeds/${scope.targetId}#${f.feed_url}` : `/feeds/${scope.targetId}`
  }
  if (scope.scope === 'folder' && scope.targetId > 0) {
    return `/folders/${scope.targetId}`
  }
  if (scope.scope === 'tag' && scope.targetId > 0) {
    return `/tags/${scope.targetId}`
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
