import { Bookmark, Check, FileUp, Link2, Palette, Plus, Server, ShieldCheck } from 'lucide-react'
import { useState } from 'react'
import type { SettingsSection } from '../pages/SettingsPage'
import type { SettingsMap } from '../types'

interface OnboardingGuideProps {
  isAdmin: boolean
  settings: SettingsMap
  onOpenAddFeed: (tab: 'feed' | 'opml' | 'clip') => void
  onOpenSettings: (section: SettingsSection) => void
  onQuickSelectTheme: (patch: SettingsMap) => Promise<void>
  onDismiss: () => void
}

interface QuickThemeOption {
  id: string
  label: string
  desc: string
  shellBg: string
  paperBg: string
  inkColor: string
  patch: SettingsMap
}

// Match real preset IDs defined in web/src/themes/presets.ts so shell + paper colors render accurately.
const QUICK_THEMES: ReadonlyArray<QuickThemeOption> = [
  {
    id: 'light-warm',
    label: '浅色暖纸',
    desc: '日间柔和护眼',
    shellBg: '#fafaf9',
    paperBg: '#f4ecd8',
    inkColor: '#3c3024',
    patch: { theme_mode: 'light', light_theme: 'pure-white', reader_paper_theme: 'warm-sand' },
  },
  {
    id: 'dark-warm',
    label: '深壳暖纸',
    desc: '暗色框架 · 暖沙正文',
    shellBg: '#09090b',
    paperBg: '#f4ecd8',
    inkColor: '#3c3024',
    patch: { theme_mode: 'dark', dark_theme: 'zinc-dark', reader_paper_theme: 'warm-sand' },
  },
  {
    id: 'slate-mist',
    label: '青灰雾纸',
    desc: '低对比度清透浅色',
    shellBg: '#ebf1f2',
    paperBg: '#f7fbfb',
    inkColor: '#202d30',
    patch: { theme_mode: 'light', light_theme: 'slate-mist', reader_paper_theme: '' },
  },
  {
    id: 'slate-blue',
    label: '板岩蓝夜',
    desc: '夜间沉浸深蓝',
    shellBg: '#12161e',
    paperBg: '#1b2230',
    inkColor: '#e2e8f0',
    patch: { theme_mode: 'dark', dark_theme: 'slate-blue', reader_paper_theme: '' },
  },
]

function isQuickThemeActive(opt: QuickThemeOption, settings: SettingsMap): boolean {
  const curMode = settings.theme_mode || 'auto'
  if (curMode !== opt.patch.theme_mode) return false
  if (opt.patch.theme_mode === 'light') {
    const curLight = settings.light_theme || 'pure-white'
    if (curLight !== opt.patch.light_theme) return false
  } else {
    const curDark = settings.dark_theme || 'zinc-dark'
    if (curDark !== opt.patch.dark_theme) return false
  }
  return (settings.reader_paper_theme || '') === (opt.patch.reader_paper_theme || '')
}

export function OnboardingGuide({
  isAdmin,
  settings,
  onOpenAddFeed,
  onOpenSettings,
  onQuickSelectTheme,
  onDismiss,
}: OnboardingGuideProps) {
  const [applyingId, setApplyingId] = useState<string | null>(null)

  const handlePickTheme = async (opt: QuickThemeOption) => {
    setApplyingId(opt.id)
    try {
      await onQuickSelectTheme(opt.patch)
    } finally {
      setApplyingId(null)
    }
  }

  return (
    <div className="mx-auto w-full max-w-xl px-4 py-6 text-left text-stone-800 dark:text-zinc-200">
      <div className="mb-5 flex items-start justify-between gap-3">
        <div className="flex items-center gap-3">
          <img src="/icon.svg" alt="" className="h-10 w-10 shrink-0 rounded-xl shadow-xs" />
          <div>
            <h2 className="text-base font-semibold text-stone-900 dark:text-zinc-50">欢迎来到讯堰（FeedWeir）</h2>
            <p className="mt-0.5 text-xs text-stone-500 dark:text-zinc-400">3 步搭建你的低噪个人阅读工作台</p>
          </div>
        </div>
        <button
          type="button"
          onClick={onDismiss}
          className="shrink-0 rounded-lg px-2.5 py-1 text-xs font-medium text-stone-500 transition hover:bg-stone-200/60 hover:text-stone-700 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
        >
          稍后再说
        </button>
      </div>

      <div className="space-y-3">
        {/* Step 1: Import or add feeds */}
        <section className="rounded-xl border border-stone-200 bg-white p-4 shadow-xs dark:border-zinc-800 dark:bg-zinc-900">
          <div className="mb-2.5 flex items-center gap-2">
            <span className="inline-flex h-5 w-5 items-center justify-center rounded-full bg-teal-600 text-[11px] font-semibold text-white">
              1
            </span>
            <h3 className="text-sm font-semibold text-stone-900 dark:text-zinc-100">订阅第一批信息源</h3>
          </div>
          <p className="mb-3 text-xs leading-relaxed text-stone-500 dark:text-zinc-400">
            从其它阅读器导入 OPML，或直接粘贴博客 / RSS 地址，也可以先剪藏一篇想读的网页。
          </p>
          <div className="flex flex-wrap gap-2">
            <button
              type="button"
              onClick={() => onOpenAddFeed('opml')}
              className="inline-flex items-center gap-1.5 rounded-lg bg-teal-600 px-3 py-1.5 text-xs font-medium text-white shadow-xs transition hover:bg-teal-700"
            >
              <FileUp className="h-3.5 w-3.5" />
              导入 OPML
            </button>
            <button
              type="button"
              onClick={() => onOpenAddFeed('feed')}
              className="inline-flex items-center gap-1.5 rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs font-medium text-stone-700 transition hover:bg-stone-50 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 dark:hover:bg-zinc-700"
            >
              <Plus className="h-3.5 w-3.5" />
              添加订阅源
            </button>
            <button
              type="button"
              onClick={() => onOpenAddFeed('clip')}
              className="inline-flex items-center gap-1.5 rounded-lg border border-stone-200 bg-white px-3 py-1.5 text-xs font-medium text-stone-700 transition hover:bg-stone-50 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 dark:hover:bg-zinc-700"
            >
              <Link2 className="h-3.5 w-3.5" />
              剪藏一篇网页
            </button>
          </div>
        </section>

        {/* Step 2: Network & proxy */}
        <section className="rounded-xl border border-stone-200 bg-white p-4 shadow-xs dark:border-zinc-800 dark:bg-zinc-900">
          <div className="mb-2 flex items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <span className="inline-flex h-5 w-5 items-center justify-center rounded-full bg-teal-600 text-[11px] font-semibold text-white">
                2
              </span>
              <h3 className="text-sm font-semibold text-stone-900 dark:text-zinc-100">网络与抓取环境</h3>
            </div>
            <Server className="h-4 w-4 text-stone-400 dark:text-zinc-500" />
          </div>
          {isAdmin ? (
            <div className="flex flex-wrap items-center justify-between gap-2">
              <p className="min-w-0 flex-1 text-xs leading-relaxed text-stone-500 dark:text-zinc-400">
                如需订阅海外源或配置渲染服务，可在「抓取与代理」中检查代理、Clash 与默认抓取周期。
              </p>
              <button
                type="button"
                onClick={() => onOpenSettings('fetcher')}
                className="shrink-0 rounded-lg border border-stone-200 bg-stone-50 px-3 py-1.5 text-xs font-medium text-stone-700 transition hover:bg-stone-100 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 dark:hover:bg-zinc-700"
              >
                配置代理 / 抓取参数
              </button>
            </div>
          ) : (
            <p className="text-xs leading-relaxed text-stone-500 dark:text-zinc-400">
              抓取代理与网络通道由服务器管理员统一维护；你的订阅源、阅读进度与批注与其他账号严格隔离。
            </p>
          )}
        </section>

        {/* Step 3: Pick theme & understand retention */}
        <section className="rounded-xl border border-stone-200 bg-white p-4 shadow-xs dark:border-zinc-800 dark:bg-zinc-900">
          <div className="mb-2.5 flex items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <span className="inline-flex h-5 w-5 items-center justify-center rounded-full bg-teal-600 text-[11px] font-semibold text-white">
                3
              </span>
              <h3 className="text-sm font-semibold text-stone-900 dark:text-zinc-100">挑选舒适阅读风格与保护说明</h3>
            </div>
            <Palette className="h-4 w-4 text-stone-400 dark:text-zinc-500" />
          </div>
          <div className="mb-3 grid grid-cols-2 gap-2">
            {QUICK_THEMES.map((opt) => {
              const active = isQuickThemeActive(opt, settings)
              return (
                <button
                  key={opt.id}
                  type="button"
                  disabled={applyingId !== null}
                  onClick={() => void handlePickTheme(opt)}
                  className={`flex items-center gap-2.5 rounded-lg border p-2 text-left transition ${
                    active
                      ? 'border-teal-500 bg-teal-50/60 dark:border-teal-500 dark:bg-teal-950/30'
                      : 'border-stone-200 hover:border-stone-300 dark:border-zinc-700 dark:hover:border-zinc-600'
                  } disabled:opacity-60`}
                >
                  <span
                    className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md border border-black/10 p-1"
                    style={{ backgroundColor: opt.shellBg }}
                  >
                    <span
                      className="flex h-full w-full items-center justify-center rounded-xs text-[10px] font-semibold"
                      style={{ backgroundColor: opt.paperBg, color: opt.inkColor }}
                    >
                      文
                    </span>
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="flex items-center gap-1 text-xs font-medium text-stone-800 dark:text-zinc-100">
                      <span className="truncate">{opt.label}</span>
                      {active && <Check className="h-3 w-3 shrink-0 text-teal-600 dark:text-teal-400" />}
                    </span>
                    <span className="block truncate text-[10px] text-stone-500 dark:text-zinc-400">{opt.desc}</span>
                  </span>
                </button>
              )
            })}
          </div>
          <div className="rounded-lg bg-stone-50 px-3 py-2 text-[11px] leading-relaxed text-stone-600 dark:bg-zinc-800/60 dark:text-zinc-400">
            <p className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <span>普通文章默认按保留天数自动清理；</span>
              <span className="inline-flex items-center gap-1 font-medium text-amber-700 dark:text-amber-300">
                <Bookmark className="h-3 w-3" />
                稍后阅读
              </span>
              <span className="inline-flex items-center gap-1 font-medium text-emerald-700 dark:text-emerald-400">
                <ShieldCheck className="h-3 w-3" />
                永久珍藏
              </span>
              <span>与打标签 / 批注文章将永久保留（退订源亦不删除）。</span>
            </p>
          </div>
        </section>
      </div>
    </div>
  )
}
