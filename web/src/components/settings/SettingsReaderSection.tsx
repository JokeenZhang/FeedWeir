import { Loader2, Save } from 'lucide-react'
import { resolveThemeState } from '../../themes/presets'
import type { SettingsMap } from '../../types'
import {
  getAnnotationDisplayMode,
  getAnnotationMarkStyle,
  isReaderTocEnabled,
  parseReaderToolbarPins,
  READER_TOOLBAR_PIN_OPTIONS,
} from '../../utils/viewConfig'
import { READER_CSS_KEYS } from './constants'

type SettingsSection = 'safety' | 'theme' | 'reader' | 'ai' | 'fetcher' | 'users' | 'account'

interface Props {
  form: SettingsMap
  saving: boolean
  savingReader: boolean
  themeState: ReturnType<typeof resolveThemeState>
  setVal: (key: string, value: string) => void
  commitReaderPatch: (patch: SettingsMap, successMessage?: string) => Promise<void> | void
  handleFontSizeInput: (raw: string) => void
  handleFontSizeBlur: () => void
  handleSelectSection: (next: SettingsSection) => void
  hasDirtyKeys: (keys: readonly string[]) => boolean
  saveFormKeys: (keys: readonly string[], successMessage?: string) => Promise<void>
}

export function SettingsReaderSection({
  form,
  saving,
  savingReader,
  themeState,
  setVal,
  commitReaderPatch,
  handleFontSizeInput,
  handleFontSizeBlur,
  handleSelectSection,
  hasDirtyKeys,
  saveFormKeys,
}: Props) {
  return (
            <form
              onSubmit={(e) => {
                e.preventDefault()
                void saveFormKeys(READER_CSS_KEYS)
              }}
              className="space-y-4 rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 className="text-base font-semibold">阅读排版与交互设置</h2>
                <span className="inline-flex items-center gap-1 rounded-full bg-stone-100 px-2.5 py-0.5 text-[11px] font-medium text-stone-500 dark:bg-zinc-800 dark:text-zinc-400">
                  {savingReader && <Loader2 className="h-3 w-3 animate-spin" />}
                  {savingReader ? '保存中…' : '自动保存'}
                </span>
              </div>
              <div className="grid gap-4 sm:grid-cols-3">
                <div>
                  <label className="mb-1 block text-xs text-stone-500">默认阅读模式</label>
                  <select
                    value={form.default_read_mode ?? 'feed'}
                    onChange={(e) => void commitReaderPatch({ default_read_mode: e.target.value })}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="feed">RSS 原文（默认）</option>
                    <option value="fulltext">提取全文（自动加载）</option>
                    <option value="embed">内嵌网页</option>
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">外观主题</label>
                  <button
                    type="button"
                    onClick={() => handleSelectSection('theme')}
                    className="flex w-full items-center justify-between rounded-lg border border-stone-300 px-3 py-2 text-left hover:bg-stone-50 dark:border-zinc-700 dark:bg-zinc-800 dark:hover:bg-zinc-700/70"
                  >
                    <span className="truncate">{themeState.summaryLabel}</span>
                    <span className="ml-2 shrink-0 text-xs text-teal-600 dark:text-teal-400">配置 →</span>
                  </button>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">正文字体</label>
                  <select
                    value={form.font_family ?? 'sans'}
                    onChange={(e) => void commitReaderPatch({ font_family: e.target.value })}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="sans">系统无衬线</option>
                    <option value="serif">衬线阅读体</option>
                    <option value="mono">等宽字体</option>
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">默认字号 (px)</label>
                  <input
                    type="number"
                    min={13}
                    max={28}
                    value={form.font_size ?? '17'}
                    onChange={(e) => handleFontSizeInput(e.target.value)}
                    onBlur={handleFontSizeBlur}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">行高</label>
                  <select
                    value={form.line_height ?? '1.78'}
                    onChange={(e) => void commitReaderPatch({ line_height: e.target.value })}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="1.5">紧凑 (1.5)</option>
                    <option value="1.78">舒适 (1.78)</option>
                    <option value="2.0">宽松 (2.0)</option>
                    <option value="2.2">超宽 (2.2)</option>
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">版心宽度 (px)</label>
                  <select
                    value={form.content_width ?? '720'}
                    onChange={(e) => void commitReaderPatch({ content_width: e.target.value })}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="620">窄版 (620px)</option>
                    <option value="720">标准 (720px)</option>
                    <option value="840">较宽 (840px)</option>
                    <option value="960">超宽 (960px)</option>
                    <option value="0">自适应全宽</option>
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">默认启动页</label>
                  <select
                    value={form.start_page ?? 'all'}
                    onChange={(e) => void commitReaderPatch({ start_page: e.target.value })}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="all">全部订阅源（无历史则默认）</option>
                    <option value="today">今日文章</option>
                    <option value="history">最近阅读</option>
                    <option value="last">恢复上次阅读位置</option>
                    <option value="pinned">特别关注（置顶订阅）</option>
                    <option value="read_later">稍后阅读</option>
                    {/^((feed|folder|tag):\d+)$/.test(form.start_page ?? '') && (
                      <option value={form.start_page}>固定视图 ({form.start_page})</option>
                    )}
                  </select>
                </div>
              </div>

              <div className="grid gap-4 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-xs text-stone-500">批注正文标记形态</label>
                  <select
                    value={getAnnotationMarkStyle(form)}
                    onChange={(e) => void commitReaderPatch({ annotation_mark_style: e.target.value })}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="underline">下划线（默认，沉浸无遮挡）</option>
                    <option value="highlight">荧光高亮（色块 + 底线）</option>
                    <option value="wavy">波浪下划线（手绘批注感）</option>
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-xs text-stone-500">批注笔记展示方式（可按订阅源单独覆写）</label>
                  <select
                    value={getAnnotationDisplayMode(form)}
                    onChange={(e) => {
                      const nextMode = e.target.value === 'sidebar' ? 'sidebar' : 'popup'
                      void commitReaderPatch({
                        annotation_display_mode: nextMode,
                        annotation_margin_notes: nextMode === 'sidebar' ? 'true' : 'false',
                      })
                    }}
                    className="w-full rounded-lg border border-stone-300 px-3 py-2 dark:border-zinc-700 dark:bg-zinc-800"
                  >
                    <option value="popup">悬停气泡 Popup（默认，不占右侧版心）</option>
                    <option value="sidebar">侧栏边注展示（宽屏随行排列）</option>
                  </select>
                </div>
              </div>

              <div className="space-y-2.5 pt-1">
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={isReaderTocEnabled(form)}
                    onChange={(e) => void commitReaderPatch({ reader_toc_enabled: String(e.target.checked) })}
                  />
                  <span>启用文章目录（在阅读器顶栏与右侧统一面板提供目录导航）</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.list_infinite_scroll !== 'false'}
                    onChange={(e) => void commitReaderPatch({ list_infinite_scroll: String(e.target.checked) })}
                  />
                  <span>文章列表滚底自动加载下一页</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.show_feed_icons !== 'false'}
                    onChange={(e) => void commitReaderPatch({ show_feed_icons: String(e.target.checked) })}
                  />
                  <span>列表显示订阅源图标</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.show_failed_feed_badge !== 'false'}
                    onChange={(e) => void commitReaderPatch({ show_failed_feed_badge: String(e.target.checked) })}
                  />
                  <span>侧边栏显示订阅源异常计数标签</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.lazy_load_images !== 'false'}
                    onChange={(e) => void commitReaderPatch({ lazy_load_images: String(e.target.checked) })}
                  />
                  <span>启用图像按需懒加载</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.hide_toolbar_on_scroll === 'true'}
                    onChange={(e) => void commitReaderPatch({ hide_toolbar_on_scroll: String(e.target.checked) })}
                  />
                  <span>向下滚动正文时隐藏顶部工具栏（默认固定展示）</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.show_reading_progress === 'true'}
                    onChange={(e) => void commitReaderPatch({ show_reading_progress: String(e.target.checked) })}
                  />
                  <span>显示阅读器顶部进度条（中性灰）</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.click_to_page === 'true'}
                    onChange={(e) => void commitReaderPatch({ click_to_page: String(e.target.checked) })}
                  />
                  <span>单击页面翻页（墨水屏/电纸书推荐开启）</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.wrap_code_blocks !== 'false'}
                    onChange={(e) => void commitReaderPatch({ wrap_code_blocks: String(e.target.checked) })}
                  />
                  <span>代码块自动换行</span>
                </label>
              </div>

              <div className="rounded-xl border border-stone-200/80 bg-stone-50/60 p-3.5 dark:border-zinc-800 dark:bg-zinc-950/40">
                <div className="mb-1 flex items-center justify-between gap-2">
                  <span className="text-xs font-semibold text-stone-700 dark:text-zinc-200">
                    阅读器顶栏固定按钮（最多 3 项）
                  </span>
                  <span className="text-[11px] text-stone-500 dark:text-zinc-400">
                    已固定 {parseReaderToolbarPins(form.reader_toolbar_pins).length} / 3
                  </span>
                </div>
                <p className="mb-2.5 text-[11px] text-stone-500 dark:text-zinc-400">
                  未勾选的动作仍会保留在阅读器右上角「更多」菜单中，保持顶栏清爽专注。
                </p>
                <div className="grid gap-2 sm:grid-cols-2">
                  {READER_TOOLBAR_PIN_OPTIONS.map((opt) => {
                    const currentPins = parseReaderToolbarPins(form.reader_toolbar_pins)
                    const checked = currentPins.includes(opt.id)
                    const disabled = savingReader || (!checked && currentPins.length >= 3)
                    return (
                      <label
                        key={opt.id}
                        className={`flex cursor-pointer items-start gap-2 rounded-lg border px-2.5 py-2 text-xs transition ${
                          checked
                            ? 'border-teal-500/70 bg-teal-50/60 dark:border-teal-700 dark:bg-teal-950/40'
                            : 'border-stone-200 bg-white dark:border-zinc-800 dark:bg-zinc-900'
                        } ${disabled ? 'cursor-not-allowed opacity-55' : ''}`}
                      >
                        <input
                          type="checkbox"
                          checked={checked}
                          disabled={disabled}
                          onChange={(e) => {
                            const nextPins = e.target.checked
                              ? [...currentPins, opt.id].slice(0, 3)
                              : currentPins.filter((id) => id !== opt.id)
                            void commitReaderPatch(
                              { reader_toolbar_pins: JSON.stringify(nextPins) },
                              '已更新阅读器顶栏固定按钮',
                            )
                          }}
                          className="mt-0.5 accent-teal-600"
                        />
                        <div className="min-w-0">
                          <div className="font-medium text-stone-800 dark:text-zinc-200">{opt.label}</div>
                          <div className="text-[11px] text-stone-500 dark:text-zinc-400">{opt.desc}</div>
                        </div>
                      </label>
                    )
                  })}
                </div>
              </div>

              <div>
                <div className="mb-1 flex items-center gap-2">
                  <label className="block text-xs text-stone-500">自定义阅读区 CSS</label>
                  {hasDirtyKeys(READER_CSS_KEYS) && (
                    <span className="rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-medium text-amber-800 dark:bg-amber-950/60 dark:text-amber-300">
                      未保存更改
                    </span>
                  )}
                </div>
                <textarea
                  rows={5}
                  value={form.custom_css ?? ''}
                  onChange={(e) => setVal('custom_css', e.target.value)}
                  placeholder=".feedweir-prose { max-width: 720px; letter-spacing: 0.01em; }"
                  className="w-full rounded-xl border border-stone-300 p-3 font-mono text-xs dark:border-zinc-700 dark:bg-zinc-800"
                />
              </div>

              <button
                type="submit"
                disabled={saving}
                className="inline-flex items-center gap-1.5 rounded-xl bg-teal-600 px-4 py-2 font-medium text-white hover:bg-teal-700 disabled:opacity-50"
              >
                <Save className="h-4 w-4" />
                保存自定义 CSS
              </button>
            </form>
  )
}
