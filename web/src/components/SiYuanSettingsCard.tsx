import { BookMarked, Check, Loader2, RefreshCw, Save, UploadCloud } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { api } from '../api/client'
import type { SiYuanConfig, SiYuanNotebook } from '../types'
import { formatRelativeTime } from '../utils/viewConfig'

interface Props {
  onConfigChanged?: (cfg: SiYuanConfig) => void
  onNotifyInfo: (msg: string) => void
  onNotifyError: (msg: string) => void
}

export function SiYuanSettingsCard({ onConfigChanged, onNotifyInfo, onNotifyError }: Props) {
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState(false)
  const [batchSyncing, setBatchSyncing] = useState(false)

  const [config, setConfig] = useState<SiYuanConfig | null>(null)
  const [enabled, setEnabled] = useState(false)
  const [baseUrl, setBaseUrl] = useState('')
  const [apiToken, setApiToken] = useState('')
  const [clearToken, setClearToken] = useState(false)
  const [notebookId, setNotebookId] = useState('')
  const [pathPrefix, setPathPrefix] = useState('/FeedWeir')
  const [autoOnReadLater, setAutoOnReadLater] = useState(true)
  const [autoOnArchiveMedia, setAutoOnArchiveMedia] = useState(true)
  const [autoOnAnnotation, setAutoOnAnnotation] = useState(true)
  const [autoOnTag, setAutoOnTag] = useState('')
  const [uploadAssets, setUploadAssets] = useState(true)
  const [notebooks, setNotebooks] = useState<SiYuanNotebook[]>([])

  const applyConfig = useCallback((cfg: SiYuanConfig) => {
    setConfig(cfg)
    setEnabled(cfg.enabled)
    setBaseUrl(cfg.base_url)
    setNotebookId(cfg.notebook_id)
    setPathPrefix(cfg.path_prefix || '/FeedWeir')
    setAutoOnReadLater(cfg.auto_on_read_later)
    setAutoOnArchiveMedia(cfg.auto_on_archive_media)
    setAutoOnAnnotation(cfg.auto_on_annotation)
    setAutoOnTag(cfg.auto_on_tag || '')
    setUploadAssets(cfg.upload_assets)
    setApiToken('')
    setClearToken(false)
  }, [])

  const loadConfig = useCallback(async () => {
    setLoading(true)
    try {
      const cfg = await api.getSiYuanConfig()
      applyConfig(cfg)
    } catch (err) {
      onNotifyError((err as Error)?.message || '加载思源笔记同步配置失败')
    } finally {
      setLoading(false)
    }
  }, [applyConfig, onNotifyError])

  useEffect(() => {
    void loadConfig()
  }, [loadConfig])

  const handleTest = async () => {
    setTesting(true)
    try {
      const res = await api.testSiYuan({
        base_url: baseUrl.trim() || undefined,
        api_token: apiToken.trim() || undefined,
      })
      setNotebooks(res.notebooks || [])
      if (!notebookId && res.notebooks?.length > 0) {
        const firstOpen = res.notebooks.find((n) => !n.closed) ?? res.notebooks[0]
        setNotebookId(firstOpen.id)
      }
      onNotifyInfo(`连接思源笔记成功，共获取 ${res.notebooks?.length ?? 0} 个笔记本`)
    } catch (err) {
      onNotifyError((err as Error)?.message || '连接思源笔记失败')
    } finally {
      setTesting(false)
    }
  }

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    try {
      const saved = await api.updateSiYuanConfig({
        enabled,
        base_url: baseUrl.trim(),
        api_token: apiToken.trim() || undefined,
        clear_token: clearToken,
        notebook_id: notebookId.trim(),
        path_prefix: pathPrefix.trim() || '/FeedWeir',
        auto_on_read_later: autoOnReadLater,
        auto_on_archive_media: autoOnArchiveMedia,
        auto_on_annotation: autoOnAnnotation,
        auto_on_tag: autoOnTag.trim(),
        upload_assets: uploadAssets,
      })
      applyConfig(saved)
      onConfigChanged?.(saved)
      onNotifyInfo('已保存思源笔记同步配置')
    } catch (err) {
      onNotifyError((err as Error)?.message || '保存思源笔记配置失败')
    } finally {
      setSaving(false)
    }
  }

  const handleBatchSync = async () => {
    setBatchSyncing(true)
    try {
      const res = await api.syncProtectedToSiYuan()
      onNotifyInfo(
        `批量同步完成：待处理 ${res.total} 篇 · 成功 ${res.synced} · 未变更 ${res.unchanged} · 失败 ${res.failed}`,
      )
      await loadConfig()
    } catch (err) {
      onNotifyError((err as Error)?.message || '批量同步到思源笔记失败')
    } finally {
      setBatchSyncing(false)
    }
  }

  return (
    <section className="rounded-2xl border border-stone-200 bg-white p-5 shadow-sm dark:border-zinc-800 dark:bg-zinc-900">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex items-start gap-3">
          <div className="rounded-xl bg-teal-50 p-2 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300">
            <BookMarked className="h-5 w-5" />
          </div>
          <div className="min-w-0">
            <h3 className="text-sm font-semibold text-stone-900 dark:text-zinc-100">思源笔记 HTTP API 增量同步</h3>
            <p className="mt-1 text-xs leading-relaxed text-stone-500 dark:text-zinc-400">
              直连你的常驻思源 Kernel HTTP API：新建文档时自动上传离线图片并写入自定义属性；已有文档追加增量更新块，完整保留你在思源内的编辑与反链。
            </p>
          </div>
        </div>
        {config && (
          <div className="text-right text-[11px] text-stone-500 dark:text-zinc-400">
            <div>
              已同步 <strong className="text-stone-800 dark:text-zinc-200">{config.synced_count}</strong> 篇
              {config.failed_count > 0 && (
                <span className="ml-1.5 text-red-600 dark:text-red-400">失败 {config.failed_count} 篇</span>
              )}
            </div>
            {config.last_sync_at && <div>最近同步：{formatRelativeTime(config.last_sync_at)}</div>}
          </div>
        )}
      </div>

      {loading ? (
        <div className="flex items-center gap-2 py-6 text-xs text-stone-500">
          <Loader2 className="h-4 w-4 animate-spin" />
          加载思源同步配置…
        </div>
      ) : (
        <form onSubmit={handleSave} className="mt-4 space-y-4">
          {config?.last_error && (
            <div className="rounded-xl border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700 dark:border-red-900/60 dark:bg-red-950/40 dark:text-red-300">
              最近错误：{config.last_error}
            </div>
          )}

          <label className="flex cursor-pointer items-center gap-2 text-xs font-medium text-stone-800 dark:text-zinc-200">
            <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
            <span>启用自动增量同步到思源笔记</span>
          </label>

          <div className="grid gap-3 sm:grid-cols-2">
            <label className="block">
              <span className="mb-1 block text-xs text-stone-600 dark:text-zinc-400">思源服务地址（Kernel URL）</span>
              <input
                type="url"
                value={baseUrl}
                onChange={(e) => setBaseUrl(e.target.value)}
                placeholder="http://192.168.1.10:6806"
                className="w-full rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
              />
            </label>
            <label className="block">
              <span className="mb-1 block text-xs text-stone-600 dark:text-zinc-400">API Token（脱敏加密存储）</span>
              <input
                type="password"
                disabled={clearToken}
                value={apiToken}
                onChange={(e) => setApiToken(e.target.value)}
                placeholder={config?.has_token ? '已保存 Token，留空保持不变' : '思源 设置 → 关于 → API Token'}
                className="w-full rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 focus:border-teal-500 focus:outline-none disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
              />
            </label>
          </div>

          {config?.has_token && (
            <label className="flex cursor-pointer items-center gap-1.5 text-xs text-stone-500 dark:text-zinc-400">
              <input
                type="checkbox"
                checked={clearToken}
                onChange={(e) => {
                  setClearToken(e.target.checked)
                  if (e.target.checked) setApiToken('')
                }}
              />
              <span>清除已保存的 API Token</span>
            </label>
          )}

          <div className="grid gap-3 sm:grid-cols-2">
            <div className="space-y-1">
              <div className="flex items-center justify-between gap-2">
                <span className="text-xs text-stone-600 dark:text-zinc-400">目标笔记本</span>
                <button
                  type="button"
                  disabled={testing}
                  onClick={() => void handleTest()}
                  className="inline-flex items-center gap-1 text-[11px] font-medium text-teal-700 hover:underline disabled:opacity-50 dark:text-teal-400"
                >
                  {testing ? <Loader2 className="h-3 w-3 animate-spin" /> : <RefreshCw className="h-3 w-3" />}
                  测试连接并拉取笔记本
                </button>
              </div>
              {notebooks.length > 0 ? (
                <select
                  value={notebookId}
                  onChange={(e) => setNotebookId(e.target.value)}
                  className="w-full rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
                >
                  <option value="">请选择笔记本…</option>
                  {notebooks.map((nb) => (
                    <option key={nb.id} value={nb.id}>
                      {nb.name} ({nb.id}){nb.closed ? ' [已关闭]' : ''}
                    </option>
                  ))}
                </select>
              ) : (
                <input
                  type="text"
                  value={notebookId}
                  onChange={(e) => setNotebookId(e.target.value)}
                  placeholder="例如：20261222010203-abcdefg"
                  className="w-full rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
                />
              )}
            </div>
            <label className="block">
              <span className="mb-1 block text-xs text-stone-600 dark:text-zinc-400">文档根目录前缀</span>
              <input
                type="text"
                value={pathPrefix}
                onChange={(e) => setPathPrefix(e.target.value)}
                placeholder="/FeedWeir"
                className="w-full rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
              />
            </label>
          </div>

          <div className="space-y-2 rounded-xl border border-stone-200 bg-stone-50/70 p-3 dark:border-zinc-800 dark:bg-zinc-950/50">
            <div className="text-xs font-medium text-stone-700 dark:text-zinc-300">自动触发条件</div>
            <div className="flex flex-wrap gap-x-4 gap-y-2 text-xs text-stone-600 dark:text-zinc-400">
              <label className="flex cursor-pointer items-center gap-1.5">
                <input type="checkbox" checked={autoOnReadLater} onChange={(e) => setAutoOnReadLater(e.target.checked)} />
                <span>加入稍后阅读 / 网页剪藏</span>
              </label>
              <label className="flex cursor-pointer items-center gap-1.5">
                <input
                  type="checkbox"
                  checked={autoOnArchiveMedia}
                  onChange={(e) => setAutoOnArchiveMedia(e.target.checked)}
                />
                <span>永久离线归档</span>
              </label>
              <label className="flex cursor-pointer items-center gap-1.5">
                <input
                  type="checkbox"
                  checked={autoOnAnnotation}
                  onChange={(e) => setAutoOnAnnotation(e.target.checked)}
                />
                <span>新增/修改划线批注</span>
              </label>
              <label className="flex cursor-pointer items-center gap-1.5">
                <input type="checkbox" checked={uploadAssets} onChange={(e) => setUploadAssets(e.target.checked)} />
                <span>上传本地离线图片到思源 assets</span>
              </label>
            </div>
            <label className="block pt-1">
              <span className="mb-1 block text-[11px] text-stone-500 dark:text-zinc-400">
                指定标签触发（可选，逗号分隔，填 * 表示任意标签）
              </span>
              <input
                type="text"
                value={autoOnTag}
                onChange={(e) => setAutoOnTag(e.target.value)}
                placeholder="例如：精读, 思源"
                className="w-full rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
              />
            </label>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2">
            <button
              type="button"
              disabled={batchSyncing || !config?.has_token || !config?.base_url || !config?.notebook_id}
              onClick={() => void handleBatchSync()}
              className="inline-flex items-center gap-1.5 rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-700 hover:bg-stone-100 disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:bg-zinc-800"
            >
              {batchSyncing ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <UploadCloud className="h-3.5 w-3.5" />}
              补齐同步未同步的受保护文章
            </button>
            <button
              type="submit"
              disabled={saving}
              className="inline-flex items-center gap-1.5 rounded-lg bg-teal-600 px-4 py-1.5 text-xs font-medium text-white hover:bg-teal-700 disabled:opacity-50"
            >
              {saving ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : config?.enabled ? <Check className="h-3.5 w-3.5" /> : <Save className="h-3.5 w-3.5" />}
              保存配置
            </button>
          </div>
        </form>
      )}
    </section>
  )
}
