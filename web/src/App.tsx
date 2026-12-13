import { Loader2, RefreshCw, Server } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api, setTokenUpdatedHandler, setUnauthorizedHandler } from './api/client'
import { AddFeedModal } from './components/AddFeedModal'
import { ArticleReader } from './components/ArticleReader'
import { GlobalPodcastBar } from './components/AudioPlayer'
import { EntryList } from './components/EntryList'
import { FeedEditModal } from './components/FeedEditModal'
import { ShortcutsModal } from './components/ShortcutsModal'
import { Sidebar } from './components/Sidebar'
import { AuthPage } from './pages/AuthPage'
import { SettingsPage } from './pages/SettingsPage'
import {
  type DesktopConfig,
  type ServerProfile,
  isDesktopApp,
  loadDesktopConfig,
  normalizeServerURL,
  openExternalURL,
  probeServer,
  saveDesktopConfig,
  syncActiveConnection,
  syncNativeTheme,
  updateUnreadBadge,
} from './platform/bridge'
import type { Entry, Feed, Folder, PodcastTrack, ReadMode, ScopeState, SettingsMap, Tag, User, ViewConfig } from './types'
import { buildAppURL, parseAppURL } from './utils/urlSync'
import {
  normalizeReadMode,
  parseJSONSafe,
  parseStartPage,
  resolveArticleReadMode,
  resolveViewConfig,
  safeExternalURL,
  serializeStartPage,
} from './utils/viewConfig'

type Pane = 'sidebar' | 'list' | 'article'

export default function App() {
  const [authReady, setAuthReady] = useState(false)
  const [authError, setAuthError] = useState('')
  const [hasUser, setHasUser] = useState(false)
  const [user, setUser] = useState<User | null>(null)

  const [pageMode, setPageMode] = useState<'reader' | 'settings'>('reader')
  const [isMobile, setIsMobile] = useState(() => window.innerWidth < 768)
  const [activePane, setActivePane] = useState<Pane>('list')

  const [settings, setSettings] = useState<SettingsMap>({})
  const [metadataReady, setMetadataReady] = useState(false)
  const [folders, setFolders] = useState<Folder[]>([])
  const [feeds, setFeeds] = useState<Feed[]>([])
  const [tags, setTags] = useState<Tag[]>([])
  const [totalUnread, setTotalUnread] = useState(0)
  const [readLaterCount, setReadLaterCount] = useState(0)

  const [scope, setScope] = useState<ScopeState>({ scope: 'all', targetId: 0, label: '全部订阅源' })
  const [searchQuery, setSearchQuery] = useState('')
  const [debouncedQuery, setDebouncedQuery] = useState('')
  const [entries, setEntries] = useState<Entry[]>([])
  const [totalEntries, setTotalEntries] = useState(0)
  const [loadingEntries, setLoadingEntries] = useState(false)
  const [selectedEntry, setSelectedEntry] = useState<Entry | null>(null)
  const [readMode, setReadMode] = useState<ReadMode>('feed')

  const [sidebarCollapsed, setSidebarCollapsed] = useState(false)
  const [fullscreen, setFullscreen] = useState(false)
  const [shortcutsOpen, setShortcutsOpen] = useState(false)
  const [addFeedOpen, setAddFeedOpen] = useState(false)
  const [addFeedInitialTab, setAddFeedInitialTab] = useState<'feed' | 'opml'>('feed')
  const [editingFeed, setEditingFeed] = useState<Feed | null>(null)
  const [loadingFulltext, setLoadingFulltext] = useState(false)
  const [archivingMedia, setArchivingMedia] = useState(false)
  const [activePodcast, setActivePodcast] = useState<PodcastTrack | null>(null)
  const [podcastPlayTrigger, setPodcastPlayTrigger] = useState(0)
  const [toast, setToast] = useState<string>('')

  const desktopMode = isDesktopApp()
  const [desktopConfig, setDesktopConfig] = useState<DesktopConfig>({ activeProfileId: '', profiles: [] })
  const [connectedUrl, setConnectedUrl] = useState('')
  const [probingServer, setProbingServer] = useState(false)
  const [desktopAuthNotice, setDesktopAuthNotice] = useState('')
  const desktopConfigRef = useRef<DesktopConfig>(desktopConfig)
  desktopConfigRef.current = desktopConfig
  const desktopConnectSeqRef = useRef(0)

  const updateDesktopConfig = useCallback(
    async (updater: (cur: DesktopConfig) => DesktopConfig, persist = true): Promise<DesktopConfig> => {
      const nextCfg = updater(desktopConfigRef.current)
      desktopConfigRef.current = nextCfg
      setDesktopConfig(nextCfg)
      if (persist) {
        await saveDesktopConfig(nextCfg)
      }
      return nextCfg
    },
    [],
  )

  const entryReqSeqRef = useRef(0)
  const bgRefreshTimersRef = useRef<number[]>([])
  const urlHydratedRef = useRef(false)
  const skipHistoryPushRef = useRef(false)
  const routeReqSeqRef = useRef(0)
  const userRef = useRef<User | null>(null)
  userRef.current = user
  const selectedEntryIdRef = useRef<number | null>(null)
  selectedEntryIdRef.current = selectedEntry?.id ?? null
  const readModeRef = useRef<ReadMode>('feed')
  readModeRef.current = readMode
  const fulltextReqSeqRef = useRef(0)
  const autoFetchFailedIdsRef = useRef<Set<number>>(new Set())
  const prefetchedIdsRef = useRef<Set<number>>(new Set())
  const fulltextPromiseMapRef = useRef<Map<number, Promise<Entry>>>(new Map())

  const clearBackgroundRefreshTimers = useCallback(() => {
    for (const id of bgRefreshTimersRef.current) {
      window.clearTimeout(id)
    }
    bgRefreshTimersRef.current = []
  }, [])

  const notifyError = useCallback((err: unknown) => {
    const msg = err instanceof Error ? err.message : String(err)
    setToast(msg)
    setTimeout(() => setToast((cur) => (cur === msg ? '' : cur)), 5500)
  }, [])

  const resetSessionState = useCallback(
    (clearURL = false) => {
      entryReqSeqRef.current += 1
      routeReqSeqRef.current += 1
      fulltextReqSeqRef.current += 1
      urlHydratedRef.current = false
      skipHistoryPushRef.current = false
      clearBackgroundRefreshTimers()
      setMetadataReady(false)
      setPageMode('reader')
      setActivePane('list')
      setSettings({})
      setFolders([])
      setFeeds([])
      setTags([])
      setTotalUnread(0)
      setReadLaterCount(0)
      setScope({ scope: 'all', targetId: 0, label: '全部订阅源' })
      setSearchQuery('')
      setDebouncedQuery('')
      setEntries([])
      setTotalEntries(0)
      setLoadingEntries(false)
      setSelectedEntry(null)
      setReadMode('feed')
      autoFetchFailedIdsRef.current.clear()
      prefetchedIdsRef.current.clear()
      fulltextPromiseMapRef.current.clear()
      setActivePodcast(null)
      setPodcastPlayTrigger(0)
      setFullscreen(false)
      setShortcutsOpen(false)
      setAddFeedOpen(false)
      setAddFeedInitialTab('feed')
      setEditingFeed(null)
      setLoadingFulltext(false)
      setArchivingMedia(false)
      if (clearURL && (window.location.pathname !== '/' || window.location.search !== '' || window.location.hash !== '')) {
        window.history.replaceState(null, '', '/')
      }
      updateUnreadBadge(0)
    },
    [clearBackgroundRefreshTimers],
  )

  useEffect(() => clearBackgroundRefreshTimers, [clearBackgroundRefreshTimers])

  useEffect(() => {
    if (user) {
      updateUnreadBadge(totalUnread)
    }
  }, [user, totalUnread])

  // Sync desktop token updates back into persisted ServerProfile
  useEffect(() => {
    if (!desktopMode) return
    setTokenUpdatedHandler((nextToken) => {
      void updateDesktopConfig((cur) => {
        if (!cur.activeProfileId) return cur
        return {
          ...cur,
          profiles: cur.profiles.map((p) =>
            p.id === cur.activeProfileId ? { ...p, token: nextToken } : p,
          ),
        }
      })
    })
    return () => setTokenUpdatedHandler(null)
  }, [desktopMode, updateDesktopConfig])

  // Register global 401 handler
  useEffect(() => {
    setUnauthorizedHandler(() => {
      resetSessionState(true)
      setUser(null)
      setHasUser(true)
      if (desktopMode) {
        setDesktopAuthNotice('登录凭证已失效或服务端拒绝认证，请重新登录')
        void updateDesktopConfig((cur) => ({
          ...cur,
          profiles: cur.profiles.map((p) =>
            p.id === cur.activeProfileId ? { ...p, token: '' } : p,
          ),
        }))
        void syncActiveConnection(connectedUrl, '')
      }
    })
    return () => setUnauthorizedHandler(null)
  }, [resetSessionState, desktopMode, connectedUrl, updateDesktopConfig])

  useEffect(() => {
    if (authReady && !user) {
      resetSessionState(true)
    }
  }, [authReady, user, resetSessionState])

  // Debounce search query
  useEffect(() => {
    const t = setTimeout(() => setDebouncedQuery(searchQuery.trim()), 250)
    return () => clearTimeout(t)
  }, [searchQuery])

  // Track responsive mobile vs desktop for independent view configs
  useEffect(() => {
    const onResize = () => setIsMobile(window.innerWidth < 768)
    window.addEventListener('resize', onResize)
    return () => window.removeEventListener('resize', onResize)
  }, [])

  // Theme application (light / sepia / dark / auto)
  useEffect(() => {
    const theme = settings.theme || 'auto'
    const apply = () => {
      const dark =
        theme === 'dark' || (theme === 'auto' && window.matchMedia('(prefers-color-scheme: dark)').matches)
      const sepia = theme === 'sepia' && !dark
      document.documentElement.classList.toggle('dark', dark)
      document.documentElement.classList.toggle('sepia', sepia)
      syncNativeTheme(theme)
    }
    apply()
    const mq = window.matchMedia('(prefers-color-scheme: dark)')
    mq.addEventListener('change', apply)
    return () => mq.removeEventListener('change', apply)
  }, [settings.theme])

  const authenticateProbedProfile = useCallback(
    async (seq: number, probedUrl: string, profileId: string, token: string) => {
      setConnectedUrl(probedUrl)
      await syncActiveConnection(probedUrl, token)
      if (seq !== desktopConnectSeqRef.current) return

      const res = await api.authStatus()
      if (seq !== desktopConnectSeqRef.current) return
      setHasUser(res.has_user)
      setAuthError('')
      setDesktopAuthNotice('')
      if (res.authenticated && res.user) {
        setUser(res.user)
      } else {
        setUser(null)
        if (token) {
          await updateDesktopConfig((cur) => ({
            ...cur,
            profiles: cur.profiles.map((p) => (p.id === profileId ? { ...p, token: '' } : p)),
          }))
          if (seq !== desktopConnectSeqRef.current) return
          await syncActiveConnection(probedUrl, '')
        }
      }
    },
    [updateDesktopConfig],
  )

  const connectDesktopProfile = useCallback(
    async (cfg: DesktopConfig, profileId: string) => {
      const seq = ++desktopConnectSeqRef.current
      const profile = cfg.profiles.find((p) => p.id === profileId)
      setAuthError('')
      setDesktopAuthNotice('')
      if (!profile || (!profile.localUrl && !profile.remoteUrl && !profile.activeUrl)) {
        setConnectedUrl('')
        await syncActiveConnection('', '')
        if (seq === desktopConnectSeqRef.current) {
          setUser(null)
          setAuthReady(true)
        }
        return
      }
      setAuthReady(false)
      setProbingServer(true)
      try {
        const probed = await probeServer(profile.localUrl, profile.remoteUrl || profile.activeUrl)
        if (seq !== desktopConnectSeqRef.current) return
        await updateDesktopConfig((cur) => ({
          ...cur,
          activeProfileId: profile.id,
          profiles: cur.profiles.map((p) => (p.id === profile.id ? { ...p, activeUrl: probed.url } : p)),
        }))
        if (seq !== desktopConnectSeqRef.current) return
        await authenticateProbedProfile(seq, probed.url, profile.id, profile.token)
      } catch (err) {
        if (seq === desktopConnectSeqRef.current) {
          setConnectedUrl('')
          setUser(null)
          setAuthError((err as Error).message || '无法连接到 FeedWeir 服务端')
        }
      } finally {
        if (seq === desktopConnectSeqRef.current) {
          setProbingServer(false)
          setAuthReady(true)
        }
      }
    },
    [authenticateProbedProfile, updateDesktopConfig],
  )

  const checkAuthStatus = useCallback(() => {
    setAuthError('')
    setAuthReady(false)
    if (desktopMode) {
      const seq = desktopConnectSeqRef.current
      void loadDesktopConfig()
        .then((cfg) => {
          if (seq !== desktopConnectSeqRef.current) return
          desktopConfigRef.current = cfg
          setDesktopConfig(cfg)
          void connectDesktopProfile(cfg, cfg.activeProfileId)
        })
        .catch((err) => {
          setAuthError((err as Error).message || '读取桌面配置失败')
          setAuthReady(true)
        })
      return
    }
    api
      .authStatus()
      .then((res) => {
        setHasUser(res.has_user)
        setUser(res.authenticated ? res.user : null)
      })
      .catch((err) => {
        setAuthError((err as Error).message || '无法连接到 FeedWeir 服务端')
      })
      .finally(() => setAuthReady(true))
  }, [desktopMode, connectDesktopProfile])

  useEffect(() => {
    checkAuthStatus()
  }, [checkAuthStatus])

  const loadMetadata = useCallback(async () => {
    try {
      const [folderRes, feedRes, tagRes, setRes] = await Promise.all([
        api.listFolders(),
        api.listFeeds(),
        api.listTags(),
        api.getSettings(),
      ])
      setFolders(folderRes.folders)
      setFeeds(feedRes.feeds)
      setTotalUnread(feedRes.total_unread)
      setReadLaterCount(feedRes.read_later_count)
      setTags(tagRes.tags)
      setSettings(setRes.settings)
    } catch (err) {
      notifyError(err)
    } finally {
      if (userRef.current) {
        setMetadataReady(true)
      }
    }
  }, [notifyError])

  useEffect(() => {
    if (user) {
      void loadMetadata()
    }
  }, [user, loadMetadata])

  const { config: viewConfig, isCustomFeed, deviceKey } = useMemo(
    () => resolveViewConfig(settings, scope, isMobile),
    [settings, scope, isMobile],
  )

  const loadEntries = useCallback(
    async (offset = 0, append = false) => {
      if (!user) return
      const seq = ++entryReqSeqRef.current
      setLoadingEntries(true)
      try {
        const res = await api.listEntries({
          scope: scope.scope,
          target_id: scope.targetId,
          only_unread: viewConfig.only_unread,
          sort_asc: viewConfig.sort_asc,
          q: debouncedQuery || undefined,
          limit: 50,
          offset,
        })
        if (seq !== entryReqSeqRef.current) return
        setEntries((prev) => {
          if (!append) return res.entries
          const seen = new Set(prev.map((p) => p.id))
          return [...prev, ...res.entries.filter((n) => !seen.has(n.id))]
        })
        setTotalEntries(res.total)
      } catch (err) {
        if (seq === entryReqSeqRef.current) notifyError(err)
      } finally {
        if (seq === entryReqSeqRef.current) setLoadingEntries(false)
      }
    },
    [user, scope.scope, scope.targetId, viewConfig.only_unread, viewConfig.sort_asc, debouncedQuery, notifyError],
  )

  useEffect(() => {
    if (user && pageMode === 'reader') {
      void loadEntries(0, false)
    }
  }, [user, pageMode, loadEntries])

  const scheduleBackgroundReload = useCallback(() => {
    clearBackgroundRefreshTimers()
    const delays = [2500, 6000, 12000, 22000]
    bgRefreshTimersRef.current = delays.map((ms) =>
      window.setTimeout(() => {
        void loadMetadata()
        void loadEntries(0, false)
      }, ms),
    )
  }, [clearBackgroundRefreshTimers, loadMetadata, loadEntries])

  const fetchFulltextDeduped = useCallback((entryId: number): Promise<Entry> => {
    const existing = fulltextPromiseMapRef.current.get(entryId)
    if (existing) return existing
    const p = api.fetchFulltext(entryId).finally(() => {
      fulltextPromiseMapRef.current.delete(entryId)
    })
    fulltextPromiseMapRef.current.set(entryId, p)
    return p
  }, [])

  const triggerFulltextFetch = useCallback(
    async (entry: Entry, isAuto = false) => {
      const reqSeq = ++fulltextReqSeqRef.current
      if (!isAuto) {
        autoFetchFailedIdsRef.current.delete(entry.id)
      }
      setLoadingFulltext(true)
      try {
        const updated = await fetchFulltextDeduped(entry.id)
        if (!userRef.current) return
        setEntries((prev) => prev.map((e) => (e.id === entry.id ? updated : e)))
        if (selectedEntryIdRef.current === entry.id && reqSeq === fulltextReqSeqRef.current) {
          setSelectedEntry(updated)
          if (!isAuto || readModeRef.current === 'fulltext') {
            setReadMode('fulltext')
          }
        }
      } catch (err) {
        if (isAuto) {
          autoFetchFailedIdsRef.current.add(entry.id)
          if (selectedEntryIdRef.current === entry.id && reqSeq === fulltextReqSeqRef.current) {
            setReadMode((cur) => (cur === 'fulltext' ? 'feed' : cur))
          }
        }
        notifyError(err)
      } finally {
        if (reqSeq === fulltextReqSeqRef.current) {
          setLoadingFulltext(false)
        }
      }
    },
    [fetchFulltextDeduped, notifyError],
  )

  const handleFetchFulltext = useCallback(
    async (entry: Entry) => {
      await triggerFulltextFetch(entry, false)
    },
    [triggerFulltextFetch],
  )

  const openEntryWithDefaultMode = useCallback(
    (entry: Entry) => {
      fulltextReqSeqRef.current += 1
      setLoadingFulltext(false)
      const resolved = resolveArticleReadMode(entry, feeds, settings)
      setReadMode(resolved.mode)
      setSelectedEntry(entry)
      setActivePane('article')
      if (resolved.autoFetchFulltext && !autoFetchFailedIdsRef.current.has(entry.id)) {
        void triggerFulltextFetch(entry, true)
      } else if (resolved.autoFetchFulltext && autoFetchFailedIdsRef.current.has(entry.id)) {
        setReadMode('feed')
      }
    },
    [feeds, settings, triggerFulltextFetch],
  )

  const applyRouteFromLocation = useCallback(
    async (isInitial = false) => {
      const reqSeq = ++routeReqSeqRef.current
      const parsed = parseAppURL(window.location.pathname, window.location.search)
      skipHistoryPushRef.current = true
      setPageMode(parsed.pageMode)

      let targetScope = parsed.scope
      if (
        isInitial &&
        !parsed.entryId &&
        parsed.scope?.scope === 'all' &&
        window.location.pathname === '/' &&
        !window.location.search &&
        settings.start_page &&
        settings.start_page !== 'all'
      ) {
        targetScope = parseStartPage(settings.start_page)
      }

      if (targetScope) {
        let nextLabel = targetScope.label
        if (targetScope.scope === 'feed') {
          const found = feeds.find((f) => f.id === targetScope!.targetId)
          if (found) nextLabel = found.title
        } else if (targetScope.scope === 'folder') {
          const found = folders.find((f) => f.id === targetScope!.targetId)
          if (found) nextLabel = found.name
        } else if (targetScope.scope === 'tag') {
          const found = tags.find((t) => t.id === targetScope!.targetId)
          if (found) nextLabel = found.name
        }
        setScope({ ...targetScope, label: nextLabel })
      }

      if (parsed.entryId) {
        const existing = entries.find((e) => e.id === parsed.entryId)
        if (existing) {
          openEntryWithDefaultMode(existing)
        } else {
          try {
            const fetched = await api.getEntry(parsed.entryId)
            if (!userRef.current || reqSeq !== routeReqSeqRef.current) return
            skipHistoryPushRef.current = true
            openEntryWithDefaultMode(fetched)
          } catch {
            if (!userRef.current || reqSeq !== routeReqSeqRef.current) return
            setSelectedEntry(null)
            setActivePane('list')
          }
        }
      } else {
        setSelectedEntry(null)
        if (parsed.pageMode === 'reader') {
          setActivePane('list')
        }
      }

      if (isInitial && userRef.current && reqSeq === routeReqSeqRef.current) {
        urlHydratedRef.current = true
      }
    },
    [entries, feeds, folders, tags, settings.start_page, openEntryWithDefaultMode],
  )

  useEffect(() => {
    if (!user || !metadataReady) return
    if (!urlHydratedRef.current) {
      void applyRouteFromLocation(true)
    }
  }, [user, metadataReady, applyRouteFromLocation])

  useEffect(() => {
    if (!user) return
    const onPopState = () => {
      void applyRouteFromLocation(false)
    }
    window.addEventListener('popstate', onPopState)
    return () => window.removeEventListener('popstate', onPopState)
  }, [user, applyRouteFromLocation])

  // Resolve deep-linked scope display label once metadata loads
  useEffect(() => {
    if (!user || scope.targetId <= 0) return
    if (scope.scope === 'feed') {
      const f = feeds.find((item) => item.id === scope.targetId)
      if (f && scope.label !== f.title) {
        setScope((prev) => (prev.scope === 'feed' && prev.targetId === f.id ? { ...prev, label: f.title } : prev))
      }
    } else if (scope.scope === 'folder') {
      const f = folders.find((item) => item.id === scope.targetId)
      if (f && scope.label !== f.name) {
        setScope((prev) => (prev.scope === 'folder' && prev.targetId === f.id ? { ...prev, label: f.name } : prev))
      }
    } else if (scope.scope === 'tag') {
      const t = tags.find((item) => item.id === scope.targetId)
      if (t && scope.label !== t.name) {
        setScope((prev) => (prev.scope === 'tag' && prev.targetId === t.id ? { ...prev, label: t.name } : prev))
      }
    }
  }, [user, scope.scope, scope.targetId, scope.label, feeds, folders, tags])

  // Sync reader/settings state to browser address bar & document title
  useEffect(() => {
    if (!user || !urlHydratedRef.current) return
    if (pageMode === 'settings') {
      document.title = '设置 - 讯堰 FeedWeir'
    } else if (selectedEntry) {
      document.title = `${selectedEntry.title} - 讯堰 FeedWeir`
    } else if (scope.label) {
      document.title = `${scope.label} - 讯堰 FeedWeir`
    } else {
      document.title = '讯堰 FeedWeir'
    }

    const nextURL = buildAppURL(pageMode, scope, selectedEntry, feeds)
    const curURL = `${window.location.pathname}${window.location.search}${window.location.hash}`
    if (skipHistoryPushRef.current) {
      skipHistoryPushRef.current = false
      if (nextURL !== curURL) {
        window.history.replaceState(null, '', nextURL)
      }
      return
    }
    if (nextURL !== curURL) {
      const nextPath = nextURL.split('#')[0]
      if (nextPath === window.location.pathname && !window.location.search) {
        window.history.replaceState(null, '', nextURL)
      } else {
        window.history.pushState(null, '', nextURL)
      }
    }
  }, [user, pageMode, scope, selectedEntry, feeds])

  const selectAndOpenEntry = useCallback(
    async (entry: Entry) => {
      openEntryWithDefaultMode(entry)
      if (!entry.is_read) {
        setEntries((prev) => prev.map((e) => (e.id === entry.id ? { ...e, is_read: true } : e)))
        setSelectedEntry((prev) => (prev && prev.id === entry.id ? { ...prev, is_read: true } : prev))
        setTotalUnread((c) => Math.max(0, c - 1))
        setFeeds((prev) =>
          prev.map((f) => (f.id === entry.feed_id ? { ...f, unread_count: Math.max(0, f.unread_count - 1) } : f)),
        )
        try {
          await api.updateEntry(entry.id, { is_read: true })
        } catch (err) {
          notifyError(err)
          void loadMetadata()
        }
      }
    },
    [openEntryWithDefaultMode, notifyError, loadMetadata],
  )

  const handleToggleRead = useCallback(
    async (entry: Entry) => {
      try {
        const updated = await api.updateEntry(entry.id, { is_read: !entry.is_read })
        setEntries((prev) => prev.map((e) => (e.id === entry.id ? updated : e)))
        setSelectedEntry((prev) => (prev?.id === entry.id ? updated : prev))
        void loadMetadata()
      } catch (err) {
        notifyError(err)
      }
    },
    [loadMetadata, notifyError],
  )

  const handleToggleReadLater = useCallback(
    async (entry: Entry) => {
      try {
        const updated = await api.updateEntry(entry.id, { is_read_later: !entry.is_read_later })
        setEntries((prev) => prev.map((e) => (e.id === entry.id ? updated : e)))
        setSelectedEntry((prev) => (prev?.id === entry.id ? updated : prev))
        void loadMetadata()
      } catch (err) {
        notifyError(err)
      }
    },
    [loadMetadata, notifyError],
  )

  const handleArchiveMedia = useCallback(
    async (entry: Entry) => {
      setArchivingMedia(true)
      try {
        const res = await api.archiveMedia(entry.id)
        setEntries((prev) => prev.map((e) => (e.id === entry.id ? res.entry : e)))
        setSelectedEntry((prev) => (prev?.id === entry.id ? res.entry : prev))
      } catch (err) {
        notifyError(err)
      } finally {
        setArchivingMedia(false)
      }
    },
    [notifyError],
  )

  const handleToggleTag = useCallback(
    async (tagId: number, attached: boolean) => {
      if (!selectedEntry) return
      try {
        const updated = attached
          ? await api.detachTag(selectedEntry.id, tagId)
          : await api.attachTag(selectedEntry.id, tagId)
        setSelectedEntry(updated)
        setEntries((prev) => prev.map((e) => (e.id === updated.id ? updated : e)))
        void loadMetadata()
      } catch (err) {
        notifyError(err)
      }
    },
    [selectedEntry, loadMetadata, notifyError],
  )

  const handleUpdateViewConfig = useCallback(
    async (next: ViewConfig, customForFeed: boolean) => {
      const globalKey = deviceKey === 'mobile' ? 'view_mobile_global' : 'view_desktop_global'
      const overrides = parseJSONSafe<Record<string, Partial<ViewConfig>>>(settings.view_feed_overrides, {})
      const overrideKey = `${deviceKey}:${scope.targetId}`

      const patch: SettingsMap = {}
      if (scope.scope === 'feed' && scope.targetId > 0 && customForFeed) {
        overrides[overrideKey] = next
        patch.view_feed_overrides = JSON.stringify(overrides)
      } else {
        patch[globalKey] = JSON.stringify(next)
      }

      try {
        const res = await api.updateSettings(patch)
        setSettings(res.settings)
      } catch (err) {
        notifyError(err)
      }
    },
    [deviceKey, settings.view_feed_overrides, scope.scope, scope.targetId, notifyError],
  )

  const handleResetFeedOverride = useCallback(async () => {
    if (scope.scope !== 'feed' || scope.targetId <= 0) return
    const overrides = parseJSONSafe<Record<string, Partial<ViewConfig>>>(settings.view_feed_overrides, {})
    const overrideKey = `${deviceKey}:${scope.targetId}`
    if (!overrides[overrideKey]) return
    delete overrides[overrideKey]
    try {
      const res = await api.updateSettings({ view_feed_overrides: JSON.stringify(overrides) })
      setSettings(res.settings)
    } catch (err) {
      notifyError(err)
    }
  }, [scope.scope, scope.targetId, deviceKey, settings.view_feed_overrides, notifyError])

  const handleMarkAboveRead = useCallback(async () => {
    if (entries.length === 0) return
    const idx = selectedEntry ? entries.findIndex((e) => e.id === selectedEntry.id) : entries.length - 1
    const targetIdx = idx >= 0 ? idx : entries.length - 1
    const ids = entries.slice(0, targetIdx + 1).filter((e) => !e.is_read).map((e) => e.id)
    if (ids.length === 0) return
    try {
      await api.markRead({ entry_ids: ids })
      await Promise.all([loadEntries(0, false), loadMetadata()])
    } catch (err) {
      notifyError(err)
    }
  }, [entries, selectedEntry, loadEntries, loadMetadata, notifyError])

  const handleMarkAllRead = useCallback(async () => {
    try {
      await api.markRead({ scope: scope.scope, target_id: scope.targetId })
      await Promise.all([loadEntries(0, false), loadMetadata()])
    } catch (err) {
      notifyError(err)
    }
  }, [scope, loadEntries, loadMetadata, notifyError])

  const handleRefresh = useCallback(async () => {
    try {
      if (scope.scope === 'feed' && scope.targetId > 0) {
        await api.refreshFeed(scope.targetId)
        await Promise.all([loadEntries(0, false), loadMetadata()])
      } else {
        await api.refreshAllFeeds()
        scheduleBackgroundReload()
      }
    } catch (err) {
      notifyError(err)
    }
  }, [scope, loadEntries, loadMetadata, scheduleBackgroundReload, notifyError])

  const selectedIndex = useMemo(
    () => (selectedEntry ? entries.findIndex((e) => e.id === selectedEntry.id) : -1),
    [entries, selectedEntry],
  )

  const stepEntry = useCallback(
    (delta: number) => {
      if (entries.length === 0) return
      const nextIdx =
        selectedIndex < 0
          ? delta > 0
            ? 0
            : entries.length - 1
          : Math.max(0, Math.min(entries.length - 1, selectedIndex + delta))
      void selectAndOpenEntry(entries[nextIdx])
    },
    [entries, selectedIndex, selectAndOpenEntry],
  )

  const handleChangeFontSize = useCallback(
    async (delta: number) => {
      const current = Number(settings.font_size || 17)
      const next = Math.max(13, Math.min(28, current + delta))
      try {
        const res = await api.updateSettings({ font_size: String(next) })
        setSettings(res.settings)
      } catch (err) {
        notifyError(err)
      }
    },
    [settings.font_size, notifyError],
  )

  // Global Keyboard Shortcuts (including H / L / ArrowLeft / ArrowRight)
  useEffect(() => {
    if (!user || pageMode !== 'reader') return
    const onKeyDown = (e: KeyboardEvent) => {
      const tag = (e.target as HTMLElement)?.tagName
      if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || (e.target as HTMLElement)?.isContentEditable) {
        return
      }
      if (e.metaKey || e.ctrlKey || e.altKey) return

      if (e.key === '?' || (e.shiftKey && e.key === '/')) {
        e.preventDefault()
        setShortcutsOpen((v) => !v)
        return
      }
      if (e.key === 'Escape') {
        setShortcutsOpen(false)
        setAddFeedOpen(false)
        return
      }

      const key = e.key.toLowerCase()
      if (key === 'h' || e.key === 'ArrowLeft') {
        e.preventDefault()
        if (activePane === 'article') {
          setActivePane('list')
        } else {
          if (!isMobile && sidebarCollapsed) setSidebarCollapsed(false)
          setActivePane('sidebar')
        }
      } else if (key === 'l' || e.key === 'ArrowRight') {
        e.preventDefault()
        if (activePane === 'sidebar') {
          setActivePane('list')
        } else if (activePane === 'list') {
          if (!selectedEntry && entries.length > 0) {
            void selectAndOpenEntry(entries[0])
          } else {
            setActivePane('article')
          }
        }
      } else if (key === 'j' || e.key === 'ArrowDown' || key === 'n') {
        e.preventDefault()
        stepEntry(1)
      } else if (key === 'k' || e.key === 'ArrowUp' || key === 'p') {
        e.preventDefault()
        stepEntry(-1)
      } else if (key === 'o' || e.key === 'Enter') {
        if (!selectedEntry && entries.length > 0) {
          e.preventDefault()
          void selectAndOpenEntry(entries[0])
        } else if (selectedEntry) {
          e.preventDefault()
          setActivePane('article')
        }
      } else if (key === 'a' && !e.shiftKey) {
        e.preventDefault()
        setAddFeedInitialTab('feed')
        setAddFeedOpen(true)
      } else if (key === 'r' && !e.shiftKey) {
        e.preventDefault()
        void handleRefresh()
      } else if (key === 'b' && !e.shiftKey) {
        e.preventDefault()
        void handleUpdateViewConfig({ ...viewConfig, only_unread: !viewConfig.only_unread }, isCustomFeed)
      } else if (key === 'm') {
        e.preventDefault()
        if (e.shiftKey) {
          void handleMarkAllRead()
        } else {
          void handleMarkAboveRead()
        }
      } else if (e.key === ',') {
        if (selectedEntry) {
          e.preventDefault()
          void handleToggleRead(selectedEntry)
        }
      } else if (key === 'y') {
        if (selectedEntry) {
          e.preventDefault()
          void handleToggleReadLater(selectedEntry)
        }
      } else if (key === 'i') {
        if (selectedEntry) {
          e.preventDefault()
          if (readMode === 'fulltext') {
            setReadMode('feed')
          } else if (selectedEntry.has_fulltext) {
            setReadMode('fulltext')
          } else {
            void handleFetchFulltext(selectedEntry)
          }
        }
      } else if (key === 'v') {
        if (e.shiftKey) {
          e.preventDefault()
          entries
            .filter((en) => !en.is_read && safeExternalURL(en.url))
            .slice(0, 10)
            .forEach((en) => openExternalURL(safeExternalURL(en.url)))
        } else if (safeExternalURL(selectedEntry?.url)) {
          e.preventDefault()
          openExternalURL(safeExternalURL(selectedEntry?.url))
        }
      } else if (key === 'c' && e.shiftKey && selectedEntry?.url) {
        e.preventDefault()
        void navigator.clipboard?.writeText(selectedEntry.url)
      } else if (key === 'u') {
        e.preventDefault()
        setFullscreen((v) => !v)
      } else if (e.key === '=' || e.key === '+') {
        e.preventDefault()
        void handleChangeFontSize(1)
      } else if (e.key === '-') {
        e.preventDefault()
        void handleChangeFontSize(-1)
      } else if (key === 't' && selectedEntry) {
        e.preventDefault()
        document.querySelector<HTMLButtonElement>('button[title="语音朗读 (T)"]')?.click()
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [
    user,
    pageMode,
    activePane,
    isMobile,
    sidebarCollapsed,
    stepEntry,
    selectedEntry,
    entries,
    selectAndOpenEntry,
    handleRefresh,
    viewConfig,
    isCustomFeed,
    handleUpdateViewConfig,
    handleMarkAllRead,
    handleMarkAboveRead,
    handleToggleRead,
    handleToggleReadLater,
    handleFetchFulltext,
    readMode,
    handleChangeFontSize,
  ])

  // Silent adjacent-entry fulltext prefetch when fulltext reading mode applies
  useEffect(() => {
    if (!user || pageMode !== 'reader' || selectedIndex < 0) return
    const next = entries[selectedIndex + 1]
    if (!next || next.has_fulltext || autoFetchFailedIdsRef.current.has(next.id) || prefetchedIdsRef.current.has(next.id)) {
      return
    }
    const resolved = resolveArticleReadMode(next, feeds, settings)
    if (!resolved.autoFetchFulltext) return

    const timer = window.setTimeout(() => {
      if (!userRef.current) return
      prefetchedIdsRef.current.add(next.id)
      void fetchFulltextDeduped(next.id)
        .then((updated) => {
          if (!userRef.current) return
          setEntries((prev) => prev.map((e) => (e.id === next.id ? updated : e)))
        })
        .catch(() => {
          // silent background prefetch failure
        })
    }, 650)
    return () => window.clearTimeout(timer)
  }, [user, pageMode, selectedIndex, entries, feeds, settings, fetchFulltextDeduped])

  const handleSelectDesktopProfile = async (id: string) => {
    setDesktopAuthNotice('')
    if (!id) {
      desktopConnectSeqRef.current += 1
      await updateDesktopConfig((cur) => ({ ...cur, activeProfileId: '' }))
      setConnectedUrl('')
      setUser(null)
      setAuthError('')
      await syncActiveConnection('', '')
      return
    }
    const nextCfg = await updateDesktopConfig((cur) => ({ ...cur, activeProfileId: id }))
    await connectDesktopProfile(nextCfg, id)
  }

  const handleSaveAndConnectDesktopProfile = async (draft: ServerProfile) => {
    const localUrl = normalizeServerURL(draft.localUrl)
    const remoteUrl = normalizeServerURL(draft.remoteUrl)
    if (!localUrl && !remoteUrl) {
      throw new Error('请至少填写一个合法的 http:// 或 https:// 服务器地址')
    }
    setDesktopAuthNotice('')
    const seq = ++desktopConnectSeqRef.current
    setProbingServer(true)
    try {
      const probed = await probeServer(localUrl, remoteUrl)
      if (seq !== desktopConnectSeqRef.current) return
      let nextProfileToken = draft.token || ''
      await updateDesktopConfig((cur) => {
        const existing = cur.profiles.find((p) => p.id === draft.id)
        nextProfileToken = existing?.token || draft.token || ''
        const nextProfile: ServerProfile = {
          ...draft,
          name: draft.name.trim() || probed.url,
          localUrl,
          remoteUrl,
          activeUrl: probed.url,
          token: nextProfileToken,
          username: existing?.username || draft.username || '',
        }
        const nextProfiles = existing
          ? cur.profiles.map((p) => (p.id === nextProfile.id ? nextProfile : p))
          : [...cur.profiles, nextProfile]
        return {
          activeProfileId: nextProfile.id,
          profiles: nextProfiles,
        }
      })
      if (seq !== desktopConnectSeqRef.current) return
      await authenticateProbedProfile(seq, probed.url, draft.id, nextProfileToken)
    } finally {
      if (seq === desktopConnectSeqRef.current) {
        setProbingServer(false)
      }
    }
  }

  const handleDeleteDesktopProfile = async (id: string) => {
    let nextId = ''
    const nextCfg = await updateDesktopConfig((cur) => {
      const nextProfiles = cur.profiles.filter((p) => p.id !== id)
      nextId = nextProfiles[0]?.id || ''
      return { activeProfileId: nextId, profiles: nextProfiles }
    })
    if (!nextId) {
      desktopConnectSeqRef.current += 1
      setConnectedUrl('')
      setUser(null)
      await syncActiveConnection('', '')
    } else {
      await connectDesktopProfile(nextCfg, nextId)
    }
  }

  if (!authReady) {
    return (
      <div className="flex h-screen items-center justify-center">
        <Loader2 className="h-6 w-6 animate-spin text-teal-600" />
      </div>
    )
  }

  if (authError) {
    return (
      <div className="flex h-screen flex-col items-center justify-center gap-3 p-4 text-center">
        <p className="text-sm text-red-600 dark:text-red-400">{authError}</p>
        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={checkAuthStatus}
            className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-4 py-2 text-sm font-medium text-white hover:bg-teal-700"
          >
            <RefreshCw className="h-4 w-4" />
            重试连接
          </button>
          {desktopMode && (
            <button
              type="button"
              onClick={() => {
                setAuthError('')
                setConnectedUrl('')
                setUser(null)
              }}
              className="inline-flex items-center gap-1.5 rounded-xl border border-stone-300 px-4 py-2 text-sm font-medium hover:bg-stone-100 dark:border-zinc-700 dark:hover:bg-zinc-800"
            >
              <Server className="h-4 w-4" />
              配置服务器
            </button>
          )}
        </div>
      </div>
    )
  }

  if (!user) {
    return (
      <AuthPage
        hasUser={hasUser}
        onAuthenticated={(u) => {
          setHasUser(true)
          setUser(u)
          setDesktopAuthNotice('')
          if (desktopMode && desktopConfigRef.current.activeProfileId) {
            void updateDesktopConfig((cur) => ({
              ...cur,
              profiles: cur.profiles.map((p) =>
                p.id === cur.activeProfileId ? { ...p, username: u.username } : p,
              ),
            }))
          }
        }}
        desktop={
          desktopMode
            ? {
                profiles: desktopConfig.profiles,
                activeProfileId: desktopConfig.activeProfileId,
                connectedUrl,
                probing: probingServer,
                initialError: desktopAuthNotice,
                onSelectProfile: (id) => void handleSelectDesktopProfile(id),
                onSaveAndConnectProfile: handleSaveAndConnectDesktopProfile,
                onDeleteProfile: handleDeleteDesktopProfile,
              }
            : undefined
        }
      />
    )
  }

  const cycleTheme = async () => {
    const order = ['auto', 'light', 'sepia', 'dark']
    const cur = settings.theme || 'auto'
    const next = order[(order.indexOf(cur) + 1) % order.length]
    try {
      const res = await api.updateSettings({ theme: next })
      setSettings(res.settings)
    } catch (err) {
      notifyError(err)
    }
  }

  const handleUpdateReadingStyle = async (patch: SettingsMap) => {
    try {
      const res = await api.updateSettings(patch)
      setSettings(res.settings)
    } catch (err) {
      notifyError(err)
    }
  }

  const handleTogglePinFeed = async (feed: Feed) => {
    try {
      await api.updateFeed(feed.id, { is_pinned: !feed.is_pinned })
      await loadMetadata()
    } catch (err) {
      notifyError(err)
    }
  }

  const handleSetStartPage = async () => {
    const startPage = serializeStartPage(scope)
    try {
      const res = await api.updateSettings({ start_page: startPage })
      setSettings(res.settings)
      setToast(`已将「${scope.label}」设为起始页`)
      setTimeout(() => setToast(''), 2500)
    } catch (err) {
      notifyError(err)
    }
  }

  const handleCreateFolder = async () => {
    const name = window.prompt('请输入新建文件夹名称：')
    if (!name?.trim()) return
    try {
      await api.createFolder(name.trim())
      void loadMetadata()
    } catch (err) {
      notifyError(err)
    }
  }

  const handleRenameFolder = async (folder: Folder) => {
    const name = window.prompt('重命名文件夹：', folder.name)
    if (!name?.trim() || name.trim() === folder.name) return
    try {
      await api.updateFolder(folder.id, name.trim())
      if (scope.scope === 'folder' && scope.targetId === folder.id) {
        setScope({ ...scope, label: name.trim() })
      }
      void loadMetadata()
    } catch (err) {
      notifyError(err)
    }
  }

  const handleDeleteFolder = async (folder: Folder) => {
    if (!window.confirm(`确定删除文件夹「${folder.name}」吗？（其下订阅源将移至未分类，不会被删除）`)) return
    try {
      await api.deleteFolder(folder.id)
      if (scope.scope === 'folder' && scope.targetId === folder.id) {
        setScope({ scope: 'all', targetId: 0, label: '全部订阅源' })
      }
      void loadMetadata()
    } catch (err) {
      notifyError(err)
    }
  }

  const handleCreateTag = async () => {
    const name = window.prompt('请输入新建标签名称：')
    if (!name?.trim()) return
    try {
      await api.createTag(name.trim())
      void loadMetadata()
    } catch (err) {
      notifyError(err)
    }
  }

  const handleRenameTag = async (tag: Tag) => {
    const name = window.prompt('重命名标签：', tag.name)
    if (!name?.trim() || name.trim() === tag.name) return
    const nextName = name.trim()
    try {
      await api.updateTag(tag.id, { name: nextName })
      if (scope.scope === 'tag' && scope.targetId === tag.id) {
        setScope({ ...scope, label: nextName })
      }
      setSelectedEntry((prev) =>
        prev ? { ...prev, tags: prev.tags.map((t) => (t.id === tag.id ? { ...t, name: nextName } : t)) } : prev,
      )
      await Promise.all([loadMetadata(), loadEntries(0, false)])
    } catch (err) {
      notifyError(err)
    }
  }

  const handleDeleteTag = async (id: number) => {
    if (!window.confirm('确认删除该标签吗？（不会删除已关联的文章）')) return
    try {
      await api.deleteTag(id)
      if (scope.scope === 'tag' && scope.targetId === id) {
        setScope({ scope: 'all', targetId: 0, label: '全部订阅源' })
      }
      void loadMetadata()
    } catch (err) {
      notifyError(err)
    }
  }

  const handleBatchMarkRead = async (entryIds: number[]) => {
    try {
      await api.markRead({ entry_ids: entryIds })
      await Promise.all([loadEntries(0, false), loadMetadata()])
    } catch (err) {
      notifyError(err)
    }
  }

  const handleBatchAttachTag = async (entryIds: number[], tagId: number) => {
    try {
      await api.batchAttachTag(entryIds, tagId)
      await Promise.all([loadEntries(0, false), loadMetadata()])
    } catch (err) {
      notifyError(err)
    }
  }

  const handleLoadMore = () => {
    const offset = viewConfig.only_unread
      ? entries.filter((e) => !e.is_read).length
      : entries.length
    void loadEntries(offset, true)
  }

  return (
    <div className="relative flex h-screen w-screen flex-col overflow-hidden">
      {toast && (
        <button
          type="button"
          onClick={() => setToast('')}
          title="点击关闭提示"
          className="fixed bottom-4 right-4 z-50 max-w-md rounded-xl bg-red-600 px-4 py-2 text-left text-xs font-medium text-white shadow-lg"
        >
          {toast}
        </button>
      )}

      <div className="flex min-h-0 flex-1 overflow-hidden">
        {pageMode === 'settings' ? (
          <SettingsPage
            user={user}
            settings={settings}
            onBack={() => {
              setPageMode('reader')
              void loadMetadata()
            }}
            onSettingsUpdated={(next) => setSettings(next)}
          />
        ) : (
          <>
        {!fullscreen && (!isMobile || activePane === 'sidebar') && (
          <Sidebar
            user={user}
            collapsed={sidebarCollapsed && !isMobile}
            focused={!isMobile && activePane === 'sidebar'}
            onToggleCollapse={() => setSidebarCollapsed((v) => !v)}
            scope={scope}
            onSelectScope={(s) => {
              setScope(s)
              setSelectedEntry(null)
              setActivePane('list')
            }}
            folders={folders}
            feeds={feeds}
            tags={tags}
            totalUnread={totalUnread}
            readLaterCount={readLaterCount}
            showFeedIcons={settings.show_feed_icons !== 'false'}
            theme={settings.theme || 'auto'}
            onCycleTheme={cycleTheme}
            onOpenSettings={() => setPageMode('settings')}
            onOpenShortcuts={() => setShortcutsOpen(true)}
            onOpenAddFeed={(tab = 'feed') => {
              setAddFeedInitialTab(tab)
              setAddFeedOpen(true)
            }}
            onCreateFolder={handleCreateFolder}
            onRenameFolder={handleRenameFolder}
            onDeleteFolder={handleDeleteFolder}
            onCreateTag={handleCreateTag}
            onRenameTag={handleRenameTag}
            onDeleteTag={handleDeleteTag}
            onEditFeed={(f) => setEditingFeed(f)}
            onTogglePinFeed={(f) => void handleTogglePinFeed(f)}
            onRefreshAll={handleRefresh}
            desktopMode={desktopMode}
            onSwitchServer={() => {
              desktopConnectSeqRef.current += 1
              resetSessionState(true)
              setUser(null)
              setConnectedUrl('')
              setAuthError('')
              setDesktopAuthNotice('')
              void syncActiveConnection('', '')
            }}
            onNotifyError={notifyError}
            onLogout={async () => {
              try {
                await api.logout()
              } finally {
                resetSessionState(true)
                setDesktopAuthNotice('')
                setUser(null)
              }
            }}
          />
        )}

        {!fullscreen && (!isMobile || activePane === 'list') && (
          <EntryList
            scope={scope}
            entries={entries}
            allTags={tags}
            total={totalEntries}
            loading={loadingEntries}
            focused={!isMobile && activePane === 'list'}
            selectedEntryId={selectedEntry?.id ?? null}
            searchQuery={searchQuery}
            onSearchChange={setSearchQuery}
            viewConfig={viewConfig}
            isCustomFeed={isCustomFeed}
            deviceKey={deviceKey}
            sidebarCollapsed={sidebarCollapsed}
            onExpandSidebar={() => setSidebarCollapsed(false)}
            onMobileBack={() => setActivePane('sidebar')}
            onSelectEntry={selectAndOpenEntry}
            onToggleRead={handleToggleRead}
            onMarkAboveRead={handleMarkAboveRead}
            onMarkAllRead={handleMarkAllRead}
            onBatchMarkRead={handleBatchMarkRead}
            onBatchAttachTag={handleBatchAttachTag}
            onRefresh={handleRefresh}
            onUpdateViewConfig={handleUpdateViewConfig}
            onResetFeedOverride={handleResetFeedOverride}
            isStartPage={(settings.start_page || 'all') === serializeStartPage(scope)}
            onSetStartPage={() => void handleSetStartPage()}
            onLoadMore={handleLoadMore}
            onScrollMarkRead={async (entryId) => {
              setEntries((prev) => prev.map((e) => (e.id === entryId ? { ...e, is_read: true } : e)))
              try {
                await api.updateEntry(entryId, { is_read: true })
                void loadMetadata()
              } catch (err) {
                notifyError(err)
              }
            }}
          />
        )}

        {(!isMobile || activePane === 'article') && (
          <ArticleReader
            entry={selectedEntry}
            allTags={tags}
            settings={settings}
            fullscreen={fullscreen}
            focused={!isMobile && activePane === 'article'}
            readMode={readMode}
            onChangeReadMode={setReadMode}
            hasPrev={selectedIndex > 0}
            hasNext={selectedIndex >= 0 && selectedIndex < entries.length - 1}
            loadingFulltext={loadingFulltext}
            archivingMedia={archivingMedia}
            activePodcastEntryId={activePodcast?.entryId ?? null}
            onBackToList={() => setActivePane('list')}
            onPrev={() => stepEntry(-1)}
            onNext={() => stepEntry(1)}
            onToggleRead={() => selectedEntry && void handleToggleRead(selectedEntry)}
            onToggleReadLater={() => selectedEntry && void handleToggleReadLater(selectedEntry)}
            onFetchFulltext={() => selectedEntry && void handleFetchFulltext(selectedEntry)}
            onArchiveMedia={() => selectedEntry && void handleArchiveMedia(selectedEntry)}
            onToggleTag={handleToggleTag}
            onToggleFullscreen={() => setFullscreen((v) => !v)}
            onChangeFontSize={handleChangeFontSize}
            onUpdateReadingStyle={(patch) => void handleUpdateReadingStyle(patch)}
            onPlayPodcast={(track) => {
              setActivePodcast(track)
              setPodcastPlayTrigger((n) => n + 1)
            }}
          />
        )}
          </>
        )}
      </div>

      {activePodcast && (
        <GlobalPodcastBar
          track={activePodcast}
          playTrigger={podcastPlayTrigger}
          onOpenEntry={(entryId) => {
            const existing = entries.find((e) => e.id === entryId)
            if (existing) {
              setPageMode('reader')
              openEntryWithDefaultMode(existing)
            } else {
              void api.getEntry(entryId).then((fetched) => {
                setPageMode('reader')
                openEntryWithDefaultMode(fetched)
              }).catch(notifyError)
            }
          }}
          onClose={() => setActivePodcast(null)}
        />
      )}

      <ShortcutsModal open={shortcutsOpen} onClose={() => setShortcutsOpen(false)} />
      <AddFeedModal
        open={addFeedOpen}
        initialTab={addFeedInitialTab}
        folders={folders}
        onClose={() => setAddFeedOpen(false)}
        onAdded={(opts) => {
          void loadMetadata()
          void loadEntries(0, false)
          if (opts?.isOpml) {
            scheduleBackgroundReload()
          }
        }}
      />
      <FeedEditModal
        feed={editingFeed}
        folders={folders}
        globalDefaultReadMode={normalizeReadMode(settings.default_read_mode)}
        onClose={() => setEditingFeed(null)}
        onUpdated={(deleted) => {
          if (deleted && editingFeed && scope.scope === 'feed' && scope.targetId === editingFeed.id) {
            setScope({ scope: 'all', targetId: 0, label: '全部订阅源' })
          }
          void loadMetadata()
          void loadEntries(0, false)
        }}
      />
    </div>
  )
}
