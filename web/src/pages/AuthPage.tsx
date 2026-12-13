import { Lock, ShieldCheck } from 'lucide-react'
import { useState } from 'react'
import { api } from '../api/client'
import type { User } from '../types'

interface Props {
  hasUser: boolean
  onAuthenticated: (user: User) => void
}

export function AuthPage({ hasUser, onAuthenticated }: Props) {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState('')

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    if (!hasUser && password !== confirm) {
      setError('两次输入的密码不一致')
      return
    }
    setSubmitting(true)
    try {
      const res = hasUser ? await api.login(username, password) : await api.setupUser(username, password)
      onAuthenticated(res.user)
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className="flex min-h-screen items-center justify-center bg-gradient-to-br from-stone-100 via-teal-50/40 to-stone-200 p-4 dark:from-zinc-950 dark:via-teal-950/20 dark:to-zinc-900">
      <div className="w-full max-w-md rounded-3xl border border-stone-200/80 bg-white p-8 shadow-xl dark:border-zinc-800 dark:bg-zinc-900">
        <div className="mb-6 flex items-center gap-3">
          <img src="/icon.svg" alt="讯堰" className="h-11 w-11 rounded-2xl shadow-sm" />
          <div>
            <h1 className="text-xl font-bold tracking-tight">讯堰 FeedWeir</h1>
            <p className="text-xs text-stone-500 dark:text-zinc-400">把奔涌的信息流蓄在自己的小堰里，从容阅读</p>
          </div>
        </div>

        <div className="mb-6 flex items-start gap-2.5 rounded-xl bg-teal-50/80 p-3 text-xs text-teal-900 dark:bg-teal-950/40 dark:text-teal-200">
          <ShieldCheck className="mt-0.5 h-4 w-4 shrink-0 text-teal-600" />
          <span>
            {hasUser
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
            <label className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">用户名</label>
            <input
              type="text"
              required
              minLength={2}
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              placeholder="例如 admin"
              className="w-full rounded-xl border border-stone-300 bg-white px-3.5 py-2.5 text-sm outline-none focus:border-teal-600 dark:border-zinc-700 dark:bg-zinc-800"
            />
          </div>
          <div>
            <label className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">密码（至少 6 位）</label>
            <input
              type="password"
              required
              minLength={6}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              className="w-full rounded-xl border border-stone-300 bg-white px-3.5 py-2.5 text-sm outline-none focus:border-teal-600 dark:border-zinc-700 dark:bg-zinc-800"
            />
          </div>
          {!hasUser && (
            <div>
              <label className="mb-1 block text-xs font-medium text-stone-600 dark:text-zinc-400">确认密码</label>
              <input
                type="password"
                required
                minLength={6}
                value={confirm}
                onChange={(e) => setConfirm(e.target.value)}
                className="w-full rounded-xl border border-stone-300 bg-white px-3.5 py-2.5 text-sm outline-none focus:border-teal-600 dark:border-zinc-700 dark:bg-zinc-800"
              />
            </div>
          )}

          <button
            type="submit"
            disabled={submitting}
            className="inline-flex w-full items-center justify-center gap-2 rounded-xl bg-teal-600 py-2.5 text-sm font-semibold text-white shadow-sm hover:bg-teal-700 disabled:opacity-50"
          >
            <Lock className="h-4 w-4" />
            {submitting ? '处理中…' : hasUser ? '登录讯堰' : '创建账号并进入'}
          </button>
        </form>
      </div>
    </div>
  )
}
