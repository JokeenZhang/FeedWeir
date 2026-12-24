import { Check, Copy, KeyRound, Loader2, Plug, Plus, ShieldAlert, Trash2 } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../api/client'
import { getActiveConnection } from '../platform/bridge'
import { formatRelativeTime } from '../utils/viewConfig'

interface McpTokenItem {
  id: number
  client_type: string
  client_name: string
  created_at: string
  last_used_at?: string
  expires_at: string
  is_current: boolean
}

interface Props {
  mcpWriteEnabled: boolean
  vectorAvailable?: boolean
  savingWriteFlag: boolean
  onToggleWriteEnabled: (next: boolean) => Promise<void>
  onNotifyInfo: (msg: string) => void
  onNotifyError: (msg: string) => void
}

const BASE_READ_TOOLS = [
  { name: 'search_entries', desc: '按关键词、范围（全部/特别关注/低噪/稍后阅读/源/文件夹/标签）与未读状态检索文章' },
  { name: 'get_entry', desc: '读取单篇文章完整元数据、Markdown/纯文本正文，并默认一并返回该文的划线笔记与文章关联' },
  { name: 'list_feeds', desc: '列示订阅源、所属文件夹、特别关注/低噪状态与未读计数' },
  { name: 'list_annotations', desc: '查询单篇文章或全局的划线引用与多条笔记记录' },
  { name: 'get_entry_links', desc: '读取文章的出链与反向链接（含手动关联与批注 @ 引用）' },
  { name: 'list_tags', desc: '列示所有个人标签与关联文章数' },
  { name: 'get_reading_stats', desc: '获取个人订阅、文章、未读、稍后阅读与批注总览统计' },
] as const

const SEMANTIC_READ_TOOL = {
  name: 'semantic_search',
  desc: '基于向量的自然语言语义检索，按相似度召回相关文章（随向量服务自动开放）',
} as const

const WRITE_TOOLS = [
  { name: 'save_read_later', desc: '将文章加入或移出「稍后阅读」' },
  { name: 'link_entries', desc: '在两篇文章之间创建或更新手动关联与备注' },
  { name: 'add_entry_tag', desc: '为文章添加已有标签或自动创建新标签' },
] as const

export function McpSettingsPanel({
  mcpWriteEnabled,
  vectorAvailable = false,
  savingWriteFlag,
  onToggleWriteEnabled,
  onNotifyInfo,
  onNotifyError,
}: Props) {
  const readTools = useMemo(
    () => (vectorAvailable ? [...BASE_READ_TOOLS, SEMANTIC_READ_TOOL] : [...BASE_READ_TOOLS]),
    [vectorAvailable],
  )
  const [tokens, setTokens] = useState<McpTokenItem[]>([])
  const [loadingTokens, setLoadingTokens] = useState(true)
  const [creatingToken, setCreatingToken] = useState(false)
  const [revokingId, setRevokingId] = useState<number | null>(null)
  const [tokenLabel, setTokenLabel] = useState('')
  const [freshToken, setFreshToken] = useState<{ id: number; name: string; raw: string } | null>(null)
  const [copiedKey, setCopiedKey] = useState<'url' | 'token' | 'config' | null>(null)
  const copyTimerRef = useRef<number | null>(null)
  const mountedRef = useRef(true)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current)
      }
    }
  }, [])

  const mcpEndpoint = useMemo(() => {
    const activeBase = getActiveConnection().baseUrl.trim()
    if (activeBase) {
      return `${activeBase.replace(/\/+$/, '')}/api/mcp`
    }
    if (typeof window !== 'undefined' && window.location?.origin) {
      return `${window.location.origin}/api/mcp`
    }
    return '/api/mcp'
  }, [])

  const loadTokens = useCallback(async () => {
    setLoadingTokens(true)
    try {
      const res = await api.listTokens()
      if (!mountedRef.current) return
      const mcpOnly = (res.tokens || []).filter((t) => t.client_type === 'mcp')
      setTokens(mcpOnly)
    } catch (err) {
      if (mountedRef.current) {
        onNotifyError((err as Error).message || '加载 MCP 令牌失败')
      }
    } finally {
      if (mountedRef.current) {
        setLoadingTokens(false)
      }
    }
  }, [onNotifyError])

  useEffect(() => {
    void loadTokens()
  }, [loadTokens])

  const copyText = async (key: 'url' | 'token' | 'config', text: string, label: string) => {
    try {
      await navigator.clipboard.writeText(text)
      setCopiedKey(key)
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current)
      }
      copyTimerRef.current = window.setTimeout(() => {
        copyTimerRef.current = null
        setCopiedKey(null)
      }, 1800)
      onNotifyInfo(`已复制${label}`)
    } catch {
      onNotifyError('复制失败，请手动选中复制')
    }
  }

  const handleCreateToken = async (e: React.FormEvent) => {
    e.preventDefault()
    if (creatingToken) return
    setCreatingToken(true)
    const clientName = tokenLabel.trim() || 'MCP 客户端'
    try {
      const res = await api.createToken('mcp', clientName)
      if (!mountedRef.current) return
      setFreshToken({ id: res.session.id, name: res.session.client_name || clientName, raw: res.token })
      setTokenLabel('')
      onNotifyInfo('已生成新的 MCP 专属令牌（明文仅展示一次）')
      await loadTokens()
    } catch (err) {
      if (mountedRef.current) {
        onNotifyError((err as Error).message || '生成 MCP 令牌失败')
      }
    } finally {
      if (mountedRef.current) {
        setCreatingToken(false)
      }
    }
  }

  const handleRevokeToken = async (tok: McpTokenItem) => {
    if (revokingId !== null) return
    setRevokingId(tok.id)
    try {
      await api.deleteToken(tok.id)
      if (!mountedRef.current) return
      setTokens((prev) => prev.filter((item) => item.id !== tok.id))
      if (freshToken?.id === tok.id) {
        setFreshToken(null)
      }
      onNotifyInfo(`已吊销 MCP 令牌「${tok.client_name || `#${tok.id}`}」`)
    } catch (err) {
      if (mountedRef.current) {
        onNotifyError((err as Error).message || '吊销令牌失败')
      }
    } finally {
      if (mountedRef.current) {
        setRevokingId(null)
      }
    }
  }

  const configSnippet = useMemo(() => {
    return JSON.stringify(
      {
        mcpServers: {
          feedweir: {
            type: 'http',
            url: mcpEndpoint,
            headers: {
              Authorization: `Bearer ${freshToken ? freshToken.raw : '<在此粘贴你的 MCP 令牌>'}`,
            },
          },
        },
      },
      null,
      2,
    )
  }, [mcpEndpoint, freshToken])

  return (
    <div className="space-y-6">
      {/* Endpoint & Permissions Card */}
      <section className="space-y-4 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
        <div className="flex items-start justify-between gap-3">
          <div>
            <h2 className="flex items-center gap-2 text-base font-semibold">
              <Plug className="h-4 w-4 text-teal-600 dark:text-teal-400" />
              内置 MCP 服务（Streamable HTTP）
            </h2>
            <p className="mt-1 text-xs leading-relaxed text-stone-500 dark:text-zinc-400">
              无需额外部署进程，可直接接入 Claude Desktop、Cursor、Antigravity 等支持 Streamable HTTP 的 AI 客户端。所有请求严格按当前账号隔离，修改密码或吊销令牌后立即失效。
            </p>
          </div>
        </div>

        {/* Endpoint URL */}
        <div className="space-y-1.5">
          <label className="block text-xs font-medium text-stone-600 dark:text-zinc-300">MCP 服务地址</label>
          <div className="flex items-center gap-2">
            <code className="min-w-0 flex-1 truncate rounded-lg border border-stone-200 bg-stone-50 px-3 py-2 font-mono text-xs text-stone-800 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200">
              {mcpEndpoint}
            </code>
            <button
              type="button"
              onClick={() => void copyText('url', mcpEndpoint, ' MCP 地址')}
              className="inline-flex shrink-0 items-center gap-1.5 rounded-lg border border-stone-200 px-3 py-2 text-xs font-medium text-stone-700 hover:bg-stone-100 dark:border-zinc-700 dark:text-zinc-200 dark:hover:bg-zinc-800"
            >
              {copiedKey === 'url' ? <Check className="h-3.5 w-3.5 text-teal-600 dark:text-teal-400" /> : <Copy className="h-3.5 w-3.5" />}
              复制地址
            </button>
          </div>
        </div>

        {/* Write Permission Toggle */}
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-stone-200 bg-stone-50 p-3.5 dark:border-zinc-800 dark:bg-zinc-800/70">
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-2 font-medium text-stone-800 dark:text-zinc-100">
              <span>允许 MCP 受控写入操作</span>
              <span
                className={`rounded-full px-2 py-0.5 text-[10px] font-medium ${
                  mcpWriteEnabled
                    ? 'bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                    : 'bg-stone-200/80 text-stone-600 dark:bg-zinc-700 dark:text-zinc-300'
                }`}
              >
                {mcpWriteEnabled ? '读写模式' : '仅只读（默认）'}
              </span>
            </div>
            <p className="mt-0.5 text-xs text-stone-500 dark:text-zinc-400">
              默认仅开放 {readTools.length} 个只读查询工具；开启后额外允许 AI 执行「加入/移出稍后阅读」「建立文章关联」「添加标签」，始终不开放任何删除操作。
            </p>
          </div>
          <label className="inline-flex cursor-pointer items-center gap-2">
            {savingWriteFlag && <Loader2 className="h-3.5 w-3.5 animate-spin text-teal-600" />}
            <input
              type="checkbox"
              aria-label="允许 MCP 受控写入操作"
              disabled={savingWriteFlag}
              checked={mcpWriteEnabled}
              onChange={(e) => void onToggleWriteEnabled(e.target.checked)}
              className="h-4 w-4 accent-teal-600"
            />
          </label>
        </div>
      </section>

      {/* Dedicated MCP Token Management */}
      <section className="space-y-4 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
        <div>
          <h3 className="flex items-center gap-2 text-base font-semibold">
            <KeyRound className="h-4 w-4 text-teal-600 dark:text-teal-400" />
            MCP 专属令牌
          </h3>
          <p className="mt-1 text-xs text-stone-500 dark:text-zinc-400">
            建议为每个 AI 客户端分别签发独立令牌（90 天有效期），可随时按单条吊销而不影响其他设备登录。
          </p>
        </div>

        <form onSubmit={(e) => void handleCreateToken(e)} className="flex flex-wrap items-center gap-2">
          <input
            type="text"
            value={tokenLabel}
            onChange={(e) => setTokenLabel(e.target.value)}
            maxLength={64}
            placeholder="令牌备注（例如：Cursor / Claude Desktop）"
            className="min-w-[200px] flex-1 rounded-lg border border-stone-300 bg-white px-3 py-2 text-xs focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-800"
          />
          <button
            type="submit"
            disabled={creatingToken}
            className="inline-flex items-center gap-1.5 rounded-lg bg-teal-600 px-3.5 py-2 text-xs font-medium text-white hover:bg-teal-700 disabled:opacity-50"
          >
            {creatingToken ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Plus className="h-3.5 w-3.5" />}
            生成 MCP 令牌
          </button>
        </form>

        {freshToken && (
          <div className="space-y-2 rounded-xl border border-amber-200 bg-amber-50 p-3.5 dark:border-amber-900/60 dark:bg-amber-950/30">
            <div className="flex items-center justify-between gap-2 text-xs font-semibold text-amber-800 dark:text-amber-300">
              <span className="inline-flex items-center gap-1.5">
                <ShieldAlert className="h-4 w-4 shrink-0" />
                新令牌「{freshToken.name}」已生成（明文仅展示一次，请妥善保存）
              </span>
              <button
                type="button"
                onClick={() => setFreshToken(null)}
                className="text-[11px] underline opacity-80 hover:opacity-100"
              >
                隐藏
              </button>
            </div>
            <div className="flex items-center gap-2">
              <code className="min-w-0 flex-1 overflow-x-auto rounded-lg border border-amber-200 bg-white px-2.5 py-1.5 font-mono text-xs text-stone-800 dark:border-amber-900/50 dark:bg-zinc-900 dark:text-zinc-100">
                {freshToken.raw}
              </code>
              <button
                type="button"
                onClick={() => void copyText('token', freshToken.raw, ' MCP 令牌')}
                className="inline-flex shrink-0 items-center gap-1 rounded-lg bg-teal-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-teal-700"
              >
                {copiedKey === 'token' ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                复制令牌
              </button>
            </div>
          </div>
        )}

        <div className="space-y-2">
          <div className="text-xs font-medium text-stone-500 dark:text-zinc-400">
            已签发的 MCP 令牌 ({tokens.length})
          </div>
          {loadingTokens ? (
            <div className="flex items-center gap-2 py-3 text-xs text-stone-400 dark:text-zinc-400">
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              加载令牌列表…
            </div>
          ) : tokens.length === 0 ? (
            <div className="rounded-xl border border-dashed border-stone-200 py-5 text-center text-xs text-stone-400 dark:border-zinc-800 dark:text-zinc-400">
              尚未生成 MCP 专属令牌，点击上方按钮即可创建。
            </div>
          ) : (
            <div className="divide-y divide-stone-100 rounded-xl border border-stone-200 dark:divide-zinc-800 dark:border-zinc-800">
              {tokens.map((tok) => (
                <div key={tok.id} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2.5 text-xs">
                  <div className="min-w-0 flex-1">
                    <div className="font-medium text-stone-800 dark:text-zinc-200">
                      {tok.client_name || `MCP 令牌 #${tok.id}`}
                    </div>
                    <div className="mt-0.5 text-[11px] text-stone-400 dark:text-zinc-400">
                      创建于 {formatRelativeTime(tok.created_at)}
                      {tok.last_used_at ? ` · 最近使用 ${formatRelativeTime(tok.last_used_at)}` : ''}
                      {tok.expires_at ? ` · 有效期至 ${tok.expires_at.slice(0, 10)}` : ''}
                    </div>
                  </div>
                  <button
                    type="button"
                    disabled={revokingId !== null}
                    onClick={() => void handleRevokeToken(tok)}
                    className="inline-flex items-center gap-1 rounded-lg border border-red-200 px-2.5 py-1 text-[11px] font-medium text-red-600 hover:bg-red-50 disabled:opacity-50 dark:border-red-900/50 dark:text-red-400 dark:hover:bg-red-950/30"
                  >
                    {revokingId === tok.id ? <Loader2 className="h-3 w-3 animate-spin" /> : <Trash2 className="h-3 w-3" />}
                    吊销
                  </button>
                </div>
              ))}
            </div>
          )}
        </div>
      </section>

      {/* Client JSON Config Snippet */}
      <section className="space-y-3 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
        <div className="flex items-center justify-between gap-2">
          <div>
            <h3 className="text-base font-semibold">客户端配置示例（JSON）</h3>
            <p className="mt-0.5 text-xs text-stone-500 dark:text-zinc-400">
              适用于支持 Streamable HTTP 的 MCP 客户端；刚生成令牌时已自动填入下方配置，可直接一键复制。
            </p>
          </div>
          <button
            type="button"
            onClick={() => void copyText('config', configSnippet, ' MCP 配置 JSON')}
            className="inline-flex shrink-0 items-center gap-1.5 rounded-lg border border-stone-200 px-3 py-1.5 text-xs font-medium text-stone-700 hover:bg-stone-100 dark:border-zinc-700 dark:text-zinc-200 dark:hover:bg-zinc-800"
          >
            {copiedKey === 'config' ? <Check className="h-3.5 w-3.5 text-teal-600 dark:text-teal-400" /> : <Copy className="h-3.5 w-3.5" />}
            复制配置
          </button>
        </div>
        <pre className="overflow-x-auto rounded-xl border border-stone-200 bg-stone-50 p-3.5 font-mono text-xs leading-relaxed text-stone-800 dark:border-zinc-800 dark:bg-zinc-800/70 dark:text-zinc-200">
          {configSnippet}
        </pre>
      </section>

      {/* Exposed Tools Reference */}
      <section className="space-y-3 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
        <h3 className="text-base font-semibold">
          可用 MCP 工具（{mcpWriteEnabled ? readTools.length + WRITE_TOOLS.length : readTools.length} / {readTools.length + WRITE_TOOLS.length} 已启用）
        </h3>
        <div className="grid gap-2 sm:grid-cols-2">
          {readTools.map((t) => (
            <div key={t.name} className="rounded-xl border border-stone-200 bg-stone-50 p-3 dark:border-zinc-800 dark:bg-zinc-800/70">
              <div className="flex items-center justify-between gap-2">
                <code className="font-mono text-xs font-semibold text-teal-700 dark:text-teal-300">{t.name}</code>
                <span className="rounded bg-stone-200/80 px-1.5 py-0.5 text-[10px] text-stone-600 dark:bg-zinc-700 dark:text-zinc-300">
                  只读
                </span>
              </div>
              <p className="mt-1 text-[11px] leading-relaxed text-stone-600 dark:text-zinc-300">{t.desc}</p>
            </div>
          ))}
          {WRITE_TOOLS.map((t) => (
            <div
              key={t.name}
              className={`rounded-xl border p-3 ${
                mcpWriteEnabled
                  ? 'border-teal-200 bg-teal-50/50 dark:border-teal-900/60 dark:bg-teal-950/30'
                  : 'border-dashed border-stone-200 bg-stone-50 opacity-65 dark:border-zinc-800 dark:bg-zinc-800/50'
              }`}
            >
              <div className="flex items-center justify-between gap-2">
                <code className="font-mono text-xs font-semibold text-stone-800 dark:text-zinc-200">{t.name}</code>
                <span
                  className={`rounded px-1.5 py-0.5 text-[10px] font-medium ${
                    mcpWriteEnabled
                      ? 'bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                      : 'bg-stone-200/80 text-stone-500 dark:bg-zinc-700 dark:text-zinc-400'
                  }`}
                >
                  {mcpWriteEnabled ? '写入 · 已启用' : '写入 · 未开启'}
                </span>
              </div>
              <p className="mt-1 text-[11px] leading-relaxed text-stone-600 dark:text-zinc-300">{t.desc}</p>
            </div>
          ))}
        </div>
      </section>
    </div>
  )
}
