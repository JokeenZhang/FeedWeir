export type ScopeType = 'all' | 'unread' | 'readlater' | 'folder' | 'feed' | 'tag';

export type ReadingListSource = 'main' | 'readlater' | 'scope';

export type SyncMutationOp = 'set_read' | 'set_read_later' | 'mark_scope_read';

export type ReaderTheme = 'auto' | 'light' | 'sepia' | 'dark';

export type ReadMode = 'feed' | 'fulltext' | 'embed';

export type FeedDefaultView = 'global' | 'feed' | 'fulltext' | 'embed';

export type FeedMarginNotesMode = 'global' | 'on' | 'off';

export type AnnotationColor = 'yellow' | 'green' | 'blue' | 'pink';

export type BreakpointType = 'sm' | 'md' | 'lg';

export interface ServerProfile {
  id: string;
  name: string;
  localUrl: string;
  remoteUrl: string;
  activeUrl: string;
  username: string;
  role: string;
  token: string;
}

export interface VaultPayload {
  activeProfileId: string;
  profiles: ServerProfile[];
}

export interface ProbeResult {
  url: string;
  latencyMs: number;
  source: string;
}

export interface HealthResponse {
  app?: string;
  status?: string;
}

export interface UserInfo {
  id: number;
  username: string;
  role: string;
}

export interface LoginResponse {
  user: UserInfo;
  token?: string;
  expires_at?: string;
}

export interface AuthStatusResponse {
  has_user: boolean;
  authenticated: boolean;
  user: UserInfo | null;
  auth_method?: string;
}

export interface TokenSession {
  id: number;
  client_type: string;
  client_name: string;
  created_at: string;
  last_used_at?: string;
  expires_at: string;
  is_current: boolean;
}

export interface TokenListResponse {
  tokens: TokenSession[];
}

export interface MediaSignItem {
  path?: string;
  signed_url: string;
}

export interface MediaSignResponse {
  items: MediaSignItem[];
}

export interface Folder {
  id: number;
  name: string;
  sort_order: number;
}

export interface Feed {
  id: number;
  public_id?: string;
  folder_id: number | null;
  title: string;
  feed_url: string;
  site_url: string;
  description: string;
  icon_url?: string;
  default_view: string;
  margin_notes_mode?: FeedMarginNotesMode;
  auto_fulltext: boolean;
  use_proxy?: boolean;
  refresh_interval_min?: number;
  unread_count: number;
  is_pinned: boolean;
  last_error: string;
}

export interface Tag {
  id: number;
  name: string;
  color: string;
}

export interface Entry {
  id: number;
  public_id?: string;
  feed_id: number;
  feed_title: string;
  feed_icon_url?: string;
  title: string;
  url: string;
  author: string;
  summary: string;
  content_html: string;
  fulltext_html: string;
  has_fulltext: boolean;
  thumbnail_url?: string;
  enclosure_url: string;
  enclosure_type: string;
  is_read: boolean;
  is_read_later: boolean;
  is_media_archived?: boolean;
  is_media_pinned?: boolean;
  published_at: string;
  created_at: string;
  updated_at: string;
  sync_seq: number;
  tags: Tag[];
}

export interface AnnotationComment {
  id: number;
  user_id: number;
  annotation_id: number;
  content: string;
  created_at: string;
  updated_at: string;
}

export interface EntryAnnotation {
  id: number;
  user_id: number;
  entry_id: number;
  view_mode: 'feed' | 'fulltext';
  quote_text: string;
  prefix_context: string;
  suffix_context: string;
  color: AnnotationColor;
  note: string;
  comments?: AnnotationComment[];
  sync_seq?: number;
  created_at: string;
  updated_at: string;
}

export interface RefreshStatus {
  running: boolean;
  total: number;
  completed: number;
  succeeded: number;
  failed: number;
  new_entries: number;
  started_at?: string;
  finished_at?: string;
}

export interface BackfillFulltextResponse {
  queued: number;
  already_running?: boolean;
}

export interface RecoveryRequest {
  window: string;
  feed_scope: string;
  refresh_feeds: boolean;
  ignore_cache: boolean;
  backfill_media: boolean;
  backfill_fulltext: boolean;
}

export interface RecoveryFailedFeed {
  feed_id: number;
  title: string;
  error: string;
}

export interface RecoveryStatus {
  running: boolean;
  phase: string;
  window?: string;
  feed_scope?: string;
  ignore_cache?: boolean;
  feeds_total: number;
  feeds_completed: number;
  feeds_succeeded: number;
  feeds_failed: number;
  new_entries: number;
  fulltext_total: number;
  fulltext_completed: number;
  fulltext_succeeded: number;
  fulltext_failed: number;
  media_entries_total: number;
  media_entries_completed: number;
  media_entries_recovered: number;
  media_images_downloaded: number;
  media_images_failed: number;
  failed_feeds?: RecoveryFailedFeed[];
  started_at?: string;
  finished_at?: string;
  last_error?: string;
}

export interface RecoveryRunResponse {
  already_running?: boolean;
  status: RecoveryStatus;
}

export interface ArchiveEntryMediaResponse {
  archived_count?: number;
  entry: Entry;
}

export interface SettingsResponse {
  settings: Record<string, string>;
}

export interface EntryAnnotationsResponse {
  annotations: EntryAnnotation[];
}

export interface WorkspaceStateSnapshot {
  scope: string;
  target_id: number;
  entry_id: number;
  updated_at: number;
  scroll_ratio?: number;
  read_mode?: string;
  device_id?: string;
  device_label?: string;
  entry_title?: string;
}

export type LocateStatus = 'matched_entry' | 'matched_feed' | 'matched_feed_only' | 'not_found';

export interface LocateQueryParams {
  type?: 'entry' | 'feed';
  code?: string;
  entry_id?: number;
  entry_public_id?: string;
  feed_id?: number;
  feed_public_id?: string;
  u?: string;
  f?: string;
}

export interface LocateResult {
  status: LocateStatus;
  match_by?: string;
  entry?: Entry;
  feed?: Feed;
  article_url?: string;
  feed_url?: string;
  title?: string;
  pos?: number;
  quote?: string;
}

export interface CreateShareLinkPayload {
  type: 'entry' | 'feed';
  entry_id?: number;
  feed_id?: number;
  pos?: number;
  quote?: string;
}

export interface ShareLinkResponse {
  code: string;
  type: 'entry' | 'feed';
  http_path: string;
  deep_link: string;
}

export interface ParsedLocator {
  type: 'entry' | 'feed';
  code?: string;
  entryId: number;
  entryPublicId?: string;
  feedId: number;
  feedPublicId?: string;
  articleUrl: string;
  feedUrl: string;
  title: string;
  pos: number;
  quote: string;
}

export interface HandoffPrompt {
  entryId: number;
  entryTitle: string;
  deviceLabel: string;
  scrollRatio: number;
  readMode: string;
  updatedAt: number;
}

export interface ClipArticlePayload {
  url: string;
  title?: string;
}

export interface ClipArticleResponse {
  entry: Entry;
  duplicate: boolean;
}

export interface UpdateFeedPayload {
  title?: string;
  is_pinned?: boolean;
  default_view?: FeedDefaultView;
  margin_notes_mode?: FeedMarginNotesMode;
  auto_fulltext?: boolean;
}

export interface CreateAnnotationPayload {
  view_mode: 'feed' | 'fulltext';
  quote_text: string;
  prefix_context: string;
  suffix_context: string;
  color: AnnotationColor;
  note: string;
}

export interface UpdateAnnotationPayload {
  color?: AnnotationColor;
  note?: string;
}

export interface UndoAction {
  entryId: number;
  op: 'read' | 'readlater';
  prevRead: boolean;
  prevReadLater: boolean;
  message: string;
}

export interface SyncCapabilities {
  mark_read_published_before: boolean;
  mark_unread: boolean;
  markdown_export: boolean;
  cross_feed_dedup: boolean;
}

export function createEmptySyncCapabilities(): SyncCapabilities {
  return {
    mark_read_published_before: false,
    mark_unread: false,
    markdown_export: false,
    cross_feed_dedup: false
  };
}

export function resolveSyncCapabilities(raw?: SyncCapabilities | null): SyncCapabilities {
  if (!raw) {
    return createEmptySyncCapabilities();
  }
  return {
    mark_read_published_before: raw.mark_read_published_before === true,
    mark_unread: raw.mark_unread === true,
    markdown_export: raw.markdown_export === true,
    cross_feed_dedup: raw.cross_feed_dedup === true
  };
}

export interface MarkReadRequest {
  scope?: string;
  target_id?: number;
  entry_ids?: number[];
  published_before?: string;
  before?: string;
  since?: string;
  q?: string;
}

export interface MarkReadResponse {
  ok: boolean;
  marked_count?: number;
  undoable?: boolean;
  marked_entry_ids?: number[];
  server_time?: string;
}

export interface MarkUnreadResponse {
  ok: boolean;
  restored_count?: number;
  server_time?: string;
}

export interface CreateFolderPayload {
  name: string;
  sort_order?: number;
}

export interface CreateTagPayload {
  name: string;
  color: string;
}

export interface BootstrapResponse {
  server_version?: string;
  user?: UserInfo;
  sync_seq: number;
  total_unread: number;
  read_later_count: number;
  annotations_count?: number;
  folders: Folder[];
  feeds: Feed[];
  tags: Tag[];
  settings?: Record<string, string>;
  capabilities?: SyncCapabilities;
}

export interface SyncChangesResponse {
  entries: Entry[];
  deleted_entry_ids: number[];
  annotations?: EntryAnnotation[];
  deleted_annotation_ids?: number[];
  has_more: boolean;
  next_seq: number;
  latest_seq: number;
  reset_required: boolean;
  total_unread?: number;
  read_later_count?: number;
  annotations_count?: number;
  folders?: Folder[];
  feeds?: Feed[];
  tags?: Tag[];
  settings?: Record<string, string>;
}

export interface SyncMutationItem {
  client_mutation_id: string;
  op: SyncMutationOp;
  entry_id?: number;
  value?: boolean;
  scope?: string;
  target_id?: number;
  client_ts?: string;
}

export interface PendingMutationRow {
  id: number;
  clientMutationId: string;
  op: SyncMutationOp;
  entryId: number;
  value: boolean;
  clientTs: string;
}

export interface SyncMutationsRequest {
  mutations: SyncMutationItem[];
}

export interface SyncMutationResult {
  client_mutation_id: string;
  ok: boolean;
  error?: string;
  sync_seq?: number;
  conflict_skipped?: boolean;
}

export interface SyncMutationsResponse {
  results: SyncMutationResult[];
  sync_seq: number;
}

export interface OkResponse {
  ok: boolean;
}

export interface ErrorResponse {
  error?: string;
}

export interface ScopeFilter {
  scope: ScopeType;
  targetId: number;
  label: string;
}

export interface PodcastTrack {
  entryId: number;
  title: string;
  feedTitle: string;
  url: string;
}

export interface DbCounts {
  totalUnread: number;
  readLaterCount: number;
  totalEntries: number;
}

export class EntryDataSource implements IDataSource {
  private items: Entry[] = [];
  private listeners: DataChangeListener[] = [];

  totalCount(): number {
    return this.items.length;
  }

  getData(index: number): Entry {
    return this.items[index];
  }

  getAll(): Entry[] {
    return this.items;
  }

  replaceAll(nextItems: Entry[]): void {
    this.items = nextItems.slice();
    this.listeners.forEach((listener) => {
      listener.onDataReloaded();
    });
  }

  updateItem(entryId: number, updater: (cur: Entry) => Entry): void {
    const idx = this.items.findIndex((item) => item.id === entryId);
    if (idx < 0) {
      return;
    }
    this.items[idx] = updater(this.items[idx]);
    this.listeners.forEach((listener) => {
      listener.onDataChange(idx);
    });
  }

  registerDataChangeListener(listener: DataChangeListener): void {
    if (this.listeners.indexOf(listener) < 0) {
      this.listeners.push(listener);
    }
  }

  unregisterDataChangeListener(listener: DataChangeListener): void {
    const pos = this.listeners.indexOf(listener);
    if (pos >= 0) {
      this.listeners.splice(pos, 1);
    }
  }
}
