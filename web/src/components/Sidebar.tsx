import {
  AlertCircle,
  Bookmark,
  ChevronDown,
  ChevronRight,
  Download,
  Folder as FolderIcon,
  FolderPlus,
  Highlighter,
  Inbox,
  Keyboard,
  LogOut,
  MessageSquarePlus,
  MoreHorizontal,
  Palette,
  PanelLeftClose,
  Pencil,
  Pin,
  Plus,
  RefreshCw,
  Rss,
  Server,
  Settings,
  ShieldCheck,
  Tag as TagIcon,
  Trash2,
  Upload,
} from 'lucide-react'
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { downloadAuthenticatedFile, isDesktopApp, isMacDesktopApp } from '../platform/bridge'
import type { Feed, Folder, ScopeState, Tag, User } from '../types'
import { proxyImageURL } from '../utils/viewConfig'

interface Props {
  user: User
  collapsed: boolean
  onToggleCollapse: () => void
  scope: ScopeState
  onSelectScope: (s: ScopeState) => void
  folders: Folder[]
  feeds: Feed[]
  tags: Tag[]
  totalUnread: number
  readLaterCount: number
  annotationsCount: number
  showFeedIcons: boolean
  themeSummaryLabel: string
  onOpenThemeSettings: () => void
  onOpenSettings: () => void
  onOpenShortcuts: () => void
  onOpenFeedback: () => void
  onOpenAddFeed: (tab?: 'feed' | 'opml') => void
  onCreateFolder: () => void
  onRenameFolder: (folder: Folder) => void
  onDeleteFolder: (folder: Folder) => void
  onCreateTag: () => void
  onRenameTag: (tag: Tag) => void
  onDeleteTag: (id: number) => void
  onEditFeed: (feed: Feed) => void
  onUnsubscribeFeed: (feed: Feed) => void
  onTogglePinFeed: (feed: Feed) => void
  onRefreshAll: () => void
  onLogout: () => void
  desktopMode?: boolean
  onSwitchServer?: () => void
  onNotifyError?: (err: unknown) => void
}

export const Sidebar = memo(function Sidebar({
  user,
  collapsed,
  onToggleCollapse,
  scope,
  onSelectScope,
  folders,
  feeds,
  tags,
  totalUnread,
  readLaterCount,
  annotationsCount,
  showFeedIcons,
  themeSummaryLabel,
  onOpenThemeSettings,
  onOpenSettings,
  onOpenShortcuts,
  onOpenFeedback,
  onOpenAddFeed,
  onCreateFolder,
  onRenameFolder,
  onDeleteFolder,
  onCreateTag,
  onRenameTag,
  onDeleteTag,
  onEditFeed,
  onUnsubscribeFeed,
  onTogglePinFeed,
  onRefreshAll,
  onLogout,
  desktopMode,
  onSwitchServer,
  onNotifyError,
}: Props) {
  const [settingsMenuOpen, setSettingsMenuOpen] = useState(false)
  const [feedMenuOpen, setFeedMenuOpen] = useState(false)
  const [expandedFolders, setExpandedFolders] = useState<Record<number, boolean>>({})
  const [onlyUnreadFeeds, setOnlyUnreadFeeds] = useState(false)
  const feedsRef = useRef(feeds)
  feedsRef.current = feeds
  const lastFocusedFeedIdRef = useRef<number>(0)

  useEffect(() => {
    if (scope.scope !== 'feed' || scope.targetId <= 0) {
      lastFocusedFeedIdRef.current = 0
      return
    }
    const targetFeed = feedsRef.current.find((f) => f.id === scope.targetId)
    if (!targetFeed) return
    if (lastFocusedFeedIdRef.current === scope.targetId) return
    lastFocusedFeedIdRef.current = scope.targetId

    if (targetFeed.folder_id) {
      setExpandedFolders((prev) =>
        prev[targetFeed.folder_id!] === false ? { ...prev, [targetFeed.folder_id!]: true } : prev,
      )
    }
    const raf = window.requestAnimationFrame(() => {
      const el = document.querySelector(`[data-sidebar-feed-id="${scope.targetId}"]`)
      el?.scrollIntoView({ block: 'nearest' })
    })
    return () => window.cancelAnimationFrame(raf)
  }, [scope.scope, scope.targetId, feeds.length])

  const handleSelectFeed = useCallback(
    (feed: Feed) => {
      onSelectScope({ scope: 'feed', targetId: feed.id, label: feed.title })
    },
    [onSelectScope],
  )

  const { folderFeedsMap, folderUnreadMap, unfolderedFeeds } = useMemo(() => {
    const visible = onlyUnreadFeeds ? feeds.filter((f) => f.unread_count > 0) : feeds
    const byFolder = new Map<number, Feed[]>()
    const unreadByFolder = new Map<number, number>()
    const unfoldered: Feed[] = []
    for (const f of feeds) {
      if (f.folder_id) {
        unreadByFolder.set(f.folder_id, (unreadByFolder.get(f.folder_id) ?? 0) + f.unread_count)
      }
    }
    for (const f of visible) {
      if (f.folder_id) {
        let list = byFolder.get(f.folder_id)
        if (!list) {
          list = []
          byFolder.set(f.folder_id, list)
        }
        list.push(f)
      } else {
        unfoldered.push(f)
      }
    }
    return { folderFeedsMap: byFolder, folderUnreadMap: unreadByFolder, unfolderedFeeds: unfoldered }
  }, [feeds, onlyUnreadFeeds])

  if (collapsed) {
    return null
  }

  const toggleFolder = (id: number) => {
    setExpandedFolders((prev) => ({ ...prev, [id]: !(prev[id] ?? true) }))
  }

  const isSelected = (s: ScopeState['scope'], id = 0) => scope.scope === s && scope.targetId === id
  const macDesktop = isMacDesktopApp()

  return (
    <aside
      className="flex h-full w-full flex-col border-r border-stone-200 bg-stone-100/70 dark:border-zinc-800 dark:bg-zinc-900/70 md:w-[var(--fw-sidebar-w,256px)] md:shrink-0"
    >
      {/* Header */}
      <div
        data-tauri-drag-region={macDesktop ? '' : undefined}
        className={`flex h-12 shrink-0 items-center justify-between px-3 ${macDesktop ? 'md:pl-[76px]' : ''}`}
      >
        <div
          data-tauri-drag-region={macDesktop ? '' : undefined}
          className="flex min-w-0 items-center gap-2"
        >
          <img src="/icon.svg" alt="讯堰" className="h-6 w-6 shrink-0 rounded-md pointer-events-none" />
          <span className="truncate font-semibold tracking-tight text-stone-900 dark:text-zinc-100 pointer-events-none">讯堰</span>
          {!macDesktop && (
            <span className="rounded bg-teal-100 px-1.5 py-0.5 text-[10px] font-medium text-teal-800 dark:bg-teal-950 dark:text-teal-300">
              FeedWeir
            </span>
          )}
        </div>
        <div className="flex items-center gap-0.5">
          <button
            type="button"
            onClick={onToggleCollapse}
            title="隐藏侧边栏 (U)"
            className="hidden rounded-lg p-1.5 text-stone-500 hover:bg-stone-200/70 md:inline-flex dark:text-zinc-400 dark:hover:bg-zinc-800"
          >
            <PanelLeftClose className="h-4 w-4" />
          </button>
        </div>
      </div>

      {/* Scrollable tree */}
      <div className="flex-1 overflow-y-auto px-2 pb-4 text-sm">
        <div className="space-y-0.5">
          <button
            type="button"
            onClick={() => onSelectScope({ scope: 'all', targetId: 0, label: '全部订阅源' })}
            className={`flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 text-left transition ${
              isSelected('all')
                ? 'bg-teal-600/12 font-medium text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
                : 'hover:bg-stone-200/60 dark:hover:bg-zinc-800/70'
            }`}
          >
            <span className="inline-flex items-center gap-2">
              <Inbox className="h-4 w-4" />
              全部
            </span>
            {totalUnread > 0 && (
              <span className="shrink-0 text-xs tabular-nums text-stone-500 dark:text-zinc-400">{totalUnread}</span>
            )}
          </button>

          <button
            type="button"
            onClick={() => onSelectScope({ scope: 'read_later', targetId: 0, label: '稍后阅读' })}
            className={`flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 text-left transition ${
              isSelected('read_later')
                ? 'bg-teal-600/12 font-medium text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
                : 'hover:bg-stone-200/60 dark:hover:bg-zinc-800/70'
            }`}
          >
            <span className="inline-flex items-center gap-2">
              <Bookmark className="h-4 w-4" />
              稍后阅读
            </span>
            {readLaterCount > 0 && (
              <span className="shrink-0 text-xs tabular-nums text-stone-500 dark:text-zinc-400">{readLaterCount}</span>
            )}
          </button>

          <button
            type="button"
            onClick={() => onSelectScope({ scope: 'annotations', targetId: 0, label: '划线与笔记' })}
            className={`flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 text-left transition ${
              isSelected('annotations')
                ? 'bg-teal-600/12 font-medium text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
                : 'hover:bg-stone-200/60 dark:hover:bg-zinc-800/70'
            }`}
          >
            <span className="inline-flex items-center gap-2">
              <Highlighter className="h-4 w-4" />
              划线与笔记
            </span>
            {annotationsCount > 0 && (
              <span className="shrink-0 text-xs tabular-nums text-stone-500 dark:text-zinc-400">{annotationsCount}</span>
            )}
          </button>
        </div>

        {/* Tags */}
        <div className="mt-4">
          <div className="mb-1 flex items-center justify-between px-2.5 text-xs font-semibold text-stone-500 dark:text-zinc-400">
            <span>标签</span>
            <button
              type="button"
              onClick={onCreateTag}
              title="新建标签"
              className="rounded p-0.5 hover:bg-stone-200 dark:hover:bg-zinc-800"
            >
              <Plus className="h-3.5 w-3.5" />
            </button>
          </div>
          {tags.map((t) => (
            <div
              key={t.id}
              className={`group flex items-center justify-between gap-1.5 rounded-lg px-2.5 py-1.5 transition ${
                isSelected('tag', t.id)
                  ? 'bg-teal-600/12 font-medium text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
                  : 'hover:bg-stone-200/60 dark:hover:bg-zinc-800/70'
              }`}
            >
              <button
                type="button"
                onClick={() => onSelectScope({ scope: 'tag', targetId: t.id, label: t.name })}
                className="flex min-w-0 flex-1 items-center gap-2 text-left"
              >
                <TagIcon className="h-3.5 w-3.5 shrink-0" style={{ color: t.color }} />
                <span className="truncate">{t.name}</span>
              </button>
              {t.count > 0 && (
                <span className="shrink-0 text-xs tabular-nums text-stone-500 group-hover:hidden group-focus-within:hidden dark:text-zinc-400">
                  {t.count}
                </span>
              )}
              <div className="hidden shrink-0 items-center gap-0.5 group-hover:flex group-focus-within:flex">
                <button
                  type="button"
                  onClick={() => onRenameTag(t)}
                  title="重命名标签"
                  className="inline-flex rounded p-0.5 text-stone-400 transition hover:text-teal-600"
                >
                  <Pencil className="h-3 w-3" />
                </button>
                <button
                  type="button"
                  onClick={() => onDeleteTag(t.id)}
                  title="删除标签"
                  className="inline-flex rounded p-0.5 text-stone-400 transition hover:text-red-500"
                >
                  <Trash2 className="h-3 w-3" />
                </button>
              </div>
            </div>
          ))}
        </div>

        {/* Subscriptions */}
        <div className="mt-4">
          <div className="relative mb-1 flex items-center justify-between px-2.5 text-xs font-semibold text-stone-500 dark:text-zinc-400">
            <span>订阅源 ({feeds.length})</span>
            <div className="flex items-center gap-1">
              <button
                type="button"
                onClick={() => onOpenAddFeed('feed')}
                title="添加订阅 (A)"
                className="rounded p-0.5 hover:bg-stone-200 dark:hover:bg-zinc-800"
              >
                <Plus className="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                onClick={() => setFeedMenuOpen((v) => !v)}
                title="订阅源管理菜单"
                className="rounded p-0.5 hover:bg-stone-200 dark:hover:bg-zinc-800"
              >
                <MoreHorizontal className="h-3.5 w-3.5" />
              </button>
            </div>

            {feedMenuOpen && (
              <>
                <div className="fixed inset-0 z-30" onClick={() => setFeedMenuOpen(false)} />
                <div className="absolute right-0 top-6 z-40 w-44 rounded-xl border border-stone-200 bg-white py-1.5 font-normal text-stone-800 shadow-xl dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-200">
                  <button
                    type="button"
                    onClick={() => {
                      setFeedMenuOpen(false)
                      onOpenAddFeed('opml')
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-xs hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <Upload className="h-3.5 w-3.5" />
                    导入 OPML…
                  </button>
                  <a
                    href="/api/opml/export"
                    onClick={(e) => {
                      setFeedMenuOpen(false)
                      if (isDesktopApp()) {
                        e.preventDefault()
                        void downloadAuthenticatedFile('/api/opml/export', 'feedweir-subscriptions.opml').catch(
                          (err) => onNotifyError?.(err),
                        )
                      }
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-xs hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <Download className="h-3.5 w-3.5" />
                    导出 OPML…
                  </a>
                  <button
                    type="button"
                    onClick={() => {
                      setFeedMenuOpen(false)
                      onCreateFolder()
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-xs hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <FolderPlus className="h-3.5 w-3.5" />
                    新建文件夹
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      setFeedMenuOpen(false)
                      onRefreshAll()
                    }}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-xs hover:bg-stone-100 dark:hover:bg-zinc-800"
                  >
                    <RefreshCw className="h-3.5 w-3.5" />
                    立即全部刷新
                  </button>
                  <label className="flex cursor-pointer items-center justify-between px-3 py-1.5 text-xs hover:bg-stone-100 dark:hover:bg-zinc-800">
                    <span>仅显示未读源</span>
                    <input
                      type="checkbox"
                      checked={onlyUnreadFeeds}
                      onChange={(e) => setOnlyUnreadFeeds(e.target.checked)}
                    />
                  </label>
                </div>
              </>
            )}
          </div>

          {/* Folders */}
          {folders.map((folder) => {
            const children = folderFeedsMap.get(folder.id) ?? []
            const folderUnread = folderUnreadMap.get(folder.id) ?? 0
            if (onlyUnreadFeeds && folderUnread === 0) return null
            const expanded = expandedFolders[folder.id] ?? true
            return (
              <div key={folder.id} className="mb-0.5">
                <div
                  className={`group flex items-center justify-between gap-1.5 rounded-lg py-1.5 pl-2 pr-2.5 transition ${
                    isSelected('folder', folder.id)
                      ? 'bg-teal-600/12 font-medium text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
                      : 'hover:bg-stone-200/60 dark:hover:bg-zinc-800/70'
                  }`}
                >
                  <button
                    type="button"
                    onClick={() => toggleFolder(folder.id)}
                    className="mr-1 rounded p-0.5 text-stone-400 hover:text-stone-700 dark:hover:text-zinc-200"
                  >
                    {expanded ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
                  </button>
                  <button
                    type="button"
                    onClick={() => onSelectScope({ scope: 'folder', targetId: folder.id, label: folder.name })}
                    className="flex min-w-0 flex-1 items-center gap-1.5 text-left"
                  >
                    <FolderIcon className="h-3.5 w-3.5 shrink-0 text-stone-500" />
                    <span className="truncate font-medium">{folder.name}</span>
                  </button>
                  {folderUnread > 0 && (
                    <span className="shrink-0 text-xs tabular-nums text-stone-500 group-hover:hidden group-focus-within:hidden dark:text-zinc-400">
                      {folderUnread}
                    </span>
                  )}
                  <div className="hidden shrink-0 items-center gap-0.5 group-hover:flex group-focus-within:flex">
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation()
                        onRenameFolder(folder)
                      }}
                      title="重命名文件夹"
                      className="inline-flex rounded p-0.5 text-stone-400 transition hover:text-teal-600"
                    >
                      <Pencil className="h-3 w-3" />
                    </button>
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation()
                        onDeleteFolder(folder)
                      }}
                      title="删除文件夹"
                      className="inline-flex rounded p-0.5 text-stone-400 transition hover:text-red-500"
                    >
                      <Trash2 className="h-3 w-3" />
                    </button>
                  </div>
                </div>
                {expanded && (
                  <div className="ml-4 space-y-0.5 border-l border-stone-200/80 pl-1 dark:border-zinc-800">
                    {children.map((feed) => (
                      <FeedRow
                        key={feed.id}
                        feed={feed}
                        selected={isSelected('feed', feed.id)}
                        showIcon={showFeedIcons}
                        onSelect={handleSelectFeed}
                        onEdit={onEditFeed}
                        onUnsubscribe={onUnsubscribeFeed}
                        onTogglePin={onTogglePinFeed}
                      />
                    ))}
                  </div>
                )}
              </div>
            )
          })}

          {/* Unfoldered feeds */}
          <div className="space-y-0.5">
            {unfolderedFeeds.map((feed) => (
              <FeedRow
                key={feed.id}
                feed={feed}
                selected={isSelected('feed', feed.id)}
                showIcon={showFeedIcons}
                onSelect={handleSelectFeed}
                onEdit={onEditFeed}
                onUnsubscribe={onUnsubscribeFeed}
                onTogglePin={onTogglePinFeed}
              />
            ))}
          </div>
        </div>
      </div>

      {/* Bottom Unified Settings & Account Menu */}
      <div className="relative shrink-0 border-t border-stone-200 p-2 dark:border-zinc-800">
        {settingsMenuOpen && (
          <>
            <div className="fixed inset-0 z-30" onClick={() => setSettingsMenuOpen(false)} />
            <div className="absolute bottom-full left-2 right-2 z-40 mb-1.5 rounded-xl border border-stone-200 bg-white py-1.5 shadow-xl dark:border-zinc-800 dark:bg-zinc-900">
              <button
                type="button"
                onClick={() => {
                  setSettingsMenuOpen(false)
                  onOpenSettings()
                }}
                className="flex w-full items-center gap-2.5 px-3 py-2 text-left text-sm hover:bg-stone-100 dark:hover:bg-zinc-800"
              >
                <ShieldCheck className="h-4 w-4 text-teal-600" />
                {user.role === 'admin' ? '设置与数据安全中心' : '个人设置与数据导出'}
              </button>
              <button
                type="button"
                onClick={() => {
                  setSettingsMenuOpen(false)
                  onOpenThemeSettings()
                }}
                className="flex w-full items-center justify-between px-3 py-2 text-left text-sm hover:bg-stone-100 dark:hover:bg-zinc-800"
              >
                <span className="inline-flex items-center gap-2.5">
                  <Palette className="h-4 w-4 text-teal-600" />
                  外观主题
                </span>
                <span className="max-w-[96px] truncate text-xs text-stone-500">{themeSummaryLabel}</span>
              </button>
              <button
                type="button"
                onClick={() => {
                  setSettingsMenuOpen(false)
                  onOpenShortcuts()
                }}
                className="flex w-full items-center gap-2.5 px-3 py-2 text-left text-sm hover:bg-stone-100 dark:hover:bg-zinc-800"
              >
                <Keyboard className="h-4 w-4" />
                键盘快捷键
              </button>
              <button
                type="button"
                onClick={() => {
                  setSettingsMenuOpen(false)
                  onOpenFeedback()
                }}
                className="flex w-full items-center gap-2.5 px-3 py-2 text-left text-sm hover:bg-stone-100 dark:hover:bg-zinc-800"
              >
                <MessageSquarePlus className="h-4 w-4 text-teal-600" />
                反馈与建议
              </button>
              {desktopMode && onSwitchServer && (
                <button
                  type="button"
                  onClick={() => {
                    setSettingsMenuOpen(false)
                    onSwitchServer()
                  }}
                  className="flex w-full items-center gap-2.5 px-3 py-2 text-left text-sm hover:bg-stone-100 dark:hover:bg-zinc-800"
                >
                  <Server className="h-4 w-4 text-teal-600" />
                  切换服务器
                </button>
              )}
              <div className="my-1 border-t border-stone-100 dark:border-zinc-800" />
              <button
                type="button"
                onClick={() => {
                  setSettingsMenuOpen(false)
                  onLogout()
                }}
                className="flex w-full items-center gap-2.5 px-3 py-2 text-left text-sm text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-950/30"
              >
                <LogOut className="h-4 w-4" />
                退出登录
              </button>
            </div>
          </>
        )}

        <button
          type="button"
          onClick={() => setSettingsMenuOpen((v) => !v)}
          aria-expanded={settingsMenuOpen}
          title="设置、反馈与账号菜单"
          className={`flex w-full items-center justify-between rounded-lg px-2.5 py-2 text-left transition ${
            settingsMenuOpen
              ? 'bg-stone-200/80 text-stone-900 dark:bg-zinc-800 dark:text-zinc-100'
              : 'text-stone-600 hover:bg-stone-200/70 dark:text-zinc-300 dark:hover:bg-zinc-800'
          }`}
        >
          <div className="flex min-w-0 items-center gap-2">
            <span className="truncate text-xs font-medium text-stone-800 dark:text-zinc-200">{user.username}</span>
            <span
              className={`shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium ${
                user.role === 'admin'
                  ? 'bg-teal-100 text-teal-800 dark:bg-teal-950 dark:text-teal-300'
                  : 'bg-stone-200 text-stone-700 dark:bg-zinc-800 dark:text-zinc-300'
              }`}
            >
              {user.role === 'admin' ? '管理员' : '普通用户'}
            </span>
          </div>
          <Settings className="h-4 w-4 shrink-0 text-stone-500 dark:text-zinc-400" />
        </button>
      </div>
    </aside>
  )
})

const FeedRow = memo(function FeedRow({
  feed,
  selected,
  showIcon,
  onSelect,
  onEdit,
  onUnsubscribe,
  onTogglePin,
}: {
  feed: Feed
  selected: boolean
  showIcon: boolean
  onSelect: (feed: Feed) => void
  onEdit: (feed: Feed) => void
  onUnsubscribe: (feed: Feed) => void
  onTogglePin: (feed: Feed) => void
}) {
  return (
    <div
      data-sidebar-feed-id={feed.id}
      className={`group flex items-center justify-between gap-1.5 rounded-lg py-1.5 pl-2 pr-2.5 transition ${
        selected
          ? 'bg-teal-600/12 font-medium text-teal-800 dark:bg-teal-500/15 dark:text-teal-300'
          : 'hover:bg-stone-200/60 dark:hover:bg-zinc-800/70'
      }`}
    >
      <button type="button" onClick={() => onSelect(feed)} className="flex min-w-0 flex-1 items-center gap-2 text-left">
        {showIcon &&
          (feed.icon_url ? (
            <img
              src={proxyImageURL(feed.icon_url, feed.site_url)}
              alt=""
              loading="lazy"
              decoding="async"
              className="h-4 w-4 shrink-0 rounded-sm object-cover"
              onError={(e) => {
                e.currentTarget.style.display = 'none'
              }}
            />
          ) : (
            <Rss className="h-3.5 w-3.5 shrink-0 text-stone-400" />
          ))}
        <span className="truncate">{feed.title}</span>
        {feed.is_pinned && (
          <Pin className="h-3 w-3 shrink-0 text-teal-600 dark:text-teal-400" />
        )}
        {feed.error_count > 0 && (
          <span title={`抓取失败: ${feed.last_error}`}>
            <AlertCircle className="h-3.5 w-3.5 shrink-0 text-amber-500" />
          </span>
        )}
      </button>
      {feed.unread_count > 0 && (
        <span className="shrink-0 text-xs tabular-nums text-stone-500 group-hover:hidden group-focus-within:hidden dark:text-zinc-400">
          {feed.unread_count}
        </span>
      )}
      <div className="hidden shrink-0 items-center gap-0.5 group-hover:flex group-focus-within:flex">
        <button
          type="button"
          onClick={(e) => {
            e.stopPropagation()
            onTogglePin(feed)
          }}
          title={feed.is_pinned ? '取消置顶' : '置顶订阅源'}
          className={`inline-flex rounded p-0.5 transition hover:text-teal-600 ${
            feed.is_pinned ? 'text-teal-600' : 'text-stone-400'
          }`}
        >
          <Pin className="h-3 w-3" />
        </button>
        <button
          type="button"
          onClick={(e) => {
            e.stopPropagation()
            onEdit(feed)
          }}
          title="编辑订阅源"
          className="inline-flex rounded p-0.5 text-stone-400 transition hover:text-stone-700 dark:hover:text-zinc-200"
        >
          <Settings className="h-3 w-3" />
        </button>
        <button
          type="button"
          onClick={(e) => {
            e.stopPropagation()
            onUnsubscribe(feed)
          }}
          title="退订此订阅源"
          className="inline-flex rounded p-0.5 text-stone-400 transition hover:text-red-500"
        >
          <Trash2 className="h-3 w-3" />
        </button>
      </div>
    </div>
  )
})
