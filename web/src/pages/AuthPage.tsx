import { Eye, EyeOff, Lock, Plus, Server, ShieldCheck, Trash2, Wifi } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { api } from '../api/client'
import { isMacDesktopApp, type ServerProfile } from '../platform/bridge'
import type { User } from '../types'

export interface DesktopAuthProps {
  profiles: ServerProfile[]
  activeProfileId: string
  connectedUrl: string
  probing: boolean
  initialError?: string
  canCancel?: boolean
  onCancel?: () => void
  onSelectProfile: (id: string) => void
  onSaveAndConnectProfile: (profile: ServerProfile) => Promise<void>
  onDeleteProfile: (id: string) => Promise<void>
}

interface Props {
  hasUser: boolean
  onAuthenticated: (user: User) => void
  desktop?: DesktopAuthProps
}

function emptyDraft(): ServerProfile {
  return {
    id: `srv-${Date.now()}`,
    name: '我的 NAS',
    localUrl: '',
    remoteUrl: '',
    activeUrl: '',
    username: '',
    token: '',
  }
}

export function AuthPage({ hasUser, onAuthenticated, desktop }: Props) {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState('')
  const [showPassword, setShowPassword] = useState(false)
  const [urlDirty, setUrlDirty] = useState(false)
  const [confirmDeleteId, setConfirmDeleteId] = useState('')
  const [setupCompleted, setSetupCompleted] = useState(false)
  const usernameInputRef = useRef<HTMLInputElement | null>(null)
  const passwordInputRef = useRef<HTMLInputElement | null>(null)
  const prevProfileIdRef = useRef<string>(desktop?.activeProfileId ?? '')
  const prevConnectedUrlRef = useRef<string>(desktop?.connectedUrl ?? '')

  const activeProfile = desktop?.profiles.find((p) => p.id === desktop.activeProfileId) || null
  const [draft, setDraft] = useState<ServerProfile>(() => activeProfile || emptyDraft())

  useEffect(() => {
    setSetupCompleted(false)
  }, [hasUser, desktop?.connectedUrl])

  useEffect(() => {
    if (!desktop) return
    const nextId = desktop.activeProfileId
    const profileChanged = prevProfileIdRef.current !== nextId
    prevProfileIdRef.current = nextId
    const cur = desktop.profiles.find((p) => p.id === nextId)
    if (cur) {
      setDraft(cur)
      setUrlDirty(false)
      if (profileChanged) {
        setUsername(cur.username || '')
        setPassword('')
        setConfirm('')
        setConfirmDeleteId('')
      }
    } else {
      setDraft(emptyDraft())
      setUrlDirty(false)
      if (profileChanged) {
        setUsername('')
        setPassword('')
        setConfirm('')
        setConfirmDeleteId('')
      }
    }
  }, [desktop?.activeProfileId, desktop?.profiles])

  useEffect(() => {
    const nextUrl = desktop?.connectedUrl || ''
    if (nextUrl && nextUrl !== prevConnectedUrlRef.current) {
      setUrlDirty(false)
      window.requestAnimationFrame(() => {
        if (username.trim()) {
          passwordInputRef.current?.focus()
        } else {
          usernameInputRef.current?.focus()
        }
      })
    }
    prevConnectedUrlRef.current = nextUrl
  }, [desktop?.connectedUrl, username])

  useEffect(() => {
    setError(desktop?.initialError || '')
  }, [desktop?.initialError])

  const formatErrMsg = (err: unknown): string => {
    if (err instanceof Error && err.message) return err.message
    const str = typeof err === 'string' ? err : String(err || '')
    return str || '操作失败，请检查网络连接或服务端状态'
  }

  const effectiveHasUser = hasUser || setupCompleted

  const handleConnect = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!desktop) return
    setError('')
    try {
      await desktop.onSaveAndConnectProfile(draft)
      setUrlDirty(false)
    } catch (err) {
      setError(formatErrMsg(err))
    }
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    if (desktop && (!desktop.connectedUrl || urlDirty)) {
      setError(urlDirty ? '服务器地址已修改，请先点击「测试并连接」验证新地址' : '请先填写并连接 FeedWeir 服务器地址')
      return
    }
    if (!effectiveHasUser && password !== confirm) {
      setError('两次输入的密码不一致')
      return
    }
    setSubmitting(true)
    try {
      if (effectiveHasUser) {
        const res = await api.login(username, password)
        onAuthenticated(res.user)
        return
      }
      await api.setupUser(username, password)
      setSetupCompleted(true)
      if (desktop) {
        // Initial setup on desktop mints a web cookie first; perform bearer login immediately so token is persisted.
        const loginRes = await api.login(username, password)
        onAuthenticated(loginRes.user)
        return
      }
      const status = await api.authStatus()
      if (status.authenticated && status.user) {
        onAuthenticated(status.user)
        return
      }
      const loginRes = await api.login(username, password)
      onAuthenticated(loginRes.user)
    } catch (err) {
      setError(formatErrMsg(err))
    } finally {
      setSubmitting(false)
    }
  }

  const serverReady = !desktop || (Boolean(desktop.connectedUrl) && !urlDirty)
  const macDesktop = isMacDesktopApp()

  return (
    <div
      className={`relative flex min-h-screen items-center justify-center overflow-y-auto bg-gradient-to-br from-stone-100 via-teal-50/40 to-stone-200 p-4 dark:from-zinc-950 dark:via-teal-950/20 dark:to-zinc-900 ${
        macDesktop ? 'pt-12' : ''
      }`}
    >
      {macDesktop && <div data-tauri-drag-region className="fixed inset-x-0 top-0 z-50 h-9" />}
      <div className="my-auto w-full max-w-md rounded-3xl border border-stone-200/80 bg-white p-8 shadow-xl dark:border-zinc-800 dark:bg-zinc-900">
        <div className="mb-5 flex items-center gap-3">
          <img src="/icon.svg" alt="讯堰" className="h-11 w-11 rounded-2xl shadow-sm" />
          <div>
            <h1 className="text-xl font-bold tracking-tight">讯堰 FeedWeir</h1>
            <p className="text-xs text-stone-500 dark:text-zinc-400">把奔涌的信息流蓄在自己的小堰里，从容阅读</p>
          </div>
        </div>

        {desktop && (
          <form
            onSubmit={handleConnect}
            className="mb-5 space-y-2.5 rounded-2xl border border-stone-200 bg-stone-50/70 p-3.5 dark:border-zinc-800 dark:bg-zinc-950/40"
          >
            <div className="flex items-center justify-between">
              <span className="inline-flex items-center gap-1.5 text-xs font-semibold text-stone-700 dark:text-zinc-200">
                <Server className="h-3.5 w-3.5 text-teal-600" />
                服务器连接（内网优先 · 外网回退）
              </span>
              <div className="flex items-center gap-1">
                <button
                  type="button"
                  onClick={() => {
                    setError('')
                    setConfirmDeleteId('')
                    setUrlDirty(false)
                    setUsername('')
                    setPassword('')
                    setConfirm('')
                    setDraft(emptyDraft())
                    desktop.onSelectProfile('')
                  }}
                  title="新建服务器配置"
                  className="inline-flex items-center gap-0.5 rounded-md border border-stone-300 bg-white px-1.5 py-0.5 text-[11px] hover:bg-stone-100 dark:border-zinc-700 dark:bg-zinc-800 dark:hover:bg-zinc-700"
                >
                  <Plus className="h-3 w-3" />
                  新增
                </button>
                {activeProfile &&
                  (confirmDeleteId === activeProfile.id ? (
                    <div className="inline-flex items-center gap-1">
                      <button
                        type="button"
                        onClick={() => {
                          setConfirmDeleteId('')
                          void desktop.onDeleteProfile(activeProfile.id)
                        }}
                        className="rounded-md bg-red-600 px-1.5 py-0.5 text-[11px] font-medium text-white hover:bg-red-700"
                      >
                        确认删除
                      </button>
                      <button
                        type="button"
                        onClick={() => setConfirmDeleteId('')}
                        className="rounded-md border border-stone-300 px-1.5 py-0.5 text-[11px] hover:bg-stone-100 dark:border-zinc-700 dark:hover:bg-zinc-700"
                      >
                        取消
                      </button>
                    </div>
                  ) : (
                    <button
                      type="button"
                      onClick={() => setConfirmDeleteId(activeProfile.id)}
                      title="删除当前服务器配置"
                      aria-label="删除当前服务器配置"
                      className="rounded-md p-1 text-stone-400 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-950/30"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  ))}
              </div>
            </div>

            {desktop.profiles.length > 0 && (
              <select
                value={desktop.activeProfileId}
                onChange={(e) => {
                  setError('')
                  desktop.onSelectProfile(e.target.value)
                }}
                className="w-full rounded-lg border border-stone-300 bg-white px-2.5 py-1.5 text-xs dark:border-zinc-700 dark:bg-zinc-800"
              >
                <option value="">-- 新建服务器配置 --</option>
                {desktop.profiles.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name || p.localUrl || p.remoteUrl}
                  </option>
                ))}
              </select>
            )}

            <input
              type="text"
              value={draft.name}
              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
              placeholder="服务器名称（如：家里的 NAS）"
              className="w-full rounded-lg border border-stone-300 bg-white px-2.5 py-1.5 text-xs outline-none focus:border-teal-600 dark:border-zinc-700 dark:bg-zinc-800"
            />
            <input
              type="url"
              value={draft.localUrl}
              onChange={(e) => {
                setDraft({ ...draft, localUrl: e.target.value })
                setUrlDirty(true)
              }}
              placeholder="内网地址（可选，如 http://192.168.1.10:8080）"
              className="w-full rounded-lg border border-stone-300 bg-white px-2.5 py-1.5 text-xs outline-none focus:border-teal-600 dark:border-zinc-700 dark:bg-zinc-800"
            />
            <input
              type="url"
              value={draft.remoteUrl}
              onChange={(e) => {
                setDraft({ ...draft, remoteUrl: e.target.value })
                setUrlDirty(true)
              }}
              placeholder="外网/反代地址（可选，如 https://rss.example.com）"
              className="w-full rounded-lg border border-stone-300 bg-white px-2.5 py-1.5 text-xs outline-none focus:border-teal-600 dark:border-zinc-700 dark:bg-zinc-800"
            />

            <div className="flex items-center justify-between gap-2 pt-0.5">
              <span className="truncate text-[11px] text-stone-500 dark:text-zinc-400">
                {urlDirty
                  ? '地址已修改，请重新测试并连接'
                  : desktop.connectedUrl
                    ? `已选通：${desktop.connectedUrl}`
                    : '尚未连接服务器'}
              </span>
              <button
                type="submit"
                disabled={desktop.probing || (!draft.localUrl.trim() && !draft.remoteUrl.trim())}
                className="inline-flex shrink-0 items-center gap-1 rounded-lg bg-stone-800 px-3 py-1.5 text-xs font-medium text-white hover:bg-stone-900 disabled:opacity-50 dark:bg-zinc-700 dark:hover:bg-zinc-600"
              >
                <Wifi className="h-3.5 w-3.5" />
                {desktop.probing ? '探测中…' : '测试并连接'}
              </button>
            </div>
            {desktop.canCancel && desktop.onCancel && (
              <div className="pt-1 text-right">
                <button
                  type="button"
                  onClick={desktop.onCancel}
                  className="text-xs font-medium text-teal-700 hover:underline dark:text-teal-400"
                >
                  返回当前会话
                </button>
              </div>
            )}
          </form>
        )}

        <div className="mb-5 flex items-start gap-2.5 rounded-xl bg-teal-50/80 p-3 text-xs text-teal-900 dark:bg-teal-950/40 dark:text-teal-200">
          <ShieldCheck className="mt-0.5 h-4 w-4 shrink-0 text-teal-600" />
          <span>
            {!serverReady
              ? urlDirty
                ? '服务器地址已变更，请先点击「测试并连接」后再登录。'
                : '请先配置并连接你的 NAS / 服务器地址，随后即可登录。'
              : effectiveHasUser
                ? '私有账号登录：仅管理员可在后台创建和管理普通用户，不开放公开注册。'
                : '首次启动：请设置你的初始管理员账号，后续可在「设置 → 用户管理」中创建普通用户。'}
          </span>
        </div>

        {error && (
          <div className="mb-4 rounded-xl bg-red-50 px-3 py-2 text-sm text-red-700 dark:bg-red-950/40 dark:text-red-300">
            {error}
          </div>
        )}

        <form onSubmit={handleSubmit} className="space-y-4">
          <div>
            <label htmlFor="fw-auth-username" className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">
              用户名
            </label>
            <input
              ref={usernameInputRef}
              id="fw-auth-username"
              type="text"
              autoComplete="username"
              required
              minLength={2}
              disabled={!serverReady || submitting}
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              placeholder="例如 admin"
              className="w-full rounded-xl border border-stone-300 bg-white px-3.5 py-2.5 text-sm outline-none focus:border-teal-600 disabled:opacity-60 dark:border-zinc-700 dark:bg-zinc-800"
            />
          </div>
          <div>
            <label htmlFor="fw-auth-password" className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">
              {effectiveHasUser ? '密码' : '密码（至少 6 位）'}
            </label>
            <div className="relative">
              <input
                ref={passwordInputRef}
                id="fw-auth-password"
                type={showPassword ? 'text' : 'password'}
                autoComplete={effectiveHasUser ? 'current-password' : 'new-password'}
                required
                minLength={effectiveHasUser ? 1 : 6}
                disabled={!serverReady || submitting}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                className="w-full rounded-xl border border-stone-300 bg-white py-2.5 pl-3.5 pr-10 text-sm outline-none focus:border-teal-600 disabled:opacity-60 dark:border-zinc-700 dark:bg-zinc-800"
              />
              <button
                type="button"
                aria-label={showPassword ? '隐藏密码' : '显示密码'}
                onClick={() => setShowPassword((v) => !v)}
                className="absolute right-2.5 top-1/2 -translate-y-1/2 rounded p-1 text-stone-400 hover:text-stone-600 dark:hover:text-zinc-200"
              >
                {showPassword ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
              </button>
            </div>
          </div>
          {!effectiveHasUser && (
            <div>
              <label htmlFor="fw-auth-confirm" className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">
                确认密码
              </label>
              <input
                id="fw-auth-confirm"
                type={showPassword ? 'text' : 'password'}
                autoComplete="new-password"
                required
                minLength={6}
                disabled={!serverReady || submitting}
                value={confirm}
                onChange={(e) => setConfirm(e.target.value)}
                className="w-full rounded-xl border border-stone-300 bg-white px-3.5 py-2.5 text-sm outline-none focus:border-teal-600 disabled:opacity-60 dark:border-zinc-700 dark:bg-zinc-800"
              />
            </div>
          )}

          <button
            type="submit"
            disabled={submitting || !serverReady}
            className="inline-flex w-full items-center justify-center gap-2 rounded-xl bg-teal-600 py-2.5 text-sm font-semibold text-white shadow-sm hover:bg-teal-700 disabled:opacity-50"
          >
            <Lock className="h-4 w-4" />
            {submitting ? '处理中…' : effectiveHasUser ? '登录讯堰' : '创建账号并进入'}
          </button>
        </form>
      </div>
    </div>
  )
}
