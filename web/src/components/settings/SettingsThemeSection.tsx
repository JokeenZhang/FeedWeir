import { Check, Palette, RotateCcw } from 'lucide-react'
import {
  DARK_THEME_PRESETS,
  DEFAULT_DARK_THEME_ID,
  DEFAULT_LIGHT_THEME_ID,
  LIGHT_THEME_PRESETS,
  resolveThemeState,
  type ThemePreset,
} from '../../themes/presets'
import type { SettingsMap } from '../../types'

interface Props {
  form: SettingsMap
  prefersDark: boolean
  savingTheme: boolean
  themeState: ReturnType<typeof resolveThemeState>
  applyThemePatch: (patch: SettingsMap, successMessage?: string) => Promise<void> | void
}

export function SettingsThemeSection({
  form,
  prefersDark,
  savingTheme,
  themeState,
  applyThemePatch,
}: Props) {
  return (
            <div className="space-y-5">
              <div className="rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div>
                    <h2 className="flex items-center gap-2 text-base font-semibold">
                      <Palette className="h-4 w-4 text-teal-600" />
                      外观主题与墨水屏
                    </h2>
                    <p className="mt-0.5 text-xs text-stone-500 dark:text-zinc-400">
                      当前生效：<span className="font-medium text-stone-800 dark:text-zinc-200">{themeState.summaryLabel}</span>
                      {!themeState.eink && (
                        <>
                          {' '}· 浅色首选「{themeState.lightPreset.name}」/ 深色首选「{themeState.darkPreset.name}」
                        </>
                      )}
                    </p>
                  </div>
                  <button
                    type="button"
                    disabled={savingTheme}
                    onClick={() =>
                      void applyThemePatch(
                        {
                          theme_mode: 'auto',
                          light_theme: DEFAULT_LIGHT_THEME_ID,
                          dark_theme: DEFAULT_DARK_THEME_ID,
                          eink_mode: 'false',
                        },
                        '已恢复默认外观主题',
                      )
                    }
                    className="inline-flex items-center gap-1.5 rounded-lg border border-stone-200 px-2.5 py-1.5 text-xs font-medium text-stone-600 hover:bg-stone-50 disabled:opacity-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
                  >
                    <RotateCcw className="h-3.5 w-3.5" />
                    恢复默认
                  </button>
                </div>

                <div className="mt-4 divide-y divide-stone-100 rounded-xl border border-stone-200/80 dark:divide-zinc-800 dark:border-zinc-800">
                  <label className="flex cursor-pointer items-center justify-between gap-4 px-4 py-3">
                    <div>
                      <div className="font-medium text-stone-900 dark:text-zinc-100">自动切换</div>
                      <div className="text-xs text-stone-500 dark:text-zinc-400">
                        跟随系统浅色 / 深色外观自动切换下面选定的浅色与深色主题
                      </div>
                    </div>
                    <input
                      type="checkbox"
                      checked={!themeState.eink && themeState.mode === 'auto'}
                      disabled={savingTheme}
                      onChange={(e) => {
                        const checked = e.target.checked
                        const nextMode = checked ? 'auto' : prefersDark ? 'dark' : 'light'
                        void applyThemePatch(
                          {
                            theme_mode: nextMode,
                            eink_mode: 'false',
                          },
                          checked ? '已开启跟随系统自动切换' : `已锁定为${nextMode === 'dark' ? '深色' : '浅色'}外观`,
                        )
                      }}
                      className="h-4 w-4 accent-teal-600"
                    />
                  </label>

                  <div className="px-4 py-3">
                    <label className="flex cursor-pointer items-center justify-between gap-4">
                      <div>
                        <div className="font-medium text-stone-900 dark:text-zinc-100">电子墨水屏幕</div>
                        <div className="text-xs text-stone-500 dark:text-zinc-400">
                          纯黑白高对比度显示，关闭过渡动画、毛玻璃与阴影，适合墨水屏与电纸书设备
                        </div>
                      </div>
                      <input
                        type="checkbox"
                        checked={themeState.eink}
                        disabled={savingTheme}
                        onChange={(e) => {
                          const enabled = e.target.checked
                          void applyThemePatch(
                            { eink_mode: String(enabled) },
                            enabled ? '已开启电子墨水屏模式' : '已退出电子墨水屏模式',
                          )
                        }}
                        className="h-4 w-4 accent-teal-600"
                      />
                    </label>
                    <label className="mt-2.5 flex cursor-pointer items-center gap-2 border-t border-stone-100 pt-2.5 text-xs text-stone-600 dark:border-zinc-800 dark:text-zinc-400">
                      <input
                        type="checkbox"
                        checked={form.click_to_page === 'true'}
                        disabled={savingTheme}
                        onChange={(e) =>
                          void applyThemePatch(
                            { click_to_page: String(e.target.checked) },
                            e.target.checked ? '已开启单击页面翻页' : '已关闭单击页面翻页',
                          )
                        }
                        className="h-3.5 w-3.5 accent-teal-600"
                      />
                      <span>联动开启「单击页面翻页」（点击正文上下区域快速翻页）</span>
                    </label>
                  </div>
                </div>
              </div>

              <div className="rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
                <div className="mb-3 flex items-center justify-between">
                  <div>
                    <h3 className="font-semibold text-stone-900 dark:text-zinc-100">浅色主题 (16 套)</h3>
                    <p className="text-xs text-stone-500 dark:text-zinc-400">
                      {themeState.mode === 'auto'
                        ? '系统处于浅色模式时生效'
                        : '点击立即应用该浅色主题'}
                    </p>
                  </div>
                  <span className="text-xs font-medium text-stone-500">{themeState.lightPreset.name}</span>
                </div>
                <div className="grid grid-cols-4 gap-2.5 sm:gap-3">
                  {LIGHT_THEME_PRESETS.map((preset) => {
                    const selected =
                      !themeState.eink &&
                      themeState.lightPreset.id === preset.id &&
                      (themeState.mode === 'light' || themeState.mode === 'auto')
                    const isPreferred = themeState.lightPreset.id === preset.id
                    return (
                      <ThemeSwatchCard
                        key={preset.id}
                        preset={preset}
                        selected={selected}
                        preferred={isPreferred}
                        disabled={savingTheme}
                        onSelect={() => {
                          const keepAuto = themeState.mode === 'auto'
                          const noticeMsg =
                            keepAuto && prefersDark
                              ? `已设「${preset.name}」为浅色首选（当前系统为深色模式）`
                              : `已切换浅色主题：${preset.name}`
                          void applyThemePatch(
                            {
                              light_theme: preset.id,
                              eink_mode: 'false',
                              ...(keepAuto ? {} : { theme_mode: 'light' }),
                            },
                            noticeMsg,
                          )
                        }}
                      />
                    )
                  })}
                </div>
              </div>

              <div className="rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
                <div className="mb-3 flex items-center justify-between">
                  <div>
                    <h3 className="font-semibold text-stone-900 dark:text-zinc-100">深色主题 (16 套)</h3>
                    <p className="text-xs text-stone-500 dark:text-zinc-400">
                      {themeState.mode === 'auto'
                        ? '系统处于深色模式时生效'
                        : '点击立即应用该深色主题'}
                    </p>
                  </div>
                  <span className="text-xs font-medium text-stone-500">{themeState.darkPreset.name}</span>
                </div>
                <div className="grid grid-cols-4 gap-2.5 sm:gap-3">
                  {DARK_THEME_PRESETS.map((preset) => {
                    const selected =
                      !themeState.eink &&
                      themeState.darkPreset.id === preset.id &&
                      (themeState.mode === 'dark' || themeState.mode === 'auto')
                    const isPreferred = themeState.darkPreset.id === preset.id
                    return (
                      <ThemeSwatchCard
                        key={preset.id}
                        preset={preset}
                        selected={selected}
                        preferred={isPreferred}
                        disabled={savingTheme}
                        onSelect={() => {
                          const keepAuto = themeState.mode === 'auto'
                          const noticeMsg =
                            keepAuto && !prefersDark
                              ? `已设「${preset.name}」为深色首选（当前系统为浅色模式）`
                              : `已切换深色主题：${preset.name}`
                          void applyThemePatch(
                            {
                              dark_theme: preset.id,
                              eink_mode: 'false',
                              ...(keepAuto ? {} : { theme_mode: 'dark' }),
                            },
                            noticeMsg,
                          )
                        }}
                      />
                    )
                  })}
                </div>
              </div>

              <div className="rounded-2xl border border-stone-200 bg-white p-5 text-sm dark:border-zinc-800 dark:bg-zinc-900">
                <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <h3 className="font-semibold text-stone-900 dark:text-zinc-100">独立阅读纸面配色</h3>
                    <p className="text-xs text-stone-500 dark:text-zinc-400">
                      可将正文阅读区域与工作台外壳解耦（例如「深邃炭灰」外壳搭配「护眼暖沙」纸面）；电子墨水屏模式始终优先使用黑白高对比度。
                    </p>
                  </div>
                  <button
                    type="button"
                    disabled={savingTheme || themeState.eink}
                    onClick={() => void applyThemePatch({ reader_paper_theme: '' }, '阅读纸面已恢复跟随外壳主题')}
                    className={`rounded-lg border px-2.5 py-1 text-xs font-medium transition disabled:opacity-50 ${
                      !(form.reader_paper_theme || '').trim()
                        ? 'border-teal-600 bg-teal-50 text-teal-700 dark:bg-teal-950/50 dark:text-teal-300'
                        : 'border-stone-200 text-stone-600 hover:bg-stone-50 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800'
                    }`}
                  >
                    跟随外壳主题
                  </button>
                </div>
                {themeState.eink && (
                  <p className="mb-3 rounded-lg bg-stone-100 px-3 py-2 text-xs text-stone-600 dark:bg-zinc-800 dark:text-zinc-300">
                    当前已开启电子墨水屏模式，纸面配色暂不生效；关闭墨水屏模式后即可应用所选纸面。
                  </p>
                )}
                <div className="space-y-3">
                  <div className="grid grid-cols-4 gap-2.5 sm:grid-cols-4">
                    {LIGHT_THEME_PRESETS.slice(0, 8).map((preset) => {
                      const selected = !themeState.eink && (form.reader_paper_theme || '') === preset.id
                      return (
                        <ThemeSwatchCard
                          key={`paper-${preset.id}`}
                          preset={preset}
                          selected={selected}
                          preferred={selected}
                          disabled={savingTheme || themeState.eink}
                          onSelect={() =>
                            void applyThemePatch(
                              { reader_paper_theme: preset.id },
                              `阅读纸面已切换为「${preset.name}」`,
                            )
                          }
                        />
                      )
                    })}
                  </div>
                  <div className="grid grid-cols-4 gap-2.5 sm:grid-cols-4">
                    {DARK_THEME_PRESETS.slice(0, 4).map((preset) => {
                      const selected = !themeState.eink && (form.reader_paper_theme || '') === preset.id
                      return (
                        <ThemeSwatchCard
                          key={`paper-${preset.id}`}
                          preset={preset}
                          selected={selected}
                          preferred={selected}
                          disabled={savingTheme || themeState.eink}
                          onSelect={() =>
                            void applyThemePatch(
                              { reader_paper_theme: preset.id },
                              `阅读纸面已切换为「${preset.name}」`,
                            )
                          }
                        />
                      )
                    })}
                  </div>
                </div>
              </div>
            </div>
  )
}

function ThemeSwatchCard({
  preset,
  selected,
  preferred,
  disabled,
  onSelect,
}: {
  preset: ThemePreset
  selected: boolean
  preferred: boolean
  disabled?: boolean
  onSelect: () => void
}) {
  return (
    <button
      type="button"
      data-theme-swatch="true"
      aria-pressed={selected}
      disabled={disabled}
      onClick={onSelect}
      title={preset.name}
      style={{
        backgroundColor: preset.surface,
        color: preset.text,
        borderColor: selected ? preset.accent : preset.border,
      }}
      className={`relative flex aspect-square flex-col items-center justify-center rounded-2xl border-2 p-2 transition hover:scale-[1.02] disabled:opacity-60 ${
        selected ? 'ring-2 ring-teal-500/35' : ''
      }`}
    >
      {preferred && (
        <span
          data-theme-swatch="true"
          style={{
            backgroundColor: preset.accent,
            color: preset.mode === 'dark' ? '#09090b' : '#ffffff',
          }}
          className="absolute right-1.5 top-1.5 inline-flex h-4 w-4 items-center justify-center rounded-full"
        >
          <Check className="h-2.5 w-2.5 stroke-[3]" />
        </span>
      )}
      <span data-theme-swatch="true" className="text-lg font-semibold tracking-tight sm:text-xl">
        Aa
      </span>
      <span
        data-theme-swatch="true"
        style={{ color: preset.muted }}
        className="mt-1 max-w-full truncate text-[10px] font-medium"
      >
        {preset.name}
      </span>
    </button>
  )
}
