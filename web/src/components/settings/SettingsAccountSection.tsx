import { Loader2, LogOut } from 'lucide-react'
import type { FormEvent } from 'react'
import { type ClientVersionInfo, isDesktopApp } from '../../platform/bridge'
import type { User } from '../../types'

interface Props {
  user: User
  clientVersion: ClientVersionInfo
  curPwd: string
  newPwd: string
  confirmNewPwd: string
  changingPwd: boolean
  desktopCloseToTray: boolean
  connectionLabel?: string
  setCurPwd: (v: string) => void
  setNewPwd: (v: string) => void
  setConfirmNewPwd: (v: string) => void
  handleChangePwd: (e: FormEvent) => Promise<void>
  onToggleCloseToTray?: (next: boolean) => Promise<void> | void
  onLogout?: () => void
}

export function SettingsAccountSection({
  user,
  clientVersion,
  curPwd,
  newPwd,
  confirmNewPwd,
  changingPwd,
  desktopCloseToTray,
  connectionLabel,
  setCurPwd,
  setNewPwd,
  setConfirmNewPwd,
  handleChangePwd,
  onToggleCloseToTray,
  onLogout,
}: Props) {
  return (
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
  )
}
