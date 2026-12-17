import { Check, CheckCircle2, Download, Loader2, RefreshCw, Save, X } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from '../api/client'
import type { ClashMode, ClashStatus } from '../types'

interface ClashProxyCardProps {
  isAdmin: boolean
  showInfo: (msg: string) => void
  showError: (msg: string) => void
  clearNotice: () => void
  onDirtyChange: (dirty: boolean) => void
  discardSignal: number
}

interface SavedClashSnapshot {
  enabled: boolean
  subscription_url: string
  interval_text: string
  mode: ClashMode
  route_all: boolean
  direct_rules: string
  proxy_rules: string
}

export function ClashProxyCard({
  isAdmin,
  showInfo,
  showError,
  clearNotice,
  onDirtyChange,
  discardSignal,
}: ClashProxyCardProps) {
  const [clashStatus, setClashStatus] = useState<ClashStatus | null>(null)
  const [clashLoading, setClashLoading] = useState(false)
  const [clashSaving, setClashSaving] = useState(false)
  const [clashRefreshing, setClashRefreshing] = useState(false)
  const [clashTesting, setClashTesting] = useState(false)
  const [clashInstalling, setClashInstalling] = useState(false)
  const [clashSelectingNode, setClashSelectingNode] = useState('')
  const [clashEnabled, setClashEnabled] = useState(false)
  const [clashSubURL, setClashSubURL] = useState('')
  const [clashIntervalText, setClashIntervalText] = useState('12')
  const [clashMode, setClashMode] = useState<ClashMode>('rule')
  const [clashRouteAll, setClashRouteAll] = useState(true)
  const [clashDirectRules, setClashDirectRules] = useState('')
  const [clashProxyRules, setClashProxyRules] = useState('')
  const [clashRulesExpanded, setClashRulesExpanded] = useState(false)
  const [clashError, setClashError] = useState('')

  const savedRef = useRef<SavedClashSnapshot | null>(null)
  const isDirtyRef = useRef(false)

  const computeIsDirty = useCallback((): boolean => {
    const saved = savedRef.current
    if (!saved) return false
    return (
      clashEnabled !== saved.enabled ||
      clashSubURL.trim() !== saved.subscription_url ||
      clashIntervalText.trim() !== saved.interval_text ||
      clashMode !== saved.mode ||
      clashRouteAll !== saved.route_all ||
      clashDirectRules !== saved.direct_rules ||
      clashProxyRules !== saved.proxy_rules
    )
  }, [clashEnabled, clashSubURL, clashIntervalText, clashMode, clashRouteAll, clashDirectRules, clashProxyRules])

  const isDirty = computeIsDirty()
  isDirtyRef.current = isDirty

  useEffect(() => {
    onDirtyChange(isDirty)
  }, [isDirty, onDirtyChange])

  useEffect(() => {
    return () => {
      onDirtyChange(false)
    }
  }, [onDirtyChange])

  useEffect(() => {
    if (discardSignal <= 0) return
    const saved = savedRef.current
    if (!saved) return
    setClashEnabled(saved.enabled)
    setClashSubURL(saved.subscription_url)
    setClashIntervalText(saved.interval_text)
    setClashMode(saved.mode)
    setClashRouteAll(saved.route_all)
    setClashDirectRules(saved.direct_rules)
    setClashProxyRules(saved.proxy_rules)
  }, [discardSignal])

  const applyStatusSnapshot = useCallback(
    (st: ClashStatus, sync: 'ifClean' | 'forceAll' | 'runtimeOnly' = 'ifClean', preserveError = false) => {
      setClashStatus(st)
      if (!preserveError || st.last_error) {
        setClashError(st.last_error || '')
      }
      const nextSaved: SavedClashSnapshot = {
        enabled: st.enabled,
        subscription_url: st.subscription_url || '',
        interval_text: String(st.update_interval_hours || 12),
        mode: (st.mode || 'rule') as ClashMode,
        route_all: st.route_all ?? true,
        direct_rules: st.direct_rules || '',
        proxy_rules: st.proxy_rules || '',
      }
      savedRef.current = nextSaved
      if (sync === 'forceAll' || (sync === 'ifClean' && !isDirtyRef.current)) {
        setClashEnabled(nextSaved.enabled)
        setClashSubURL(nextSaved.subscription_url)
        setClashIntervalText(nextSaved.interval_text)
        setClashMode(nextSaved.mode)
        setClashRouteAll(nextSaved.route_all)
        setClashDirectRules(nextSaved.direct_rules)
        setClashProxyRules(nextSaved.proxy_rules)
        if (nextSaved.direct_rules || nextSaved.proxy_rules) {
          setClashRulesExpanded(true)
        }
      }
    },
    [],
  )

  const loadClashStatus = useCallback(
    async (sync: 'ifClean' | 'forceAll' | 'runtimeOnly' = 'ifClean', preserveError = false, silent = false) => {
      if (!isAdmin) return
      if (!silent) {
        setClashLoading(true)
      }
      try {
        const st = await api.getAdminClashStatus()
        applyStatusSnapshot(st, sync, preserveError)
      } catch (err) {
        if (!preserveError) {
          setClashError((err as Error).message || '加载内置 Clash 状态失败')
        }
      } finally {
        if (!silent) {
          setClashLoading(false)
        }
      }
    },
    [applyStatusSnapshot, isAdmin],
  )

  useEffect(() => {
    if (isAdmin) {
      void loadClashStatus('ifClean')
    }
  }, [isAdmin, loadClashStatus])

  const handleSaveClashConfig = async (overrideEnabled?: boolean) => {
    if (clashSaving) return
    const nextEnabled = overrideEnabled ?? clashEnabled
    const parsedInterval = Number.parseInt(clashIntervalText.trim() || '12', 10)
    if (!Number.isFinite(parsedInterval) || parsedInterval < 1 || parsedInterval > 168) {
      const msg = '自动更新周期须为 1~168 小时之间的整数'
      setClashError(msg)
      showError(msg)
      return
    }
    setClashSaving(true)
    clearNotice()
    try {
      const st = await api.updateAdminClashConfig({
        enabled: nextEnabled,
        subscription_url: clashSubURL.trim(),
        update_interval_hours: parsedInterval,
        mode: clashMode,
        route_all: clashRouteAll,
        direct_rules: clashDirectRules,
        proxy_rules: clashProxyRules,
      })
      applyStatusSnapshot(st, 'forceAll')
      const modeLabel = st.mode === 'global' ? '全局代理' : st.mode === 'direct' ? '全局直连' : '规则模式'
      showInfo(
        st.enabled
          ? st.running
            ? `内置 Clash 已应用（${modeLabel} · ${st.active_node || st.selected_node || '默认节点'}）`
            : '内置 Clash 配置已保存'
          : '内置 Clash 已停用并保存',
      )
    } catch (err) {
      const msg = (err as Error).message || '保存内置 Clash 配置失败'
      setClashError(msg)
      showError(msg)
      void loadClashStatus('runtimeOnly', true, true)
    } finally {
      setClashSaving(false)
    }
  }

  const handleToggleClashEnabled = async (nextEnabled: boolean) => {
    if (clashSaving) return
    setClashEnabled(nextEnabled)
    if (!nextEnabled) {
      // Stop immediately via minimal patch so invalid unsaved draft URLs/rules never block disabling Clash.
      setClashSaving(true)
      clearNotice()
      try {
        const st = await api.updateAdminClashConfig({ enabled: false })
        setClashEnabled(st.enabled)
        applyStatusSnapshot(st, 'runtimeOnly')
        showInfo('内置 Clash 已停用并保存')
      } catch (err) {
        setClashEnabled(savedRef.current?.enabled ?? true)
        const msg = (err as Error).message || '停用内置 Clash 失败'
        setClashError(msg)
        showError(msg)
        void loadClashStatus('runtimeOnly', true, true)
      } finally {
        setClashSaving(false)
      }
      return
    }
    if (clashSubURL.trim() !== '') {
      void handleSaveClashConfig(true)
    }
  }

  const handleChangeClashMode = async (nextMode: ClashMode) => {
    if (clashSaving || nextMode === clashMode) return
    const prevMode = clashMode
    setClashMode(nextMode)
    if (!clashStatus?.running) {
      return
    }
    setClashSaving(true)
    clearNotice()
    try {
      const st = await api.updateAdminClashConfig({ mode: nextMode })
      setClashMode(st.mode)
      applyStatusSnapshot(st, 'runtimeOnly')
      const modeLabel = st.mode === 'global' ? '全局代理' : st.mode === 'direct' ? '全局直连' : '规则模式'
      showInfo(`已热切换出站模式为：${modeLabel}`)
    } catch (err) {
      setClashMode(savedRef.current?.mode ?? prevMode)
      const msg = (err as Error).message || '切换出站模式失败'
      setClashError(msg)
      showError(msg)
      void loadClashStatus('runtimeOnly', true, true)
    } finally {
      setClashSaving(false)
    }
  }

  const handleToggleClashRouteAll = async (nextRouteAll: boolean) => {
    if (clashSaving) return
    const prevRouteAll = clashRouteAll
    setClashRouteAll(nextRouteAll)
    if (!clashStatus?.running) {
      return
    }
    setClashSaving(true)
    clearNotice()
    try {
      const st = await api.updateAdminClashConfig({ route_all: nextRouteAll })
      setClashRouteAll(st.route_all)
      applyStatusSnapshot(st, 'runtimeOnly')
      showInfo(st.route_all ? '已开启全站默认交由 Clash 分流' : '已关闭全站默认分流（仅勾选代理的源走 Clash）')
    } catch (err) {
      setClashRouteAll(savedRef.current?.route_all ?? prevRouteAll)
      const msg = (err as Error).message || '更新全站分流开关失败'
      setClashError(msg)
      showError(msg)
      void loadClashStatus('runtimeOnly', true, true)
    } finally {
      setClashSaving(false)
    }
  }

  const handleRefreshClash = async () => {
    if (clashRefreshing) return
    setClashRefreshing(true)
    clearNotice()
    try {
      const st = await api.refreshAdminClash()
      applyStatusSnapshot(st, 'ifClean')
      showInfo(`订阅已更新，共识别 ${st.nodes.length} 个可用节点`)
    } catch (err) {
      const msg = (err as Error).message || '刷新 Clash 订阅失败'
      setClashError(msg)
      showError(msg)
      void loadClashStatus('runtimeOnly', true, true)
    } finally {
      setClashRefreshing(false)
    }
  }

  const handleSelectClashNode = async (nodeName: string) => {
    if (!nodeName || clashSelectingNode) return
    setClashSelectingNode(nodeName)
    clearNotice()
    try {
      const st = await api.selectAdminClashNode(nodeName)
      applyStatusSnapshot(st, 'ifClean')
      showInfo(`已切换 Clash 节点为：${nodeName}`)
    } catch (err) {
      const msg = (err as Error).message || '切换 Clash 节点失败'
      setClashError(msg)
      showError(msg)
    } finally {
      setClashSelectingNode('')
    }
  }

  const handleTestClashDelays = async () => {
    if (clashTesting) return
    setClashTesting(true)
    clearNotice()
    try {
      const st = await api.testAdminClashDelays()
      applyStatusSnapshot(st, 'runtimeOnly')
      showInfo('已完成 Clash 节点延迟测速')
    } catch (err) {
      const msg = (err as Error).message || '节点测速失败'
      setClashError(msg)
      showError(msg)
    } finally {
      setClashTesting(false)
    }
  }

  const handleInstallClashBinary = async () => {
    if (clashInstalling) return
    setClashInstalling(true)
    clearNotice()
    try {
      const st = await api.installAdminClashBinary()
      applyStatusSnapshot(st, 'ifClean')
      showInfo(`已安装 Mihomo 内核：${st.version || st.binary_path || '就绪'}`)
    } catch (err) {
      const msg = (err as Error).message || '自动下载 Mihomo 内核失败'
      setClashError(msg)
      showError(msg)
    } finally {
      setClashInstalling(false)
    }
  }

  return (
    <div className="space-y-4 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-base font-semibold">内置 Clash 订阅代理（Mihomo 内核）</h2>
          <p className="mt-1 text-xs text-stone-500 dark:text-zinc-400">
            只需粘贴 Clash 订阅链接即可由讯堰托管内核与节点切换，无需手写 config.yaml 或额外部署容器。
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <span
            className={`inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-xs font-medium ${
              clashStatus?.running
                ? 'bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                : clashStatus?.binary_found
                  ? 'bg-stone-100 text-stone-600 dark:bg-zinc-800 dark:text-zinc-300'
                  : 'bg-amber-50 text-amber-700 dark:bg-amber-950/50 dark:text-amber-300'
            }`}
          >
            <span
              className={`h-1.5 w-1.5 rounded-full ${
                clashStatus?.running
                  ? 'bg-teal-500'
                  : clashStatus?.binary_found
                    ? 'bg-stone-400'
                    : 'bg-amber-500'
              }`}
            />
            {clashLoading
              ? '检查状态中…'
              : clashStatus?.running
                ? `运行中${clashStatus.active_node ? ` · ${clashStatus.active_node}` : ''}`
                : clashStatus?.binary_found
                  ? '内核就绪（未启动）'
                  : '未检测到 Mihomo 内核'}
          </span>
          <button
            type="button"
            disabled={clashLoading}
            onClick={() => void loadClashStatus('ifClean')}
            className="inline-flex items-center gap-1 rounded-lg border border-stone-200 px-2.5 py-1 text-xs text-stone-600 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
          >
            <RefreshCw className={`h-3.5 w-3.5 ${clashLoading ? 'animate-spin' : ''}`} />
            刷新状态
          </button>
        </div>
      </div>

      {clashStatus && !clashStatus.binary_found && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-200 bg-amber-50/80 px-3.5 py-2.5 text-xs text-amber-900 dark:border-amber-900/50 dark:bg-amber-950/30 dark:text-amber-200">
          <div>
            <div className="font-medium">尚未检测到 Mihomo 内核二进制</div>
            <div className="mt-0.5 text-[11px] opacity-85">
              Docker 镜像默认内置该内核；本地开发或纯二进制部署可点击右侧按钮自动下载对应架构的 Mihomo 内核。
            </div>
          </div>
          <button
            type="button"
            disabled={clashInstalling}
            onClick={() => void handleInstallClashBinary()}
            className="inline-flex items-center gap-1.5 rounded-lg bg-amber-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-amber-700 disabled:opacity-50"
          >
            {clashInstalling ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Download className="h-3.5 w-3.5" />}
            {clashInstalling ? '下载安装中…' : '自动下载 Mihomo 内核'}
          </button>
        </div>
      )}

      {clashStatus?.binary_found && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 rounded-lg bg-stone-50 px-3 py-2 text-[11px] text-stone-500 dark:bg-zinc-800/60 dark:text-zinc-400">
          <span>
            内核：<span className="font-mono text-stone-700 dark:text-zinc-200">{clashStatus.version || '已就绪'}</span>
          </span>
          <span
            className={
              clashStatus.cn_rules_ready ? 'text-teal-600 dark:text-teal-400' : 'text-amber-600 dark:text-amber-400'
            }
          >
            {clashStatus.cn_rules_ready ? 'CN 直连规则已就绪' : 'CN 规则集未缓存（启用后自动拉取）'}
          </span>
          {clashStatus.proxy_url && (
            <span>
              本地代理通道：<span className="font-mono text-stone-700 dark:text-zinc-200">{clashStatus.proxy_url}</span>
            </span>
          )}
          {clashStatus.last_updated_at && (
            <span>上次更新：{new Date(clashStatus.last_updated_at).toLocaleString('zh-CN')}</span>
          )}
        </div>
      )}

      <div className="space-y-2">
        <label className="flex items-center gap-2.5 text-sm font-medium text-stone-800 dark:text-zinc-100">
          <input
            type="checkbox"
            checked={clashEnabled}
            disabled={clashSaving}
            onChange={(e) => void handleToggleClashEnabled(e.target.checked)}
            className="h-4 w-4 rounded border-stone-300 text-teal-600 focus:ring-teal-500"
          />
          启用内置 Clash 代理（绕过中国大陆规则分流 / 节点测速 / 自动故障转移）
        </label>
        <label className="flex items-center gap-2.5 pl-6 text-xs text-stone-600 dark:text-zinc-300">
          <input
            type="checkbox"
            checked={clashRouteAll}
            disabled={clashSaving}
            onChange={(e) => void handleToggleClashRouteAll(e.target.checked)}
            className="h-3.5 w-3.5 rounded border-stone-300 text-teal-600 focus:ring-teal-500"
          />
          全站抓取与离线图片默认交由内置 Clash 规则分流（免逐个订阅源勾选「优先走代理」，海外源不再先等直连超时）
        </label>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-stone-200/80 bg-stone-50/70 px-3 py-2 dark:border-zinc-800 dark:bg-zinc-800/40">
        <span className="text-xs font-medium text-stone-600 dark:text-zinc-300">出站工作模式</span>
        <div className="inline-flex rounded-lg border border-stone-200 bg-white p-0.5 dark:border-zinc-700 dark:bg-zinc-900">
          {(
            [
              { id: 'rule', label: '规则模式（国内直连）' },
              { id: 'global', label: '全局代理' },
              { id: 'direct', label: '全局直连' },
            ] as const
          ).map((opt) => {
            const active = clashMode === opt.id
            return (
              <button
                key={opt.id}
                type="button"
                disabled={clashSaving}
                onClick={() => void handleChangeClashMode(opt.id)}
                className={`rounded-md px-2.5 py-1 text-xs font-medium transition ${
                  active
                    ? 'bg-teal-600 text-white shadow-sm'
                    : 'text-stone-600 hover:text-stone-900 dark:text-zinc-300 dark:hover:text-white'
                }`}
              >
                {opt.label}
              </button>
            )
          })}
        </div>
      </div>

      <div className="grid gap-3 sm:grid-cols-[1fr_140px]">
        <div>
          <label className="mb-1 block text-xs text-stone-500">Clash 订阅链接（http:// 或 https://）</label>
          <input
            type="url"
            value={clashSubURL}
            onChange={(e) => setClashSubURL(e.target.value)}
            placeholder="https://example.com/api/v1/client/subscribe?token=..."
            className="w-full rounded-lg border border-stone-300 px-3 py-2 font-mono text-xs dark:border-zinc-700 dark:bg-zinc-800"
          />
        </div>
        <div>
          <label className="mb-1 block text-xs text-stone-500">自动更新周期（小时）</label>
          <input
            type="number"
            min={1}
            max={168}
            value={clashIntervalText}
            onChange={(e) => setClashIntervalText(e.target.value)}
            className="w-full rounded-lg border border-stone-300 px-3 py-2 text-xs dark:border-zinc-700 dark:bg-zinc-800"
          />
        </div>
      </div>

      <div>
        <button
          type="button"
          onClick={() => setClashRulesExpanded((v) => !v)}
          className="text-xs font-medium text-teal-700 hover:underline dark:text-teal-400"
        >
          {clashRulesExpanded ? '▾ 收起自定义分流规则' : '▸ 自定义分流规则（可选 · 优先于 CN 默认规则）'}
        </button>
        {clashRulesExpanded && (
          <div className="mt-2 grid gap-3 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-xs text-stone-500">强制直连域名 / 网段（每行一条）</label>
              <textarea
                rows={3}
                value={clashDirectRules}
                onChange={(e) => setClashDirectRules(e.target.value)}
                placeholder={'example.cn\n192.168.50.0/24'}
                className="w-full rounded-lg border border-stone-300 p-2 font-mono text-xs dark:border-zinc-700 dark:bg-zinc-800"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs text-stone-500">强制走代理域名 / 网段（每行一条）</label>
              <textarea
                rows={3}
                value={clashProxyRules}
                onChange={(e) => setClashProxyRules(e.target.value)}
                placeholder={'rsshub.app\nsubstack.com'}
                className="w-full rounded-lg border border-stone-300 p-2 font-mono text-xs dark:border-zinc-700 dark:bg-zinc-800"
              />
            </div>
          </div>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <button
          type="button"
          disabled={clashSaving}
          onClick={() => void handleSaveClashConfig()}
          className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-3.5 py-2 text-xs font-medium text-white hover:bg-teal-700 disabled:opacity-50"
        >
          {clashSaving ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Save className="h-3.5 w-3.5" />}
          {clashSaving ? '应用中…' : '保存并应用'}
        </button>
        <button
          type="button"
          disabled={clashRefreshing || !clashStatus?.running}
          onClick={() => void handleRefreshClash()}
          className="inline-flex items-center gap-1.5 rounded-xl border border-stone-300 px-3 py-2 text-xs font-medium text-stone-700 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-200 dark:hover:bg-zinc-800"
        >
          <RefreshCw className={`h-3.5 w-3.5 ${clashRefreshing ? 'animate-spin' : ''}`} />
          立即更新订阅
        </button>
        <button
          type="button"
          disabled={clashTesting || !clashStatus?.running}
          onClick={() => void handleTestClashDelays()}
          className="inline-flex items-center gap-1.5 rounded-xl border border-stone-300 px-3 py-2 text-xs font-medium text-stone-700 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-200 dark:hover:bg-zinc-800"
        >
          {clashTesting ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <CheckCircle2 className="h-3.5 w-3.5" />}
          {clashTesting ? '测速中…' : '节点测速'}
        </button>
      </div>

      {clashStatus?.running && (
        <div className="space-y-2 border-t border-stone-100 pt-3 dark:border-zinc-800">
          <div className="flex items-center justify-between text-xs text-stone-500 dark:text-zinc-400">
            <span>可用代理节点（{clashStatus.nodes.length} 个）</span>
            {clashStatus.active_node && (
              <span>
                当前出口：<span className="font-medium text-teal-600 dark:text-teal-400">{clashStatus.active_node}</span>
              </span>
            )}
          </div>
          {clashStatus.nodes.length === 0 ? (
            <div className="rounded-lg bg-stone-50 px-3 py-2 text-xs text-stone-500 dark:bg-zinc-800/50 dark:text-zinc-400">
              订阅已加载，暂无可选节点；可尝试点击「立即更新订阅」。
            </div>
          ) : (
            <div className="grid max-h-60 gap-2 overflow-y-auto pr-1 sm:grid-cols-2 lg:grid-cols-3">
              {clashStatus.nodes.map((node) => {
                const isActive = (clashStatus.active_node || clashStatus.selected_node) === node.name
                const selectingThis = clashSelectingNode === node.name
                return (
                  <button
                    key={node.name}
                    type="button"
                    disabled={Boolean(clashSelectingNode)}
                    onClick={() => void handleSelectClashNode(node.name)}
                    className={`flex items-center justify-between gap-2 rounded-xl border px-3 py-2 text-left text-xs transition ${
                      isActive
                        ? 'border-teal-500 bg-teal-50/80 text-teal-900 dark:border-teal-600 dark:bg-teal-950/40 dark:text-teal-100'
                        : 'border-stone-200 bg-white text-stone-700 hover:border-stone-300 hover:bg-stone-50 dark:border-zinc-700 dark:bg-zinc-800/50 dark:text-zinc-200 dark:hover:border-zinc-600 dark:hover:bg-zinc-800'
                    }`}
                  >
                    <div className="min-w-0 flex-1">
                      <div className="truncate font-medium">
                        {node.name === 'AUTO'
                          ? '自动测速 (AUTO)'
                          : node.name === 'FALLBACK'
                            ? '故障转移 (FALLBACK)'
                            : node.name}
                      </div>
                      <div className="mt-0.5 text-[10px] text-stone-400 dark:text-zinc-400">
                        {node.type || 'Proxy'}
                      </div>
                    </div>
                    <div className="shrink-0 font-mono text-[11px]">
                      {selectingThis ? (
                        <Loader2 className="h-3.5 w-3.5 animate-spin text-teal-600" />
                      ) : node.delay > 0 ? (
                        <span
                          className={
                            node.delay < 300
                              ? 'text-teal-600 dark:text-teal-400'
                              : node.delay < 800
                                ? 'text-amber-600 dark:text-amber-400'
                                : 'text-red-500'
                          }
                        >
                          {node.delay}ms
                        </span>
                      ) : isActive ? (
                        <Check className="h-3.5 w-3.5 text-teal-600 dark:text-teal-400" />
                      ) : (
                        <span className="text-stone-400">—</span>
                      )}
                    </div>
                  </button>
                )
              })}
            </div>
          )}
        </div>
      )}

      {clashError && (
        <div className="flex items-start justify-between gap-2 rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700 dark:border-red-900/60 dark:bg-red-950/40 dark:text-red-300">
          <span className="max-h-28 min-w-0 flex-1 overflow-y-auto break-words leading-relaxed">{clashError}</span>
          <button
            type="button"
            onClick={() => setClashError('')}
            aria-label="关闭 Clash 错误提示"
            className="shrink-0 rounded p-0.5 opacity-70 hover:opacity-100"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      )}
    </div>
  )
}
