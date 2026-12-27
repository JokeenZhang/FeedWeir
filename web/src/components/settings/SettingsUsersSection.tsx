import { Ban, CheckCircle2, Loader2, Trash2, UserPlus } from 'lucide-react'
import type { FormEvent } from 'react'
import type { AdminUser, User } from '../../types'

interface Props {
  user: User
  users: AdminUser[]
  newUsername: string
  newUserPwd: string
  newUserRole: 'user' | 'admin'
  creatingUser: boolean
  setNewUsername: (v: string) => void
  setNewUserPwd: (v: string) => void
  setNewUserRole: (v: 'user' | 'admin') => void
  handleCreateUser: (e: FormEvent) => Promise<void>
  handleToggleUserRole: (target: AdminUser) => void
  handleToggleUserDisabled: (target: AdminUser) => void
  handleResetUserPassword: (target: AdminUser) => void
  handleDeleteUser: (target: AdminUser) => void
}

export function SettingsUsersSection({
  user,
  users,
  newUsername,
  newUserPwd,
  newUserRole,
  creatingUser,
  setNewUsername,
  setNewUserPwd,
  setNewUserRole,
  handleCreateUser,
  handleToggleUserRole,
  handleToggleUserDisabled,
  handleResetUserPassword,
  handleDeleteUser,
}: Props) {
  return (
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
  )
}
