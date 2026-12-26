export interface User {
  id: number
  username: string
  role: 'admin' | 'user'
  disabled?: boolean
  created_at?: string
}

export interface AdminUser extends User {
  feed_count: number
  entry_count: number
}

export interface Folder {
  id: number
  name: string
  sort_order: number
  created_at: string
}

export type ReadMode = 'feed' | 'fulltext' | 'embed'
export type FeedDefaultView = 'global' | ReadMode
export type FeedMarginNotesMode = 'global' | 'on' | 'off'

export interface PodcastTrack {
  entryId: number
  title: string
  feedTitle: string
  src: string
}

export interface Feed {
  id: number
  public_id?: string
  folder_id: number | null
  title: string
  feed_url: string
  site_url: string
  description: string
  icon_url: string
  auto_fulltext: boolean
  use_proxy: boolean
  default_view: FeedDefaultView
  margin_notes_mode?: FeedMarginNotesMode
  is_pinned: boolean
  is_archived?: boolean
  archived_at?: string | null
  refresh_interval_min: number
  last_fetched_at: string | null
  next_fetch_at?: string | null
  last_error: string
  error_count: number
  scraper_selector?: string
  user_agent?: string
  has_cookie?: boolean
  unread_count: number
  entry_count?: number
  archive_rules_count?: number
  archived_entry_count?: number
  unsubscribed_at?: string | null
  created_at: string
  updated_at: string
}

export type FeedCleanupMode = 'none' | 'unprotected' | 'all'

export type ArchiveRuleMatchField = 'title' | 'title_summary' | 'content' | 'author' | 'url'
export type ArchiveRuleMatchType = 'keywords' | 'regex'

export interface FeedArchiveRule {
  id: number
  user_id: number
  feed_id: number
  name: string
  match_field: ArchiveRuleMatchField
  match_type: ArchiveRuleMatchType
  pattern: string
  max_content_chars: number
  mark_read: boolean
  enabled: boolean
  created_at: string
  updated_at: string
}

export interface ArchiveRulePreviewSample {
  id: number
  title: string
  published_at: string
  is_read: boolean
}

export interface ArchiveRulePreviewResult {
  matched_count: number
  evaluated_count: number
  samples: ArchiveRulePreviewSample[]
}

export interface RetentionPolicy {
  global_read_days: number
  global_unread_days: number
  max_days: number
  effective_read_days: number
  effective_unread_days: number
}

export interface Tag {
  id: number
  name: string
  color: string
  count: number
  created_at: string
}

export interface Entry {
  id: number
  public_id?: string
  feed_id: number
  feed_title: string
  feed_icon_url: string
  feed_site_url: string
  guid: string
  title: string
  url: string
  author: string
  summary: string
  content_html: string
  fulltext_html: string
  has_fulltext: boolean
  thumbnail_url: string
  enclosure_url: string
  enclosure_type: string
  enclosure_length: number
  published_at: string
  is_read: boolean
  is_read_later: boolean
  is_media_archived: boolean
  is_media_pinned?: boolean
  is_archived?: boolean
  archived_at?: string | null
  created_at: string
  tags: Tag[]
  score?: number
  match_snippet?: string
}

export interface SimilarEntry extends Entry {
  score: number
}

export interface VectorJobStatus {
  running: boolean
  model?: string
  total: number
  processed: number
  succeeded: number
  failed: number
  skipped: number
  last_error?: string
  started_at?: string
  finished_at?: string
}

export interface VectorStatus {
  enabled: boolean
  configured: boolean
  ready: boolean
  model: string
  total_entries: number
  indexed_entries: number
  other_model_entries: number
  job: VectorJobStatus
}

export interface EmbeddingTestResult {
  ok: boolean
  model: string
  dimensions: number
  latency_ms: number
}

export type ViewLayout = 'list' | 'magazine' | 'columns' | 'grid'

export interface ViewConfig {
  layout: ViewLayout
  sort_asc: boolean
  mark_read_on_scroll: boolean
  show_thumbnail: boolean
  summary_lines: number
  open_in_new_tab: boolean
  only_unread: boolean
}

export interface ScopeState {
  scope: 'all' | 'today' | 'history' | 'pinned' | 'archived' | 'read_later' | 'annotations' | 'tag' | 'folder' | 'feed'
  targetId: number
  label: string
}

export interface BackupRecord {
  id: number
  filename: string
  size_bytes: number
  trigger_type: string
  created_at: string
}

export interface StorageStats {
  db_bytes: number
  assets_bytes: number
  assets_count: number
  backups_bytes: number
  backups_count: number
  feed_count: number
  entry_count: number
  unread_count: number
  read_later_count: number
  protected_count: number
  media_archived_count: number
  data_dir?: string
  assets_dir?: string
  backups_dir?: string
}

export type SettingsMap = Record<string, string>

export type AnnotationColor = 'yellow' | 'green' | 'blue' | 'pink'

export interface AnnotationComment {
  id: number
  user_id: number
  annotation_id: number
  content: string
  created_at: string
  updated_at: string
}

export interface EntryAnnotation {
  id: number
  user_id: number
  entry_id: number
  view_mode: 'feed' | 'fulltext'
  quote_text: string
  prefix_context: string
  suffix_context: string
  color: AnnotationColor
  note: string
  comments?: AnnotationComment[]
  sync_seq?: number
  created_at: string
  updated_at: string
}

export interface EntryAnnotationItem extends EntryAnnotation {
  entry_title: string
  entry_url: string
  entry_published_at: string
  feed_id: number
  feed_title: string
}

export type EntryLinkRelationType = 'manual' | 'mention'

export interface EntryLink {
  id: number
  user_id: number
  source_entry_id: number
  target_entry_id: number
  relation_type: EntryLinkRelationType
  annotation_id?: number
  comment_id?: number
  note: string
  created_at: string
  peer_entry_id: number
  peer_title: string
  peer_feed_title: string
  peer_published_at?: string | null
}

export interface EntryLinksResult {
  outgoing: EntryLink[]
  incoming: EntryLink[]
}

export type WebDAVMode = 'profile' | 'full' | 'db'
export type WebDAVAssetScope = 'protected' | 'none' | 'all'

export interface WebDAVConfig {
  enabled: boolean
  url: string
  username: string
  has_password: boolean
  path: string
  mode: WebDAVMode
  asset_scope: WebDAVAssetScope
  keep_count: number
  last_backup_at?: string
  last_error?: string
}

export interface WebDAVBackupFile {
  name: string
  mode: WebDAVMode
  size: number
  modified_at: string
}

export interface WebDAVRestoreSummary {
  filename: string
  mode: WebDAVMode
  restored_settings: number
  imported_feeds: number
  restored_feeds: number
  skipped_feeds: number
  created_folders: number
  restored_tags: number
  restored_entries?: number
  restored_annotations?: number
  restored_links?: number
  restored_assets?: number
  restart_required?: boolean
  staged_path?: string
}

export interface ProxyTestResult {
  ok: boolean
  status_code: number
  latency_ms: number
  test_url: string
  proxy_url: string
}

export interface SyncBootstrapResponse {
  server_version: string
  user: User
  sync_seq: number
  total_unread: number
  read_later_count: number
  pinned_unread?: number
  annotations_count?: number
  folders: Folder[]
  feeds: Feed[]
  tags: Tag[]
  settings: SettingsMap
  capabilities?: {
    mark_read_published_before?: boolean
    mark_unread?: boolean
    markdown_export?: boolean
    cross_feed_dedup?: boolean
  }
}

export interface SyncChangesResponse {
  entries: Entry[]
  deleted_entry_ids: number[]
  annotations?: EntryAnnotation[]
  deleted_annotation_ids?: number[]
  has_more: boolean
  next_seq: number
  latest_seq: number
  reset_required: boolean
  total_unread: number
  read_later_count: number
  pinned_unread?: number
  annotations_count?: number
  folders: Folder[]
  feeds: Feed[]
  tags: Tag[]
  settings?: SettingsMap
  refresh_running?: boolean
}

export interface UnsubscribedCandidate {
  feed_id?: number
  feed_url: string
  title: string
  site_url: string
  folder_name?: string
  unsubscribed_at?: string
  cleanup_mode?: string
}

export interface OPMLImportResult {
  imported_feeds: number
  restored_feeds?: number
  skipped_feeds: number
  created_folders: number
  new_feed_ids?: number[]
  unsubscribed_candidates?: UnsubscribedCandidate[]
}

export type OPMLPreviewStatus = 'new' | 'active' | 'archived' | 'unsubscribed'

export interface OPMLPreviewItem {
  feed_url: string
  canonical_url: string
  title: string
  site_url: string
  folder_name?: string
  status: OPMLPreviewStatus
  existing_feed_id?: number
  existing_title?: string
  existing_folder_name?: string
  archived_at?: string
  unsubscribed_at?: string
  cleanup_mode?: string
}

export interface OPMLPreviewSummary {
  total: number
  new_count: number
  active_count: number
  archived_count: number
  unsubscribed_count: number
  invalid_count: number
  duplicate_in_file_count: number
}

export interface OPMLPreviewResult {
  summary: OPMLPreviewSummary
  items: OPMLPreviewItem[]
}

export interface OPMLSelectedFeedInput {
  feed_url: string
  title?: string
  site_url?: string
  folder_name?: string
}

export interface OPMLImportSelectedResult {
  imported_feeds: number
  restored_feeds: number
  unarchived_feeds: number
  skipped_feeds: number
  created_folders: number
  new_feed_ids: number[]
}

export interface RefreshStatus {
  running: boolean
  total: number
  completed: number
  succeeded: number
  failed: number
  new_entries: number
  started_at?: string
  finished_at?: string
}

export interface RefreshBarState {
  active: boolean
  indeterminate?: boolean
  completed: number
  total: number
  label: string
}

export interface BackfillFulltextResult {
  queued: number
  already_running?: boolean
}

export type ClashMode = 'rule' | 'global' | 'direct'

export interface ClashNode {
  name: string
  type: string
  delay: number
}

export interface ClashStatus {
  enabled: boolean
  running: boolean
  binary_found: boolean
  binary_path?: string
  version?: string
  subscription_url: string
  update_interval_hours: number
  mode: ClashMode
  route_all: boolean
  direct_rules: string
  proxy_rules: string
  cn_rules_ready: boolean
  proxy_url?: string
  selected_node: string
  active_node?: string
  nodes: ClashNode[]
  last_updated_at?: string
  last_error?: string
}

export type RecoveryWindow = '24h' | '7d' | 'unread'
export type RecoveryFeedScope = 'all' | 'failed'

export interface RecoveryRequest {
  window?: RecoveryWindow
  feed_scope?: RecoveryFeedScope
  refresh_feeds?: boolean
  ignore_cache?: boolean
  backfill_media?: boolean
  backfill_fulltext?: boolean
}

export interface RecoveryFailedFeed {
  feed_id: number
  title: string
  error: string
}

export interface RecoveryStatus {
  running: boolean
  phase: string
  window?: string
  feed_scope?: string
  ignore_cache?: boolean
  feeds_total: number
  feeds_completed: number
  feeds_succeeded: number
  feeds_failed: number
  new_entries: number
  fulltext_total: number
  fulltext_completed: number
  fulltext_succeeded: number
  fulltext_failed: number
  media_entries_total: number
  media_entries_completed: number
  media_entries_recovered: number
  media_images_downloaded: number
  media_images_failed: number
  failed_feeds?: RecoveryFailedFeed[]
  started_at?: string
  finished_at?: string
  last_error?: string
}

export type ServerLogLevel = 'debug' | 'info' | 'warn' | 'error'

export interface AdminLogFileInfo {
  name: string
  size_bytes: number
  modified_at: string
}

export interface AdminLogsResponse {
  level: ServerLogLevel
  format: string
  logs_dir: string
  file_logging_enabled: boolean
  files: AdminLogFileInfo[]
  lines: string[]
  total_lines: number
}

export type FeedHealthStatusFlag = 'error' | 'stale' | 'low_signal'

export interface FeedHealthItem {
  feed_id: number
  title: string
  feed_url: string
  site_url: string
  icon_url: string
  folder_id: number | null
  folder_name: string
  is_pinned: boolean
  is_archived: boolean
  error_count: number
  last_error: string
  last_fetched_at?: string | null
  created_at: string
  total_entries: number
  unread_entries: number
  latest_entry_at?: string | null
  days_since_latest?: number | null
  window_entries: number
  window_read_entries: number
  window_opened_entries: number
  window_protected_entries: number
  protected_entries: number
  tracked_entries: number
  tracked_opened_entries: number
  read_rate: number
  open_rate?: number | null
  status_flags: FeedHealthStatusFlag[]
}

export interface FeedHealthSummary {
  total_feeds: number
  healthy_count: number
  error_count: number
  stale_count: number
  low_signal_count: number
}

export interface FeedHealthReport {
  window_days: number
  stale_days: number
  include_archived: boolean
  open_tracking_started_at?: string | null
  generated_at: string
  summary: FeedHealthSummary
  items: FeedHealthItem[]
}

export interface ClipArticlePayload {
  url: string
  title?: string
  tags?: string[]
  use_proxy?: boolean
  force_refresh?: boolean
}

export interface ClipArticleResult {
  entry: Entry
  duplicate: boolean
}

export type IngestRuleScopeType = 'global' | 'folder' | 'feed'
export type IngestRuleMatchField = 'title' | 'title_summary' | 'content' | 'author' | 'url'
export type IngestRuleMatchType = 'contains' | 'exclude' | 'regex'
export type IngestWebhookFormat = 'json' | 'feishu' | 'bark' | 'telegram'

export interface IngestRule {
  id: number
  user_id: number
  name: string
  scope_type: IngestRuleScopeType
  scope_id: number
  priority: number
  match_field: IngestRuleMatchField
  match_type: IngestRuleMatchType
  pattern: string
  action_drop: boolean
  action_mark_read: boolean
  action_archive: boolean
  action_read_later: boolean
  action_pin_media: boolean
  action_tags: string[]
  has_webhook: boolean
  webhook_host: string
  webhook_format: IngestWebhookFormat
  stop_on_match: boolean
  enabled: boolean
  hit_count: number
  last_hit_at?: string | null
  created_at: string
  updated_at: string
}

export interface IngestRuleInput {
  name?: string
  scope_type: IngestRuleScopeType
  scope_id: number
  priority?: number
  match_field: IngestRuleMatchField
  match_type: IngestRuleMatchType
  pattern: string
  action_drop?: boolean
  action_mark_read?: boolean
  action_archive?: boolean
  action_read_later?: boolean
  action_pin_media?: boolean
  action_tags?: string[]
  webhook_url?: string
  clear_webhook?: boolean
  webhook_format?: IngestWebhookFormat
  stop_on_match?: boolean
  enabled?: boolean
}

export interface IngestRulePreviewSample {
  id: number
  feed_title: string
  title: string
  published_at: string
  is_read: boolean
}

export interface IngestRulePreviewResult {
  matched_count: number
  evaluated_count: number
  samples: IngestRulePreviewSample[]
}

export interface SiYuanNotebook {
  id: string
  name: string
  closed: boolean
}

export interface SiYuanConfig {
  user_id: number
  enabled: boolean
  base_url: string
  notebook_id: string
  path_prefix: string
  auto_on_read_later: boolean
  auto_on_archive_media: boolean
  auto_on_annotation: boolean
  auto_on_tag: string
  upload_assets: boolean
  last_sync_at?: string | null
  last_error: string
  updated_at?: string
  has_token: boolean
  synced_count: number
  failed_count: number
}

export interface SiYuanConfigInput {
  enabled: boolean
  base_url: string
  api_token?: string
  clear_token?: boolean
  notebook_id: string
  path_prefix: string
  auto_on_read_later: boolean
  auto_on_archive_media: boolean
  auto_on_annotation: boolean
  auto_on_tag: string
  upload_assets: boolean
}

export interface SiYuanSyncResult {
  doc_id: string
  path: string
  status: 'created' | 'updated' | 'unchanged'
  uploaded_assets: number
}

export interface SiYuanBatchSyncResult {
  total: number
  synced: number
  unchanged: number
  failed: number
}

export type LocateStatus = 'matched_entry' | 'matched_feed' | 'matched_feed_only' | 'not_found'

export interface LocateResult {
  status: LocateStatus
  match_by?: 'entry_id' | 'canonical_url' | 'feed_id' | 'canonical_feed_url'
  entry?: Entry
  feed?: Feed
  article_url?: string
  feed_url?: string
  title?: string
  pos?: number
  quote?: string
}

export interface ShareLinkResult {
  code: string
  type: 'entry' | 'feed'
  http_path: string
  deep_link: string
}
