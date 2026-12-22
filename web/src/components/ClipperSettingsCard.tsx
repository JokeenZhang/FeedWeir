import { Check, Copy, Globe, KeyRound, Loader2, Plus, ShieldAlert, Trash2 } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../api/client'
import { getActiveConnection } from '../platform/bridge'
import { formatRelativeTime } from '../utils/viewConfig'

interface ClipperTokenItem {
  id: number
  client_type: string
  client_name: string
  created_at: string
  last_used_at?: string
  expires_at: string
  is_current: boolean
}

interface Props {
  onNotifyInfo: (msg: string) => void
  onNotifyError: (msg: string) => void
}

export function ClipperSettingsCard({ onNotifyInfo, onNotifyError }: Props) {
  const [tokens, setTokens] = useState<ClipperTokenItem[]>([])
  const [loadingTokens, setLoadingTokens] = useState(true)
  const [creatingToken, setCreatingToken] = useState(false)
  const [revokingId, setRevokingId] = useState<number | null>(null)
  const [tokenLabel, setTokenLabel] = useState('')
  const [freshToken, setFreshToken] = useState<{ id: number; name: string; raw: string } | null>(null)
  const [copiedKey, setCopiedKey] = useState<'url' | 'token' | 'curl' | 'bookmarklet' | null>(null)
  const copyTimerRef = useRef<number | null>(null)
  const loadSeqRef = useRef(0)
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

  const clipEndpoint = useMemo(() => {
    const activeBase = getActiveConnection().baseUrl.trim()
    if (activeBase) {
      return `${activeBase.replace(/\/+$/, '')}/api/clip`
    }
    if (typeof window !== 'undefined' && window.location?.origin) {
      return `${window.location.origin}/api/clip`
    }
    return '/api/clip'
  }, [])

  const loadTokens = useCallback(async () => {
    const seq = ++loadSeqRef.current
    setLoadingTokens(true)
    try {
      const res = await api.listTokens()
      if (!mountedRef.current || seq !== loadSeqRef.current) return
      const clipperOnly = (res.tokens || []).filter((t) => t.client_type === 'clipper')
      setTokens(clipperOnly)
    } catch (err) {
      if (mountedRef.current && seq === loadSeqRef.current) {
        onNotifyError((err as Error).message || '加载剪藏令牌失败')
      }
    } finally {
      if (mountedRef.current && seq === loadSeqRef.current) {
        setLoadingTokens(false)
      }
    }
  }, [onNotifyError])

  useEffect(() => {
    void loadTokens()
  }, [loadTokens])

  const copyText = async (key: 'url' | 'token' | 'curl' | 'bookmarklet', text: string, label: string) => {
    try {
      await navigator.clipboard.writeText(text)
      setCopiedKey(key)
      onNotifyInfo(`已复制${label}`)
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current)
      }
      copyTimerRef.current = window.setTimeout(() => {
        if (mountedRef.current) setCopiedKey(null)
      }, 1800)
    } catch {
      onNotifyError(`复制${label}失败，请手动选中复制`)
    }
  }

  const handleCreateToken = async () => {
    setCreatingToken(true)
    try {
      const name = tokenLabel.trim() || '网页剪藏令牌'
      const res = await api.createToken('clipper', name)
      if (!mountedRef.current) return
      setFreshToken({ id: res.session.id, name: res.session.client_name || name, raw: res.token })
      setTokenLabel('')
      onNotifyInfo('已生成新的网页剪藏令牌，请立即妥善保存')
      await loadTokens()
    } catch (err) {
      if (mountedRef.current) {
        onNotifyError((err as Error).message || '生成剪藏令牌失败')
      }
    } finally {
      if (mountedRef.current) {
        setCreatingToken(false)
      }
    }
  }

  const handleRevokeToken = async (id: number) => {
    setRevokingId(id)
    try {
      await api.deleteToken(id)
      if (!mountedRef.current) return
      if (freshToken?.id === id) setFreshToken(null)
      onNotifyInfo('已吊销该剪藏令牌')
      await loadTokens()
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

  const hasFreshToken = Boolean(freshToken?.raw)
  const sampleToken = freshToken?.raw || '<YOUR_CLIPPER_TOKEN>'
  const escapedEndpoint = clipEndpoint.replace(/'/g, "'\\''")
  const curlSnippet = useMemo(
    () =>
      `curl -X POST '${escapedEndpoint}' \\\n  -H 'Authorization: Bearer ${sampleToken}' \\\n  -H 'Content-Type: application/json' \\\n  -d '{"url":"https://example.com/article","tags":["精读"]}'`,
    [escapedEndpoint, sampleToken],
  )
  const bookmarkletSnippet = useMemo(
    () =>
      `javascript:(async()=>{const t=${JSON.stringify(sampleToken)};try{const r=await fetch(${JSON.stringify(clipEndpoint)},{method:'POST',headers:{'Content-Type':'application/json','Authorization':'Bearer '+t},body:JSON.stringify({url:location.href,title:document.title})});const d=await r.json();alert(r.ok?(d.duplicate?'已在 FeedWeir 中存在，已确保受保护':'已剪藏到 FeedWeir'):(d.error||'剪藏失败'));}catch(e){alert('剪藏请求失败: '+e);}})();`,
    [clipEndpoint, sampleToken],
  )

  return (
    <section className="rounded-2xl border border-stone-200 bg-white p-5 shadow-sm dark:border-zinc-800 dark:bg-zinc-900">
      <div className="flex items-start gap-3">
        <div className="rounded-xl bg-teal-50 p-2 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300">
          <Globe className="h-5 w-5" />
        </div>
        <div className="min-w-0 flex-1">
          <h3 className="text-sm font-semibold text-stone-900 dark:text-zinc-100">网页剪藏（Web Clipper）</h3>
          <p className="mt-1 text-xs leading-relaxed text-stone-500 dark:text-zinc-400">
            通过最小权限剪藏令牌调用 <code className="rounded bg-stone-100 px-1 py-0.5 dark:bg-zinc-800">POST /api/clip</code>，适合浏览器书签脚本（Bookmarklet）、iOS/鸿蒙快捷指令或 CLI 脚本。该令牌<strong>仅</strong>允许提交剪藏，无法访问订阅、文章列表或管理接口。
          </p>
        </div>
      </div>

      {/* Endpoint */}
      <div className="mt-4 flex items-center gap-2 rounded-xl border border-stone-200 bg-stone-50 px-3 py-2 dark:border-zinc-800 dark:bg-zinc-950/60">
        <span className="shrink-0 text-[11px] font-medium text-stone-500 dark:text-zinc-400">接口地址</span>
        <code className="min-w-0 flex-1 truncate text-xs text-stone-800 dark:text-zinc-200">{clipEndpoint}</code>
        <button
          type="button"
          onClick={() => void copyText('url', clipEndpoint, '剪藏接口地址')}
          className="inline-flex shrink-0 items-center gap-1 rounded-lg border border-stone-200 bg-white px-2.5 py-1 text-[11px] text-stone-700 hover:bg-stone-100 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:bg-zinc-800"
        >
          {copiedKey === 'url' ? <Check className="h-3.5 w-3.5 text-teal-600" /> : <Copy className="h-3.5 w-3.5" />}
          复制
        </button>
      </div>

      {/* Mint token */}
      <div className="mt-4 space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <input
            type="text"
            value={tokenLabel}
            onChange={(e) => setTokenLabel(e.target.value)}
            placeholder="令牌备注（例如：Chrome 书签脚本 / 手机快捷指令）"
            className="min-w-[200px] flex-1 rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs text-stone-900 placeholder:text-stone-400 focus:border-teal-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-100"
          />
          <button
            type="button"
            disabled={creatingToken}
            onClick={() => void handleCreateToken()}
            className="inline-flex items-center gap-1.5 rounded-lg bg-teal-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-teal-700 disabled:opacity-50"
          >
            {creatingToken ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Plus className="h-3.5 w-3.5" />}
            生成剪藏令牌
          </button>
        </div>

        {freshToken && (
          <div className="rounded-xl border border-amber-200 bg-amber-50/80 p-3 dark:border-amber-900/60 dark:bg-amber-950/30">
            <div className="flex items-start gap-2 text-xs text-amber-800 dark:text-amber-300">
              <ShieldAlert className="mt-0.5 h-4 w-4 shrink-0" />
              <span>
                新令牌「<strong>{freshToken.name}</strong>」仅在此时完整显示一次，请立即复制保存：
              </span>
            </div>
            <div className="mt-2 flex items-center gap-2">
              <code className="min-w-0 flex-1 overflow-x-auto rounded-lg bg-white px-2.5 py-1.5 text-xs text-stone-900 dark:bg-zinc-950 dark:text-zinc-100">
                {freshToken.raw}
              </code>
              <button
                type="button"
                onClick={() => void copyText('token', freshToken.raw, '剪藏令牌')}
                className="inline-flex shrink-0 items-center gap-1 rounded-lg bg-amber-600 px-2.5 py-1.5 text-xs font-medium text-white hover:bg-amber-700"
              >
                {copiedKey === 'token' ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                复制令牌
              </button>
            </div>
          </div>
        )}

        {/* Active clipper tokens */}
        <div className="space-y-2">
          <div className="flex items-center gap-1.5 text-xs font-medium text-stone-700 dark:text-zinc-300">
            <KeyRound className="h-3.5 w-3.5" />
            已签发的剪藏令牌（{tokens.length}）
          </div>
          {loadingTokens ? (
            <div className="flex items-center gap-1.5 py-2 text-xs text-stone-500">
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              加载中…
            </div>
          ) : tokens.length === 0 ? (
            <p className="text-xs text-stone-500 dark:text-zinc-400">尚未创建剪藏令牌。</p>
          ) : (
            <div className="space-y-1.5">
              {tokens.map((tok) => (
                <div
                  key={tok.id}
                  className="flex items-center justify-between gap-2 rounded-lg border border-stone-200 px-3 py-2 text-xs dark:border-zinc-800"
                >
                  <div className="min-w-0">
                    <div className="truncate font-medium text-stone-800 dark:text-zinc-200">
                      {tok.client_name || '网页剪藏令牌'}
                    </div>
                    <div className="text-[11px] text-stone-500 dark:text-zinc-400">
                      创建于 {formatRelativeTime(tok.created_at)}
                      {tok.last_used_at ? ` · 最近使用 ${formatRelativeTime(tok.last_used_at)}` : ' · 尚未使用'}
                    </div>
                  </div>
                  <button
                    type="button"
                    disabled={revokingId === tok.id}
                    onClick={() => void handleRevokeToken(tok.id)}
                    className="inline-flex shrink-0 items-center gap-1 rounded-lg border border-red-200 px-2 py-1 text-[11px] text-red-600 hover:bg-red-50 disabled:opacity-50 dark:border-red-900/60 dark:text-red-400 dark:hover:bg-red-950/40"
                  >
                    {revokingId === tok.id ? (
                      <Loader2 className="h-3 w-3 animate-spin" />
                    ) : (
                      <Trash2 className="h-3 w-3" />
                    )}
                    吊销
                  </button>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>

      {/* Snippets */}
      <div className="mt-5 grid gap-3 md:grid-cols-2">
        <div className="rounded-xl border border-stone-200 p-3 dark:border-zinc-800">
          <div className="mb-1.5 flex items-center justify-between gap-2">
            <span className="text-xs font-medium text-stone-700 dark:text-zinc-300">cURL 示例</span>
            <button
              type="button"
              onClick={() => void copyText('curl', curlSnippet, 'cURL 示例')}
              className="inline-flex items-center gap-1 text-[11px] text-teal-700 hover:underline dark:text-teal-400"
            >
              {copiedKey === 'curl' ? <Check className="h-3 w-3" /> : <Copy className="h-3 w-3" />}
              复制
            </button>
          </div>
          <pre className="max-h-28 overflow-auto rounded-lg bg-stone-50 p-2 text-[10px] leading-relaxed text-stone-700 dark:bg-zinc-950 dark:text-zinc-300">
            {curlSnippet}
          </pre>
        </div>

        <div className="rounded-xl border border-stone-200 p-3 dark:border-zinc-800">
          <div className="mb-1.5 flex items-center justify-between gap-2">
            <span className="text-xs font-medium text-stone-700 dark:text-zinc-300">浏览器书签脚本（Bookmarklet）</span>
            <button
              type="button"
              disabled={!hasFreshToken}
              onClick={() => void copyText('bookmarklet', bookmarkletSnippet, '书签脚本')}
              className="inline-flex items-center gap-1 text-[11px] text-teal-700 hover:underline disabled:cursor-not-allowed disabled:opacity-50 dark:text-teal-400"
            >
              {copiedKey === 'bookmarklet' ? <Check className="h-3 w-3" /> : <Copy className="h-3 w-3" />}
              复制
            </button>
          </div>
          <p className="text-[11px] leading-relaxed text-stone-500 dark:text-zinc-400">
            {hasFreshToken
              ? '已自动嵌入刚才生成的新令牌；新建浏览器书签并粘贴到「网址」栏即可一键剪藏（严格 CSP 站点请改用快捷指令或扩展）。'
              : '请先在上方生成一个新剪藏令牌，再复制已嵌入令牌的书签脚本（旧令牌不会再次明文展示）。'}
          </p>
        </div>
      </div>
    </section>
  )
}
