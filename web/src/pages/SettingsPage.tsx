import {
  BookOpen,
  KeyRound,
  Loader2,
  MessageSquarePlus,
  Palette,
  RefreshCw,
  Search,
  ShieldCheck,
  Sparkles,
  Users,
  X,
} from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from '../api/client'
import { ActionDialog, type ActionDialogConfig } from '../components/ActionDialog'
import { ClipperSettingsCard } from '../components/ClipperSettingsCard'
import { McpSettingsPanel } from '../components/McpSettingsPanel'
import { SettingsAccountSection } from '../components/settings/SettingsAccountSection'
import { SettingsFetcherSection } from '../components/settings/SettingsFetcherSection'
import { SettingsReaderSection } from '../components/settings/SettingsReaderSection'
import { SettingsSafetySection } from '../components/settings/SettingsSafetySection'
import { SettingsThemeSection } from '../components/settings/SettingsThemeSection'
import { SettingsUsersSection } from '../components/settings/SettingsUsersSection'
import { GLOBAL_RETENTION_KEYS, GLOBAL_SETTING_KEYS, USER_RETENTION_KEYS } from '../components/settings/constants'
import { SiYuanSettingsCard } from '../components/SiYuanSettingsCard'
import { VectorSettingsCard } from '../components/VectorSettingsCard'
import {
  type ClientVersionInfo,
  downloadAuthenticatedFile,
  getClientVersionInfo,
  getWebAppVersion,
  isDesktopApp,
  isMacDesktopApp,
} from '../platform/bridge'
import { resolveThemeState } from '../themes/presets'
import type {
  AdminUser,
  BackupRecord,
  Feed,
  ProxyTestResult,
  RetentionPolicy,
  SettingsMap,
  StorageStats,
  User,
  WebDAVAssetScope,
  WebDAVBackupFile,
  WebDAVMode,
} from '../types'
import { formatBytes } from '../utils/viewConfig'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'


export type SettingsSection = 'safety' | 'theme' | 'reader' | 'ai' | 'fetcher' | 'users' | 'account'

interface Props {
  user: User
  settings: SettingsMap
  prefersDark?: boolean
  initialSection?: SettingsSection
  disableEsc?: boolean
  onBack: () => void
  onCommitSettings: (patch: SettingsMap) => Promise<SettingsMap>
  onFeedsChanged?: () => void
  onLogout?: () => void
  onOpenFeedback?: () => void
  desktopCloseToTray?: boolean
  onToggleCloseToTray?: (next: boolean) => Promise<void> | void
  connectionLabel?: string
}

interface SettingsSearchEntry {
  id: string
  label: string
  sectionLabel: string
  keywords: string
  target: SettingsSection
  adminOnly?: boolean
}

const SETTINGS_SEARCH_INDEX: ReadonlyArray<SettingsSearchEntry> = [
  { id: 'theme-mode', label: '浅色 / 深色与 32 套主题', sectionLabel: '外观与纸面', keywords: '主题 配色 深色 浅色 跟随系统 theme', target: 'theme' },
  { id: 'paper-theme', label: '独立阅读纸面配色', sectionLabel: '外观与纸面', keywords: '纸面 暖沙 护眼 正文 背景 paper', target: 'theme' },
  { id: 'eink-mode', label: '电子墨水屏模式', sectionLabel: '外观与纸面', keywords: '墨水屏 eink 黑白 高对比度', target: 'theme' },
  { id: 'custom-css', label: '自定义阅读 CSS', sectionLabel: '外观与纸面', keywords: 'css 样式 自定义', target: 'theme' },
  { id: 'typography', label: '字号、字体、行距与栏宽', sectionLabel: '阅读与排版', keywords: '字号 字体 行高 宽度 衬线 等宽', target: 'reader' },
  { id: 'toolbar-pins', label: '阅读器顶栏固定按钮', sectionLabel: '阅读与排版', keywords: '顶栏 固定 按钮 pin 槽位 tts 分享', target: 'reader' },
  { id: 'scroll-chrome', label: '滚动隐藏工具栏与目录', sectionLabel: '阅读与排版', keywords: '滚动 隐藏 工具栏 目录 进度条 批注 边注', target: 'reader' },
  { id: 'start-page', label: '默认启动页面', sectionLabel: '阅读与排版', keywords: '启动页 首页 今日 全部 最近阅读 start', target: 'reader' },
  { id: 'infinite-scroll', label: '列表滚底自动加载', sectionLabel: '阅读与排版', keywords: '自动加载 翻页 分页 无限滚动', target: 'reader' },
  { id: 'ai-vector', label: '向量语义搜索与 Embedding', sectionLabel: 'AI、剪藏与集成', keywords: 'ai 向量 语义 embedding 搜索', target: 'ai' },
  { id: 'clipper', label: '浏览器剪藏与令牌', sectionLabel: 'AI、剪藏与集成', keywords: '剪藏 clipper 浏览器 扩展', target: 'ai' },
  { id: 'siyuan', label: '思源笔记同步', sectionLabel: 'AI、剪藏与集成', keywords: '思源 siyuan 笔记 同步', target: 'ai' },
  { id: 'mcp', label: 'MCP 接口与读写权限', sectionLabel: 'AI、剪藏与集成', keywords: 'mcp api 助手 读写', target: 'ai' },
  { id: 'retention', label: '文章保留天数与自动清理', sectionLabel: '数据与备份', keywords: '保留 清理 过期 天数 永久珍藏 媒体', target: 'safety' },
  { id: 'backup-webdav', label: '备份、WebDAV 与便携导出', sectionLabel: '数据与备份', keywords: '备份 webdav 导出 zip opml 恢复', target: 'safety' },
  { id: 'network-recovery', label: '网络恢复与历史补图', sectionLabel: '数据与备份', keywords: '恢复 补图 诊断 日志 抓取失败', target: 'safety' },
  { id: 'proxy-clash', label: '抓取代理、Clash 与渲染服务', sectionLabel: '抓取与代理', keywords: '代理 proxy clash playwright 刷新', target: 'fetcher', adminOnly: true },
  { id: 'users', label: '用户管理与配额', sectionLabel: '用户管理', keywords: '用户 账号 管理员 密码 配额', target: 'users', adminOnly: true },
  { id: 'account', label: '修改密码、退出与客户端信息', sectionLabel: '账号与客户端', keywords: '密码 退出 版本 客户端 托盘', target: 'account' },
]

export function SettingsPage({
  user,
  settings,
  prefersDark: prefersDarkProp,
  initialSection = 'safety',
  disableEsc = false,
  onBack,
  onCommitSettings,
  onFeedsChanged,
  onLogout,
  onOpenFeedback,
  desktopCloseToTray = true,
  onToggleCloseToTray,
  connectionLabel,
}: Props) {
  const isAdmin = user.role === 'admin'
  const [clientVersion, setClientVersion] = useState<ClientVersionInfo>(() => ({
    platform: isDesktopApp() ? 'desktop' : 'web',
    label: isDesktopApp() ? '桌面端' : 'Web 端',
    version: getWebAppVersion(),
  }))
  const [section, setSection] = useState<SettingsSection>(initialSection)
  const [settingsSearch, setSettingsSearch] = useState('')
  const [form, setForm] = useState<SettingsMap>(settings)
  const [saving, setSaving] = useState(false)
  const [savingTheme, setSavingTheme] = useState(false)
  const [savingReader, setSavingReader] = useState(false)
  const [savingMcpWrite, setSavingMcpWrite] = useState(false)
  const [notice, setNotice] = useState<{ kind: 'info' | 'error'; message: string } | null>(null)
  const noticeTimerRef = useRef<number | null>(null)
  const fontSizeTimerRef = useRef<number | null>(null)
  const [dialogConfig, setDialogConfig] = useState<ActionDialogConfig | null>(null)
  const themePatchSeqRef = useRef(0)
  const readerPatchSeqRef = useRef(0)
  const settingsFormMergeSeqRef = useRef(0)
  const dialogCardRef = useRef<HTMLDivElement | null>(null)
  const wdRestoreCardRef = useRef<HTMLDivElement | null>(null)
  const dirtyKeysRef = useRef<Set<string>>(new Set())
  const settingsRef = useRef(settings)
  settingsRef.current = settings
  const formRef = useRef(form)
  formRef.current = form

  useModalFocusTrap(dialogCardRef, true)

  const clearNotice = useCallback(() => {
    if (noticeTimerRef.current !== null) {
      window.clearTimeout(noticeTimerRef.current)
      noticeTimerRef.current = null
    }
    setNotice(null)
  }, [])

  const showNotice = useCallback((kind: 'info' | 'error', message: string) => {
    if (noticeTimerRef.current !== null) {
      window.clearTimeout(noticeTimerRef.current)
    }
    setNotice({ kind, message })
    noticeTimerRef.current = window.setTimeout(
      () => {
        noticeTimerRef.current = null
        setNotice((cur) => (cur && cur.kind === kind && cur.message === message ? null : cur))
      },
      kind === 'error' ? 7000 : 4000,
    )
  }, [])

  const showInfo = useCallback((msg: string) => showNotice('info', msg), [showNotice])
  const showError = useCallback((msg: string) => showNotice('error', msg), [showNotice])
  const handleRecoveryNotice = useCallback(
    (kind: 'info' | 'error', msg: string) => showNotice(kind, msg),
    [showNotice],
  )

  useEffect(() => {
    let active = true
    void getClientVersionInfo().then((info) => {
      if (active) setClientVersion(info)
    })
    return () => {
      active = false
    }
  }, [])

  useEffect(() => {
    return () => {
      if (noticeTimerRef.current !== null) {
        window.clearTimeout(noticeTimerRef.current)
      }
      if (fontSizeTimerRef.current !== null) {
        window.clearTimeout(fontSizeTimerRef.current)
      }
    }
  }, [])
  const [backups, setBackups] = useState<BackupRecord[]>([])
  const [stats, setStats] = useState<StorageStats | null>(null)
  const [retentionPolicy, setRetentionPolicy] = useState<RetentionPolicy | null>(null)
  const [unsubscribedFeeds, setUnsubscribedFeeds] = useState<Feed[]>([])
  const [workingFeedIds, setWorkingFeedIds] = useState<Record<number, boolean>>({})
  const workingFeedIdsRef = useRef<Set<number>>(new Set())
  const [creatingBackup, setCreatingBackup] = useState(false)
  const [pruning, setPruning] = useState(false)
  const [pruningMy, setPruningMy] = useState(false)

  // WebDAV personal backup/restore state
  const [wdEnabled, setWdEnabled] = useState(false)
  const [wdUrl, setWdUrl] = useState('')
  const [wdUsername, setWdUsername] = useState('')
  const [wdPassword, setWdPassword] = useState('')
  const [wdHasPassword, setWdHasPassword] = useState(false)
  const [wdClearPassword, setWdClearPassword] = useState(false)
  const [wdPath, setWdPath] = useState('/FeedWeir')
  const [wdMode, setWdMode] = useState<WebDAVMode>('profile')
  const [wdAssetScope, setWdAssetScope] = useState<WebDAVAssetScope>('protected')
  const [wdKeepCount, setWdKeepCount] = useState('10')
  const [wdLastBackupAt, setWdLastBackupAt] = useState('')
  const [wdLastError, setWdLastError] = useState('')
  const [wdFiles, setWdFiles] = useState<WebDAVBackupFile[]>([])
  const [wdFilesLoaded, setWdFilesLoaded] = useState(false)
  const [wdSaving, setWdSaving] = useState(false)
  const [wdTesting, setWdTesting] = useState(false)
  const [wdBackingUp, setWdBackingUp] = useState(false)
  const [wdLoadingFiles, setWdLoadingFiles] = useState(false)
  const [wdRestoringFile, setWdRestoringFile] = useState<string | null>(null)
  const [wdRestoreTarget, setWdRestoreTarget] = useState<WebDAVBackupFile | null>(null)
  const [wdRestartNotice, setWdRestartNotice] = useState<string | null>(null)
  useModalFocusTrap(wdRestoreCardRef, Boolean(wdRestoreTarget))
  const wdDirtyRef = useRef(false)
  const wdSavedRef = useRef<{
    enabled: boolean
    url: string
    username: string
    has_password: boolean
    path: string
    mode: WebDAVMode
    asset_scope: WebDAVAssetScope
    keep_count: string
  }>({
    enabled: false,
    url: '',
    username: '',
    has_password: false,
    path: '/FeedWeir',
    mode: 'profile',
    asset_scope: 'protected',
    keep_count: '10',
  })

  // Admin built-in Clash dirty tracking (UI & API state live in ClashProxyCard)
  const [clashDiscardSignal, setClashDiscardSignal] = useState(0)
  const clashDirtyRef = useRef(false)
  const handleClashDirtyChange = useCallback((dirty: boolean) => {
    clashDirtyRef.current = dirty
  }, [])

  // Admin proxy diagnostics state
  const [proxyTestUrl, setProxyTestUrl] = useState('https://cp.cloudflare.com/generate_204')
  const [testingProxy, setTestingProxy] = useState(false)
  const [proxyTestResult, setProxyTestResult] = useState<ProxyTestResult | null>(null)
  const [proxyTestError, setProxyTestError] = useState('')

  // Admin user management state
  const [users, setUsers] = useState<AdminUser[]>([])
  const [newUsername, setNewUsername] = useState('')
  const [newUserPwd, setNewUserPwd] = useState('')
  const [newUserRole, setNewUserRole] = useState<'user' | 'admin'>('user')
  const [creatingUser, setCreatingUser] = useState(false)

  const [curPwd, setCurPwd] = useState('')

  const [downloadingPath, setDownloadingPath] = useState('')
  const handleDesktopDownload = (e: React.MouseEvent, path: string, suggestedFilename: string) => {
    if (!isDesktopApp()) return
    e.preventDefault()
    if (downloadingPath) return
    setDownloadingPath(path)
    showInfo(`正在保存 ${suggestedFilename}…`)
    void downloadAuthenticatedFile(path, suggestedFilename)
      .then((saved) => {
        if (saved) showInfo(`已保存 ${suggestedFilename}`)
      })
      .catch((err) => showError((err as Error).message))
      .finally(() => setDownloadingPath(''))
  }
  const [newPwd, setNewPwd] = useState('')
  const [confirmNewPwd, setConfirmNewPwd] = useState('')
  const [changingPwd, setChangingPwd] = useState(false)

  const discardUnsavedChanges = useCallback(() => {
    if (fontSizeTimerRef.current !== null) {
      window.clearTimeout(fontSizeTimerRef.current)
      fontSizeTimerRef.current = null
    }
    dirtyKeysRef.current.clear()
    wdDirtyRef.current = false
    clashDirtyRef.current = false
    setForm({ ...settingsRef.current })
    const savedWd = wdSavedRef.current
    if (savedWd) {
      setWdEnabled(savedWd.enabled)
      setWdUrl(savedWd.url)
      setWdUsername(savedWd.username)
      setWdHasPassword(savedWd.has_password)
      setWdClearPassword(false)
      setWdPassword('')
      setWdPath(savedWd.path)
      setWdMode(savedWd.mode)
      setWdAssetScope(savedWd.asset_scope)
      setWdKeepCount(savedWd.keep_count)
    }
    clashDirtyRef.current = false
    setClashDiscardSignal((n) => n + 1)
  }, [])

  const runWithUnsavedGuard = useCallback(
    (proceed: () => void) => {
      if (dirtyKeysRef.current.size === 0 && !wdDirtyRef.current && !clashDirtyRef.current) {
        proceed()
        return
      }
      setDialogConfig({
        kind: 'confirm',
        title: '放弃未保存的更改？',
        description: '当前页面有尚未保存的表单修改，离开或切换标签页将丢失这些改动。',
        confirmLabel: '放弃并继续',
        danger: true,
        onConfirm: () => {
          discardUnsavedChanges()
          proceed()
        },
      })
    },
    [discardUnsavedChanges],
  )

  const handleRequestClose = useCallback(() => {
    runWithUnsavedGuard(onBack)
  }, [runWithUnsavedGuard, onBack])

  const handleSelectSection = useCallback(
    (next: SettingsSection) => {
      if (next === section) return
      runWithUnsavedGuard(() => {
        clearNotice()
        setSection(next)
      })
    },
    [section, runWithUnsavedGuard, clearNotice],
  )

  useEffect(() => {
    setForm((prev) => {
      const next: SettingsMap = { ...settings }
      dirtyKeysRef.current.forEach((k) => {
        if (prev[k] !== undefined) next[k] = prev[k]
      })
      return next
    })
  }, [settings])

  useEffect(() => {
    setSection(initialSection)
  }, [initialSection])

  useEffect(() => {
    if (disableEsc || dialogConfig) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing) {
        e.stopPropagation()
        e.stopImmediatePropagation()
        if (wdRestoreTarget) {
          if (!wdRestoringFile) setWdRestoreTarget(null)
          return
        }
        handleRequestClose()
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [disableEsc, dialogConfig, handleRequestClose, wdRestoreTarget, wdRestoringFile])

  const loadSafetyData = useCallback(async () => {
    try {
      const [safetyRes, unsubRes, wdRes] = await Promise.all([
        isAdmin ? api.listBackups() : api.getMyStats(),
        api.listUnsubscribedFeeds(),
        api.getWebDAVConfig().catch(() => null),
      ])
      if ('backups' in safetyRes && Array.isArray(safetyRes.backups)) {
        setBackups(safetyRes.backups as BackupRecord[])
      }
      setStats(safetyRes.stats)
      if (safetyRes.retention_policy) {
        setRetentionPolicy(safetyRes.retention_policy)
      }
      setUnsubscribedFeeds(unsubRes.feeds)
      if (wdRes?.config) {
        wdSavedRef.current = {
          enabled: wdRes.config.enabled,
          url: wdRes.config.url,
          username: wdRes.config.username,
          has_password: wdRes.config.has_password,
          path: wdRes.config.path || '/FeedWeir',
          mode: wdRes.config.mode,
          asset_scope: wdRes.config.asset_scope || 'protected',
          keep_count: String(wdRes.config.keep_count || 10),
        }
        if (!wdDirtyRef.current) {
          setWdEnabled(wdRes.config.enabled)
          setWdUrl(wdRes.config.url)
          setWdUsername(wdRes.config.username)
          setWdHasPassword(wdRes.config.has_password)
          setWdClearPassword(false)
          setWdPath(wdRes.config.path || '/FeedWeir')
          setWdMode(wdRes.config.mode)
          setWdAssetScope(wdRes.config.asset_scope || 'protected')
          setWdKeepCount(String(wdRes.config.keep_count || 10))
        }
        setWdLastBackupAt(wdRes.config.last_backup_at || '')
        setWdLastError(wdRes.config.last_error || '')
      }
    } catch (err) {
      showError((err as Error).message || '加载统计或备份信息失败')
    }
  }, [isAdmin, showError])

  const loadUsers = useCallback(async () => {
    if (!isAdmin) return
    try {
      const res = await api.listUsers()
      setUsers(res.users)
    } catch (err) {
      showError((err as Error).message)
    }
  }, [isAdmin, showError])

  useEffect(() => {
    void loadSafetyData()
    if (isAdmin) {
      void loadUsers()
    }
  }, [isAdmin, loadSafetyData, loadUsers])

  const saveFormKeys = async (keys: readonly string[]) => {
    const mergeSeq = ++settingsFormMergeSeqRef.current
    setSaving(true)
    clearNotice()
    try {
      const payload: SettingsMap = {}
      for (const k of keys) {
        if (form[k] !== undefined) payload[k] = form[k]
      }
      const nextSettings = await onCommitSettings(payload)
      for (const k of keys) {
        if (formRef.current[k] === payload[k]) {
          dirtyKeysRef.current.delete(k)
        }
      }
      if (mergeSeq === settingsFormMergeSeqRef.current) {
        setForm((prev) => {
          const next: SettingsMap = { ...nextSettings }
          dirtyKeysRef.current.forEach((k) => {
            if (prev[k] !== undefined) next[k] = prev[k]
          })
          return next
        })
      }
      showInfo('配置已保存')
      if (keys === GLOBAL_SETTING_KEYS || keys === USER_RETENTION_KEYS) {
        await loadSafetyData()
      }
    } catch (err) {
      showError((err as Error).message)
    } finally {
      setSaving(false)
    }
  }

  const handleRunMyPruneNow = () => {
    const hasUnsaved = USER_RETENTION_KEYS.some((k) => dirtyKeysRef.current.has(k))
    setDialogConfig({
      kind: 'confirm',
      title: '清理我的过期普通文章？',
      description: `将按当前已保存的保留策略清理超期普通文章并回收无引用图片（稍后阅读、标签与永久珍藏文章始终免删）。${
        hasUnsaved ? '注意：你修改的个人保留天数尚未保存，本次清理将按已保存策略执行。' : ''
      }`,
      confirmLabel: '立即清理',
      danger: true,
      onConfirm: async () => {
        setPruningMy(true)
        clearNotice()
        try {
          const res = await api.runMyPrune()
          showInfo(`已清理我的过期文章 ${res.pruned_entries} 篇，回收无引用图片 ${res.removed_assets} 个`)
          if (res.retention_policy) {
            setRetentionPolicy(res.retention_policy)
          }
          await loadSafetyData()
          onFeedsChanged?.()
        } catch (err) {
          showError((err as Error).message || '执行个人清理失败')
          throw err
        } finally {
          setPruningMy(false)
        }
      },
    })
  }

  const setFeedWorking = (id: number, busy: boolean) => {
    setWorkingFeedIds((prev) => {
      if (busy) return { ...prev, [id]: true }
      const next = { ...prev }
      delete next[id]
      return next
    })
  }

  const handleRestoreArchivedFeed = async (feed: Feed) => {
    if (workingFeedIdsRef.current.has(feed.id)) return
    workingFeedIdsRef.current.add(feed.id)
    setFeedWorking(feed.id, true)
    clearNotice()
    try {
      await api.restoreFeed(feed.id)
      showInfo(`已恢复订阅「${feed.title}」及其历史文章`)
      await loadSafetyData()
      onFeedsChanged?.()
    } catch (err) {
      showError((err as Error).message || '恢复订阅失败')
    } finally {
      workingFeedIdsRef.current.delete(feed.id)
      setFeedWorking(feed.id, false)
    }
  }

  const handlePurgeArchivedFeed = (feed: Feed, cleanup: 'unprotected' | 'all') => {
    if (workingFeedIdsRef.current.has(feed.id)) return
    const confirmMsg =
      cleanup === 'all'
        ? `确定彻底删除「${feed.title}」及名下全部 ${feed.entry_count ?? 0} 篇文章（含收藏和标签）吗？不可恢复。`
        : `确定移除「${feed.title}」并清理普通文章吗？（仅保留稍后阅读、带标签或永久珍藏文章）`
    setDialogConfig({
      kind: 'confirm',
      title: cleanup === 'all' ? `彻底删除「${feed.title}」` : `清理已退订保留源「${feed.title}」`,
      description: confirmMsg,
      confirmLabel: cleanup === 'all' ? '彻底删除' : '清理并移除',
      danger: cleanup === 'all',
      onConfirm: async () => {
        if (workingFeedIdsRef.current.has(feed.id)) return
        workingFeedIdsRef.current.add(feed.id)
        setFeedWorking(feed.id, true)
        clearNotice()
        try {
          await api.deleteFeed(feed.id, cleanup)
          showInfo(cleanup === 'all' ? `已彻底清除「${feed.title}」全部数据` : `已清理并移除已退订保留源「${feed.title}」`)
          await loadSafetyData()
          onFeedsChanged?.()
        } catch (err) {
          showError((err as Error).message || '清理已退订保留源失败')
          throw err
        } finally {
          workingFeedIdsRef.current.delete(feed.id)
          setFeedWorking(feed.id, false)
        }
      },
    })
  }

  const handleCreateBackup = async () => {
    setCreatingBackup(true)
    clearNotice()
    try {
      const rec = await api.createBackup()
      showInfo(`已生成一致性热备份：${rec.filename}`)
      await loadSafetyData()
    } catch (err) {
      showError((err as Error).message)
    } finally {
      setCreatingBackup(false)
    }
  }

  const handleDeleteBackup = (filename: string) => {
    setDialogConfig({
      kind: 'confirm',
      title: '删除热备份快照',
      description: `确定删除备份文件 ${filename} 吗？删除后不可恢复。`,
      confirmLabel: '删除备份',
      danger: true,
      onConfirm: async () => {
        clearNotice()
        await api.deleteBackup(filename)
        showInfo(`已删除备份文件：${filename}`)
        await loadSafetyData()
      },
    })
  }

  const handleRunPruneNow = () => {
    const hasUnsaved = GLOBAL_RETENTION_KEYS.some((k) => dirtyKeysRef.current.has(k))
    setDialogConfig({
      kind: 'confirm',
      title: '执行全站过期文章清理与图片回收？',
      description: `将按当前已保存的全站及各用户保留策略清理超期普通文章并回收无引用图片（受保护文章始终免删）。${
        hasUnsaved ? '注意：全站保留策略存在未保存更改，本次清理将按已保存策略执行。' : ''
      }`,
      confirmLabel: '立即清理',
      danger: true,
      onConfirm: async () => {
        setPruning(true)
        clearNotice()
        try {
          const res = await api.runMaintenancePrune()
          showInfo(`清理完成：清除过期文章 ${res.pruned_entries} 篇，回收无引用图片 ${res.removed_assets} 个`)
          await loadSafetyData()
          onFeedsChanged?.()
        } catch (err) {
          showError((err as Error).message || '执行清理失败')
          throw err
        } finally {
          setPruning(false)
        }
      },
    })
  }

  const handleSaveWebDAVConfig = async (e: React.FormEvent) => {
    e.preventDefault()
    if (wdSaving) return
    setWdSaving(true)
    clearNotice()
    try {
      const res = await api.updateWebDAVConfig({
        enabled: wdEnabled,
        url: wdUrl.trim(),
        username: wdUsername.trim(),
        password: wdPassword || undefined,
        clear_password: wdClearPassword,
        path: wdPath.trim() || '/FeedWeir',
        mode: wdMode,
        asset_scope: wdAssetScope,
        keep_count: Math.max(1, Math.min(100, Number(wdKeepCount) || 10)),
      })
      wdDirtyRef.current = false
      wdSavedRef.current = {
        enabled: res.config.enabled,
        url: res.config.url,
        username: res.config.username,
        has_password: res.config.has_password,
        path: res.config.path,
        mode: res.config.mode,
        asset_scope: res.config.asset_scope || 'protected',
        keep_count: String(res.config.keep_count),
      }
      setWdPassword('')
      setWdClearPassword(false)
      setWdEnabled(res.config.enabled)
      setWdUrl(res.config.url)
      setWdUsername(res.config.username)
      setWdHasPassword(res.config.has_password)
      setWdPath(res.config.path)
      setWdMode(res.config.mode)
      setWdAssetScope(res.config.asset_scope || 'protected')
      setWdKeepCount(String(res.config.keep_count))
      setWdLastBackupAt(res.config.last_backup_at || '')
      setWdLastError(res.config.last_error || '')
      showInfo('WebDAV 个人备份配置已保存')
    } catch (err) {
      showError((err as Error).message || '保存 WebDAV 配置失败')
    } finally {
      setWdSaving(false)
    }
  }

  const handleTestWebDAV = async () => {
    if (wdTesting) return
    setWdTesting(true)
    clearNotice()
    try {
      await api.testWebDAV({
        url: wdUrl.trim(),
        username: wdUsername.trim(),
        password: wdPassword || undefined,
        clear_password: wdClearPassword,
        path: wdPath.trim() || '/FeedWeir',
      })
      showInfo('WebDAV 连接与认证测试成功')
    } catch (err) {
      showError((err as Error).message || 'WebDAV 连接测试失败')
    } finally {
      setWdTesting(false)
    }
  }

  const handleRunWebDAVBackupNow = async () => {
    if (wdBackingUp) return
    setWdBackingUp(true)
    clearNotice()
    try {
      if (wdDirtyRef.current) {
        const saved = await api.updateWebDAVConfig({
          enabled: wdEnabled,
          url: wdUrl.trim(),
          username: wdUsername.trim(),
          password: wdPassword || undefined,
          clear_password: wdClearPassword,
          path: wdPath.trim() || '/FeedWeir',
          mode: wdMode,
          asset_scope: wdAssetScope,
          keep_count: Math.max(1, Math.min(100, Number(wdKeepCount) || 10)),
        })
        wdDirtyRef.current = false
        wdSavedRef.current = {
          enabled: saved.config.enabled,
          url: saved.config.url,
          username: saved.config.username,
          has_password: saved.config.has_password,
          path: saved.config.path,
          mode: saved.config.mode,
          asset_scope: saved.config.asset_scope || 'protected',
          keep_count: String(saved.config.keep_count),
        }
        setWdPassword('')
        setWdClearPassword(false)
        setWdHasPassword(saved.config.has_password)
      }
      const res = await api.runWebDAVBackup(wdMode, wdMode === 'full' ? wdAssetScope : undefined)
      showInfo(`云端备份成功：${res.filename}（${formatBytes(res.size_bytes)}）`)
      await Promise.all([loadSafetyData(), handleLoadWebDAVBackups()])
    } catch (err) {
      showError((err as Error).message || '执行 WebDAV 备份失败')
      await loadSafetyData()
    } finally {
      setWdBackingUp(false)
    }
  }

  const handleLoadWebDAVBackups = async () => {
    if (wdLoadingFiles) return
    setWdLoadingFiles(true)
    try {
      const res = await api.listWebDAVBackups()
      setWdFiles(res.files || [])
      setWdFilesLoaded(true)
    } catch (err) {
      showError((err as Error).message || '读取 WebDAV 云端备份列表失败')
    } finally {
      setWdLoadingFiles(false)
    }
  }

  const handleConfirmWebDAVRestore = async () => {
    if (!wdRestoreTarget || wdRestoringFile) return
    const target = wdRestoreTarget
    setWdRestoringFile(target.name)
    clearNotice()
    try {
      const res = await api.restoreWebDAVBackup(target.name)
      setWdRestoreTarget(null)
      if (res.restart_required) {
        const msg = `整库 SQLite 快照已校验并暂存（${res.staged_path || 'feedweir.db.pending-restore'}）。请重启 FeedWeir 容器以完成整库切换（启动时将自动备份原数据库）。`
        setWdRestartNotice(msg)
        showInfo(msg)
      } else {
        const parts = [
          `更新个人设置 ${res.restored_settings} 项`,
          `新增订阅 ${res.imported_feeds} 个`,
          `恢复低噪 / 已退订订阅 ${res.restored_feeds} 个`,
          `恢复标签 ${res.restored_tags} 个`,
        ]
        if ((res.restored_entries ?? 0) > 0) {
          parts.push(`恢复文章 ${res.restored_entries} 篇`)
        }
        if ((res.restored_annotations ?? 0) > 0) {
          parts.push(`恢复划线笔记 ${res.restored_annotations} 条`)
        }
        if ((res.restored_assets ?? 0) > 0) {
          parts.push(`恢复离线图片 ${res.restored_assets} 个`)
        }
        showInfo(`已从云端备份恢复：${parts.join('，')}`)
      }
      await loadSafetyData()
      onFeedsChanged?.()
    } catch (err) {
      showError((err as Error).message || '从 WebDAV 恢复失败')
    } finally {
      setWdRestoringFile(null)
    }
  }

  const handleTestAdminProxy = async () => {
    if (testingProxy) return
    setTestingProxy(true)
    setProxyTestResult(null)
    setProxyTestError('')
    clearNotice()
    try {
      const res = await api.testAdminProxy({
        proxy_url: (form.proxy_url ?? '').trim() || undefined,
        test_url: proxyTestUrl.trim() || undefined,
      })
      setProxyTestResult(res)
      showInfo(`代理连通性测试通过：HTTP ${res.status_code}（耗时 ${res.latency_ms} ms）`)
    } catch (err) {
      const msg = (err as Error).message || '代理连通性测试失败'
      setProxyTestError(msg)
      showError(msg)
    } finally {
      setTestingProxy(false)
    }
  }

  const handleCreateUser = async (e: React.FormEvent) => {
    e.preventDefault()
    setCreatingUser(true)
    clearNotice()
    try {
      const res = await api.createUser(newUsername, newUserPwd, newUserRole)
      setNewUsername('')
      setNewUserPwd('')
      setNewUserRole('user')
      showInfo(`已创建用户：${res.user.username}`)
      await loadUsers()
    } catch (err) {
      showError((err as Error).message)
    } finally {
      setCreatingUser(false)
    }
  }

  const handleToggleUserRole = (target: AdminUser) => {
    const nextRole = target.role === 'admin' ? 'user' : 'admin'
    const actionLabel = nextRole === 'admin' ? '设为管理员' : '降为普通用户'
    setDialogConfig({
      kind: 'confirm',
      title: `${actionLabel}：${target.username}`,
      description: `确定将用户「${target.username}」${actionLabel}吗？`,
      confirmLabel: actionLabel,
      onConfirm: async () => {
        clearNotice()
        await api.updateUser(target.id, { role: nextRole })
        showInfo(`已将「${target.username}」${actionLabel}`)
        await loadUsers()
      },
    })
  }

  const handleToggleUserDisabled = (target: AdminUser) => {
    const next = !target.disabled
    const actionLabel = next ? '禁用' : '启用'
    if (!next) {
      clearNotice()
      void api
        .updateUser(target.id, { disabled: false })
        .then(async () => {
          showInfo(`已启用用户：${target.username}`)
          await loadUsers()
        })
        .catch((err) => showError((err as Error).message))
      return
    }
    setDialogConfig({
      kind: 'confirm',
      title: `禁用用户「${target.username}」`,
      description: '禁用后该用户无法登录，且当前登录会话将立即失效。',
      confirmLabel: actionLabel,
      danger: true,
      onConfirm: async () => {
        clearNotice()
        await api.updateUser(target.id, { disabled: true })
        showInfo(`已禁用用户：${target.username}`)
        await loadUsers()
      },
    })
  }

  const handleResetUserPassword = (target: AdminUser) => {
    setDialogConfig({
      kind: 'prompt',
      title: `重置「${target.username}」密码`,
      description: '密码长度需在 6-72 个字符之间，对方需使用新密码重新登录。',
      label: '新密码',
      placeholder: '请输入至少 6 位新密码',
      inputType: 'password',
      minLength: 6,
      maxLength: 72,
      confirmLabel: '确认重置',
      onSubmit: async (pwd) => {
        clearNotice()
        await api.updateUser(target.id, { new_password: pwd })
        showInfo(`已重置「${target.username}」密码，对方需使用新密码重新登录`)
      },
    })
  }

  const handleDeleteUser = (target: AdminUser) => {
    setDialogConfig({
      kind: 'confirm',
      title: `永久删除用户「${target.username}」`,
      description: '将同步删除其名下所有订阅、文章与标签数据，此操作不可恢复。',
      confirmLabel: '永久删除',
      danger: true,
      onConfirm: async () => {
        clearNotice()
        await api.deleteUser(target.id)
        showInfo(`已删除用户：${target.username}`)
        await loadUsers()
      },
    })
  }

  const handleChangePwd = async (e: React.FormEvent) => {
    e.preventDefault()
    if (changingPwd) return
    clearNotice()
    if (newPwd !== confirmNewPwd) {
      showError('两次输入的新密码不一致')
      return
    }
    setChangingPwd(true)
    try {
      await api.changePassword(curPwd, newPwd)
      setCurPwd('')
      setNewPwd('')
      setConfirmNewPwd('')
      showInfo('密码修改成功')
    } catch (err) {
      showError((err as Error).message)
    } finally {
      setChangingPwd(false)
    }
  }

  const hasDirtyKeys = (keys: readonly string[]) => keys.some((k) => dirtyKeysRef.current.has(k))

  const setVal = (key: string, value: string) => {
    dirtyKeysRef.current.add(key)
    setForm((prev) => ({ ...prev, [key]: value }))
  }

  const prefersDark =
    prefersDarkProp !== undefined
      ? prefersDarkProp
      : typeof window !== 'undefined' && typeof window.matchMedia === 'function'
        ? window.matchMedia('(prefers-color-scheme: dark)').matches
        : false
  const themeState = resolveThemeState(form, prefersDark)

  const applyThemePatch = async (patch: SettingsMap, customNotice?: string) => {
    const seq = ++themePatchSeqRef.current
    const mergeSeq = ++settingsFormMergeSeqRef.current
    const patchKeys = Object.keys(patch)
    for (const k of patchKeys) {
      dirtyKeysRef.current.delete(k)
    }
    setForm((prev) => ({ ...prev, ...patch }))
    setSavingTheme(true)
    clearNotice()
    try {
      const nextSettings = await onCommitSettings(patch)
      if (seq !== themePatchSeqRef.current) return
      if (mergeSeq === settingsFormMergeSeqRef.current) {
        setForm((prev) => {
          const next: SettingsMap = { ...nextSettings }
          dirtyKeysRef.current.forEach((k) => {
            if (prev[k] !== undefined) next[k] = prev[k]
          })
          return next
        })
      }
      showInfo(customNotice || '外观主题已更新')
    } catch (err) {
      if (seq !== themePatchSeqRef.current) return
      setForm((prev) => {
        const rolled = { ...prev }
        const baseline = settingsRef.current
        for (const k of patchKeys) {
          if (baseline[k] !== undefined) {
            rolled[k] = baseline[k]
          } else {
            delete rolled[k]
          }
        }
        return rolled
      })
      showError((err as Error).message || '保存外观主题失败')
    } finally {
      if (seq === themePatchSeqRef.current) {
        setSavingTheme(false)
      }
    }
  }

  const commitReaderPatch = async (patch: SettingsMap, customNotice?: string) => {
    const seq = ++readerPatchSeqRef.current
    const mergeSeq = ++settingsFormMergeSeqRef.current
    const patchKeys = Object.keys(patch)
    for (const k of patchKeys) {
      dirtyKeysRef.current.delete(k)
    }
    setForm((prev) => ({ ...prev, ...patch }))
    setSavingReader(true)
    clearNotice()
    try {
      const nextSettings = await onCommitSettings(patch)
      if (seq !== readerPatchSeqRef.current) return
      if (mergeSeq === settingsFormMergeSeqRef.current) {
        setForm((prev) => {
          const next: SettingsMap = { ...nextSettings }
          dirtyKeysRef.current.forEach((k) => {
            if (prev[k] !== undefined) next[k] = prev[k]
          })
          return next
        })
      }
      showInfo(customNotice || '阅读设置已更新')
    } catch (err) {
      if (seq !== readerPatchSeqRef.current) return
      setForm((prev) => {
        const rolled = { ...prev }
        const baseline = settingsRef.current
        for (const k of patchKeys) {
          if (baseline[k] !== undefined) {
            rolled[k] = baseline[k]
          } else {
            delete rolled[k]
          }
        }
        return rolled
      })
      showError((err as Error).message || '保存阅读设置失败')
    } finally {
      if (seq === readerPatchSeqRef.current) {
        setSavingReader(false)
      }
    }
  }

  const handleFontSizeInput = (raw: string) => {
    dirtyKeysRef.current.add('font_size')
    setForm((prev) => ({ ...prev, font_size: raw }))
    if (fontSizeTimerRef.current !== null) {
      window.clearTimeout(fontSizeTimerRef.current)
      fontSizeTimerRef.current = null
    }
    const parsed = Number(raw)
    if (raw.trim() !== '' && Number.isInteger(parsed) && parsed >= 13 && parsed <= 28) {
      fontSizeTimerRef.current = window.setTimeout(() => {
        fontSizeTimerRef.current = null
        if (String(parsed) !== (settingsRef.current.font_size ?? '17')) {
          void commitReaderPatch({ font_size: String(parsed) }, '正文字号已更新')
        } else {
          dirtyKeysRef.current.delete('font_size')
        }
      }, 250)
    }
  }

  const handleFontSizeBlur = () => {
    if (fontSizeTimerRef.current !== null) {
      window.clearTimeout(fontSizeTimerRef.current)
      fontSizeTimerRef.current = null
    }
    const raw = (formRef.current.font_size ?? '').trim()
    const parsed = Number(raw)
    const fallback = Number(settingsRef.current.font_size ?? '17') || 17
    const clamped = raw === '' || Number.isNaN(parsed) ? fallback : Math.max(13, Math.min(28, Math.round(parsed)))
    const nextVal = String(clamped)
    setForm((prev) => ({ ...prev, font_size: nextVal }))
    if (nextVal !== (settingsRef.current.font_size ?? '17')) {
      void commitReaderPatch({ font_size: nextVal }, '正文字号已更新')
    } else {
      dirtyKeysRef.current.delete('font_size')
    }
  }

  const navGroups: Array<{
    heading: string
    items: Array<{
      id: SettingsSection
      label: string
      Icon: typeof Palette
      onClick: () => void
      isActive: boolean
    }>
  }> = [
    {
      heading: '阅读体验',
      items: [
        {
          id: 'theme',
          label: '外观与纸面',
          Icon: Palette,
          onClick: () => handleSelectSection('theme'),
          isActive: section === 'theme',
        },
        {
          id: 'reader',
          label: '阅读与排版',
          Icon: BookOpen,
          onClick: () => handleSelectSection('reader'),
          isActive: section === 'reader',
        },
      ],
    },
    {
      heading: '知识与自动化',
      items: [
        {
          id: 'ai',
          label: 'AI、剪藏与集成',
          Icon: Sparkles,
          onClick: () => handleSelectSection('ai'),
          isActive: section === 'ai',
        },
      ],
    },
    {
      heading: '数据与系统',
      items: [
        {
          id: 'safety',
          label: isAdmin ? '数据与备份' : '个人数据与导出',
          Icon: ShieldCheck,
          onClick: () => handleSelectSection('safety'),
          isActive: section === 'safety',
        },
        ...(isAdmin
          ? [
              {
                id: 'fetcher' as const,
                label: '抓取与代理',
                Icon: RefreshCw,
                onClick: () => handleSelectSection('fetcher'),
                isActive: section === 'fetcher',
              },
              {
                id: 'users' as const,
                label: '用户管理',
                Icon: Users,
                onClick: () => handleSelectSection('users'),
                isActive: section === 'users',
              },
            ]
          : []),
        {
          id: 'account',
          label: '账号与客户端',
          Icon: KeyRound,
          onClick: () => handleSelectSection('account'),
          isActive: section === 'account',
        },
      ],
    },
  ]

  const searchQueryTrimmed = settingsSearch.trim().toLowerCase()
  const searchResults = searchQueryTrimmed
    ? SETTINGS_SEARCH_INDEX.filter((item) => {
        if (item.adminOnly && !isAdmin) return false
        const hay = `${item.label} ${item.sectionLabel} ${item.keywords}`.toLowerCase()
        return hay.includes(searchQueryTrimmed)
      })
    : []

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={isAdmin ? '系统设置与数据安全中心' : '个人设置'}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) handleRequestClose()
      }}
      className="fixed inset-0 z-[45] flex items-center justify-center bg-black/45 md:p-4 md:backdrop-blur-[2px]"
    >
      <div
        ref={dialogCardRef}
        className="relative flex h-full w-full flex-col overflow-hidden bg-stone-50 dark:bg-zinc-950 md:h-[88vh] md:max-h-[860px] md:max-w-5xl md:rounded-2xl md:border md:border-stone-200 md:shadow-2xl md:dark:border-zinc-800"
      >
        <header
          data-tauri-drag-region={isMacDesktopApp() ? '' : undefined}
          className={`flex h-14 shrink-0 items-center justify-between border-b border-stone-200 bg-white px-4 md:px-6 dark:border-zinc-800 dark:bg-zinc-900 ${
            isMacDesktopApp() ? 'pl-[80px] md:pl-6' : ''
          }`}
        >
          <div className="pointer-events-none flex min-w-0 items-center gap-2.5">
            <h1 className="truncate text-base font-semibold">
              {isAdmin ? '系统设置与数据安全中心' : `个人设置 (${user.username})`}
            </h1>
            <span
              className={`hidden shrink-0 rounded px-1.5 py-0.5 text-[11px] font-medium sm:inline-block ${
                isAdmin
                  ? 'bg-teal-100 text-teal-800 dark:bg-teal-950 dark:text-teal-300'
                  : 'bg-stone-200 text-stone-700 dark:bg-zinc-800 dark:text-zinc-300'
              }`}
            >
              {isAdmin ? '管理员' : '普通用户'}
            </span>
          </div>
          <div className="flex items-center gap-2.5">
            <kbd className="hidden rounded border border-stone-200 bg-stone-100 px-1.5 py-0.5 font-mono text-[11px] text-stone-500 md:inline-block dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-400">
              Esc
            </kbd>
            <button
              type="button"
              onClick={handleRequestClose}
              aria-label="关闭设置"
              title="关闭设置 (Esc)"
              className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 hover:text-stone-800 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-100"
            >
              <X className="h-5 w-5" />
            </button>
          </div>
        </header>

        {notice && (
          <div className="pointer-events-none absolute inset-x-4 top-[4.25rem] z-20 flex justify-end md:inset-x-6">
            <div
              role={notice.kind === 'error' ? 'alert' : 'status'}
              className={`pointer-events-auto flex max-w-md items-start justify-between gap-3 rounded-xl border px-3.5 py-2.5 text-xs font-medium shadow-lg backdrop-blur-sm ${
                notice.kind === 'error'
                  ? 'border-red-200 bg-red-50/95 text-red-700 dark:border-red-900/70 dark:bg-red-950/95 dark:text-red-200'
                  : 'border-teal-200 bg-teal-50/95 text-teal-800 dark:border-teal-900/70 dark:bg-teal-950/95 dark:text-teal-200'
              }`}
            >
              <span className="break-words leading-relaxed">{notice.message}</span>
              <button
                type="button"
                onClick={clearNotice}
                aria-label="关闭提示"
                className="shrink-0 rounded p-0.5 opacity-70 hover:opacity-100"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            </div>
          </div>
        )}

        <div className="mx-auto flex min-h-0 w-full flex-1 flex-col gap-5 overflow-y-auto p-4 md:flex-row md:gap-0 md:overflow-hidden md:p-0">
          {/* Left Nav */}
          <nav className="flex shrink-0 flex-wrap gap-1 md:h-full md:w-60 md:flex-col md:overflow-y-auto md:border-r md:border-stone-200/80 md:p-4 dark:md:border-zinc-800/80">
            <div className="relative mb-2 w-full">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-stone-400 dark:text-zinc-500" />
              <input
                type="text"
                value={settingsSearch}
                onChange={(e) => setSettingsSearch(e.target.value)}
                placeholder="搜索设置项…"
                aria-label="搜索设置项"
                className="w-full rounded-lg border border-stone-200 bg-white py-1.5 pl-8 pr-7 text-xs text-stone-800 outline-none transition placeholder:text-stone-400 focus:border-teal-500 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-100 dark:placeholder:text-zinc-500"
              />
              {settingsSearch && (
                <button
                  type="button"
                  onClick={() => setSettingsSearch('')}
                  aria-label="清空搜索"
                  className="absolute right-1.5 top-1/2 -translate-y-1/2 rounded p-0.5 text-stone-400 hover:text-stone-600 dark:hover:text-zinc-200"
                >
                  <X className="h-3 w-3" />
                </button>
              )}
            </div>
            {searchQueryTrimmed ? (
              <div className="flex w-full flex-col gap-1">
                {searchResults.length === 0 ? (
                  <div className="px-3 py-4 text-center text-xs text-stone-400 dark:text-zinc-500">
                    未找到匹配的设置项
                  </div>
                ) : (
                  searchResults.map((item) => (
                    <button
                      key={item.id}
                      type="button"
                      onClick={() => {
                        setSettingsSearch('')
                        handleSelectSection(item.target)
                      }}
                      className="flex w-full items-center justify-between gap-2 rounded-xl px-3 py-2 text-left text-xs transition hover:bg-stone-200/70 dark:hover:bg-zinc-800"
                    >
                      <span className="truncate font-medium text-stone-800 dark:text-zinc-100">{item.label}</span>
                      <span className="shrink-0 text-[10px] text-stone-400 dark:text-zinc-500">{item.sectionLabel}</span>
                    </button>
                  ))
                )}
              </div>
            ) : (
            navGroups.map((group, groupIdx) => (
              <div
                key={group.heading}
                className={`contents md:flex md:flex-col md:gap-1 ${groupIdx > 0 ? 'md:mt-3 md:border-t md:border-stone-200/80 md:pt-3 dark:md:border-zinc-800/80' : ''}`}
              >
                <div className="hidden px-3 pb-1 pt-0.5 text-[11px] font-semibold uppercase tracking-wider text-stone-400 md:block dark:text-zinc-500">
                  {group.heading}
                </div>
                {group.items.map(({ id, label, Icon, onClick, isActive }) => (
                  <button
                    key={id}
                    type="button"
                    onClick={onClick}
                    className={`flex items-center gap-2.5 rounded-xl px-3.5 py-2 text-left text-sm font-medium transition ${
                      isActive
                        ? 'bg-teal-600 text-white shadow-sm'
                        : 'text-stone-600 hover:bg-stone-200/70 dark:text-zinc-300 dark:hover:bg-zinc-800'
                    }`}
                  >
                    <Icon className="h-4 w-4 shrink-0" />
                    <span className="truncate">{label}</span>
                  </button>
                ))}
              </div>
            ))
            )}
            <div className="contents md:mt-auto md:block md:border-t md:border-stone-200/80 md:pt-3 dark:md:border-zinc-800/80">
              {onOpenFeedback && (
                <button
                  type="button"
                  onClick={onOpenFeedback}
                  className="flex w-auto items-center gap-2.5 rounded-xl px-3.5 py-2.5 text-left text-sm font-medium text-stone-600 transition hover:bg-stone-200/70 md:w-full dark:text-zinc-300 dark:hover:bg-zinc-800"
                >
                  <MessageSquarePlus className="h-4 w-4 shrink-0 text-teal-600 dark:text-teal-400" />
                  反馈与建议
                </button>
              )}
              <div className="mt-2 hidden px-3.5 text-[11px] text-stone-400 md:block dark:text-zinc-500">
                FeedWeir {clientVersion.platform === 'desktop' ? 'Desktop' : 'Web'} v{clientVersion.version}
              </div>
            </div>
          </nav>

        {/* Right Panel */}
        <div className="min-w-0 flex-1 space-y-6 md:min-h-0 md:overflow-y-auto md:p-6">
          {section === 'safety' && (
            <SettingsSafetySection
              isAdmin={isAdmin}
              form={form}
              saving={saving}
              stats={stats}
              retentionPolicy={retentionPolicy}
              backups={backups}
              unsubscribedFeeds={unsubscribedFeeds}
              workingFeedIds={workingFeedIds}
              creatingBackup={creatingBackup}
              pruning={pruning}
              pruningMy={pruningMy}
              webdav={{
                state: {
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
                },
                actions: {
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
                },
              }}
              setVal={setVal}
              hasDirtyKeys={hasDirtyKeys}
              saveFormKeys={saveFormKeys}
              handleRunMyPruneNow={handleRunMyPruneNow}
              handleRunPruneNow={handleRunPruneNow}
              handleCreateBackup={handleCreateBackup}
              handleDeleteBackup={handleDeleteBackup}
              handleDesktopDownload={handleDesktopDownload}
              handleRestoreArchivedFeed={handleRestoreArchivedFeed}
              handlePurgeArchivedFeed={handlePurgeArchivedFeed}
              handleRecoveryNotice={handleRecoveryNotice}
              onFeedsChanged={onFeedsChanged}
            />
          )}

          {section === 'users' && isAdmin && (
            <SettingsUsersSection
              user={user}
              users={users}
              newUsername={newUsername}
              newUserPwd={newUserPwd}
              newUserRole={newUserRole}
              creatingUser={creatingUser}
              setNewUsername={setNewUsername}
              setNewUserPwd={setNewUserPwd}
              setNewUserRole={setNewUserRole}
              handleCreateUser={handleCreateUser}
              handleToggleUserRole={handleToggleUserRole}
              handleToggleUserDisabled={handleToggleUserDisabled}
              handleResetUserPassword={handleResetUserPassword}
              handleDeleteUser={handleDeleteUser}
            />
          )}

          {section === 'theme' && (
            <SettingsThemeSection
              form={form}
              prefersDark={prefersDark}
              savingTheme={savingTheme}
              themeState={themeState}
              applyThemePatch={applyThemePatch}
            />
          )}

          {section === 'reader' && (
            <SettingsReaderSection
              form={form}
              saving={saving}
              savingReader={savingReader}
              themeState={themeState}
              setVal={setVal}
              commitReaderPatch={commitReaderPatch}
              handleFontSizeInput={handleFontSizeInput}
              handleFontSizeBlur={handleFontSizeBlur}
              handleSelectSection={handleSelectSection}
              hasDirtyKeys={hasDirtyKeys}
              saveFormKeys={saveFormKeys}
            />
          )}

          {section === 'ai' && (
            <div className="space-y-6">
              <VectorSettingsCard
                isAdmin={isAdmin}
                settings={form}
                onCommitSettings={async (patch) => {
                  const committed = await onCommitSettings(patch)
                  setForm((prev) => ({ ...prev, ...committed }))
                  return committed
                }}
                onNotifyInfo={showInfo}
                onNotifyError={showError}
              />
              <McpSettingsPanel
                mcpWriteEnabled={form.mcp_write_enabled === 'true'}
                vectorAvailable={form.vector_available === 'true'}
                savingWriteFlag={savingMcpWrite}
                onToggleWriteEnabled={async (next) => {
                  setSavingMcpWrite(true)
                  clearNotice()
                  try {
                    const committed = await onCommitSettings({ mcp_write_enabled: String(next) })
                    setForm((prev) => ({ ...prev, mcp_write_enabled: committed.mcp_write_enabled ?? String(next) }))
                    showInfo(next ? '已开启 MCP 受控写入权限' : '已切换为 MCP 仅只读模式')
                  } catch (err) {
                    showError((err as Error).message || '更新 MCP 权限失败')
                  } finally {
                    setSavingMcpWrite(false)
                  }
                }}
                onNotifyInfo={showInfo}
                onNotifyError={showError}
              />
              <ClipperSettingsCard onNotifyInfo={showInfo} onNotifyError={showError} />
              <SiYuanSettingsCard onNotifyInfo={showInfo} onNotifyError={showError} />
            </div>
          )}


          {section === 'fetcher' && isAdmin && (
            <SettingsFetcherSection
              form={form}
              saving={saving}
              isAdmin={isAdmin}
              clashDiscardSignal={clashDiscardSignal}
              proxyTestUrl={proxyTestUrl}
              testingProxy={testingProxy}
              proxyTestResult={proxyTestResult}
              proxyTestError={proxyTestError}
              setVal={setVal}
              setProxyTestUrl={setProxyTestUrl}
              setProxyTestResult={setProxyTestResult}
              setProxyTestError={setProxyTestError}
              hasDirtyKeys={hasDirtyKeys}
              saveFormKeys={saveFormKeys}
              handleTestAdminProxy={handleTestAdminProxy}
              handleClashDirtyChange={handleClashDirtyChange}
              showInfo={showInfo}
              showError={showError}
              clearNotice={clearNotice}
            />
          )}

          {section === 'account' && (
            <SettingsAccountSection
              user={user}
              clientVersion={clientVersion}
              curPwd={curPwd}
              newPwd={newPwd}
              confirmNewPwd={confirmNewPwd}
              changingPwd={changingPwd}
              desktopCloseToTray={desktopCloseToTray}
              connectionLabel={connectionLabel}
              setCurPwd={setCurPwd}
              setNewPwd={setNewPwd}
              setConfirmNewPwd={setConfirmNewPwd}
              handleChangePwd={handleChangePwd}
              onToggleCloseToTray={onToggleCloseToTray}
              onLogout={onLogout}
            />
          )}
        </div>
      </div>
    </div>

    {wdRestoreTarget && (
      <div
        role="dialog"
        aria-modal="true"
        aria-label="确认从 WebDAV 恢复个人配置与订阅"
        className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-xs"
        onMouseDown={(e) => {
          if (e.target === e.currentTarget && !wdRestoringFile) setWdRestoreTarget(null)
        }}
      >
        <div
          ref={wdRestoreCardRef}
          className="w-full max-w-md space-y-3 rounded-2xl border border-stone-200 bg-white p-5 shadow-2xl dark:border-zinc-800 dark:bg-zinc-900"
        >
          <div className="flex items-center justify-between">
            <h3 className="text-base font-semibold">确认从云端备份恢复</h3>
            <button
              type="button"
              disabled={Boolean(wdRestoringFile)}
              onClick={() => setWdRestoreTarget(null)}
              aria-label="关闭恢复确认"
              className="rounded-lg p-1 text-stone-400 hover:bg-stone-100 dark:hover:bg-zinc-800"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
          <div className="rounded-xl bg-stone-50 p-3 text-xs text-stone-600 dark:bg-zinc-800/70 dark:text-zinc-300">
            <div className="truncate font-mono font-medium text-stone-800 dark:text-zinc-100">{wdRestoreTarget.name}</div>
            {wdRestoreTarget.mode === 'db' ? (
              <p className="mt-1.5 leading-relaxed text-amber-800 dark:text-amber-300">
                整库恢复模式：将下载并校验 SQLite 快照中的核心表结构与完整性，暂存为待生效数据库（feedweir.db.pending-restore）。下次重启 FeedWeir 容器时将自动备份当前数据库并切换为该快照（若需离线图片，请配合全量归档恢复或同步 /assets 卷）。
              </p>
            ) : wdRestoreTarget.mode === 'full' ? (
              <p className="mt-1.5 leading-relaxed">
                全量无损合并恢复：将恢复个人阅读/主题/视图设置、订阅源及单源偏好、历史文章、标签、划线与评论时间线，以及归档包内携带的离线图片；不会删除当前已有的文章，也不会覆盖当前的 WebDAV 连接与密码配置。
              </p>
            ) : (
              <p className="mt-1.5 leading-relaxed">
                恢复过程为无损合并：将恢复个人阅读/主题/视图设置、导入并恢复已低噪或已退订的订阅源与文件夹、恢复标签定义；不会删除当前已有的文章，也不会覆盖当前的 WebDAV 连接与密码配置。
              </p>
            )}
          </div>
          <div className="flex justify-end gap-2 pt-1">
            <button
              type="button"
              disabled={Boolean(wdRestoringFile)}
              onClick={() => setWdRestoreTarget(null)}
              className="rounded-xl border border-stone-200 px-3.5 py-2 text-xs font-medium text-stone-600 hover:bg-stone-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
            >
              取消
            </button>
            <button
              type="button"
              disabled={Boolean(wdRestoringFile)}
              onClick={() => void handleConfirmWebDAVRestore()}
              className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-4 py-2 text-xs font-medium text-white hover:bg-teal-700 disabled:opacity-50"
            >
              {wdRestoringFile && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              开始恢复
            </button>
          </div>
        </div>
      </div>
    )}

    <ActionDialog config={dialogConfig} onClose={() => setDialogConfig(null)} />
  </div>
  )
}

