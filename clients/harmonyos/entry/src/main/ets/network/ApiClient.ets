import { http } from '@kit.NetworkKit';
import {
  ArchiveEntryMediaResponse,
  AuthStatusResponse,
  BackfillFulltextResponse,
  BootstrapResponse,
  ClipArticlePayload,
  ClipArticleResponse,
  CreateAnnotationPayload,
  CreateFolderPayload,
  CreateShareLinkPayload,
  CreateTagPayload,
  Entry,
  EntryAnnotation,
  EntryAnnotationsResponse,
  ErrorResponse,
  Feed,
  Folder,
  LocateQueryParams,
  LocateResult,
  LoginResponse,
  MarkReadRequest,
  MarkReadResponse,
  MarkUnreadResponse,
  MediaSignResponse,
  OkResponse,
  RecoveryRequest,
  RecoveryRunResponse,
  RecoveryStatus,
  RefreshStatus,
  SettingsResponse,
  ShareLinkResponse,
  SyncChangesResponse,
  SyncMutationsRequest,
  SyncMutationsResponse,
  Tag,
  TokenListResponse,
  UpdateAnnotationPayload,
  UpdateFeedPayload
} from '../model/Types';
import { normalizeServerUrl } from './ServerProbe';
import { appLogger } from '../utils/AppLogger';

interface LoginPayload {
  username: string;
  password: string;
  client_type: string;
  client_name: string;
}

interface AddFeedPayload {
  feed_url: string;
}

interface MarkUnreadPayload {
  entry_ids: number[];
}

interface MediaSignRequestPayload {
  paths: string[];
}

interface RefreshAllResponse {
  queued: number;
}

interface UpdateSettingsPayload {
  settings: Record<string, string>;
}

interface CommentContentPayload {
  content: string;
}

interface TagIdPayload {
  tag_id: number;
}

export class HttpStatusError extends Error {
  status: number;

  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

export interface HttpTransportResponse {
  responseCode: number;
  result: string;
  header: Record<string, string>;
}

export interface HttpTransport {
  request(url: string, options: http.HttpRequestOptions): Promise<HttpTransportResponse>;
}

class DefaultHttpTransport implements HttpTransport {
  async request(url: string, options: http.HttpRequestOptions): Promise<HttpTransportResponse> {
    const req = http.createHttp();
    try {
      const resp = await req.request(url, options);
      return {
        responseCode: resp.responseCode,
        result: typeof resp.result === 'string' ? resp.result : '',
        header: (resp.header as Record<string, string>) ?? {}
      };
    } finally {
      req.destroy();
    }
  }
}

export class ApiClient {
  private baseUrl: string = '';
  private token: string = '';
  private onUnauthorized: (() => void) | null = null;
  private transport: HttpTransport;

  constructor(transport?: HttpTransport) {
    this.transport = transport ?? new DefaultHttpTransport();
  }

  setConnection(baseUrl: string, token: string): void {
    this.baseUrl = normalizeServerUrl(baseUrl);
    this.token = token.trim();
  }

  getBaseUrl(): string {
    return this.baseUrl;
  }

  getToken(): string {
    return this.token;
  }

  setUnauthorizedHandler(cb: (() => void) | null): void {
    this.onUnauthorized = cb;
  }

  private async requestRaw(
    method: http.RequestMethod,
    path: string,
    payloadJson?: string,
    isPublicAuth: boolean = false
  ): Promise<string> {
    if (!this.baseUrl) {
      throw new Error('尚未连接 FeedWeir 服务器');
    }
    const pathOnly = path.split('?')[0];
    const startedAt = Date.now();
    try {
      const headers: Record<string, string> = {};
      if (this.token.length > 0) {
        headers['Authorization'] = `Bearer ${this.token}`;
      }
      if (payloadJson !== undefined) {
        headers['Content-Type'] = 'application/json';
      }
      const resp = await this.transport.request(`${this.baseUrl}${path}`, {
        method,
        header: headers,
        extraData: payloadJson,
        expectDataType: http.HttpDataType.STRING,
        connectTimeout: 15000,
        readTimeout: 45000
      });
      const rawBody = resp.result;
      const respHeaders = resp.header;
      const reqId = respHeaders['x-request-id'] ?? respHeaders['X-Request-Id'] ?? '';
      if (resp.responseCode < 200 || resp.responseCode >= 300) {
        if (resp.responseCode === 401 && !isPublicAuth && this.onUnauthorized) {
          this.onUnauthorized();
        }
        let msg = `请求失败 (HTTP ${resp.responseCode})`;
        try {
          const parsedErr = JSON.parse(rawBody) as ErrorResponse;
          if (parsedErr.error) {
            msg = parsedErr.error;
          }
        } catch {
          // ignore invalid JSON error payload
        }
        const durMs = Date.now() - startedAt;
        const reqPart = reqId ? ` req_id=${reqId}` : '';
        if (resp.responseCode >= 500) {
          appLogger.error('ApiClient', `${method} ${pathOnly} status=${resp.responseCode} (${durMs}ms)${reqPart}: ${msg}`);
        } else {
          appLogger.warn('ApiClient', `${method} ${pathOnly} status=${resp.responseCode} (${durMs}ms)${reqPart}: ${msg}`);
        }
        throw new HttpStatusError(resp.responseCode, msg);
      }
      return rawBody;
    } catch (err) {
      if (!(err instanceof HttpStatusError)) {
        const durMs = Date.now() - startedAt;
        appLogger.warn('ApiClient', `${method} ${pathOnly} network error (${durMs}ms): ${String(err)}`);
      }
      throw err as Error;
    }
  }

  private async request<T>(
    method: http.RequestMethod,
    path: string,
    payloadJson?: string,
    isPublicAuth: boolean = false
  ): Promise<T> {
    const rawBody = await this.requestRaw(method, path, payloadJson, isPublicAuth);
    if (!rawBody) {
      return JSON.parse('{}') as T;
    }
    return JSON.parse(rawBody) as T;
  }

  private async requestText(
    method: http.RequestMethod,
    path: string,
    isPublicAuth: boolean = false
  ): Promise<string> {
    return this.requestRaw(method, path, undefined, isPublicAuth);
  }

  async authStatus(): Promise<AuthStatusResponse> {
    return this.request<AuthStatusResponse>(http.RequestMethod.GET, '/api/auth/status', undefined, true);
  }

  async login(username: string, password: string, clientName: string): Promise<LoginResponse> {
    const body: LoginPayload = {
      username,
      password,
      client_type: 'harmonyos',
      client_name: clientName
    };
    return this.request<LoginResponse>(http.RequestMethod.POST, '/api/auth/login', JSON.stringify(body), true);
  }

  async logout(): Promise<OkResponse> {
    return this.request<OkResponse>(http.RequestMethod.POST, '/api/auth/logout', '{}', true);
  }

  async listTokens(): Promise<TokenListResponse> {
    return this.request<TokenListResponse>(http.RequestMethod.GET, '/api/auth/tokens');
  }

  async revokeToken(id: number): Promise<OkResponse> {
    return this.request<OkResponse>(http.RequestMethod.DELETE, `/api/auth/tokens/${id}`);
  }

  async bootstrap(): Promise<BootstrapResponse> {
    return this.request<BootstrapResponse>(http.RequestMethod.GET, '/api/sync/bootstrap');
  }

  async syncChanges(
    sinceSeq: number,
    limit: number = 200,
    includeContent: boolean = false
  ): Promise<SyncChangesResponse> {
    const inc = includeContent ? 'true' : 'false';
    return this.request<SyncChangesResponse>(
      http.RequestMethod.GET,
      `/api/sync/changes?since_seq=${sinceSeq}&limit=${limit}&include_content=${inc}`
    );
  }

  async syncMutations(reqBody: SyncMutationsRequest): Promise<SyncMutationsResponse> {
    return this.request<SyncMutationsResponse>(
      http.RequestMethod.POST,
      '/api/sync/mutations',
      JSON.stringify(reqBody)
    );
  }

  async getEntry(id: number): Promise<Entry> {
    return this.request<Entry>(http.RequestMethod.GET, `/api/entries/${id}`);
  }

  async locate(params: LocateQueryParams): Promise<LocateResult> {
    const parts: string[] = [];
    if (params.code) {
      parts.push(`code=${encodeURIComponent(params.code)}`);
    } else if (params.type) {
      parts.push(`type=${encodeURIComponent(params.type)}`);
    }
    if (params.entry_public_id) {
      parts.push(`entry_id=${encodeURIComponent(params.entry_public_id)}`);
    } else if (params.entry_id !== undefined && params.entry_id > 0) {
      parts.push(`entry_id=${params.entry_id}`);
    }
    if (params.feed_public_id) {
      parts.push(`feed_id=${encodeURIComponent(params.feed_public_id)}`);
    } else if (params.feed_id !== undefined && params.feed_id > 0) {
      parts.push(`feed_id=${params.feed_id}`);
    }
    if (params.u) {
      parts.push(`u=${encodeURIComponent(params.u)}`);
    }
    if (params.f) {
      parts.push(`f=${encodeURIComponent(params.f)}`);
    }
    return this.request<LocateResult>(http.RequestMethod.GET, `/api/locate?${parts.join('&')}`);
  }

  async createShareLink(payload: CreateShareLinkPayload): Promise<ShareLinkResponse> {
    return this.request<ShareLinkResponse>(
      http.RequestMethod.POST,
      '/api/share-links',
      JSON.stringify(payload)
    );
  }

  async clipArticle(url: string, title?: string): Promise<ClipArticleResponse> {
    const payload: ClipArticlePayload = title ? { url, title } : { url };
    return this.request<ClipArticleResponse>(http.RequestMethod.POST, '/api/clip', JSON.stringify(payload));
  }

  async fetchFulltext(id: number, force: boolean = false): Promise<Entry> {
    const suffix = force ? '?force=true' : '';
    return this.request<Entry>(http.RequestMethod.POST, `/api/entries/${id}/fulltext${suffix}`, '{}');
  }

  async markRead(payload: MarkReadRequest): Promise<MarkReadResponse> {
    return this.request<MarkReadResponse>(
      http.RequestMethod.POST,
      '/api/entries/mark-read',
      JSON.stringify(payload)
    );
  }

  async markAllRead(scope: string, targetId: number): Promise<OkResponse> {
    const res = await this.markRead({ scope, target_id: targetId });
    return { ok: res.ok };
  }

  async markUnread(entryIds: number[]): Promise<MarkUnreadResponse> {
    const body: MarkUnreadPayload = { entry_ids: entryIds };
    return this.request<MarkUnreadResponse>(
      http.RequestMethod.POST,
      '/api/entries/mark-unread',
      JSON.stringify(body)
    );
  }

  async exportEntryMarkdown(entryId: number, mode: 'full' | 'highlights' = 'full'): Promise<string> {
    return this.requestText(
      http.RequestMethod.GET,
      `/api/entries/${entryId}/markdown?mode=${mode}`
    );
  }

  async createFolder(name: string, sortOrder: number = 0): Promise<Folder> {
    const body: CreateFolderPayload = { name: name.trim(), sort_order: sortOrder };
    return this.request<Folder>(http.RequestMethod.POST, '/api/folders', JSON.stringify(body));
  }

  async deleteFolder(folderId: number): Promise<OkResponse> {
    return this.request<OkResponse>(http.RequestMethod.DELETE, `/api/folders/${folderId}`);
  }

  async createTag(name: string, color: string = '#0ea5e9'): Promise<Tag> {
    const body: CreateTagPayload = { name: name.trim(), color };
    return this.request<Tag>(http.RequestMethod.POST, '/api/tags', JSON.stringify(body));
  }

  async deleteTag(tagId: number): Promise<OkResponse> {
    return this.request<OkResponse>(http.RequestMethod.DELETE, `/api/tags/${tagId}`);
  }

  async createFeed(feedUrl: string): Promise<Feed> {
    const body: AddFeedPayload = { feed_url: feedUrl };
    return this.request<Feed>(http.RequestMethod.POST, '/api/feeds', JSON.stringify(body));
  }

  async refreshAllFeeds(): Promise<RefreshAllResponse> {
    return this.request<RefreshAllResponse>(http.RequestMethod.POST, '/api/feeds/refresh-all', '{}');
  }

  async getRefreshStatus(): Promise<RefreshStatus> {
    return this.request<RefreshStatus>(http.RequestMethod.GET, '/api/feeds/refresh-status');
  }

  async runRecovery(payload: RecoveryRequest): Promise<RecoveryRunResponse> {
    return this.request<RecoveryRunResponse>(
      http.RequestMethod.POST,
      '/api/recovery/run',
      JSON.stringify(payload)
    );
  }

  async getRecoveryStatus(): Promise<RecoveryStatus> {
    return this.request<RecoveryStatus>(http.RequestMethod.GET, '/api/recovery/status');
  }

  async refreshFeed(feedId: number): Promise<OkResponse> {
    return this.request<OkResponse>(http.RequestMethod.POST, `/api/feeds/${feedId}/refresh`, '{}');
  }

  async updateFeed(feedId: number, patch: UpdateFeedPayload): Promise<Feed> {
    return this.request<Feed>(http.RequestMethod.PATCH, `/api/feeds/${feedId}`, JSON.stringify(patch));
  }

  async deleteFeed(feedId: number, cleanup: string = 'unprotected'): Promise<OkResponse> {
    return this.request<OkResponse>(
      http.RequestMethod.DELETE,
      `/api/feeds/${feedId}?cleanup=${encodeURIComponent(cleanup)}`
    );
  }

  async backfillFeedFulltext(feedId: number, limit: number = 30): Promise<BackfillFulltextResponse> {
    return this.request<BackfillFulltextResponse>(
      http.RequestMethod.POST,
      `/api/feeds/${feedId}/backfill-fulltext?limit=${limit}`,
      '{}'
    );
  }

  async archiveEntryMedia(entryId: number): Promise<ArchiveEntryMediaResponse> {
    return this.request<ArchiveEntryMediaResponse>(
      http.RequestMethod.POST,
      `/api/entries/${entryId}/archive-media`,
      '{}'
    );
  }

  async unarchiveEntryMedia(entryId: number): Promise<ArchiveEntryMediaResponse> {
    return this.request<ArchiveEntryMediaResponse>(
      http.RequestMethod.DELETE,
      `/api/entries/${entryId}/archive-media`
    );
  }

  async attachEntryTag(entryId: number, tagId: number): Promise<Entry> {
    const body: TagIdPayload = { tag_id: tagId };
    return this.request<Entry>(
      http.RequestMethod.POST,
      `/api/entries/${entryId}/tags`,
      JSON.stringify(body)
    );
  }

  async detachEntryTag(entryId: number, tagId: number): Promise<Entry> {
    return this.request<Entry>(
      http.RequestMethod.DELETE,
      `/api/entries/${entryId}/tags/${tagId}`
    );
  }

  async getSettings(): Promise<Record<string, string>> {
    const res = await this.request<SettingsResponse>(http.RequestMethod.GET, '/api/settings');
    return res.settings ?? {};
  }

  async updateSettings(settings: Record<string, string>): Promise<Record<string, string>> {
    const body: UpdateSettingsPayload = { settings };
    const res = await this.request<SettingsResponse>(
      http.RequestMethod.PUT,
      '/api/settings',
      JSON.stringify(body)
    );
    return res.settings ?? {};
  }

  async listEntryAnnotations(entryId: number): Promise<EntryAnnotation[]> {
    const res = await this.request<EntryAnnotationsResponse>(
      http.RequestMethod.GET,
      `/api/entries/${entryId}/annotations`
    );
    return res.annotations ?? [];
  }

  async createEntryAnnotation(entryId: number, payload: CreateAnnotationPayload): Promise<EntryAnnotation> {
    return this.request<EntryAnnotation>(
      http.RequestMethod.POST,
      `/api/entries/${entryId}/annotations`,
      JSON.stringify(payload)
    );
  }

  async updateAnnotation(annotationId: number, payload: UpdateAnnotationPayload): Promise<EntryAnnotation> {
    return this.request<EntryAnnotation>(
      http.RequestMethod.PATCH,
      `/api/annotations/${annotationId}`,
      JSON.stringify(payload)
    );
  }

  async deleteAnnotation(annotationId: number): Promise<OkResponse> {
    return this.request<OkResponse>(http.RequestMethod.DELETE, `/api/annotations/${annotationId}`);
  }

  async createAnnotationComment(annotationId: number, content: string): Promise<EntryAnnotation> {
    const body: CommentContentPayload = { content };
    return this.request<EntryAnnotation>(
      http.RequestMethod.POST,
      `/api/annotations/${annotationId}/comments`,
      JSON.stringify(body)
    );
  }

  async updateAnnotationComment(
    annotationId: number,
    commentId: number,
    content: string
  ): Promise<EntryAnnotation> {
    const body: CommentContentPayload = { content };
    return this.request<EntryAnnotation>(
      http.RequestMethod.PATCH,
      `/api/annotations/${annotationId}/comments/${commentId}`,
      JSON.stringify(body)
    );
  }

  async deleteAnnotationComment(annotationId: number, commentId: number): Promise<EntryAnnotation> {
    return this.request<EntryAnnotation>(
      http.RequestMethod.DELETE,
      `/api/annotations/${annotationId}/comments/${commentId}`
    );
  }

  async signMediaPath(relPath: string): Promise<string> {
    const body: MediaSignRequestPayload = { paths: [relPath] };
    const res = await this.request<MediaSignResponse>(
      http.RequestMethod.POST,
      '/api/media/sign',
      JSON.stringify(body)
    );
    const signed = res.items && res.items.length > 0 ? res.items[0].signed_url : '';
    if (!signed) {
      return '';
    }
    if (signed.startsWith('http://') || signed.startsWith('https://')) {
      return signed;
    }
    return `${this.baseUrl}${signed.startsWith('/') ? '' : '/'}${signed}`;
  }
}
