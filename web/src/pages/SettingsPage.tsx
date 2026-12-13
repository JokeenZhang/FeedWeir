import {
  ArrowLeft,
  Ban,
  CheckCircle2,
  Database,
  Download,
  FileArchive,
  HardDrive,
  KeyRound,
  Loader2,
  Plus,
  RefreshCw,
  Save,
  ShieldCheck,
  Trash2,
  UserPlus,
  Users,
} from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { api } from '../api/client'
import { downloadAuthenticatedFile, isDesktopApp, isMacDesktopApp } from '../platform/bridge'
import type { AdminUser, BackupRecord, SettingsMap, StorageStats, User } from '../types'
import { formatBytes } from '../utils/viewConfig'

interface Props {
  user: User
  settings: SettingsMap
  onBack: () => void
  onSettingsUpdated: (next: SettingsMap) => void
}

type Section = 'safety' | 'reader' | 'fetcher' | 'users' | 'account'

const USER_SETTING_KEYS = [
  'theme',
  'font_size',
  'font_family',
  'line_height',
  'content_width',
  'lazy_load_images',
  'hide_toolbar_on_scroll',
  'click_to_page',
  'wrap_code_blocks',
  'show_feed_icons',
  'custom_css',
  'default_read_mode',
] as const

const GLOBAL_SETTING_KEYS = [
  'proxy_url',
  'renderer_url',
  'renderer_token',
  'default_refresh_min',
  'retention_days',
  'unread_retention_days',
  'archive_all_media',
  'archive_media_on_save',
  'backup_enabled',
  'backup_hour',
  'backup_keep_count',
] as const

export function SettingsPage({ user, settings, onBack, onSettingsUpdated }: Props) {
  const isAdmin = user.role === 'admin'
  const [section, setSection] = useState<Section>('safety')
  const [form, setForm] = useState<SettingsMap>(settings)
  const [saving, setSaving] = useState(false)
  const [notice, setNotice] = useState('')
  const [backups, setBackups] = useState<BackupRecord[]>([])
  const [stats, setStats] = useState<StorageStats | null>(null)
  const [creatingBackup, setCreatingBackup] = useState(false)
  const [pruning, setPruning] = useState(false)

  // Admin user management state
  const [users, setUsers] = useState<AdminUser[]>([])
  const [newUsername, setNewUsername] = useState('')
  const [newUserPwd, setNewUserPwd] = useState('')
  const [newUserRole, setNewUserRole] = useState<'user' | 'admin'>('user')
  const [creatingUser, setCreatingUser] = useState(false)

  const [curPwd, setCurPwd] = useState('')

  const handleDesktopDownload = (e: React.MouseEvent, path: string, suggestedFilename: string) => {
    if (!isDesktopApp()) return
    e.preventDefault()
    void downloadAuthenticatedFile(path, suggestedFilename)
      .then((saved) => {
        if (saved) setNotice(`已保存 ${suggestedFilename}`)
      })
      .catch((err) => setNotice((err as Error).message))
  }
  const [newPwd, setNewPwd] = useState('')

  useEffect(() => {
    setForm(settings)
  }, [settings])

  const loadSafetyData = useCallback(async () => {
    try {
      if (isAdmin) {
        const res = await api.listBackups()
        setBackups(res.backups)
        setStats(res.stats)
      } else {
        const res = await api.getMyStats()
        setStats(res.stats)
      }
    } catch (err) {
      setNotice((err as Error).message || '加载统计或备份信息失败')
    }
  }, [isAdmin])

  const loadUsers = useCallback(async () => {
    if (!isAdmin) return
    try {
      const res = await api.listUsers()
      setUsers(res.users)
    } catch (err) {
      setNotice((err as Error).message)
    }
  }, [isAdmin])

  useEffect(() => {
    void loadSafetyData()
    if (isAdmin) {
      void loadUsers()
    }
  }, [isAdmin, loadSafetyData, loadUsers])

  const saveFormKeys = async (keys: readonly string[]) => {
    setSaving(true)
    setNotice('')
    try {
      const payload: SettingsMap = {}
      for (const k of keys) {
        if (form[k] !== undefined) payload[k] = form[k]
      }
      const res = await api.updateSettings(payload)
      onSettingsUpdated(res.settings)
      setNotice('配置已保存')
    } catch (err) {
      setNotice((err as Error).message)
    } finally {
      setSaving(false)
    }
  }

  const handleCreateBackup = async () => {
    setCreatingBackup(true)
    setNotice('')
    try {
      const rec = await api.createBackup()
      setNotice(`已生成一致性热备份：${rec.filename}`)
      await loadSafetyData()
    } catch (err) {
      setNotice((err as Error).message)
    } finally {
      setCreatingBackup(false)
    }
  }

  const handleDeleteBackup = async (filename: string) => {
    if (!window.confirm(`确定删除备份文件 ${filename} 吗？`)) return
    setNotice('')
    try {
      await api.deleteBackup(filename)
      setNotice(`已删除备份文件：${filename}`)
      await loadSafetyData()
    } catch (err) {
      setNotice((err as Error).message || '删除备份失败')
    }
  }

  const handleRunPruneNow = async () => {
    setPruning(true)
    setNotice('')
    try {
      const res = await api.runMaintenancePrune()
      setNotice(`清理完成：清除过期文章 ${res.pruned_entries} 篇，回收无引用图片 ${res.removed_assets} 个`)
      await loadSafetyData()
    } catch (err) {
      setNotice((err as Error).message || '执行清理失败')
    } finally {
      setPruning(false)
    }
  }

  const handleCreateUser = async (e: React.FormEvent) => {
    e.preventDefault()
    setCreatingUser(true)
    setNotice('')
    try {
      const res = await api.createUser(newUsername, newUserPwd, newUserRole)
      setNewUsername('')
      setNewUserPwd('')
      setNewUserRole('user')
      setNotice(`已创建用户：${res.user.username}`)
      await loadUsers()
    } catch (err) {
      setNotice((err as Error).message)
    } finally {
      setCreatingUser(false)
    }
  }

  const handleToggleUserRole = async (target: AdminUser) => {
    const nextRole = target.role === 'admin' ? 'user' : 'admin'
    const actionLabel = nextRole === 'admin' ? '设为管理员' : '降为普通用户'
    if (!window.confirm(`确定将用户「${target.username}」${actionLabel}吗？`)) return
    setNotice('')
    try {
      await api.updateUser(target.id, { role: nextRole })
      setNotice(`已将「${target.username}」${actionLabel}`)
      await loadUsers()
    } catch (err) {
      setNotice((err as Error).message)
    }
  }

  const handleToggleUserDisabled = async (target: AdminUser) => {
    const next = !target.disabled
    const actionLabel = next ? '禁用' : '启用'
    if (next && !window.confirm(`确定禁用用户「${target.username}」吗？其当前登录会话将立即失效。`)) return
    setNotice('')
    try {
      await api.updateUser(target.id, { disabled: next })
      setNotice(`已${actionLabel}用户：${target.username}`)
      await loadUsers()
    } catch (err) {
      setNotice((err as Error).message)
    }
  }

  const handleResetUserPassword = async (target: AdminUser) => {
    const pwd = window.prompt(`为「${target.username}」设置新密码（6-72 字节）：`)
    if (!pwd) return
    setNotice('')
    try {
      await api.updateUser(target.id, { new_password: pwd })
      setNotice(`已重置「${target.username}」密码，对方需使用新密码重新登录`)
    } catch (err) {
      setNotice((err as Error).message)
    }
  }

  const handleDeleteUser = async (target: AdminUser) => {
    if (!window.confirm(`确定永久删除用户「${target.username}」及其名下所有订阅、文章与标签吗？此操作不可恢复。`)) {
      return
    }
    setNotice('')
    try {
      await api.deleteUser(target.id)
      setNotice(`已删除用户：${target.username}`)
      await loadUsers()
    } catch (err) {
      setNotice((err as Error).message)
    }
  }

  const handleChangePwd = async (e: React.FormEvent) => {
    e.preventDefault()
    setNotice('')
    try {
      await api.changePassword(curPwd, newPwd)
      setCurPwd('')
      setNewPwd('')
      setNotice('密码修改成功')
    } catch (err) {
      setNotice((err as Error).message)
    }
  }

  const setVal = (key: string, value: string) => setForm((prev) => ({ ...prev, [key]: value }))

  const navItems = [
    { id: 'safety' as const, label: isAdmin ? '数据安全中心' : '个人数据与导出', Icon: ShieldCheck },
    { id: 'reader' as const, label: '阅读与墨水屏', Icon: FileArchive },
    ...(isAdmin
      ? [
          { id: 'users' as const, label: '用户管理', Icon: Users },
          { id: 'fetcher' as const, label: '抓取与代理', Icon: RefreshCw },
        ]
      : []),
    { id: 'account' as const, label: '账号密码', Icon: KeyRound },
  ]

  return (
    <div className="flex h-full min-h-0 w-full flex-1 flex-col bg-stone-50 dark:bg-zinc-950">
      <header
        data-tauri-drag-region={isMacDesktopApp() ? '' : undefined}
        className={`flex h-14 shrink-0 items-center justify-between border-b border-stone-200 bg-white px-4 dark:border-zinc-800 dark:bg-zinc-900 ${
          isMacDesktopApp() ? 'pl-[80px]' : ''
        }`}
      >
        <div className="flex items-center gap-3">
          <button
            type="button"
            onClick={onBack}
            className="inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-sm font-medium text-stone-700 hover:bg-stone-100 dark:text-zinc-200 dark:hover:bg-zinc-800"
          >
            <ArrowLeft className="h-4 w-4" />
            返回阅读器
          </button>
          <span className="text-sm font-semibold text-stone-400">/</span>
          <h1 className="text-base font-semibold">
            {isAdmin ? '系统设置与数据安全中心' : `个人设置 (${user.username})`}
          </h1>
        </div>
        {notice && (
          <span className="rounded-lg bg-teal-50 px-3 py-1 text-xs font-medium text-teal-700 dark:bg-teal-950 dark:text-teal-300">
            {notice}
          </span>
        )}
      </header>

      <div className="mx-auto flex w-full max-w-5xl flex-1 flex-col gap-6 overflow-y-auto p-4 md:flex-row md:p-6">
        {/* Left Nav */}
        <nav className="flex shrink-0 flex-wrap gap-1 md:w-52 md:flex-col">
          {navItems.map(({ id, label, Icon }) => (
            <button
              key={id}
              type="button"
              onClick={() => setSection(id)}
              className={`flex items-center gap-2.5 rounded-xl px-3.5 py-2.5 text-left text-sm font-medium transition ${
                section === id
                  ? 'bg-teal-600 text-white shadow-sm'
                  : 'text-stone-600 hover:bg-stone-200/70 dark:text-zinc-300 dark:hover:bg-zinc-800'
              }`}
            >
              <Icon className="h-4 w-4" />
              {label}
            </button>
          ))}
        </nav>

        {/* Right Panel */}
        <div className="flex-1 space-y-6">
          {section === 'safety' && (
            <>
              {/* Stats Grid */}
              {stats && (
                <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                  {isAdmin ? (
                    <>
                      <StatCard label="SQLite 主库" value={formatBytes(stats.db_bytes)} sub={`${stats.entry_count} 篇文章`} />
                      <StatCard label="全站受保护文章" value={String(stats.protected_count)} sub="稍后阅读/标签/永久归档免删" />
                      <StatCard label="本地图片资产" value={formatBytes(stats.assets_bytes)} sub={`${stats.assets_count} 个本地文件`} />
                      <StatCard label="热备份快照" value={String(stats.backups_count)} sub={formatBytes(stats.backups_bytes)} />
                    </>
                  ) : (
                    <>
                      <StatCard label="我的订阅源" value={String(stats.feed_count)} sub="独立订阅空间" />
                      <StatCard label="我的文章" value={String(stats.entry_count)} sub={`未读 ${stats.unread_count} 篇`} />
                      <StatCard label="受保护文章" value={String(stats.protected_count)} sub="稍后阅读/标签/永久归档免删" />
                      <StatCard label="已转内链文章" value={String(stats.media_archived_count)} sub="配图已存本地" />
                    </>
                  )}
                </div>
              )}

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
                    onClick={(e) => handleDesktopDownload(e, '/api/opml/export', 'feedweir-subscriptions.opml')}
                    className="inline-flex items-center gap-2 rounded-xl border border-stone-300 px-4 py-2 text-sm font-medium hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800"
                  >
                    <Download className="h-4 w-4" />
                    导出我的订阅 OPML
                  </a>
                  <a
                    href="/api/export/archive"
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
                    <h2 className="text-base font-semibold">全站保留策略、图片内链与自动备份规则（管理员）</h2>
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
                        <p className="mt-1 text-[11px] text-stone-400">仅「稍后阅读」、带标签与手动「永久离线归档」的文章免于自动清理；清理文章时同步回收其独占的本地图片。</p>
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
                        className="inline-flex items-center gap-1.5 rounded-xl bg-stone-900 px-3.5 py-2 text-xs font-medium text-white hover:bg-stone-800 dark:bg-zinc-100 dark:text-zinc-900"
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
          )}

          {section === 'users' && isAdmin && (
            <>
              <form
                onSubmit={handleCreateUser}
                className="space-y-4 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900"
              >
                <h2 className="flex items-center gap-2 text-base font-semibold">
                  <UserPlus className="h-4 w-4 text-teal-600" />
                  创建新用户（不开放公开注册）
                </h2>
                <div className="grid gap-3 sm:grid-cols-3">
                  <div>
                    <label className="mb-1 block text-xs text-stone-500">用户名（2-64位）</label>
                    <input
                      type="text"
                      required
                      minLength={2}
                      maxLength={64}
                      value={newUsername}
                      onChange={(e) => setNewUsername(e.target.value)}
                      placeholder="例如 family1"
                      className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                    />
                  </div>
                  <div>
                    <label className="mb-1 block text-xs text-stone-500">初始密码（至少6位）</label>
                    <input
                      type="password"
                      required
                      minLength={6}
                      maxLength={72}
                      value={newUserPwd}
                      onChange={(e) => setNewUserPwd(e.target.value)}
                      className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                    />
                  </div>
                  <div>
                    <label className="mb-1 block text-xs text-stone-500">角色权限</label>
                    <select
                      value={newUserRole}
                      onChange={(e) => setNewUserRole(e.target.value as 'user' | 'admin')}
                      className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                    >
                      <option value="user">普通用户（独立阅读空间）</option>
                      <option value="admin">管理员</option>
                    </select>
                  </div>
                </div>
                <button
                  type="submit"
                  disabled={creatingUser}
                  className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-4 py-2 font-medium text-white hover:bg-teal-700 disabled:opacity-50"
                >
                  {creatingUser ? <Loader2 className="h-4 w-4 animate-spin" /> : <UserPlus className="h-4 w-4" />}
                  创建账号
                </button>
              </form>

              <div className="rounded-2xl border border-stone-200 bg-white p-5 dark:border-zinc-800 dark:bg-zinc-900">
                <h2 className="mb-3 text-base font-semibold">用户列表 ({users.length})</h2>
                <div className="divide-y divide-stone-100 dark:divide-zinc-800">
                  {users.map((u) => {
                    const isSelf = u.id === user.id
                    return (
                      <div key={u.id} className="flex flex-wrap items-center justify-between gap-3 py-3 text-sm">
                        <div>
                          <div className="flex items-center gap-2">
                            <span className="font-medium">{u.username}</span>
                            <span
                              className={`rounded px-1.5 py-0.5 text-[11px] font-medium ${
                                u.role === 'admin'
                                  ? 'bg-teal-100 text-teal-800 dark:bg-teal-950 dark:text-teal-300'
                                  : 'bg-stone-100 text-stone-700 dark:bg-zinc-800 dark:text-zinc-300'
                              }`}
                            >
                              {u.role === 'admin' ? '管理员' : '普通用户'}
                            </span>
                            {u.disabled && (
                              <span className="rounded bg-red-100 px-1.5 py-0.5 text-[11px] font-medium text-red-700 dark:bg-red-950 dark:text-red-300">
                                已禁用
                              </span>
                            )}
                            {isSelf && <span className="text-xs text-stone-400">(当前登录)</span>}
                          </div>
                          <div className="mt-0.5 text-xs text-stone-500">
                            {u.feed_count} 个订阅 · {u.entry_count} 篇文章
                          </div>
                        </div>

                        <div className="flex items-center gap-1.5">
                          <button
                            type="button"
                            disabled={isSelf}
                            onClick={() => void handleToggleUserRole(u)}
                            className="rounded-lg border border-stone-200 px-2.5 py-1 text-xs hover:bg-stone-50 disabled:opacity-40 dark:border-zinc-700 dark:hover:bg-zinc-800"
                          >
                            {u.role === 'admin' ? '降为普通用户' : '设为管理员'}
                          </button>
                          <button
                            type="button"
                            onClick={() => void handleResetUserPassword(u)}
                            className="rounded-lg border border-stone-200 px-2.5 py-1 text-xs hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800"
                          >
                            重置密码
                          </button>
                          <button
                            type="button"
                            disabled={isSelf}
                            onClick={() => void handleToggleUserDisabled(u)}
                            className="inline-flex items-center gap-1 rounded-lg border border-stone-200 px-2.5 py-1 text-xs hover:bg-stone-50 disabled:opacity-40 dark:border-zinc-700 dark:hover:bg-zinc-800"
                          >
                            {u.disabled ? (
                              <>
                                <CheckCircle2 className="h-3.5 w-3.5 text-emerald-600" />
                                启用
                              </>
                            ) : (
                              <>
                                <Ban className="h-3.5 w-3.5 text-amber-600" />
                                禁用
                              </>
                            )}
                          </button>
                          <button
                            type="button"
                            disabled={isSelf || u.role === 'admin'}
                            onClick={() => void handleDeleteUser(u)}
                            title={u.role === 'admin' ? '管理员不可直接删除' : '删除用户'}
                            className="rounded-lg p-1.5 text-stone-400 hover:bg-red-50 hover:text-red-600 disabled:opacity-30 dark:hover:bg-red-950/30"
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </button>
                        </div>
                      </div>
                    )
                  })}
                </div>
              </div>
            </>
          )}

          {section === 'reader' && (
            <form
              onSubmit={(e) => {
                e.preventDefault()
                void saveFormKeys(USER_SETTING_KEYS)
              }}
              className="space-y-4 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900"
            >
              <h2 className="text-base font-semibold">个人阅读器与墨水屏选项</h2>
              <div className="grid gap-4 sm:grid-cols-3">
                <div>
                  <label className="mb-1 block text-xs text-stone-500">默认阅读模式</label>
                  <select
                    value={form.default_read_mode ?? 'feed'}
                    onChange={(e) => setVal('default_read_mode', e.target.value)}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="feed">订阅源文本（默认）</option>
                    <option value="fulltext">自动加载网页全文</option>
                    <option value="embed">内嵌源网页</option>
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">外观主题</label>
                  <select
                    value={form.theme ?? 'auto'}
                    onChange={(e) => setVal('theme', e.target.value)}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="auto">跟随系统</option>
                    <option value="light">浅色模式</option>
                    <option value="sepia">护眼纸质</option>
                    <option value="dark">深色模式</option>
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">正文字体</label>
                  <select
                    value={form.font_family ?? 'sans'}
                    onChange={(e) => setVal('font_family', e.target.value)}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="sans">系统无衬线</option>
                    <option value="serif">衬线阅读体</option>
                    <option value="mono">等宽字体</option>
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">默认字号 (px)</label>
                  <input
                    type="number"
                    min={13}
                    max={28}
                    value={form.font_size ?? '17'}
                    onChange={(e) => setVal('font_size', e.target.value)}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">行高</label>
                  <select
                    value={form.line_height ?? '1.78'}
                    onChange={(e) => setVal('line_height', e.target.value)}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="1.5">紧凑 (1.5)</option>
                    <option value="1.78">舒适 (1.78)</option>
                    <option value="2.0">宽松 (2.0)</option>
                    <option value="2.2">超宽 (2.2)</option>
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">版心宽度 (px)</label>
                  <select
                    value={form.content_width ?? '720'}
                    onChange={(e) => setVal('content_width', e.target.value)}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="620">窄版 (620px)</option>
                    <option value="720">标准 (720px)</option>
                    <option value="880">宽版 (880px)</option>
                  </select>
                </div>
              </div>

              <div className="space-y-2.5 pt-1">
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.show_feed_icons !== 'false'}
                    onChange={(e) => setVal('show_feed_icons', String(e.target.checked))}
                  />
                  <span>列表显示订阅源图标</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.lazy_load_images !== 'false'}
                    onChange={(e) => setVal('lazy_load_images', String(e.target.checked))}
                  />
                  <span>启用图像按需懒加载</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.hide_toolbar_on_scroll !== 'false'}
                    onChange={(e) => setVal('hide_toolbar_on_scroll', String(e.target.checked))}
                  />
                  <span>向下滚动正文时隐藏顶部工具栏</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.click_to_page === 'true'}
                    onChange={(e) => setVal('click_to_page', String(e.target.checked))}
                  />
                  <span>单击页面翻页（墨水屏/电纸书推荐开启）</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.wrap_code_blocks !== 'false'}
                    onChange={(e) => setVal('wrap_code_blocks', String(e.target.checked))}
                  />
                  <span>代码块自动换行</span>
                </label>
              </div>

              <div>
                <label className="mb-1 block text-xs text-stone-500">自定义阅读区 CSS</label>
                <textarea
                  rows={5}
                  value={form.custom_css ?? ''}
                  onChange={(e) => setVal('custom_css', e.target.value)}
                  placeholder=".feedweir-prose { max-width: 720px; letter-spacing: 0.01em; }"
                  className="w-full rounded-xl border border-stone-300 p-3 font-mono text-xs dark:border-zinc-700 dark:bg-zinc-800"
                />
              </div>

              <button
                type="submit"
                disabled={saving}
                className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-4 py-2 font-medium text-white hover:bg-teal-700"
              >
                <Save className="h-4 w-4" />
                保存阅读设置
              </button>
            </form>
          )}

          {section === 'fetcher' && isAdmin && (
            <form
              onSubmit={(e) => {
                e.preventDefault()
                void saveFormKeys(GLOBAL_SETTING_KEYS)
              }}
              className="space-y-4 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900"
            >
              <h2 className="text-base font-semibold">全站抓取调度与代理设置（管理员）</h2>
              <div>
                <label className="mb-1 block text-xs text-stone-500">
                  全局代理地址（可选，支持 http:// / https:// / socks5://）
                </label>
                <input
                  type="text"
                  value={form.proxy_url ?? ''}
                  onChange={(e) => setVal('proxy_url', e.target.value)}
                  placeholder="http://192.168.1.2:7890"
                  className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                />
                <p className="mt-1 text-[11px] text-stone-400">
                  勾选了「优先通过全局代理」的订阅源会直接走此代理；其余订阅源在直连超时、被墙或遇到 403/5xx 时也会自动回退此代理重试一次（覆盖 RSS、全文与图片下载）。
                </p>
              </div>
              <div className="grid gap-4 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-xs text-stone-500">
                    外部 JS 渲染服务地址（可选，兼容 Firecrawl /v1/scrape）
                  </label>
                  <input
                    type="text"
                    value={form.renderer_url ?? ''}
                    onChange={(e) => setVal('renderer_url', e.target.value)}
                    placeholder="http://127.0.0.1:3002/v1/scrape"
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  />
                  <p className="mt-1 text-[11px] text-stone-400">
                    默认留空保持零浏览器开销；仅当普通 HTTP 全文抓取失败时回退调用。
                  </p>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">外部渲染服务 Bearer Token（可选）</label>
                  <input
                    type="password"
                    value={form.renderer_token ?? ''}
                    onChange={(e) => setVal('renderer_token', e.target.value)}
                    placeholder="无认证要求留空即可"
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  />
                </div>
              </div>
              <div>
                <label className="mb-1 block text-xs text-stone-500">默认刷新间隔（分钟）</label>
                <input
                  type="number"
                  min={5}
                  max={1440}
                  value={form.default_refresh_min ?? '30'}
                  onChange={(e) => setVal('default_refresh_min', e.target.value)}
                  className="w-48 rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                />
              </div>
              <button
                type="submit"
                disabled={saving}
                className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-4 py-2 font-medium text-white hover:bg-teal-700"
              >
                <Save className="h-4 w-4" />
                保存抓取配置
              </button>
            </form>
          )}

          {section === 'account' && (
            <form
              onSubmit={handleChangePwd}
              className="space-y-4 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900"
            >
              <h2 className="text-base font-semibold">修改当前账号密码 ({user.username})</h2>
              <div className="max-w-sm space-y-3">
                <div>
                  <label className="mb-1 block text-xs text-stone-500">当前密码</label>
                  <input
                    type="password"
                    required
                    value={curPwd}
                    onChange={(e) => setCurPwd(e.target.value)}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">新密码（至少 6 位）</label>
                  <input
                    type="password"
                    required
                    minLength={6}
                    value={newPwd}
                    onChange={(e) => setNewPwd(e.target.value)}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  />
                </div>
                <button
                  type="submit"
                  className="rounded-xl bg-teal-600 px-4 py-2 font-medium text-white hover:bg-teal-700"
                >
                  更新密码
                </button>
              </div>
            </form>
          )}
        </div>
      </div>
    </div>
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
