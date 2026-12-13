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

export interface PodcastTrack {
  entryId: number
  title: string
  feedTitle: string
  src: string
}

export interface Feed {
  id: number
  folder_id: number | null
  title: string
  feed_url: string
  site_url: string
  description: string
  icon_url: string
  auto_fulltext: boolean
  use_proxy: boolean
  default_view: FeedDefaultView
  is_pinned: boolean
  refresh_interval_min: number
  last_fetched_at: string | null
  next_fetch_at?: string | null
  last_error: string
  error_count: number
  scraper_selector?: string
  user_agent?: string
  has_cookie?: boolean
  unread_count: number
  created_at: string
  updated_at: string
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
  created_at: string
  tags: Tag[]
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
  scope: 'all' | 'read_later' | 'tag' | 'folder' | 'feed'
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
