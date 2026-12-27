export const GLOBAL_FETCHER_KEYS = [
  'proxy_url',
  'renderer_url',
  'renderer_token',
  'default_refresh_min',
  'initial_fetch_max_entries',
] as const

export const GLOBAL_RETENTION_KEYS = [
  'retention_days',
  'unread_retention_days',
  'max_user_retention_days',
  'archive_all_media',
  'archive_media_on_save',
  'backup_enabled',
  'backup_hour',
  'backup_keep_count',
] as const

export const GLOBAL_SETTING_KEYS = [...GLOBAL_FETCHER_KEYS, ...GLOBAL_RETENTION_KEYS] as const

export const USER_RETENTION_KEYS = ['user_retention_days', 'user_unread_retention_days'] as const

export const READER_CSS_KEYS = ['custom_css'] as const
