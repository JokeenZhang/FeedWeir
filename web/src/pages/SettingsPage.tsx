import {
  Archive,
  Ban,
  BookOpen,
  Check,
  CheckCircle2,
  Clock,
  Cloud,
  Database,
  Download,
  FileArchive,
  Filter,
  HardDrive,
  HeartPulse,
  KeyRound,
  Loader2,
  LogOut,
  MessageSquarePlus,
  Palette,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  ShieldCheck,
  Sparkles,
  Trash2,
  UploadCloud,
  UserPlus,
  Users,
  X,
} from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from '../api/client'
import { ActionDialog, type ActionDialogConfig } from '../components/ActionDialog'
import { ClashProxyCard } from '../components/ClashProxyCard'
import { ClipperSettingsCard } from '../components/ClipperSettingsCard'
import { McpSettingsPanel } from '../components/McpSettingsPanel'
import { RecoveryAndDiagnosticsSection } from '../components/RecoveryAndDiagnosticsSection'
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
import {
  DARK_THEME_PRESETS,
  DEFAULT_DARK_THEME_ID,
  DEFAULT_LIGHT_THEME_ID,
  LIGHT_THEME_PRESETS,
  resolveThemeState,
  type ThemePreset,
} from '../themes/presets'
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
import {
  formatBytes,
  getAnnotationDisplayMode,
  getAnnotationMarkStyle,
  isReaderTocEnabled,
  parseReaderToolbarPins,
  READER_TOOLBAR_PIN_OPTIONS,
} from '../utils/viewConfig'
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
  onOpenIngestRules?: () => void
  onOpenFeedHealth?: () => void
  connectionLabel?: string
}

interface SettingsSearchEntry {
  id: string
  label: string
  sectionLabel: string
  keywords: string
  target: SettingsSection | 'ingest_rules' | 'feed_health'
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
  { id: 'ingest-rules', label: '入库与低噪折叠规则', sectionLabel: '快捷入口', keywords: '规则 过滤 webhook 折叠 入库', target: 'ingest_rules' },
  { id: 'feed-health', label: '订阅源健康度体检', sectionLabel: '快捷入口', keywords: '健康 体检 失败 异常 失效', target: 'feed_health' },
  { id: 'retention', label: '文章保留天数与自动清理', sectionLabel: '数据与备份', keywords: '保留 清理 过期 天数 永久珍藏 媒体', target: 'safety' },
  { id: 'backup-webdav', label: '备份、WebDAV 与便携导出', sectionLabel: '数据与备份', keywords: '备份 webdav 导出 zip opml 恢复', target: 'safety' },
  { id: 'network-recovery', label: '网络恢复与历史补图', sectionLabel: '数据与备份', keywords: '恢复 补图 诊断 日志 抓取失败', target: 'safety' },
  { id: 'proxy-clash', label: '抓取代理、Clash 与渲染服务', sectionLabel: '抓取与代理', keywords: '代理 proxy clash playwright 刷新', target: 'fetcher', adminOnly: true },
  { id: 'users', label: '用户管理与配额', sectionLabel: '用户管理', keywords: '用户 账号 管理员 密码 配额', target: 'users', adminOnly: true },
  { id: 'account', label: '修改密码、退出与客户端信息', sectionLabel: '账号与客户端', keywords: '密码 退出 版本 客户端 托盘', target: 'account' },
]

const GLOBAL_FETCHER_KEYS = [
  'proxy_url',
  'renderer_url',
  'renderer_token',
  'default_refresh_min',
  'initial_fetch_max_entries',
] as const

const GLOBAL_RETENTION_KEYS = [
  'retention_days',
  'unread_retention_days',
  'max_user_retention_days',
  'archive_all_media',
  'archive_media_on_save',
  'backup_enabled',
  'backup_hour',
  'backup_keep_count',
] as const

const GLOBAL_SETTING_KEYS = [...GLOBAL_FETCHER_KEYS, ...GLOBAL_RETENTION_KEYS] as const

const USER_RETENTION_KEYS = ['user_retention_days', 'user_unread_retention_days'] as const

const READER_CSS_KEYS = ['custom_css'] as const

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
  onOpenIngestRules,
  onOpenFeedHealth,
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
      id: SettingsSection | 'ingest_rules' | 'feed_health'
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
        ...(onOpenIngestRules
          ? [
              {
                id: 'ingest_rules' as const,
                label: '入库与过滤规则',
                Icon: Filter,
                onClick: () => runWithUnsavedGuard(() => onOpenIngestRules()),
                isActive: false,
              },
            ]
          : []),
        ...(onOpenFeedHealth
          ? [
              {
                id: 'feed_health' as const,
                label: '订阅源健康度',
                Icon: HeartPulse,
                onClick: () => runWithUnsavedGuard(() => onOpenFeedHealth()),
                isActive: false,
              },
            ]
          : []),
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
        if (item.target === 'ingest_rules' && !onOpenIngestRules) return false
        if (item.target === 'feed_health' && !onOpenFeedHealth) return false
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
              {searchQueryTrimmed && (
                <div className="absolute left-0 right-0 top-full z-30 mt-1 max-h-64 overflow-y-auto rounded-xl border border-stone-200 bg-white p-1 shadow-lg dark:border-zinc-700 dark:bg-zinc-900">
                  {searchResults.length === 0 ? (
                    <div className="px-3 py-3 text-center text-xs text-stone-400 dark:text-zinc-500">
                      未找到匹配的设置项
                    </div>
                  ) : (
                    searchResults.map((item) => (
                      <button
                        key={item.id}
                        type="button"
                        onClick={() => {
                          setSettingsSearch('')
                          if (item.target === 'ingest_rules') {
                            runWithUnsavedGuard(() => onOpenIngestRules?.())
                          } else if (item.target === 'feed_health') {
                            runWithUnsavedGuard(() => onOpenFeedHealth?.())
                          } else {
                            handleSelectSection(item.target)
                          }
                        }}
                        className="flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-left text-xs transition hover:bg-stone-100 dark:hover:bg-zinc-800"
                      >
                        <span className="truncate font-medium text-stone-800 dark:text-zinc-100">{item.label}</span>
                        <span className="shrink-0 text-[10px] text-stone-400 dark:text-zinc-500">{item.sectionLabel}</span>
                      </button>
                    ))
                  )}
                </div>
              )}
            </div>
            {navGroups.map((group, groupIdx) => (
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
            ))}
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

          {section === 'theme' && (
            <div className="space-y-5">
              <div className="rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div>
                    <h2 className="flex items-center gap-2 text-base font-semibold">
                      <Palette className="h-4 w-4 text-teal-600" />
                      外观主题与墨水屏
                    </h2>
                    <p className="mt-0.5 text-xs text-stone-500 dark:text-zinc-400">
                      当前生效：<span className="font-medium text-stone-800 dark:text-zinc-200">{themeState.summaryLabel}</span>
                      {!themeState.eink && (
                        <>
                          {' '}· 浅色首选「{themeState.lightPreset.name}」/ 深色首选「{themeState.darkPreset.name}」
                        </>
                      )}
                    </p>
                  </div>
                  <button
                    type="button"
                    disabled={savingTheme}
                    onClick={() =>
                      void applyThemePatch(
                        {
                          theme_mode: 'auto',
                          light_theme: DEFAULT_LIGHT_THEME_ID,
                          dark_theme: DEFAULT_DARK_THEME_ID,
                          eink_mode: 'false',
                        },
                        '已恢复默认外观主题',
                      )
                    }
                    className="inline-flex items-center gap-1.5 rounded-lg border border-stone-200 px-2.5 py-1.5 text-xs font-medium text-stone-600 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
                  >
                    <RotateCcw className="h-3.5 w-3.5" />
                    恢复默认
                  </button>
                </div>

                <div className="mt-4 divide-y divide-stone-100 rounded-xl border border-stone-200/80 dark:divide-zinc-800 dark:border-zinc-800">
                  <label className="flex cursor-pointer items-center justify-between gap-4 px-4 py-3">
                    <div>
                      <div className="font-medium text-stone-900 dark:text-zinc-100">自动切换</div>
                      <div className="text-xs text-stone-500 dark:text-zinc-400">
                        跟随系统浅色 / 深色外观自动切换下面选定的浅色与深色主题
                      </div>
                    </div>
                    <input
                      type="checkbox"
                      checked={!themeState.eink && themeState.mode === 'auto'}
                      disabled={savingTheme}
                      onChange={(e) => {
                        const checked = e.target.checked
                        const nextMode = checked ? 'auto' : prefersDark ? 'dark' : 'light'
                        void applyThemePatch(
                          {
                            theme_mode: nextMode,
                            eink_mode: 'false',
                          },
                          checked ? '已开启跟随系统自动切换' : `已锁定为${nextMode === 'dark' ? '深色' : '浅色'}外观`,
                        )
                      }}
                      className="h-4 w-4 accent-teal-600"
                    />
                  </label>

                  <div className="px-4 py-3">
                    <label className="flex cursor-pointer items-center justify-between gap-4">
                      <div>
                        <div className="font-medium text-stone-900 dark:text-zinc-100">电子墨水屏幕</div>
                        <div className="text-xs text-stone-500 dark:text-zinc-400">
                          纯黑白高对比度显示，关闭过渡动画、毛玻璃与阴影，适合墨水屏与电纸书设备
                        </div>
                      </div>
                      <input
                        type="checkbox"
                        checked={themeState.eink}
                        disabled={savingTheme}
                        onChange={(e) => {
                          const enabled = e.target.checked
                          void applyThemePatch(
                            { eink_mode: String(enabled) },
                            enabled ? '已开启电子墨水屏模式' : '已退出电子墨水屏模式',
                          )
                        }}
                        className="h-4 w-4 accent-teal-600"
                      />
                    </label>
                    <label className="mt-2.5 flex cursor-pointer items-center gap-2 border-t border-stone-100 pt-2.5 text-xs text-stone-600 dark:border-zinc-800 dark:text-zinc-400">
                      <input
                        type="checkbox"
                        checked={form.click_to_page === 'true'}
                        disabled={savingTheme}
                        onChange={(e) =>
                          void applyThemePatch(
                            { click_to_page: String(e.target.checked) },
                            e.target.checked ? '已开启单击页面翻页' : '已关闭单击页面翻页',
                          )
                        }
                        className="h-3.5 w-3.5 accent-teal-600"
                      />
                      <span>联动开启「单击页面翻页」（点击正文上下区域快速翻页）</span>
                    </label>
                  </div>
                </div>
              </div>

              <div className="rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
                <div className="mb-3 flex items-center justify-between">
                  <div>
                    <h3 className="font-semibold text-stone-900 dark:text-zinc-100">浅色主题 (16 套)</h3>
                    <p className="text-xs text-stone-500 dark:text-zinc-400">
                      {themeState.mode === 'auto'
                        ? '系统处于浅色模式时生效'
                        : '点击立即应用该浅色主题'}
                    </p>
                  </div>
                  <span className="text-xs font-medium text-stone-500">{themeState.lightPreset.name}</span>
                </div>
                <div className="grid grid-cols-4 gap-2.5 sm:gap-3">
                  {LIGHT_THEME_PRESETS.map((preset) => {
                    const selected =
                      !themeState.eink &&
                      themeState.lightPreset.id === preset.id &&
                      (themeState.mode === 'light' || themeState.mode === 'auto')
                    const isPreferred = themeState.lightPreset.id === preset.id
                    return (
                      <ThemeSwatchCard
                        key={preset.id}
                        preset={preset}
                        selected={selected}
                        preferred={isPreferred}
                        disabled={savingTheme}
                        onSelect={() => {
                          const keepAuto = themeState.mode === 'auto'
                          const noticeMsg =
                            keepAuto && prefersDark
                              ? `已设「${preset.name}」为浅色首选（当前系统为深色模式）`
                              : `已切换浅色主题：${preset.name}`
                          void applyThemePatch(
                            {
                              light_theme: preset.id,
                              eink_mode: 'false',
                              ...(keepAuto ? {} : { theme_mode: 'light' }),
                            },
                            noticeMsg,
                          )
                        }}
                      />
                    )
                  })}
                </div>
              </div>

              <div className="rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
                <div className="mb-3 flex items-center justify-between">
                  <div>
                    <h3 className="font-semibold text-stone-900 dark:text-zinc-100">深色主题 (16 套)</h3>
                    <p className="text-xs text-stone-500 dark:text-zinc-400">
                      {themeState.mode === 'auto'
                        ? '系统处于深色模式时生效'
                        : '点击立即应用该深色主题'}
                    </p>
                  </div>
                  <span className="text-xs font-medium text-stone-500">{themeState.darkPreset.name}</span>
                </div>
                <div className="grid grid-cols-4 gap-2.5 sm:gap-3">
                  {DARK_THEME_PRESETS.map((preset) => {
                    const selected =
                      !themeState.eink &&
                      themeState.darkPreset.id === preset.id &&
                      (themeState.mode === 'dark' || themeState.mode === 'auto')
                    const isPreferred = themeState.darkPreset.id === preset.id
                    return (
                      <ThemeSwatchCard
                        key={preset.id}
                        preset={preset}
                        selected={selected}
                        preferred={isPreferred}
                        disabled={savingTheme}
                        onSelect={() => {
                          const keepAuto = themeState.mode === 'auto'
                          const noticeMsg =
                            keepAuto && !prefersDark
                              ? `已设「${preset.name}」为深色首选（当前系统为浅色模式）`
                              : `已切换深色主题：${preset.name}`
                          void applyThemePatch(
                            {
                              dark_theme: preset.id,
                              eink_mode: 'false',
                              ...(keepAuto ? {} : { theme_mode: 'dark' }),
                            },
                            noticeMsg,
                          )
                        }}
                      />
                    )
                  })}
                </div>
              </div>

              <div className="rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
                <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <h3 className="font-semibold text-stone-900 dark:text-zinc-100">独立阅读纸面配色</h3>
                    <p className="text-xs text-stone-500 dark:text-zinc-400">
                      可将正文阅读区域与工作台外壳解耦（例如「深邃炭灰」外壳搭配「护眼暖沙」纸面）；电子墨水屏模式始终优先使用黑白高对比度。
                    </p>
                  </div>
                  <button
                    type="button"
                    disabled={savingTheme || themeState.eink}
                    onClick={() => void applyThemePatch({ reader_paper_theme: '' }, '阅读纸面已恢复跟随外壳主题')}
                    className={`rounded-lg border px-2.5 py-1 text-xs font-medium transition disabled:opacity-50 ${
                      !(form.reader_paper_theme || '').trim()
                        ? 'border-teal-600 bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                        : 'border-stone-200 text-stone-600 hover:bg-stone-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800'
                    }`}
                  >
                    跟随外壳主题
                  </button>
                </div>
                {themeState.eink && (
                  <p className="mb-3 rounded-lg bg-stone-100 px-3 py-2 text-xs text-stone-600 dark:bg-zinc-800 dark:text-zinc-300">
                    当前已开启电子墨水屏模式，纸面配色暂不生效；关闭墨水屏模式后即可应用所选纸面。
                  </p>
                )}
                <div className="space-y-3">
                  <div className="grid grid-cols-4 gap-2.5 sm:grid-cols-4">
                    {LIGHT_THEME_PRESETS.slice(0, 8).map((preset) => {
                      const selected = !themeState.eink && (form.reader_paper_theme || '') === preset.id
                      return (
                        <ThemeSwatchCard
                          key={`paper-${preset.id}`}
                          preset={preset}
                          selected={selected}
                          preferred={selected}
                          disabled={savingTheme || themeState.eink}
                          onSelect={() =>
                            void applyThemePatch(
                              { reader_paper_theme: preset.id },
                              `阅读纸面已切换为「${preset.name}」`,
                            )
                          }
                        />
                      )
                    })}
                  </div>
                  <div className="grid grid-cols-4 gap-2.5 sm:grid-cols-4">
                    {DARK_THEME_PRESETS.slice(0, 4).map((preset) => {
                      const selected = !themeState.eink && (form.reader_paper_theme || '') === preset.id
                      return (
                        <ThemeSwatchCard
                          key={`paper-${preset.id}`}
                          preset={preset}
                          selected={selected}
                          preferred={selected}
                          disabled={savingTheme || themeState.eink}
                          onSelect={() =>
                            void applyThemePatch(
                              { reader_paper_theme: preset.id },
                              `阅读纸面已切换为「${preset.name}」`,
                            )
                          }
                        />
                      )
                    })}
                  </div>
                </div>
              </div>
            </div>
          )}

          {section === 'reader' && (
            <form
              onSubmit={(e) => {
                e.preventDefault()
                void saveFormKeys(READER_CSS_KEYS)
              }}
              className="space-y-4 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 className="text-base font-semibold">阅读排版与交互设置</h2>
                <span className="inline-flex items-center gap-1 rounded-full bg-stone-100 px-2.5 py-0.5 text-[11px] font-medium text-stone-500 dark:bg-zinc-800 dark:text-zinc-400">
                  {savingReader && <Loader2 className="h-3 w-3 animate-spin" />}
                  {savingReader ? '保存中…' : '自动保存'}
                </span>
              </div>
              <div className="grid gap-4 sm:grid-cols-3">
                <div>
                  <label className="mb-1 block text-xs text-stone-500">默认阅读模式</label>
                  <select
                    value={form.default_read_mode ?? 'feed'}
                    onChange={(e) => void commitReaderPatch({ default_read_mode: e.target.value })}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="feed">RSS 原文（默认）</option>
                    <option value="fulltext">提取全文（自动加载）</option>
                    <option value="embed">内嵌网页</option>
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">外观主题</label>
                  <button
                    type="button"
                    onClick={() => handleSelectSection('theme')}
                    className="flex w-full items-center justify-between rounded-lg border border-stone-300 px-3 py-2 text-left hover:bg-stone-50 dark:border-zinc-700 dark:bg-zinc-800 dark:hover:bg-zinc-700/70"
                  >
                    <span className="truncate">{themeState.summaryLabel}</span>
                    <span className="ml-2 shrink-0 text-xs text-teal-600 dark:text-teal-400">配置 →</span>
                  </button>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">正文字体</label>
                  <select
                    value={form.font_family ?? 'sans'}
                    onChange={(e) => void commitReaderPatch({ font_family: e.target.value })}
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
                    onChange={(e) => handleFontSizeInput(e.target.value)}
                    onBlur={handleFontSizeBlur}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">行高</label>
                  <select
                    value={form.line_height ?? '1.78'}
                    onChange={(e) => void commitReaderPatch({ line_height: e.target.value })}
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
                    onChange={(e) => void commitReaderPatch({ content_width: e.target.value })}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="620">窄版 (620px)</option>
                    <option value="720">标准 (720px)</option>
                    <option value="840">较宽 (840px)</option>
                    <option value="960">超宽 (960px)</option>
                    <option value="0">自适应全宽</option>
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">默认启动页</label>
                  <select
                    value={form.start_page ?? 'all'}
                    onChange={(e) => void commitReaderPatch({ start_page: e.target.value })}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="all">全部订阅源（无历史则默认）</option>
                    <option value="today">今日文章</option>
                    <option value="history">最近阅读</option>
                    <option value="last">恢复上次阅读位置</option>
                    <option value="pinned">特别关注（置顶订阅）</option>
                    <option value="read_later">稍后阅读</option>
                    {/^((feed|folder|tag):\d+)$/.test(form.start_page ?? '') && (
                      <option value={form.start_page}>固定视图 ({form.start_page})</option>
                    )}
                  </select>
                </div>
              </div>

              <div className="grid gap-4 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-xs text-stone-500">批注正文标记形态</label>
                  <select
                    value={getAnnotationMarkStyle(form)}
                    onChange={(e) => void commitReaderPatch({ annotation_mark_style: e.target.value })}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="underline">下划线（默认，沉浸无遮挡）</option>
                    <option value="highlight">荧光高亮（色块 + 底线）</option>
                    <option value="wavy">波浪下划线（手绘批注感）</option>
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">批注笔记展示方式（可按订阅源单独覆写）</label>
                  <select
                    value={getAnnotationDisplayMode(form)}
                    onChange={(e) => {
                      const nextMode = e.target.value === 'sidebar' ? 'sidebar' : 'popup'
                      void commitReaderPatch({
                        annotation_display_mode: nextMode,
                        annotation_margin_notes: nextMode === 'sidebar' ? 'true' : 'false',
                      })
                    }}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="popup">悬停气泡 Popup（默认，不占右侧版心）</option>
                    <option value="sidebar">侧栏边注展示（宽屏随行排列）</option>
                  </select>
                </div>
              </div>

              <div className="space-y-2.5 pt-1">
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={isReaderTocEnabled(form)}
                    onChange={(e) => void commitReaderPatch({ reader_toc_enabled: String(e.target.checked) })}
                  />
                  <span>启用文章目录（在阅读器顶栏与右侧统一面板提供目录导航）</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.list_infinite_scroll !== 'false'}
                    onChange={(e) => void commitReaderPatch({ list_infinite_scroll: String(e.target.checked) })}
                  />
                  <span>文章列表滚底自动加载下一页</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.show_feed_icons !== 'false'}
                    onChange={(e) => void commitReaderPatch({ show_feed_icons: String(e.target.checked) })}
                  />
                  <span>列表显示订阅源图标</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.show_failed_feed_badge !== 'false'}
                    onChange={(e) => void commitReaderPatch({ show_failed_feed_badge: String(e.target.checked) })}
                  />
                  <span>侧边栏显示订阅源异常计数标签</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.lazy_load_images !== 'false'}
                    onChange={(e) => void commitReaderPatch({ lazy_load_images: String(e.target.checked) })}
                  />
                  <span>启用图像按需懒加载</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.hide_toolbar_on_scroll === 'true'}
                    onChange={(e) => void commitReaderPatch({ hide_toolbar_on_scroll: String(e.target.checked) })}
                  />
                  <span>向下滚动正文时隐藏顶部工具栏（默认固定展示）</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.show_reading_progress === 'true'}
                    onChange={(e) => void commitReaderPatch({ show_reading_progress: String(e.target.checked) })}
                  />
                  <span>显示阅读器顶部进度条（中性灰）</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.click_to_page === 'true'}
                    onChange={(e) => void commitReaderPatch({ click_to_page: String(e.target.checked) })}
                  />
                  <span>单击页面翻页（墨水屏/电纸书推荐开启）</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.wrap_code_blocks !== 'false'}
                    onChange={(e) => void commitReaderPatch({ wrap_code_blocks: String(e.target.checked) })}
                  />
                  <span>代码块自动换行</span>
                </label>
              </div>

              <div className="rounded-xl border border-stone-200/80 bg-stone-50/60 p-3.5 dark:border-zinc-800 dark:bg-zinc-950/40">
                <div className="mb-1 flex items-center justify-between gap-2">
                  <span className="text-xs font-semibold text-stone-700 dark:text-zinc-200">
                    阅读器顶栏固定按钮（最多 3 项）
                  </span>
                  <span className="text-[11px] text-stone-500 dark:text-zinc-400">
                    已固定 {parseReaderToolbarPins(form.reader_toolbar_pins).length} / 3
                  </span>
                </div>
                <p className="mb-2.5 text-[11px] text-stone-500 dark:text-zinc-400">
                  未勾选的动作仍会保留在阅读器右上角「更多」菜单中，保持顶栏清爽专注。
                </p>
                <div className="grid gap-2 sm:grid-cols-2">
                  {READER_TOOLBAR_PIN_OPTIONS.map((opt) => {
                    const currentPins = parseReaderToolbarPins(form.reader_toolbar_pins)
                    const checked = currentPins.includes(opt.id)
                    const disabled = savingReader || (!checked && currentPins.length >= 3)
                    return (
                      <label
                        key={opt.id}
                        className={`flex cursor-pointer items-start gap-2 rounded-lg border px-2.5 py-2 text-xs transition ${
                          checked
                            ? 'border-teal-500/70 bg-teal-50/60 dark:border-teal-700 dark:bg-teal-950/40'
                            : 'border-stone-200 bg-white dark:border-zinc-800 dark:bg-zinc-900'
                        } ${disabled ? 'cursor-not-allowed opacity-55' : ''}`}
                      >
                        <input
                          type="checkbox"
                          checked={checked}
                          disabled={disabled}
                          onChange={(e) => {
                            const nextPins = e.target.checked
                              ? [...currentPins, opt.id].slice(0, 3)
                              : currentPins.filter((id) => id !== opt.id)
                            void commitReaderPatch(
                              { reader_toolbar_pins: JSON.stringify(nextPins) },
                              '已更新阅读器顶栏固定按钮',
                            )
                          }}
                          className="mt-0.5 accent-teal-600"
                        />
                        <div className="min-w-0">
                          <div className="font-medium text-stone-800 dark:text-zinc-200">{opt.label}</div>
                          <div className="text-[11px] text-stone-500 dark:text-zinc-400">{opt.desc}</div>
                        </div>
                      </label>
                    )
                  })}
                </div>
              </div>

              <div>
                <div className="mb-1 flex items-center gap-2">
                  <label className="block text-xs text-stone-500">自定义阅读区 CSS</label>
                  {hasDirtyKeys(READER_CSS_KEYS) && (
                    <span className="rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-medium text-amber-800 dark:bg-amber-950/60 dark:text-amber-300">
                      未保存更改
                    </span>
                  )}
                </div>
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
                className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-4 py-2 font-medium text-white hover:bg-teal-700 disabled:opacity-50"
              >
                <Save className="h-4 w-4" />
                保存自定义 CSS
              </button>
            </form>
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
            <div className="space-y-6">
              <ClashProxyCard
                isAdmin={isAdmin}
                showInfo={showInfo}
                showError={showError}
                clearNotice={clearNotice}
                onDirtyChange={handleClashDirtyChange}
                discardSignal={clashDiscardSignal}
              />

              <form
                onSubmit={(e) => {
                  e.preventDefault()
                  void saveFormKeys(GLOBAL_SETTING_KEYS)
                }}
                className="space-y-4 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900"
              >
              <h2 className="flex flex-wrap items-center gap-2 text-base font-semibold">
                <span>全站抓取调度与代理设置（管理员）</span>
                {hasDirtyKeys(GLOBAL_FETCHER_KEYS) && (
                  <span className="rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-medium text-amber-800 dark:bg-amber-950/60 dark:text-amber-300">
                    未保存更改
                  </span>
                )}
              </h2>
              <div className="space-y-2.5">
                <div>
                  <label className="mb-1 block text-xs text-stone-500">
                    全局代理地址（可选，支持 http:// / https:// / socks5:// / socks5h://）
                  </label>
                  <div className="flex flex-wrap gap-2">
                    <input
                      type="text"
                      value={form.proxy_url ?? ''}
                      onChange={(e) => {
                        setVal('proxy_url', e.target.value)
                        setProxyTestResult(null)
                        setProxyTestError('')
                      }}
                      placeholder="http://192.168.1.2:7890"
                      className="min-w-[220px] flex-1 rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                    />
                    <input
                      type="url"
                      value={proxyTestUrl}
                      onChange={(e) => setProxyTestUrl(e.target.value)}
                      placeholder="https://cp.cloudflare.com/generate_204"
                      aria-label="代理测试目标 URL"
                      className="w-full rounded-lg border border-stone-300 px-3 py-2 font-mono text-xs sm:w-64 dark:border-zinc-700 dark:bg-zinc-800"
                    />
                    <button
                      type="button"
                      disabled={testingProxy}
                      onClick={() => void handleTestAdminProxy()}
                      className="inline-flex items-center gap-1.5 rounded-xl border border-stone-300 px-3.5 py-2 text-xs font-medium text-stone-700 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-200 dark:hover:bg-zinc-800"
                    >
                      {testingProxy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <CheckCircle2 className="h-3.5 w-3.5" />}
                      测试代理连通性
                    </button>
                  </div>
                  <p className="mt-1 text-[11px] text-stone-400">
                    勾选了「优先通过全局代理」的订阅源会直接走此代理；其余订阅源在直连超时、被墙或遇到 403/5xx 时也会自动回退此代理重试一次（覆盖 RSS、全文、WebDAV 与图片下载）。
                  </p>
                  {proxyTestResult && (
                    <div className="mt-2 rounded-lg border border-teal-200 bg-teal-50 px-3 py-2 text-xs text-teal-800 dark:border-teal-900/60 dark:bg-teal-950/40 dark:text-teal-300">
                      通过代理 <span className="font-mono">{proxyTestResult.proxy_url}</span> 访问 <span className="font-mono">{proxyTestResult.test_url}</span> 成功：HTTP {proxyTestResult.status_code} · 延迟 {proxyTestResult.latency_ms} ms
                    </div>
                  )}
                  {proxyTestError && (
                    <div className="mt-2 rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700 dark:border-red-900/60 dark:bg-red-950/40 dark:text-red-300">
                      {proxyTestError}
                    </div>
                  )}
                </div>
                <div className="rounded-xl border border-stone-200 bg-stone-50/80 p-3 text-xs text-stone-600 dark:border-zinc-800 dark:bg-zinc-800/50 dark:text-zinc-300">
                  <div className="font-medium text-stone-800 dark:text-zinc-100">外部代理与内置 Clash 的优先级说明</div>
                  <p className="mt-1 leading-relaxed">
                    若上方已启用「内置 Clash 订阅代理」且内核处于运行状态，所有代理流量将优先经由内置 Clash 本地端口转发；仅在使用外部 Clash Verge / 独立代理网关时，才需要在此填写手动代理地址。
                  </p>
                </div>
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
              <div className="grid gap-4 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-xs text-stone-500">默认刷新间隔（分钟）</label>
                  <input
                    type="number"
                    min={5}
                    max={1440}
                    value={form.default_refresh_min ?? '30'}
                    onChange={(e) => setVal('default_refresh_min', e.target.value)}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">新订阅首次抓取条数上限（0 = 不限）</label>
                  <input
                    type="number"
                    min={0}
                    max={1000}
                    value={form.initial_fetch_max_entries ?? '0'}
                    onChange={(e) => setVal('initial_fetch_max_entries', e.target.value)}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  />
                </div>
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
            </div>
          )}

          {section === 'account' && (
            <div className="space-y-6">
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
                      disabled={changingPwd}
                      value={curPwd}
                      onChange={(e) => setCurPwd(e.target.value)}
                      className="w-full rounded-lg border border-stone-300 px-3 py-2 disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-800"
                    />
                  </div>
                  <div>
                    <label className="mb-1 block text-xs text-stone-500">新密码（至少 6 位）</label>
                    <input
                      type="password"
                      required
                      minLength={6}
                      disabled={changingPwd}
                      value={newPwd}
                      onChange={(e) => setNewPwd(e.target.value)}
                      className="w-full rounded-lg border border-stone-300 px-3 py-2 disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-800"
                    />
                  </div>
                  <div>
                    <label className="mb-1 block text-xs text-stone-500">确认新密码</label>
                    <input
                      type="password"
                      required
                      minLength={6}
                      disabled={changingPwd}
                      value={confirmNewPwd}
                      onChange={(e) => setConfirmNewPwd(e.target.value)}
                      className="w-full rounded-lg border border-stone-300 px-3 py-2 disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-800"
                    />
                  </div>
                  <button
                    type="submit"
                    disabled={changingPwd}
                    className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-4 py-2 font-medium text-white hover:bg-teal-700 disabled:opacity-50"
                  >
                    {changingPwd && <Loader2 className="h-4 w-4 animate-spin" />}
                    {changingPwd ? '更新中…' : '更新密码'}
                  </button>
                </div>
              </form>

              {isDesktopApp() && onToggleCloseToTray && (
                <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
                  <div>
                    <div className="font-semibold">关闭主窗口时最小化到托盘</div>
                    <div className="mt-0.5 text-xs text-stone-500 dark:text-zinc-400">
                      开启后点击关闭按钮不会中断播客播放或退出程序，可从系统托盘或 Dock 图标随时恢复。
                    </div>
                  </div>
                  <input
                    type="checkbox"
                    aria-label="关闭主窗口时最小化到托盘"
                    checked={desktopCloseToTray}
                    onChange={(e) => void onToggleCloseToTray(e.target.checked)}
                    className="h-4 w-4 accent-teal-600"
                  />
                </div>
              )}

              {onLogout && (
                <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
                  <div>
                    <div className="font-semibold text-stone-900 dark:text-zinc-100">退出当前账号</div>
                    <div className="mt-0.5 text-xs text-stone-500 dark:text-zinc-400">
                      注销当前浏览器或桌面端登录凭证，本地保留的订阅与文章数据不受影响。
                    </div>
                  </div>
                  <button
                    type="button"
                    onClick={onLogout}
                    className="inline-flex items-center gap-1.5 rounded-xl border border-red-200 bg-red-50 px-4 py-2 font-medium text-red-600 hover:bg-red-100 dark:border-red-900/50 dark:bg-red-950/30 dark:text-red-400 dark:hover:bg-red-950/50"
                  >
                    <LogOut className="h-4 w-4" />
                    退出登录
                  </button>
                </div>
              )}

              <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
                <div>
                  <div className="font-semibold text-stone-900 dark:text-zinc-100">关于讯堰 FeedWeir</div>
                  <div className="mt-0.5 text-xs text-stone-500 dark:text-zinc-400">
                    当前版本：{clientVersion.label} v{clientVersion.version}
                    {clientVersion.platform === 'desktop' && connectionLabel ? ` · ${connectionLabel}` : ''}
                  </div>
                </div>
                <span className="rounded-lg bg-stone-100 px-2.5 py-1 font-mono text-xs text-stone-600 dark:bg-zinc-800 dark:text-zinc-300">
                  v{clientVersion.version}
                </span>
              </div>
            </div>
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

function StatCard({ label, value, sub }: { label: string; value: string; sub: string }) {
  return (
    <div className="rounded-2xl border border-stone-200 bg-white p-4 dark:border-zinc-800 dark:bg-zinc-900">
      <div className="text-xs text-stone-500 dark:text-zinc-400">{label}</div>
      <div className="mt-1 text-xl font-bold text-stone-900 dark:text-zinc-100">{value}</div>
      <div className="mt-0.5 text-[11px] text-stone-400">{sub}</div>
    </div>
  )
}

function ThemeSwatchCard({
  preset,
  selected,
  preferred,
  disabled,
  onSelect,
}: {
  preset: ThemePreset
  selected: boolean
  preferred: boolean
  disabled?: boolean
  onSelect: () => void
}) {
  return (
    <button
      type="button"
      data-theme-swatch="true"
      aria-pressed={selected}
      disabled={disabled}
      onClick={onSelect}
      title={preset.name}
      style={{
        backgroundColor: preset.surface,
        color: preset.text,
        borderColor: selected ? preset.accent : preset.border,
      }}
      className={`relative flex aspect-square flex-col items-center justify-center rounded-2xl border-2 p-2 transition hover:scale-[1.02] disabled:opacity-60 ${
        selected ? 'ring-2 ring-teal-500/35' : ''
      }`}
    >
      {preferred && (
        <span
          data-theme-swatch="true"
          style={{
            backgroundColor: preset.accent,
            color: preset.mode === 'dark' ? '#09090b' : '#ffffff',
          }}
          className="absolute right-1.5 top-1.5 inline-flex h-4 w-4 items-center justify-center rounded-full"
        >
          <Check className="h-2.5 w-2.5 stroke-[3]" />
        </span>
      )}
      <span data-theme-swatch="true" className="text-lg font-semibold tracking-tight sm:text-xl">
        Aa
      </span>
      <span
        data-theme-swatch="true"
        style={{ color: preset.muted }}
        className="mt-1 max-w-full truncate text-[10px] font-medium"
      >
        {preset.name}
      </span>
    </button>
  )
}
