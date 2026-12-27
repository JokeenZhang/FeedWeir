import { CheckCircle2, Loader2, Save } from 'lucide-react'
import type { ProxyTestResult, SettingsMap } from '../../types'
import { ClashProxyCard } from '../ClashProxyCard'
import { GLOBAL_FETCHER_KEYS, GLOBAL_SETTING_KEYS } from './constants'

interface Props {
  form: SettingsMap
  saving: boolean
  isAdmin: boolean
  clashDiscardSignal: number
  proxyTestUrl: string
  testingProxy: boolean
  proxyTestResult: ProxyTestResult | null
  proxyTestError: string
  setVal: (key: string, value: string) => void
  setProxyTestUrl: (v: string) => void
  setProxyTestResult: (v: ProxyTestResult | null) => void
  setProxyTestError: (v: string) => void
  hasDirtyKeys: (keys: readonly string[]) => boolean
  saveFormKeys: (keys: readonly string[], successMessage?: string) => Promise<void>
  handleTestAdminProxy: () => Promise<void>
  handleClashDirtyChange: (dirty: boolean) => void
  showInfo: (msg: string) => void
  showError: (msg: string) => void
  clearNotice: () => void
}

export function SettingsFetcherSection({
  form,
  saving,
  isAdmin,
  clashDiscardSignal,
  proxyTestUrl,
  testingProxy,
  proxyTestResult,
  proxyTestError,
  setVal,
  setProxyTestUrl,
  setProxyTestResult,
  setProxyTestError,
  hasDirtyKeys,
  saveFormKeys,
  handleTestAdminProxy,
  handleClashDirtyChange,
  showInfo,
  showError,
  clearNotice,
}: Props) {
  return (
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
  )
}
