import {
  desktopFetch,
  getActiveConnection,
  getDesktopClientName,
  isDesktopApp,
  setDownloadUnauthorizedHandler,
  syncActiveConnection,
} from '../platform/bridge'
import { clientLog } from '../utils/logger'
import type {
  AdminLogsResponse,
  AdminUser,
  AnnotationColor,
  ArchiveRuleMatchField,
  ArchiveRuleMatchType,
  ArchiveRulePreviewResult,
  BackfillFulltextResult,
  BackupRecord,
  ClashMode,
  ClashStatus,
  ClipArticlePayload,
  ClipArticleResult,
  EmbeddingTestResult,
  Entry,
  EntryAnnotation,
  EntryAnnotationItem,
  EntryLink,
  EntryLinksResult,
  Feed,
  FeedArchiveRule,
  FeedCleanupMode,
  FeedDefaultView,
  FeedHealthReport,
  FeedMarginNotesMode,
  Folder,
  IngestRule,
  IngestRuleInput,
  IngestRulePreviewResult,
  LocateResult,
  OPMLImportResult,
  OPMLImportSelectedResult,
  OPMLPreviewResult,
  OPMLSelectedFeedInput,
  ProxyTestResult,
  RecoveryRequest,
  RecoveryStatus,
  RefreshStatus,
  RetentionPolicy,
  ServerLogLevel,
  ShareLinkResult,
  SettingsMap,
  SimilarEntry,
  SiYuanBatchSyncResult,
  SiYuanConfig,
  SiYuanConfigInput,
  SiYuanNotebook,
  SiYuanSyncResult,
  StorageStats,
  SyncBootstrapResponse,
  SyncChangesResponse,
  Tag,
  User,
  VectorJobStatus,
  VectorStatus,
  WebDAVAssetScope,
  WebDAVBackupFile,
  WebDAVConfig,
  WebDAVMode,
  WebDAVRestoreSummary,
} from '../types'

let onUnauthorized: (() => void) | null = null
let onTokenUpdated: ((token: string) => void) | null = null

export function setUnauthorizedHandler(cb: (() => void) | null) {
  onUnauthorized = cb
  setDownloadUnauthorizedHandler(cb)
}

export function setTokenUpdatedHandler(cb: ((token: string) => void) | null) {
  onTokenUpdated = cb
}

async function applyDesktopToken(token: string) {
  if (!isDesktopApp()) return
  const cur = getActiveConnection()
  await syncActiveConnection(cur.baseUrl, token)
  onTokenUpdated?.(token)
}

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const desktop = isDesktopApp()
  const headers: Record<string, string> = {
    ...(init?.body && !(init.body instanceof FormData) ? { 'Content-Type': 'application/json' } : {}),
    ...((init?.headers as Record<string, string>) ?? {}),
  }

  const method = (init?.method || 'GET').toUpperCase()
  const pathOnly = url.split('?')[0]
  const startedAt = typeof performance !== 'undefined' ? performance.now() : Date.now()
  let res: Response
  try {
    res = desktop
      ? await desktopFetch(url, { ...init, headers })
      : await fetch(url, {
          credentials: 'same-origin',
          ...init,
          headers,
        })
  } catch (err) {
    const durMs = Math.round((typeof performance !== 'undefined' ? performance.now() : Date.now()) - startedAt)
    clientLog.warn('api', `${method} ${pathOnly} network error (${durMs}ms): ${err instanceof Error ? err.message : String(err)}`)
    throw err
  }

  if (!res.ok) {
    const reqId = res.headers.get('X-Request-Id') || undefined
    const durMs = Math.round((typeof performance !== 'undefined' ? performance.now() : Date.now()) - startedAt)
    const isPublicAuth =
      url === '/api/auth/login' ||
      url === '/api/auth/setup' ||
      url === '/api/auth/status' ||
      url === '/api/auth/logout'
    if (res.status === 401 && !isPublicAuth) {
      onUnauthorized?.()
    }
    let msg = `请求失败 (${res.status})`
    try {
      const data = await res.json()
      if (data?.error) msg = data.error
    } catch {
      // ignore non-json error
    }
    if (res.status >= 500) {
      clientLog.error('api', `${method} ${pathOnly} status=${res.status} (${durMs}ms): ${msg}`, reqId)
    } else {
      clientLog.warn('api', `${method} ${pathOnly} status=${res.status} (${durMs}ms): ${msg}`, reqId)
    }
    throw new Error(msg)
  }
  return res.json() as Promise<T>
}

async function requestText(url: string, init?: RequestInit): Promise<{ text: string; headers: Headers }> {
  const desktop = isDesktopApp()
  const headers: Record<string, string> = {
    ...((init?.headers as Record<string, string>) ?? {}),
  }

  const method = (init?.method || 'GET').toUpperCase()
  const pathOnly = url.split('?')[0]
  const startedAt = typeof performance !== 'undefined' ? performance.now() : Date.now()
  let res: Response
  try {
    res = desktop
      ? await desktopFetch(url, { ...init, headers })
      : await fetch(url, {
          credentials: 'same-origin',
          ...init,
          headers,
        })
  } catch (err) {
    const durMs = Math.round((typeof performance !== 'undefined' ? performance.now() : Date.now()) - startedAt)
    clientLog.warn('api', `${method} ${pathOnly} network error (${durMs}ms): ${err instanceof Error ? err.message : String(err)}`)
    throw err
  }

  if (!res.ok) {
    const reqId = res.headers.get('X-Request-Id') || undefined
    const durMs = Math.round((typeof performance !== 'undefined' ? performance.now() : Date.now()) - startedAt)
    if (res.status === 401) {
      onUnauthorized?.()
    }
    let msg = `请求失败 (${res.status})`
    try {
      const data = await res.json()
      if (data?.error) msg = data.error
    } catch {
      // ignore non-json error
    }
    if (res.status >= 500) {
      clientLog.error('api', `${method} ${pathOnly} status=${res.status} (${durMs}ms): ${msg}`, reqId)
    } else {
      clientLog.warn('api', `${method} ${pathOnly} status=${res.status} (${durMs}ms): ${msg}`, reqId)
    }
    throw new Error(msg)
  }
  const text = await res.text()
  return { text, headers: res.headers }
}

export const api = {
  authStatus: () =>
    request<{ has_user: boolean; authenticated: boolean; user: User | null; auth_method?: string }>('/api/auth/status'),
  setupUser: (username: string, password: string) =>
    request<{ user: User }>('/api/auth/setup', { method: 'POST', body: JSON.stringify({ username, password }) }),
  login: async (username: string, password: string) => {
    const desktop = isDesktopApp()
    const payload = desktop
      ? { username, password, client_type: 'desktop', client_name: getDesktopClientName() }
      : { username, password }
    const res = await request<{ user: User; token?: string; expires_at?: string }>('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    if (desktop) {
      if (!res.token) {
        throw new Error('服务端未返回桌面端令牌，请确认 FeedWeir 服务端已升级并重启到支持客户端鉴权的版本')
      }
      await applyDesktopToken(res.token)
    }
    return res
  },
  logout: async () => {
    const res = await request<{ ok: boolean }>('/api/auth/logout', { method: 'POST' })
    await applyDesktopToken('')
    return res
  },
  changePassword: async (current_password: string, new_password: string) => {
    const res = await request<{ ok: boolean; token?: string }>('/api/auth/password', {
      method: 'POST',
      body: JSON.stringify({ current_password, new_password }),
    })
    if (res.token) {
      await applyDesktopToken(res.token)
    }
    return res
  },
  listTokens: () =>
    request<{
      tokens: Array<{
        id: number
        client_type: string
        client_name: string
        created_at: string
        last_used_at?: string
        expires_at: string
        is_current: boolean
      }>
    }>('/api/auth/tokens'),
  createToken: (client_type: string, client_name: string) =>
    request<{ session: { id: number; client_type: string; client_name: string }; token: string }>('/api/auth/tokens', {
      method: 'POST',
      body: JSON.stringify({ client_type, client_name }),
    }),
  deleteToken: (id: number) => request<{ ok: boolean }>(`/api/auth/tokens/${id}`, { method: 'DELETE' }),

  listFolders: () => request<{ folders: Folder[] }>('/api/folders'),
  createFolder: (name: string) => request<Folder>('/api/folders', { method: 'POST', body: JSON.stringify({ name }) }),
  updateFolder: (id: number, name: string) =>
    request<Folder>(`/api/folders/${id}`, { method: 'PATCH', body: JSON.stringify({ name }) }),
  deleteFolder: (id: number) => request<{ ok: boolean }>(`/api/folders/${id}`, { method: 'DELETE' }),

  listFeeds: () =>
    request<{ feeds: Feed[]; total_unread: number; read_later_count: number; pinned_unread?: number; annotations_count?: number }>(
      '/api/feeds',
    ),
  listUnsubscribedFeeds: () => request<{ feeds: Feed[] }>('/api/feeds/unsubscribed'),
  discoverFeeds: (url: string, use_proxy = false) =>
    request<{ feeds: Array<{ title: string; feed_url: string; site_url: string; description: string }> }>(
      '/api/feeds/discover',
      { method: 'POST', body: JSON.stringify({ url, use_proxy }) },
    ),
  createFeed: (payload: {
    feed_url: string
    title?: string
    site_url?: string
    folder_id?: number | null
    auto_fulltext?: boolean
    use_proxy?: boolean
    default_view?: FeedDefaultView
    margin_notes_mode?: FeedMarginNotesMode
    refresh_interval_min?: number
  }) => request<Feed>('/api/feeds', { method: 'POST', body: JSON.stringify(payload) }),
  updateFeed: (
    id: number,
    payload: {
      title?: string
      folder_id?: number | null
      clear_folder?: boolean
      auto_fulltext?: boolean
      use_proxy?: boolean
      default_view?: FeedDefaultView
      margin_notes_mode?: FeedMarginNotesMode
      is_pinned?: boolean
      is_archived?: boolean
      refresh_interval_min?: number
      scraper_selector?: string
      user_agent?: string
      request_cookie?: string
      clear_cookie?: boolean
    },
  ) => request<Feed>(`/api/feeds/${id}`, { method: 'PATCH', body: JSON.stringify(payload) }),
  deleteFeed: (id: number, cleanup: FeedCleanupMode = 'unprotected') =>
    request<{ ok: boolean; cleanup?: FeedCleanupMode }>(`/api/feeds/${id}?cleanup=${encodeURIComponent(cleanup)}`, {
      method: 'DELETE',
    }),
  restoreFeed: (id: number) => request<Feed>(`/api/feeds/${id}/restore`, { method: 'POST' }),
  refreshFeed: (id: number) => request<{ inserted: number; feed: Feed }>(`/api/feeds/${id}/refresh`, { method: 'POST' }),
  refreshAllFeeds: () => request<{ queued: number; already_running?: boolean }>('/api/feeds/refresh-all', { method: 'POST' }),
  getRefreshStatus: () => request<RefreshStatus>('/api/feeds/refresh-status'),
  runRecovery: (payload: RecoveryRequest) =>
    request<{ already_running?: boolean; status: RecoveryStatus }>('/api/recovery/run', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  getRecoveryStatus: () => request<RecoveryStatus>('/api/recovery/status'),
  backfillFeedFulltext: (id: number, limit = 30) =>
    request<BackfillFulltextResult>(`/api/feeds/${id}/backfill-fulltext?limit=${limit}`, { method: 'POST' }),
  listFeedArchiveRules: (feedId: number) =>
    request<{ rules: FeedArchiveRule[] }>(`/api/feeds/${feedId}/archive-rules`),
  getFeedHealth: (params?: { window_days?: number; stale_days?: number; include_archived?: boolean }) => {
    const sp = new URLSearchParams()
    if (params?.window_days) sp.set('window_days', String(params.window_days))
    if (params?.stale_days) sp.set('stale_days', String(params.stale_days))
    if (params?.include_archived) sp.set('include_archived', 'true')
    const qs = sp.toString()
    return request<FeedHealthReport>(`/api/feeds/health${qs ? `?${qs}` : ''}`)
  },
  createFeedArchiveRule: (
    feedId: number,
    payload: {
      name?: string
      match_field: ArchiveRuleMatchField
      match_type: ArchiveRuleMatchType
      pattern: string
      max_content_chars?: number
      mark_read?: boolean
      enabled?: boolean
    },
  ) =>
    request<FeedArchiveRule>(`/api/feeds/${feedId}/archive-rules`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateFeedArchiveRule: (
    feedId: number,
    ruleId: number,
    payload: {
      name?: string
      match_field?: ArchiveRuleMatchField
      match_type?: ArchiveRuleMatchType
      pattern?: string
      max_content_chars?: number
      mark_read?: boolean
      enabled?: boolean
    },
  ) =>
    request<FeedArchiveRule>(`/api/feeds/${feedId}/archive-rules/${ruleId}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteFeedArchiveRule: (feedId: number, ruleId: number) =>
    request<{ ok: boolean }>(`/api/feeds/${feedId}/archive-rules/${ruleId}`, { method: 'DELETE' }),
  previewFeedArchiveRules: (
    feedId: number,
    rule?: {
      name?: string
      match_field: ArchiveRuleMatchField
      match_type: ArchiveRuleMatchType
      pattern: string
      max_content_chars?: number
      mark_read?: boolean
    },
  ) =>
    request<ArchiveRulePreviewResult>(`/api/feeds/${feedId}/archive-rules/preview`, {
      method: 'POST',
      body: JSON.stringify(rule ? { rule } : {}),
    }),
  applyFeedArchiveRules: (feedId: number) =>
    request<{ ok: boolean; archived_count: number }>(`/api/feeds/${feedId}/archive-rules/apply`, {
      method: 'POST',
    }),
  batchResubscribeFeeds: (
    items: Array<{
      feed_id?: number
      feed_url: string
      title?: string
      site_url?: string
      folder_name?: string
    }>,
  ) =>
    request<{ imported_feeds: number; restored_feeds: number; skipped_feeds: number; feed_ids: number[] }>(
      '/api/feeds/resubscribe-batch',
      { method: 'POST', body: JSON.stringify({ items }) },
    ),

  previewOPML: (file: File) => {
    const fd = new FormData()
    fd.append('file', file)
    return request<OPMLPreviewResult>('/api/opml/preview', {
      method: 'POST',
      body: fd,
    })
  },

  importSelectedOPML: (items: OPMLSelectedFeedInput[]) =>
    request<OPMLImportSelectedResult>('/api/opml/import-selected', {
      method: 'POST',
      body: JSON.stringify({ items }),
    }),

  importOPML: (file: File, deferUnsubscribed = true) => {
    const fd = new FormData()
    fd.append('file', file)
    return request<OPMLImportResult>(`/api/opml/import${deferUnsubscribed ? '?defer_unsubscribed=true' : ''}`, {
      method: 'POST',
      body: fd,
    })
  },

  listEntries: (params: {
    scope: string
    target_id?: number
    only_unread?: boolean
    include_archived?: boolean
    archived_only?: boolean
    sort_asc?: boolean
    omit_content?: boolean
    since?: string
    q?: string
    limit?: number
    offset?: number
  }) => {
    const sp = new URLSearchParams()
    sp.set('scope', params.scope)
    if (params.target_id) sp.set('target_id', String(params.target_id))
    if (params.only_unread) sp.set('only_unread', 'true')
    if (params.include_archived) sp.set('include_archived', 'true')
    if (params.archived_only) sp.set('archived_only', 'true')
    if (params.sort_asc) sp.set('sort_asc', 'true')
    if (params.omit_content) sp.set('omit_content', 'true')
    if (params.since) sp.set('since', params.since)
    if (params.q) sp.set('q', params.q)
    if (params.limit) sp.set('limit', String(params.limit))
    if (params.offset) sp.set('offset', String(params.offset))
    return request<{ entries: Entry[]; total: number }>(`/api/entries?${sp.toString()}`)
  },
  getEntry: (id: number | string) => request<Entry>(`/api/entries/${encodeURIComponent(String(id))}`),
  clipArticle: (payload: ClipArticlePayload) =>
    request<ClipArticleResult>('/api/clip', { method: 'POST', body: JSON.stringify(payload) }),
  listIngestRules: () => request<{ rules: IngestRule[] }>('/api/rules'),
  createIngestRule: (payload: IngestRuleInput) =>
    request<IngestRule>('/api/rules', { method: 'POST', body: JSON.stringify(payload) }),
  updateIngestRule: (id: number, payload: Partial<IngestRuleInput>) =>
    request<IngestRule>(`/api/rules/${id}`, { method: 'PATCH', body: JSON.stringify(payload) }),
  deleteIngestRule: (id: number) => request<{ ok: boolean }>(`/api/rules/${id}`, { method: 'DELETE' }),
  previewIngestRule: (payload: {
    scope_type: IngestRuleInput['scope_type']
    scope_id: number
    match_field: IngestRuleInput['match_field']
    match_type: IngestRuleInput['match_type']
    pattern: string
  }) => request<IngestRulePreviewResult>('/api/rules/preview', { method: 'POST', body: JSON.stringify(payload) }),
  testIngestRuleWebhook: (id: number) =>
    request<{ ok: boolean }>(`/api/rules/${id}/test-webhook`, { method: 'POST' }),
  getSiYuanConfig: () => request<SiYuanConfig>('/api/siyuan/config'),
  updateSiYuanConfig: (payload: SiYuanConfigInput) =>
    request<SiYuanConfig>('/api/siyuan/config', { method: 'PUT', body: JSON.stringify(payload) }),
  testSiYuan: (payload?: { base_url?: string; api_token?: string }) =>
    request<{ ok: boolean; notebooks: SiYuanNotebook[] }>('/api/siyuan/test', {
      method: 'POST',
      body: JSON.stringify(payload ?? {}),
    }),
  syncEntryToSiYuan: (entryId: number) =>
    request<SiYuanSyncResult>(`/api/siyuan/sync-entry/${entryId}`, { method: 'POST' }),
  syncProtectedToSiYuan: () =>
    request<SiYuanBatchSyncResult>('/api/siyuan/sync-protected', { method: 'POST' }),
  updateEntry: (id: number, payload: { is_read?: boolean; is_read_later?: boolean; is_archived?: boolean; opened?: boolean }) =>
    request<Entry>(`/api/entries/${id}`, { method: 'PATCH', body: JSON.stringify(payload) }),
  markRead: (payload: {
    entry_ids?: number[]
    scope?: string
    target_id?: number
    before?: string
    published_before?: string
    since?: string
    q?: string
  }) =>
    request<{
      ok: boolean
      marked_count?: number
      undoable?: boolean
      marked_entry_ids?: number[]
      server_time?: string
    }>('/api/entries/mark-read', { method: 'POST', body: JSON.stringify(payload) }),
  markUnread: (payload: { entry_ids: number[] }) =>
    request<{
      ok: boolean
      restored_count: number
      server_time?: string
    }>('/api/entries/mark-unread', { method: 'POST', body: JSON.stringify(payload) }),
  fetchFulltext: (id: number, force = false) =>
    request<Entry>(`/api/entries/${id}/fulltext${force ? '?force=true' : ''}`, { method: 'POST' }),
  archiveMedia: (id: number) =>
    request<{ archived_count: number; entry: Entry }>(`/api/entries/${id}/archive-media`, { method: 'POST' }),
  unarchiveMedia: (id: number) =>
    request<{ entry: Entry }>(`/api/entries/${id}/archive-media`, { method: 'DELETE' }),

  listUserAnnotations: (params?: { q?: string; limit?: number; offset?: number }) => {
    const sp = new URLSearchParams()
    if (params?.q) sp.set('q', params.q)
    if (params?.limit) sp.set('limit', String(params.limit))
    if (params?.offset) sp.set('offset', String(params.offset))
    const qs = sp.toString()
    return request<{ annotations: EntryAnnotationItem[]; total: number }>(`/api/annotations${qs ? `?${qs}` : ''}`)
  },
  exportEntryMarkdown: (
    id: number | string,
    opts?: { mode?: 'full' | 'highlights'; download?: boolean },
  ) => {
    const sp = new URLSearchParams()
    if (opts?.mode) sp.set('mode', opts.mode)
    if (opts?.download) sp.set('download', '1')
    const qs = sp.toString()
    return requestText(`/api/entries/${encodeURIComponent(String(id))}/markdown${qs ? `?${qs}` : ''}`)
  },
  exportAnnotationsMarkdown: (q?: string) => {
    const sp = new URLSearchParams()
    sp.set('format', 'markdown')
    if (q && q.trim()) sp.set('q', q.trim())
    return requestText(`/api/annotations/export?${sp.toString()}`)
  },
  listAnnotations: (entryId: number) =>
    request<{ annotations: EntryAnnotation[] }>(`/api/entries/${entryId}/annotations`),
  createAnnotation: (
    entryId: number,
    payload: {
      view_mode: 'feed' | 'fulltext'
      quote_text: string
      prefix_context?: string
      suffix_context?: string
      color?: AnnotationColor
      note?: string
    },
  ) =>
    request<EntryAnnotation>(`/api/entries/${entryId}/annotations`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateAnnotation: (id: number, payload: { color?: AnnotationColor; note?: string }) =>
    request<EntryAnnotation>(`/api/annotations/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteAnnotation: (id: number) => request<{ ok: boolean }>(`/api/annotations/${id}`, { method: 'DELETE' }),
  createAnnotationComment: (annotationId: number, content: string) =>
    request<EntryAnnotation>(`/api/annotations/${annotationId}/comments`, {
      method: 'POST',
      body: JSON.stringify({ content }),
    }),
  updateAnnotationComment: (annotationId: number, commentId: number, content: string) =>
    request<EntryAnnotation>(`/api/annotations/${annotationId}/comments/${commentId}`, {
      method: 'PATCH',
      body: JSON.stringify({ content }),
    }),
  deleteAnnotationComment: (annotationId: number, commentId: number) =>
    request<EntryAnnotation>(`/api/annotations/${annotationId}/comments/${commentId}`, {
      method: 'DELETE',
    }),
  listEntryLinks: (entryId: number) =>
    request<EntryLinksResult>(`/api/entries/${entryId}/links`),
  createEntryLink: (entryId: number, payload: { target_entry_id: number; note?: string }) =>
    request<EntryLink>(`/api/entries/${entryId}/links`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  deleteEntryLink: (entryId: number, linkId: number) =>
    request<{ ok: boolean }>(`/api/entries/${entryId}/links/${linkId}`, {
      method: 'DELETE',
    }),

  getVectorStatus: () => request<VectorStatus>('/api/vector/status'),
  triggerVectorReindex: (payload?: { limit?: number; force?: boolean }) =>
    request<{ started: boolean; already_running: boolean; job: VectorJobStatus }>('/api/vector/reindex', {
      method: 'POST',
      body: JSON.stringify(payload || {}),
    }),
  semanticSearchEntries: (q: string, limit = 25) => {
    const sp = new URLSearchParams()
    sp.set('q', q)
    sp.set('limit', String(limit))
    return request<{ model: string; total: number; entries: SimilarEntry[] }>(`/api/entries/semantic-search?${sp.toString()}`)
  },
  listSimilarEntries: (entryId: number, limit = 6) =>
    request<{ entry_id: number; model: string; entries: SimilarEntry[] }>(`/api/entries/${entryId}/similar?limit=${limit}`),
  testAdminEmbedding: (payload: { base_url?: string; model?: string; api_key?: string; clear_api_key?: boolean; dimensions?: number }) =>
    request<EmbeddingTestResult>('/api/admin/embedding/test', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  listTags: () => request<{ tags: Tag[] }>('/api/tags'),
  createTag: (name: string, color = '#0ea5e9') =>
    request<Tag>('/api/tags', { method: 'POST', body: JSON.stringify({ name, color }) }),
  updateTag: (id: number, payload: { name?: string; color?: string }) =>
    request<Tag>(`/api/tags/${id}`, { method: 'PATCH', body: JSON.stringify(payload) }),
  deleteTag: (id: number) => request<{ ok: boolean }>(`/api/tags/${id}`, { method: 'DELETE' }),
  attachTag: (entryId: number, tagId: number) =>
    request<Entry>(`/api/entries/${entryId}/tags`, { method: 'POST', body: JSON.stringify({ tag_id: tagId }) }),
  batchAttachTag: (entry_ids: number[], tag_id: number) =>
    request<{ ok: boolean; count: number }>('/api/entries/batch-tags', {
      method: 'POST',
      body: JSON.stringify({ entry_ids, tag_id }),
    }),
  detachTag: (entryId: number, tagId: number) =>
    request<Entry>(`/api/entries/${entryId}/tags/${tagId}`, { method: 'DELETE' }),

  getSettings: () => request<{ settings: SettingsMap }>('/api/settings'),
  updateSettings: (settings: SettingsMap) =>
    request<{ settings: SettingsMap }>('/api/settings', { method: 'PUT', body: JSON.stringify({ settings }) }),

  getMyStats: () => request<{ stats: StorageStats; retention_policy?: RetentionPolicy }>('/api/me/stats'),
  runMyPrune: () =>
    request<{ pruned_entries: number; removed_assets: number; retention_policy?: RetentionPolicy }>('/api/me/prune', {
      method: 'POST',
    }),

  getWebDAVConfig: () => request<{ config: WebDAVConfig }>('/api/webdav/config'),
  updateWebDAVConfig: (payload: {
    enabled?: boolean
    url?: string
    username?: string
    password?: string
    clear_password?: boolean
    path?: string
    mode?: WebDAVMode
    asset_scope?: WebDAVAssetScope
    keep_count?: number
  }) => request<{ config: WebDAVConfig }>('/api/webdav/config', { method: 'PUT', body: JSON.stringify(payload) }),
  testWebDAV: (payload?: {
    url?: string
    username?: string
    password?: string
    clear_password?: boolean
    path?: string
  }) => request<{ ok: boolean }>('/api/webdav/test', { method: 'POST', body: JSON.stringify(payload ?? {}) }),
  runWebDAVBackup: (mode?: WebDAVMode, assetScope?: WebDAVAssetScope) =>
    request<{ filename: string; mode: WebDAVMode; size_bytes: number; uploaded_at: string; rotated: number }>(
      '/api/webdav/backup',
      {
        method: 'POST',
        body: JSON.stringify({
          ...(mode ? { mode } : {}),
          ...(assetScope ? { asset_scope: assetScope } : {}),
        }),
      },
    ),
  listWebDAVBackups: () => request<{ files: WebDAVBackupFile[] }>('/api/webdav/backups'),
  restoreWebDAVBackup: (filename: string) =>
    request<WebDAVRestoreSummary>('/api/webdav/restore', { method: 'POST', body: JSON.stringify({ filename }) }),

  syncBootstrap: () => request<SyncBootstrapResponse>('/api/sync/bootstrap'),
  syncChanges: (sinceSeq: number, limit = 100, includeContent = false) =>
    request<SyncChangesResponse>(
      `/api/sync/changes?since_seq=${encodeURIComponent(String(sinceSeq))}&limit=${encodeURIComponent(String(limit))}&include_content=${includeContent ? 'true' : 'false'}`,
    ),
  locate: (params: {
    type?: 'entry' | 'feed'
    code?: string
    entry_id?: number | string
    feed_id?: number | string
    u?: string
    f?: string
  }) => {
    const sp = new URLSearchParams()
    if (params.code) {
      sp.set('code', params.code)
    } else if (params.type) {
      sp.set('type', params.type)
    }
    if (params.entry_id !== undefined && params.entry_id !== '' && params.entry_id !== 0) {
      sp.set('entry_id', String(params.entry_id))
    }
    if (params.feed_id !== undefined && params.feed_id !== '' && params.feed_id !== 0) {
      sp.set('feed_id', String(params.feed_id))
    }
    if (params.u) sp.set('u', params.u)
    if (params.f) sp.set('f', params.f)
    return request<LocateResult>(`/api/locate?${sp.toString()}`)
  },
  createShareLink: (payload: {
    type: 'entry' | 'feed'
    entry_id?: number
    feed_id?: number
    pos?: number
    quote?: string
  }) =>
    request<ShareLinkResult>('/api/share-links', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  listBackups: () =>
    request<{ backups: BackupRecord[]; stats: StorageStats; retention_policy?: RetentionPolicy }>('/api/backups'),
  createBackup: () => request<BackupRecord>('/api/backups', { method: 'POST' }),
  deleteBackup: (filename: string) =>
    request<{ ok: boolean }>(`/api/backups/${encodeURIComponent(filename)}`, { method: 'DELETE' }),
  runMaintenancePrune: () =>
    request<{ pruned_entries: number; removed_assets: number }>('/api/maintenance/prune', { method: 'POST' }),

  listUsers: () => request<{ users: AdminUser[] }>('/api/admin/users'),
  createUser: (username: string, password: string, role: 'admin' | 'user' = 'user') =>
    request<{ user: User }>('/api/admin/users', {
      method: 'POST',
      body: JSON.stringify({ username, password, role }),
    }),
  updateUser: (id: number, payload: { disabled?: boolean; role?: 'admin' | 'user'; new_password?: string }) =>
    request<{ user: User }>(`/api/admin/users/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteUser: (id: number) => request<{ ok: boolean }>(`/api/admin/users/${id}`, { method: 'DELETE' }),
  testAdminProxy: (payload?: { proxy_url?: string; test_url?: string }) =>
    request<ProxyTestResult>('/api/admin/proxy/test', {
      method: 'POST',
      body: JSON.stringify(payload ?? {}),
    }),
  getAdminClashStatus: () => request<ClashStatus>('/api/admin/clash/status'),
  updateAdminClashConfig: (payload: {
    enabled?: boolean
    subscription_url?: string
    update_interval_hours?: number
    selected_node?: string
    mode?: ClashMode
    route_all?: boolean
    direct_rules?: string
    proxy_rules?: string
  }) =>
    request<ClashStatus>('/api/admin/clash/config', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  refreshAdminClash: () =>
    request<ClashStatus>('/api/admin/clash/refresh', {
      method: 'POST',
    }),
  selectAdminClashNode: (node: string) =>
    request<ClashStatus>('/api/admin/clash/select', {
      method: 'POST',
      body: JSON.stringify({ node }),
    }),
  testAdminClashDelays: () =>
    request<ClashStatus>('/api/admin/clash/test', {
      method: 'POST',
    }),
  installAdminClashBinary: () =>
    request<ClashStatus>('/api/admin/clash/install-binary', {
      method: 'POST',
    }),
  getAdminLogs: (lines = 200) =>
    request<AdminLogsResponse>(`/api/admin/diagnostics/logs?lines=${encodeURIComponent(String(lines))}`),
  setAdminLogLevel: (level: ServerLogLevel, ttl_minutes?: number) =>
    request<{ level: ServerLogLevel; revert_in_minutes: number }>('/api/admin/diagnostics/log-level', {
      method: 'PUT',
      body: JSON.stringify({ level, ...(ttl_minutes !== undefined ? { ttl_minutes } : {}) }),
    }),
}
