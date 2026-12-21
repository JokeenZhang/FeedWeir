import { CheckCircle2, Database, Loader2, Play, RefreshCw, Save, Sparkles } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from '../api/client'
import type { SettingsMap, VectorStatus } from '../types'

interface Props {
  isAdmin: boolean
  settings: SettingsMap
  onCommitSettings: (patch: SettingsMap) => Promise<SettingsMap>
  onNotifyInfo: (msg: string) => void
  onNotifyError: (msg: string) => void
}

export function VectorSettingsCard({
  isAdmin,
  settings,
  onCommitSettings,
  onNotifyInfo,
  onNotifyError,
}: Props) {
  const [enabled, setEnabled] = useState(settings.embedding_enabled === 'true')
  const [baseUrl, setBaseUrl] = useState(settings.embedding_base_url || '')
  const [model, setModel] = useState(settings.embedding_model || '')
  const [apiKeyDraft, setApiKeyDraft] = useState('')
  const [clearApiKey, setClearApiKey] = useState(false)
  const [dimensions, setDimensions] = useState(settings.embedding_dimensions || '')
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState(false)
  const [testResult, setTestResult] = useState<{ model: string; dimensions: number; latencyMs: number } | null>(null)

  const [status, setStatus] = useState<VectorStatus | null>(null)
  const [loadingStatus, setLoadingStatus] = useState(true)
  const [startingReindex, setStartingReindex] = useState(false)
  const mountedRef = useRef(true)

  const hasSavedApiKey = settings.embedding_has_api_key === 'true' && !clearApiKey

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  useEffect(() => {
    setEnabled(settings.embedding_enabled === 'true')
    setBaseUrl(settings.embedding_base_url || '')
    setModel(settings.embedding_model || '')
    setDimensions(settings.embedding_dimensions || '')
  }, [settings.embedding_enabled, settings.embedding_base_url, settings.embedding_model, settings.embedding_dimensions])

  const loadStatus = useCallback(async (silent = false) => {
    if (!silent) setLoadingStatus(true)
    try {
      const res = await api.getVectorStatus()
      if (!mountedRef.current) return
      setStatus(res)
    } catch (err) {
      if (!silent && mountedRef.current) {
        onNotifyError((err as Error).message || '加载向量索引状态失败')
      }
    } finally {
      if (!silent && mountedRef.current) {
        setLoadingStatus(false)
      }
    }
  }, [onNotifyError])

  useEffect(() => {
    void loadStatus(false)
  }, [loadStatus])

  // Poll live progress while background indexing job is running.
  useEffect(() => {
    if (!status?.job?.running) return
    const timer = window.setInterval(() => {
      void loadStatus(true)
    }, 2000)
    return () => window.clearInterval(timer)
  }, [status?.job?.running, loadStatus])

  const handleSaveConfig = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!isAdmin || saving) return
    setSaving(true)
    try {
      const patch: SettingsMap = {
        embedding_enabled: String(enabled),
        embedding_base_url: baseUrl.trim(),
        embedding_model: model.trim(),
        embedding_dimensions: dimensions.trim(),
      }
      if (clearApiKey) {
        patch.embedding_api_key = ''
      } else if (apiKeyDraft.trim() !== '') {
        patch.embedding_api_key = apiKeyDraft.trim()
      }
      await onCommitSettings(patch)
      if (!mountedRef.current) return
      setApiKeyDraft('')
      setClearApiKey(false)
      onNotifyInfo('向量 Embedding 配置已保存')
      await loadStatus(true)
    } catch (err) {
      if (mountedRef.current) {
        onNotifyError((err as Error).message || '保存向量配置失败')
      }
    } finally {
      if (mountedRef.current) {
        setSaving(false)
      }
    }
  }

  const handleTestConnection = async () => {
    if (!isAdmin || testing) return
    setTesting(true)
    setTestResult(null)
    try {
      const dimsNum = dimensions.trim() ? Number(dimensions.trim()) : 0
      const res = await api.testAdminEmbedding({
        base_url: baseUrl.trim(),
        model: model.trim(),
        ...(clearApiKey ? { clear_api_key: true } : apiKeyDraft.trim() ? { api_key: apiKeyDraft.trim() } : {}),
        dimensions: Number.isFinite(dimsNum) && dimsNum >= 0 ? dimsNum : 0,
      })
      if (!mountedRef.current) return
      setTestResult({ model: res.model, dimensions: res.dimensions, latencyMs: res.latency_ms })
      onNotifyInfo(`Embedding 连接成功：${res.model}（${res.dimensions} 维，${res.latency_ms}ms）`)
    } catch (err) {
      if (mountedRef.current) {
        onNotifyError((err as Error).message || 'Embedding 连接测试失败')
      }
    } finally {
      if (mountedRef.current) {
        setTesting(false)
      }
    }
  }

  const handleTriggerReindex = async (force: boolean) => {
    if (startingReindex || status?.job?.running) return
    setStartingReindex(true)
    try {
      const res = await api.triggerVectorReindex(force ? { force: true } : { limit: 500, force: false })
      if (!mountedRef.current) return
      onNotifyInfo(res.already_running ? '已有向量索引任务正在后台运行' : force ? '已启动全量向量重建任务' : '已启动增量向量补齐任务')
      await loadStatus(true)
    } catch (err) {
      if (mountedRef.current) {
        onNotifyError((err as Error).message || '启动向量索引失败')
      }
    } finally {
      if (mountedRef.current) {
        setStartingReindex(false)
      }
    }
  }

  const coveragePct =
    status && status.total_entries > 0
      ? Math.min(100, Math.round((status.indexed_entries / status.total_entries) * 100))
      : 0

  return (
    <div className="space-y-6">
      {isAdmin && (
        <form
          onSubmit={(e) => void handleSaveConfig(e)}
          className="space-y-4 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900"
        >
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h2 className="flex items-center gap-2 text-base font-semibold">
                <Sparkles className="h-4 w-4 text-teal-600 dark:text-teal-400" />
                向量语义检索（管理员全局 Embedding 配置）
              </h2>
              <p className="mt-1 text-xs leading-relaxed text-stone-500 dark:text-zinc-400">
                纯 Go SQLite 本地存储向量（零外部向量库依赖），兼容所有 OpenAI `/v1/embeddings` 协议接口（如 OpenAI、SiliconFlow、Ollama 本地模型）。配置后所有用户均可在各自数据隔离空间内使用语义搜索、相似文章推荐及 MCP `semantic_search`。
              </p>
            </div>
            <label className="inline-flex cursor-pointer items-center gap-2 rounded-xl border border-stone-200 bg-stone-50 px-3 py-1.5 text-xs font-medium dark:border-zinc-700 dark:bg-zinc-800">
              <input
                type="checkbox"
                checked={enabled}
                onChange={(e) => setEnabled(e.target.checked)}
                className="h-4 w-4 accent-teal-600"
              />
              <span>启用向量功能</span>
            </label>
          </div>

          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-xs text-stone-500 dark:text-zinc-400">Embedding 接口地址（Base URL）</label>
              <input
                type="url"
                value={baseUrl}
                onChange={(e) => setBaseUrl(e.target.value)}
                placeholder="https://api.openai.com/v1 或 http://127.0.0.1:11434/v1"
                className="w-full rounded-lg border border-stone-300 bg-white px-3 py-2 text-xs focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-800"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs text-stone-500 dark:text-zinc-400">模型名称（Model）</label>
              <input
                type="text"
                value={model}
                onChange={(e) => setModel(e.target.value)}
                placeholder="text-embedding-3-small / bge-m3 / nomic-embed-text"
                className="w-full rounded-lg border border-stone-300 bg-white px-3 py-2 text-xs focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-800"
              />
            </div>
            <div>
              <div className="mb-1 flex items-center justify-between text-xs text-stone-500 dark:text-zinc-400">
                <span>API Key（本地 Ollama 可留空）</span>
                {hasSavedApiKey && (
                  <button
                    type="button"
                    onClick={() => {
                      setClearApiKey(true)
                      setApiKeyDraft('')
                    }}
                    className="text-[11px] text-red-600 hover:underline dark:text-red-400"
                  >
                    清除已存密钥
                  </button>
                )}
              </div>
              <input
                type="password"
                value={apiKeyDraft}
                onChange={(e) => {
                  setApiKeyDraft(e.target.value)
                  if (e.target.value) setClearApiKey(false)
                }}
                placeholder={hasSavedApiKey ? '已安全保存密钥（留空保持不变）' : clearApiKey ? '保存后将清空密钥' : 'sk-...'}
                autoComplete="new-password"
                className="w-full rounded-lg border border-stone-300 bg-white px-3 py-2 text-xs focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-800"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs text-stone-500 dark:text-zinc-400">输出维度（可选，默认跟随模型）</label>
              <input
                type="number"
                min={0}
                max={4096}
                value={dimensions}
                onChange={(e) => setDimensions(e.target.value)}
                placeholder="留空或 0 使用默认维度"
                className="w-full rounded-lg border border-stone-300 bg-white px-3 py-2 text-xs focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-800"
              />
            </div>
          </div>

          {testResult && (
            <div className="flex items-center gap-2 rounded-xl border border-teal-200 bg-teal-50/50 px-3 py-2 text-xs text-teal-700 dark:border-teal-900/60 dark:bg-teal-950/30 dark:text-teal-300">
              <CheckCircle2 className="h-4 w-4 shrink-0" />
              <span>
                连通正常：模型 <code>{testResult.model}</code>，维度 {testResult.dimensions}，耗时 {testResult.latencyMs}ms
              </span>
            </div>
          )}

          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              disabled={testing || !baseUrl.trim() || !model.trim()}
              onClick={() => void handleTestConnection()}
              className="inline-flex items-center gap-1.5 rounded-lg border border-stone-200 px-3.5 py-2 text-xs font-medium text-stone-700 hover:bg-stone-100 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-200 dark:hover:bg-zinc-800"
            >
              {testing ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Play className="h-3.5 w-3.5" />}
              测试连接
            </button>
            <button
              type="submit"
              disabled={saving}
              className="inline-flex items-center gap-1.5 rounded-lg bg-teal-600 px-4 py-2 text-xs font-medium text-white hover:bg-teal-700 disabled:opacity-50"
            >
              {saving ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Save className="h-3.5 w-3.5" />}
              保存向量配置
            </button>
          </div>
        </form>
      )}

      {/* Personal Vector Index Status Card */}
      <section className="space-y-3 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="flex items-center gap-2 text-base font-semibold">
              <Database className="h-4 w-4 text-teal-600 dark:text-teal-400" />
              个人文章向量索引
            </h3>
            <p className="mt-0.5 text-xs text-stone-500 dark:text-zinc-400">
              向量数据严格按当前账号隔离；补齐索引优先处理收藏与近期文章，支持增量跳过未变正文。
            </p>
          </div>
          {status?.ready && (
            <div className="flex items-center gap-2">
              <button
                type="button"
                disabled={startingReindex || status.job.running}
                onClick={() => void handleTriggerReindex(false)}
                className="inline-flex items-center gap-1.5 rounded-lg bg-teal-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-teal-700 disabled:opacity-50"
              >
                {status.job.running || startingReindex ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <RefreshCw className="h-3.5 w-3.5" />
                )}
                {status.job.running ? '正在索引…' : '增量补齐向量'}
              </button>
              {(status.indexed_entries > 0 || status.other_model_entries > 0) && (
                <button
                  type="button"
                  disabled={startingReindex || status.job.running}
                  onClick={() => void handleTriggerReindex(true)}
                  className="rounded-lg border border-stone-200 px-3 py-1.5 text-xs font-medium text-stone-600 hover:bg-stone-100 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
                >
                  重建索引
                </button>
              )}
            </div>
          )}
        </div>

        {loadingStatus && !status ? (
          <div className="flex items-center gap-2 py-3 text-xs text-stone-400 dark:text-zinc-400">
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
            正在读取向量索引状态…
          </div>
        ) : !status?.ready ? (
          <div className="rounded-xl border border-dashed border-stone-200 bg-stone-50 p-4 text-xs text-stone-500 dark:border-zinc-800 dark:bg-zinc-800/50 dark:text-zinc-400">
            {isAdmin
              ? '尚未启用或完成配置，请在上方填写 Embedding 接口地址与模型名称并勾选「启用向量功能」后保存。'
              : '管理员尚未启用全局向量服务，启用后即可在此查看个人索引进度并使用语义搜索与相似文章推荐。'}
          </div>
        ) : (
          <div className="space-y-2.5 rounded-xl border border-stone-200 bg-stone-50 p-3.5 dark:border-zinc-800 dark:bg-zinc-800/70">
            <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
              <span className="font-medium text-stone-700 dark:text-zinc-200">
                当前模型：<code className="font-mono text-teal-700 dark:text-teal-300">{status.model}</code>
              </span>
              <span className="tabular-nums text-stone-500 dark:text-zinc-400">
                已索引 {status.indexed_entries} / {status.total_entries} 篇（{coveragePct}%）
              </span>
            </div>
            <div className="h-2 w-full overflow-hidden rounded-full bg-stone-200/80 dark:bg-zinc-700">
              <div
                className="h-full rounded-full bg-teal-600 transition-all duration-300"
                style={{ width: `${coveragePct}%` }}
              />
            </div>
            {status.job.running ? (
              <div className="text-[11px] text-teal-700 dark:text-teal-300">
                后台补齐中：已处理 {status.job.processed} / {status.job.total}（成功 {status.job.succeeded} · 跳过 {status.job.skipped} · 失败 {status.job.failed}）
              </div>
            ) : status.job.finished_at ? (
              <div className="text-[11px] text-stone-500 dark:text-zinc-400">
                最近一次任务：成功 {status.job.succeeded} · 跳过 {status.job.skipped} · 失败 {status.job.failed}
                {status.job.last_error ? `（错误：${status.job.last_error}）` : ''}
              </div>
            ) : null}
          </div>
        )}
      </section>
    </div>
  )
}
