import {
  Archive,
  CheckCircle2,
  Clock,
  Cloud,
  Database,
  Download,
  FileArchive,
  HardDrive,
  Loader2,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Trash2,
  UploadCloud,
  X,
} from 'lucide-react'
import type { FormEvent, MouseEvent, MutableRefObject } from 'react'
import type {
  BackupRecord,
  Feed,
  RetentionPolicy,
  SettingsMap,
  StorageStats,
  WebDAVAssetScope,
  WebDAVBackupFile,
  WebDAVMode,
} from '../../types'
import { formatBytes } from '../../utils/viewConfig'
import { RecoveryAndDiagnosticsSection } from '../RecoveryAndDiagnosticsSection'
import { GLOBAL_RETENTION_KEYS, GLOBAL_SETTING_KEYS, USER_RETENTION_KEYS } from './constants'

export interface WebDAVSafetyProps {
  state: {
    enabled: boolean
    url: string
    username: string
    password: string
    hasPassword: boolean
    clearPassword: boolean
    path: string
    mode: WebDAVMode
    assetScope: WebDAVAssetScope
    keepCount: string
    lastBackupAt: string
    lastError: string
    files: WebDAVBackupFile[]
    filesLoaded: boolean
    saving: boolean
    testing: boolean
    backingUp: boolean
    loadingFiles: boolean
    restoringFile: string | null
    restartNotice: string | null
    dirtyRef: MutableRefObject<boolean>
  }
  actions: {
    setEnabled: (v: boolean) => void
    setUrl: (v: string) => void
    setUsername: (v: string) => void
    setPassword: (v: string) => void
    setClearPassword: (v: boolean) => void
    setPath: (v: string) => void
    setMode: (v: WebDAVMode) => void
    setAssetScope: (v: WebDAVAssetScope) => void
    setKeepCount: (v: string) => void
    setRestoreTarget: (v: WebDAVBackupFile | null) => void
    setRestartNotice: (v: string | null) => void
    saveConfig: (e: FormEvent) => Promise<void>
    testConnection: () => Promise<void>
    runBackupNow: () => Promise<void>
    loadBackups: () => Promise<void>
  }
}

interface Props {
  isAdmin: boolean
  form: SettingsMap
  saving: boolean
  stats: StorageStats | null
  retentionPolicy: RetentionPolicy | null
  backups: BackupRecord[]
  unsubscribedFeeds: Feed[]
  workingFeedIds: Record<number, boolean>
  creatingBackup: boolean
  pruning: boolean
  pruningMy: boolean
  webdav: WebDAVSafetyProps
  setVal: (key: string, value: string) => void
  hasDirtyKeys: (keys: readonly string[]) => boolean
  saveFormKeys: (keys: readonly string[], successMessage?: string) => Promise<void>
  handleRunMyPruneNow: () => void
  handleRunPruneNow: () => void
  handleCreateBackup: () => Promise<void>
  handleDeleteBackup: (filename: string) => void
  handleDesktopDownload: (e: MouseEvent, path: string, suggestedFilename: string) => void
  handleRestoreArchivedFeed: (feed: Feed) => Promise<void>
  handlePurgeArchivedFeed: (feed: Feed, cleanup: 'unprotected' | 'all') => void
  handleRecoveryNotice: (kind: 'info' | 'error', msg: string) => void
  onFeedsChanged?: () => void
}

export function SettingsSafetySection({
  isAdmin,
  form,
  saving,
  stats,
  retentionPolicy,
  backups,
  unsubscribedFeeds,
  workingFeedIds,
  creatingBackup,
  pruning,
  pruningMy,
  webdav,
  setVal,
  hasDirtyKeys,
  saveFormKeys,
  handleRunMyPruneNow,
  handleRunPruneNow,
  handleCreateBackup,
  handleDeleteBackup,
  handleDesktopDownload,
  handleRestoreArchivedFeed,
  handlePurgeArchivedFeed,
  handleRecoveryNotice,
  onFeedsChanged,
}: Props) {
  const {
    enabled: wdEnabled,
    url: wdUrl,
    username: wdUsername,
    password: wdPassword,
    hasPassword: wdHasPassword,
    clearPassword: wdClearPassword,
    path: wdPath,
    mode: wdMode,
    assetScope: wdAssetScope,
    keepCount: wdKeepCount,
    lastBackupAt: wdLastBackupAt,
    lastError: wdLastError,
    files: wdFiles,
    filesLoaded: wdFilesLoaded,
    saving: wdSaving,
    testing: wdTesting,
    backingUp: wdBackingUp,
    loadingFiles: wdLoadingFiles,
    restoringFile: wdRestoringFile,
    restartNotice: wdRestartNotice,
    dirtyRef: wdDirtyRef,
  } = webdav.state
  const {
    setEnabled: setWdEnabled,
    setUrl: setWdUrl,
    setUsername: setWdUsername,
    setPassword: setWdPassword,
    setClearPassword: setWdClearPassword,
    setPath: setWdPath,
    setMode: setWdMode,
    setAssetScope: setWdAssetScope,
    setKeepCount: setWdKeepCount,
    setRestoreTarget: setWdRestoreTarget,
    setRestartNotice: setWdRestartNotice,
    saveConfig: handleSaveWebDAVConfig,
    testConnection: handleTestWebDAV,
    runBackupNow: handleRunWebDAVBackupNow,
    loadBackups: handleLoadWebDAVBackups,
  } = webdav.actions
  return (
            <>
              {/* Stats Grid */}
              {stats && (
                <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                  {isAdmin ? (
                    <>
                      <StatCard label="SQLite 主库" value={formatBytes(stats.db_bytes)} sub={`${stats.entry_count} 篇文章`} />
                      <StatCard label="全站受保护文章" value={String(stats.protected_count)} sub="稍后阅读/标签/笔记/永久珍藏免删" />
                      <StatCard label="本地图片资产" value={formatBytes(stats.assets_bytes)} sub={`${stats.assets_count} 个本地文件`} />
                      <StatCard label="热备份快照" value={String(stats.backups_count)} sub={formatBytes(stats.backups_bytes)} />
                    </>
                  ) : (
                    <>
                      <StatCard label="我的订阅源" value={String(stats.feed_count)} sub="独立订阅空间" />
                      <StatCard label="我的文章" value={String(stats.entry_count)} sub={`未读 ${stats.unread_count} 篇`} />
                      <StatCard label="受保护文章" value={String(stats.protected_count)} sub="稍后阅读/标签/笔记/永久珍藏免删" />
                      <StatCard label="已转内链文章" value={String(stats.media_archived_count)} sub="配图已存本地" />
                    </>
                  )}
                </div>
              )}

              {/* Network Recovery & Diagnostics */}
              <RecoveryAndDiagnosticsSection
                isAdmin={isAdmin}
                onFeedsChanged={onFeedsChanged}
                onNotice={handleRecoveryNotice}
              />

              {/* Zero lock-in personal exports */}
              <div className="rounded-2xl border border-stone-200 bg-white p-5 dark:border-zinc-800 dark:bg-zinc-900">
                <h2 className="mb-1 flex items-center gap-2 text-base font-semibold">
                  <HardDrive className="h-4 w-4 text-teal-600" />
                  零锁定个人数据导出
                </h2>
                <p className="mb-4 text-xs text-stone-500 dark:text-zinc-400">
                  随时以开放标准格式带走你名下的全部订阅、阅读状态与珍藏文章，可直接导入 Obsidian / 思源笔记或其他 RSS 阅读器。
                </p>
                <div className="flex flex-wrap gap-3">
                  <a
                    href="/api/opml/export"
                    download="feedweir-subscriptions.opml"
                    onClick={(e) => handleDesktopDownload(e, '/api/opml/export', 'feedweir-subscriptions.opml')}
                    className="inline-flex items-center gap-2 rounded-xl border border-stone-300 px-4 py-2 text-sm font-medium hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800"
                  >
                    <Download className="h-4 w-4" />
                    导出我的订阅 OPML
                  </a>
                  <a
                    href="/api/export/archive"
                    download="feedweir-archive.zip"
                    onClick={(e) => handleDesktopDownload(e, '/api/export/archive', 'feedweir-archive.zip')}
                    className="inline-flex items-center gap-2 rounded-xl bg-teal-600 px-4 py-2 text-sm font-medium text-white hover:bg-teal-700"
                  >
                    <FileArchive className="h-4 w-4" />
                    下载我的全量归档 (.zip)
                  </a>
                </div>
                <p className="mt-2.5 text-[11px] text-stone-400">
                  归档包内含：subscriptions.opml + metadata.json + saved/*.md（含 YAML Frontmatter）+ 关联的离线图片 assets/*
                </p>
              </div>

              {/* Per-user WebDAV backup & restore */}
              <form
                onSubmit={(e) => void handleSaveWebDAVConfig(e)}
                className="space-y-4 rounded-2xl border border-stone-200 bg-white p-5 dark:border-zinc-800 dark:bg-zinc-900"
              >
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div>
                    <h2 className="flex flex-wrap items-center gap-2 text-base font-semibold">
                      <Cloud className="h-4 w-4 text-teal-600" />
                      WebDAV 个人云备份与恢复
                      {wdDirtyRef.current && (
                        <span className="rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-medium text-amber-800 dark:bg-amber-950/60 dark:text-amber-300">
                          未保存更改
                        </span>
                      )}
                    </h2>
                    <p className="mt-0.5 text-xs text-stone-500 dark:text-zinc-400">
                      支持将个人配置（阅读偏好、主题、视图与划线笔记）、订阅 OPML 与全量归档推送到自有 WebDAV 网盘（密码仅只写加密存储，不回显、不导出）。
                    </p>
                  </div>
                  {wdLastBackupAt && (
                    <span className="rounded-lg bg-stone-100 px-2.5 py-1 text-[11px] text-stone-600 dark:bg-zinc-800 dark:text-zinc-300">
                      上次备份：{new Date(wdLastBackupAt).toLocaleString('zh-CN')}
                    </span>
                  )}
                </div>

                {wdLastError && (
                  <div className="rounded-xl border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-900/50 dark:bg-amber-950/30 dark:text-amber-300">
                    最近备份异常：{wdLastError}
                  </div>
                )}

                {wdRestartNotice && (
                  <div className="flex items-start justify-between gap-2 rounded-xl border border-amber-300 bg-amber-50 px-3 py-2.5 text-xs font-medium text-amber-900 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-200">
                    <span className="leading-relaxed">{wdRestartNotice}</span>
                    <button
                      type="button"
                      onClick={() => setWdRestartNotice(null)}
                      aria-label="关闭重启提示"
                      className="shrink-0 rounded p-0.5 opacity-70 hover:opacity-100"
                    >
                      <X className="h-3.5 w-3.5" />
                    </button>
                  </div>
                )}

                <div className="grid gap-4 text-sm sm:grid-cols-2">
                  <div className="sm:col-span-2">
                    <label className="mb-1 block text-xs text-stone-500">WebDAV 服务根地址</label>
                    <input
                      type="url"
                      placeholder="https://dav.example.com/dav"
                      value={wdUrl}
                      onChange={(e) => {
                        wdDirtyRef.current = true
                        setWdUrl(e.target.value)
                      }}
                      className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                    />
                  </div>
                  <div>
                    <label className="mb-1 block text-xs text-stone-500">账号 / 用户名</label>
                    <input
                      type="text"
                      value={wdUsername}
                      onChange={(e) => {
                        wdDirtyRef.current = true
                        setWdUsername(e.target.value)
                      }}
                      className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                    />
                  </div>
                  <div>
                    <div className="mb-1 flex items-center justify-between text-xs text-stone-500">
                      <span>应用密码</span>
                      {wdHasPassword && (
                        <label className="inline-flex cursor-pointer items-center gap-1 text-[11px] text-stone-500">
                          <input
                            type="checkbox"
                            checked={wdClearPassword}
                            onChange={(e) => {
                              wdDirtyRef.current = true
                              setWdClearPassword(e.target.checked)
                            }}
                          />
                          清除已存密码
                        </label>
                      )}
                    </div>
                    <input
                      type="password"
                      disabled={wdClearPassword}
                      placeholder={wdHasPassword ? '已保存密码，留空保持不变' : '输入 WebDAV 密码或应用专用密码'}
                      value={wdPassword}
                      onChange={(e) => {
                        wdDirtyRef.current = true
                        setWdPassword(e.target.value)
                      }}
                      className="w-full rounded-lg border border-stone-300 px-3 py-2 disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-800"
                    />
                  </div>
                  <div>
                    <label className="mb-1 block text-xs text-stone-500">远端存放目录</label>
                    <input
                      type="text"
                      placeholder="/FeedWeir"
                      value={wdPath}
                      onChange={(e) => {
                        wdDirtyRef.current = true
                        setWdPath(e.target.value)
                      }}
                      className="w-full rounded-lg border border-stone-300 px-3 py-2 font-mono text-xs dark:border-zinc-700 dark:bg-zinc-800"
                    />
                  </div>
                  <div className="grid grid-cols-2 gap-3">
                    <div>
                      <label className="mb-1 block text-xs text-stone-500">备份内容模式</label>
                      <select
                        value={wdMode}
                        onChange={(e) => {
                          wdDirtyRef.current = true
                          setWdMode(e.target.value as WebDAVMode)
                        }}
                        className="w-full rounded-lg border border-stone-300 px-2.5 py-2 text-xs dark:border-zinc-700 dark:bg-zinc-800"
                      >
                        <option value="profile">轻量快照 (配置 + OPML + 笔记，不含图片)</option>
                        <option value="full">全量便携归档 (.zip，含文章、笔记与可选图片)</option>
                        {isAdmin && (
                          <option value="db">整库 SQLite 快照 (.zip，用于新容器完整灾备)</option>
                        )}
                      </select>
                    </div>
                    <div>
                      <label className="mb-1 block text-xs text-stone-500">云端保留份数</label>
                      <input
                        type="number"
                        min={1}
                        max={100}
                        value={wdKeepCount}
                        onChange={(e) => {
                          wdDirtyRef.current = true
                          setWdKeepCount(e.target.value)
                        }}
                        className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                      />
                    </div>
                  </div>
                  {wdMode === 'full' && (
                    <div className="sm:col-span-2">
                      <label className="mb-1 block text-xs text-stone-500">全量归档图片打包策略</label>
                      <select
                        value={wdAssetScope}
                        onChange={(e) => {
                          wdDirtyRef.current = true
                          setWdAssetScope(e.target.value as WebDAVAssetScope)
                        }}
                        className="w-full rounded-lg border border-stone-300 px-2.5 py-2 text-xs dark:border-zinc-700 dark:bg-zinc-800"
                      >
                        <option value="protected">仅受保护文章图片（推荐：稍后阅读 / 标签 / 笔记 / 永久珍藏）</option>
                        <option value="none">不打包图片（最小体积，仅保留文字与订阅结构）</option>
                        <option value="all">打包全部本地缓存图片（体积较大）</option>
                      </select>
                      <p className="mt-1 text-[11px] text-stone-400">
                        普通未收藏文章的历史配图无需打包到云盘；恢复订阅后若需看图仍可直接回源拉取。
                      </p>
                    </div>
                  )}
                  <div className="sm:col-span-2">
                    <label className="inline-flex cursor-pointer items-center gap-2 text-sm">
                      <input
                        type="checkbox"
                        checked={wdEnabled}
                        onChange={(e) => {
                          wdDirtyRef.current = true
                          setWdEnabled(e.target.checked)
                        }}
                      />
                      <span>开启每日自动 WebDAV 个人备份</span>
                    </label>
                  </div>
                </div>

                <div className="flex flex-wrap items-center gap-2.5">
                  <button
                    type="button"
                    disabled={wdTesting}
                    onClick={() => void handleTestWebDAV()}
                    className="inline-flex items-center gap-1.5 rounded-xl border border-stone-300 px-3.5 py-2 text-sm font-medium text-stone-700 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-200 dark:hover:bg-zinc-800"
                  >
                    {wdTesting ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}
                    测试连接
                  </button>
                  <button
                    type="submit"
                    disabled={wdSaving}
                    className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-4 py-2 text-sm font-medium text-white hover:bg-teal-700 disabled:opacity-50"
                  >
                    {wdSaving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}
                    保存 WebDAV 配置
                  </button>
                  <button
                    type="button"
                    disabled={wdBackingUp}
                    onClick={() => void handleRunWebDAVBackupNow()}
                    className="inline-flex items-center gap-1.5 rounded-xl border border-teal-600/40 bg-teal-50/70 px-3.5 py-2 text-sm font-medium text-teal-700 hover:bg-teal-100/70 disabled:opacity-50 dark:bg-teal-950/30 dark:text-teal-300 dark:hover:bg-teal-950/50"
                  >
                    {wdBackingUp ? <Loader2 className="h-4 w-4 animate-spin" /> : <UploadCloud className="h-4 w-4" />}
                    立即备份到云端
                  </button>
                  <button
                    type="button"
                    disabled={wdLoadingFiles}
                    onClick={() => void handleLoadWebDAVBackups()}
                    className="inline-flex items-center gap-1.5 rounded-xl border border-stone-300 px-3.5 py-2 text-sm font-medium text-stone-700 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-200 dark:hover:bg-zinc-800"
                  >
                    {wdLoadingFiles ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}
                    查看云端备份
                  </button>
                </div>

                {wdFilesLoaded && wdFiles.length === 0 && (
                  <div className="mt-2 rounded-xl border border-dashed border-stone-200 px-3 py-4 text-center text-xs text-stone-400 dark:border-zinc-800 dark:text-zinc-500">
                    云端暂无历史备份文件
                  </div>
                )}

                {wdFiles.length > 0 && (
                  <div className="mt-2 divide-y divide-stone-100 rounded-xl border border-stone-200 text-xs dark:divide-zinc-800 dark:border-zinc-800">
                    {wdFiles.map((wf) => (
                      <div key={wf.name} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2.5">
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-2">
                            <span className="truncate font-mono font-medium text-stone-800 dark:text-zinc-100">{wf.name}</span>
                            <span className="rounded bg-stone-100 px-1.5 py-0.5 text-[10px] text-stone-600 dark:bg-zinc-800 dark:text-zinc-300">
                              {wf.mode === 'db' ? '整库 DB' : wf.mode === 'full' ? '全量 ZIP' : '轻量配置'}
                            </span>
                          </div>
                          <div className="mt-0.5 text-[11px] text-stone-500">
                            {formatBytes(wf.size)}
                            {wf.modified_at && !wf.modified_at.startsWith('0001-')
                              ? ` · ${new Date(wf.modified_at).toLocaleString('zh-CN')}`
                              : ''}
                          </div>
                        </div>
                        <button
                          type="button"
                          disabled={Boolean(wdRestoringFile)}
                          onClick={() => setWdRestoreTarget(wf)}
                          className="inline-flex items-center gap-1 rounded-lg bg-stone-900 px-2.5 py-1.5 text-xs font-medium text-white hover:bg-stone-700 disabled:opacity-50 dark:bg-zinc-700 dark:hover:bg-zinc-600"
                        >
                          <RotateCcw className="h-3.5 w-3.5" />
                          从该备份恢复
                        </button>
                      </div>
                    ))}
                  </div>
                )}
              </form>

              {/* Per-user cache retention policy */}
              <form
                onSubmit={(e) => {
                  e.preventDefault()
                  void saveFormKeys(USER_RETENTION_KEYS)
                }}
                className="space-y-4 rounded-2xl border border-stone-200 bg-white p-5 dark:border-zinc-800 dark:bg-zinc-900"
              >
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div>
                    <h2 className="flex flex-wrap items-center gap-2 text-base font-semibold">
                      <Clock className="h-4 w-4 text-teal-600" />
                      个人文章缓存保留策略
                      {hasDirtyKeys(USER_RETENTION_KEYS) && (
                        <span className="rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-medium text-amber-800 dark:bg-amber-950/60 dark:text-amber-300">
                          未保存更改
                        </span>
                      )}
                    </h2>
                    <p className="mt-0.5 text-xs text-stone-500 dark:text-zinc-400">
                      留空跟随全站默认；填 <code className="rounded bg-stone-100 px-1 dark:bg-zinc-800">0</code> 表示不自动清理；或填 <code className="rounded bg-stone-100 px-1 dark:bg-zinc-800">3~3650</code> 天。受保护文章（稍后阅读 / 标签 / 永久珍藏）始终免删。
                    </p>
                  </div>
                  {retentionPolicy && (
                    <span className="rounded-lg bg-stone-100 px-2.5 py-1 text-xs text-stone-600 dark:bg-zinc-800 dark:text-zinc-300">
                      当前生效：已读 {retentionPolicy.effective_read_days === 0 ? '不清理' : `${retentionPolicy.effective_read_days} 天`} · 未读 {retentionPolicy.effective_unread_days === 0 ? '不清理' : `${retentionPolicy.effective_unread_days} 天`}
                      {retentionPolicy.max_days > 0 ? `（上限 ${retentionPolicy.max_days} 天）` : ''}
                    </span>
                  )}
                </div>

                <div className="grid gap-4 text-sm sm:grid-cols-2">
                  <div>
                    <label className="mb-1 block text-xs text-stone-500">
                      我的普通已读文章保留天数（留空跟随全站 {retentionPolicy?.global_read_days ?? 180} 天）
                    </label>
                    <input
                      type="number"
                      min={0}
                      max={3650}
                      placeholder={retentionPolicy ? `跟随全局 (${retentionPolicy.global_read_days} 天)` : '跟随全局'}
                      value={form.user_retention_days ?? ''}
                      onChange={(e) => setVal('user_retention_days', e.target.value)}
                      className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                    />
                  </div>
                  <div>
                    <label className="mb-1 block text-xs text-stone-500">
                      我的普通未读文章保留天数（留空跟随全站 {retentionPolicy?.global_unread_days ?? 180} 天）
                    </label>
                    <input
                      type="number"
                      min={0}
                      max={3650}
                      placeholder={retentionPolicy ? `跟随全局 (${retentionPolicy.global_unread_days} 天)` : '跟随全局'}
                      value={form.user_unread_retention_days ?? ''}
                      onChange={(e) => setVal('user_unread_retention_days', e.target.value)}
                      className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                    />
                  </div>
                </div>

                <div className="flex flex-wrap items-center gap-3">
                  <button
                    type="submit"
                    disabled={saving}
                    className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-4 py-2 text-sm font-medium text-white hover:bg-teal-700 disabled:opacity-50"
                  >
                    <Save className="h-4 w-4" />
                    保存个人保留策略
                  </button>
                  <button
                    type="button"
                    disabled={pruningMy}
                    onClick={() => void handleRunMyPruneNow()}
                    className="inline-flex items-center gap-1.5 rounded-xl border border-stone-300 px-4 py-2 text-sm font-medium text-stone-700 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-200 dark:hover:bg-zinc-800"
                  >
                    {pruningMy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Trash2 className="h-4 w-4" />}
                    立即清理我的过期文章
                  </button>
                </div>
              </form>

              {/* Soft-unsubscribed archived feeds */}
              <div className="rounded-2xl border border-stone-200 bg-white p-5 dark:border-zinc-800 dark:bg-zinc-900">
                <div className="mb-3 flex items-center justify-between gap-2">
                  <div>
                    <h2 className="flex items-center gap-2 text-base font-semibold">
                      <Archive className="h-4 w-4 text-teal-600" />
                      已退订保留源 ({unsubscribedFeeds.length})
                    </h2>
                    <p className="text-xs text-stone-500 dark:text-zinc-400">
                      退订时选择「保留全部历史数据」的订阅源会暂存于此；恢复订阅或重新导入 OPML 时将自动无损衔接历史文章且不重复抓取。
                    </p>
                  </div>
                </div>
                {unsubscribedFeeds.length === 0 ? (
                  <p className="py-5 text-center text-sm text-stone-400">暂无保留历史数据的已退订订阅源。</p>
                ) : (
                  <div className="divide-y divide-stone-100 text-sm dark:divide-zinc-800">
                    {unsubscribedFeeds.map((uf) => {
                      const busy = Boolean(workingFeedIds[uf.id])
                      return (
                        <div key={uf.id} className="flex flex-wrap items-center justify-between gap-3 py-3">
                          <div className="min-w-0 flex-1">
                            <div className="truncate font-medium text-stone-900 dark:text-zinc-100">{uf.title}</div>
                            <div className="truncate text-xs text-stone-500 dark:text-zinc-400">
                              {uf.feed_url} · {uf.entry_count ?? 0} 篇历史文章
                              {uf.unsubscribed_at ? ` · 退订于 ${new Date(uf.unsubscribed_at).toLocaleString('zh-CN')}` : ''}
                            </div>
                          </div>
                          <div className="flex flex-wrap items-center gap-1.5">
                            <button
                              type="button"
                              disabled={busy}
                              onClick={() => void handleRestoreArchivedFeed(uf)}
                              className="inline-flex items-center gap-1 rounded-lg bg-teal-600 px-2.5 py-1.5 text-xs font-medium text-white hover:bg-teal-700 disabled:opacity-50"
                            >
                              {busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RotateCcw className="h-3.5 w-3.5" />}
                              恢复订阅
                            </button>
                            <button
                              type="button"
                              disabled={busy}
                              onClick={() => void handlePurgeArchivedFeed(uf, 'unprotected')}
                              className="rounded-lg border border-stone-200 px-2.5 py-1.5 text-xs text-stone-600 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
                            >
                              删普通文章
                            </button>
                            <button
                              type="button"
                              disabled={busy}
                              onClick={() => void handlePurgeArchivedFeed(uf, 'all')}
                              className="rounded-lg border border-red-200 px-2.5 py-1.5 text-xs text-red-600 hover:bg-red-50 disabled:opacity-50 dark:border-red-900/50 dark:text-red-400 dark:hover:bg-red-950/30"
                            >
                              彻底删除
                            </button>
                          </div>
                        </div>
                      )
                    })}
                  </div>
                )}
              </div>

              {isAdmin && stats?.data_dir && (
                <div className="rounded-2xl border border-stone-200 bg-white p-4 text-xs text-stone-600 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-300">
                  <div className="mb-2 font-semibold text-stone-800 dark:text-zinc-100">当前生效存储挂载路径</div>
                  <div className="grid gap-1.5 font-mono sm:grid-cols-3">
                    <div className="truncate" title={stats.data_dir}>主库：{stats.data_dir}</div>
                    <div className="truncate" title={stats.assets_dir}>图片：{stats.assets_dir}</div>
                    <div className="truncate" title={stats.backups_dir}>备份：{stats.backups_dir}</div>
                  </div>
                </div>
              )}

              {isAdmin && (
                <>
                  {/* Global Retention & Backup Strategy */}
                  <form
                    onSubmit={(e) => {
                      e.preventDefault()
                      void saveFormKeys(GLOBAL_SETTING_KEYS)
                    }}
                    className="space-y-4 rounded-2xl border border-stone-200 bg-white p-5 dark:border-zinc-800 dark:bg-zinc-900"
                  >
                    <h2 className="flex flex-wrap items-center gap-2 text-base font-semibold">
                      <span>全站保留策略、图片内链与自动备份规则（管理员）</span>
                      {hasDirtyKeys(GLOBAL_RETENTION_KEYS) && (
                        <span className="rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-medium text-amber-800 dark:bg-amber-950/60 dark:text-amber-300">
                          未保存更改
                        </span>
                      )}
                    </h2>
                    <div className="grid gap-4 text-sm sm:grid-cols-2">
                      <div>
                        <label className="mb-1 block text-xs text-stone-500">普通已读文章保留天数（0 = 不清理，最小 3 天，默认 180）</label>
                        <input
                          type="number"
                          min={0}
                          max={3650}
                          value={form.retention_days ?? '180'}
                          onChange={(e) => setVal('retention_days', e.target.value)}
                          className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                        />
                        <p className="mt-1 text-[11px] text-stone-400">仅「稍后阅读」、带标签与手动「永久珍藏」的文章免于自动清理；清理文章时同步回收其独占的本地图片。</p>
                      </div>
                      <div>
                        <label className="mb-1 block text-xs text-stone-500">普通未读文章保留天数（0 = 不清理，最小 3 天，默认 180）</label>
                        <input
                          type="number"
                          min={0}
                          max={3650}
                          value={form.unread_retention_days ?? '180'}
                          onChange={(e) => setVal('unread_retention_days', e.target.value)}
                          className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                        />
                        <p className="mt-1 text-[11px] text-stone-400">超期未读普通文章自动清理并同步回收对应图片，防止订阅积累爆盘。</p>
                      </div>
                      <div>
                        <label className="mb-1 block text-xs text-stone-500">热备份保留份数</label>
                        <input
                          type="number"
                          min={1}
                          max={100}
                          value={form.backup_keep_count ?? '14'}
                          onChange={(e) => setVal('backup_keep_count', e.target.value)}
                          className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                        />
                      </div>
                      <div>
                        <label className="mb-1 block text-xs text-stone-500">每日自动维护/备份时间（小时 0-23）</label>
                        <input
                          type="number"
                          min={0}
                          max={23}
                          value={form.backup_hour ?? '3'}
                          onChange={(e) => setVal('backup_hour', e.target.value)}
                          className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                        />
                      </div>
                      <div className="sm:col-span-2">
                        <label className="mb-1 block text-xs text-stone-500">
                          普通用户个人保留天数上限（0 = 不限制，最小 3 天，默认 0）
                        </label>
                        <input
                          type="number"
                          min={0}
                          max={3650}
                          value={form.max_user_retention_days ?? '0'}
                          onChange={(e) => setVal('max_user_retention_days', e.target.value)}
                          className="w-full rounded-lg border border-stone-300 px-3 py-2 sm:w-64 dark:border-zinc-700 dark:bg-zinc-800"
                        />
                        <p className="mt-1 text-[11px] text-stone-400">
                          大于 0 时限制普通用户（含个人覆盖设置）的最大保留天数，且禁止其设为 0（不清理）。
                        </p>
                      </div>
                      <div className="flex flex-col justify-center gap-2 sm:col-span-2">
                        <label className="flex cursor-pointer items-center gap-2">
                          <input
                            type="checkbox"
                            checked={form.archive_all_media !== 'false'}
                            onChange={(e) => setVal('archive_all_media', String(e.target.checked))}
                          />
                          <span>所有新文章与抓全文后的图片自动下载为本地内链（推荐，防源站删图）</span>
                        </label>
                        <label className="flex cursor-pointer items-center gap-2">
                          <input
                            type="checkbox"
                            checked={form.archive_media_on_save === 'true'}
                            onChange={(e) => setVal('archive_media_on_save', String(e.target.checked))}
                          />
                          <span>加入稍后阅读或打标签时补全缺失配图</span>
                        </label>
                        <label className="flex cursor-pointer items-center gap-2">
                          <input
                            type="checkbox"
                            checked={form.backup_enabled === 'true'}
                            onChange={(e) => setVal('backup_enabled', String(e.target.checked))}
                          />
                          <span>启用每日 SQLite 一致性热备份</span>
                        </label>
                      </div>
                    </div>
                    <div className="flex flex-wrap items-center gap-3">
                      <button
                        type="submit"
                        disabled={saving}
                        className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-4 py-2 text-sm font-medium text-white hover:bg-teal-700"
                      >
                        <Save className="h-4 w-4" />
                        保存策略
                      </button>
                      <button
                        type="button"
                        onClick={handleRunPruneNow}
                        disabled={pruning}
                        className="inline-flex items-center gap-1.5 rounded-xl border border-stone-300 px-4 py-2 text-sm font-medium text-stone-700 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-200 dark:hover:bg-zinc-800"
                      >
                        {pruning ? <Loader2 className="h-4 w-4 animate-spin" /> : <Trash2 className="h-4 w-4" />}
                        立即执行清理与图片回收
                      </button>
                    </div>
                  </form>

                  {/* Global SQLite Backup List */}
                  <div className="rounded-2xl border border-stone-200 bg-white p-5 dark:border-zinc-800 dark:bg-zinc-900">
                    <div className="mb-3 flex items-center justify-between">
                      <div>
                        <h2 className="flex items-center gap-2 text-base font-semibold">
                          <Database className="h-4 w-4 text-teal-600" />
                          全站 SQLite 热备份快照
                        </h2>
                        <p className="text-xs text-stone-500">建议配合 NAS 的同步备份功能将 backups 目录同步至网盘实现 3-2-1 备份。</p>
                      </div>
                      <button
                        type="button"
                        onClick={handleCreateBackup}
                        disabled={creatingBackup}
                        className="inline-flex items-center gap-1.5 rounded-xl bg-stone-900 px-3.5 py-2 text-xs font-medium text-white hover:bg-stone-800 dark:bg-zinc-100 dark:text-zinc-900 dark:hover:bg-zinc-200"
                      >
                        {creatingBackup ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Plus className="h-3.5 w-3.5" />}
                        立即备份
                      </button>
                    </div>

                    {backups.length === 0 ? (
                      <p className="py-6 text-center text-sm text-stone-400">暂无备份记录，点击右上角「立即备份」生成首份快照。</p>
                    ) : (
                      <div className="divide-y divide-stone-100 dark:divide-zinc-800">
                        {backups.map((b) => (
                          <div key={b.id} className="flex items-center justify-between py-2.5 text-sm">
                            <div>
                              <div className="font-mono text-xs font-medium">{b.filename}</div>
                              <div className="text-xs text-stone-500">
                                {new Date(b.created_at).toLocaleString('zh-CN')} · {formatBytes(b.size_bytes)} ·{' '}
                                {b.trigger_type === 'auto' ? '自动备份' : '手动备份'}
                              </div>
                            </div>
                            <div className="flex items-center gap-2">
                              <a
                                href={`/api/backups/${encodeURIComponent(b.filename)}/download`}
                                download={b.filename}
                                onClick={(e) =>
                                  handleDesktopDownload(
                                    e,
                                    `/api/backups/${encodeURIComponent(b.filename)}/download`,
                                    b.filename,
                                  )
                                }
                                className="inline-flex items-center gap-1 rounded-lg border border-stone-200 px-2.5 py-1 text-xs hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800"
                              >
                                <Download className="h-3.5 w-3.5" />
                                下载
                              </a>
                              <button
                                type="button"
                                onClick={() => handleDeleteBackup(b.filename)}
                                className="rounded-lg p-1.5 text-stone-400 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-950/30"
                              >
                                <Trash2 className="h-3.5 w-3.5" />
                              </button>
                            </div>
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                </>
              )}
            </>
  )
}

function StatCard({ label, value, sub }: { label: string; value: string; sub: string }) {
  return (
    <div className="rounded-2xl border border-stone-200 bg-white p-4 dark:border-zinc-800 dark:bg-zinc-900">
      <div className="text-xs text-stone-500 dark:text-zinc-400">{label}</div>
      <div className="mt-1 text-xl font-bold text-stone-900 dark:text-zinc-100">{value}</div>
      <div className="mt-0.5 text-[11px] text-stone-400">{sub}</div>
    </div>
  )
}

