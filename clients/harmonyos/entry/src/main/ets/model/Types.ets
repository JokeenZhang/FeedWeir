export type ScopeType = 'all' | 'unread' | 'readlater' | 'folder' | 'feed' | 'tag';

export type ReadingListSource = 'main' | 'readlater' | 'scope';

export type SyncMutationOp = 'set_read' | 'set_read_later' | 'mark_scope_read';

export type ReaderTheme = 'auto' | 'light' | 'sepia' | 'dark';

export type ReadMode = 'feed' | 'fulltext' | 'embed';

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
  folder_id: number | null;
  title: string;
  feed_url: string;
  site_url: string;
  description: string;
  icon_url?: string;
  default_view: string;
  auto_fulltext: boolean;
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
  published_at: string;
  created_at: string;
  updated_at: string;
  sync_seq: number;
  tags: Tag[];
}

export interface UndoAction {
  entryId: number;
  op: 'read' | 'readlater';
  prevRead: boolean;
  prevReadLater: boolean;
  message: string;
}

export interface BootstrapResponse {
  server_version?: string;
  user?: UserInfo;
  sync_seq: number;
  total_unread: number;
  read_later_count: number;
  folders: Folder[];
  feeds: Feed[];
  tags: Tag[];
}

export interface SyncChangesResponse {
  entries: Entry[];
  deleted_entry_ids: number[];
  has_more: boolean;
  next_seq: number;
  latest_seq: number;
  reset_required: boolean;
  total_unread?: number;
  read_later_count?: number;
  folders?: Folder[];
  feeds?: Feed[];
  tags?: Tag[];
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
