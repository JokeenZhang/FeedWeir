import type { SettingsMap } from '../types'

export interface ThemePreset {
  id: string
  name: string
  mode: 'light' | 'dark'
  bg: string
  surface: string
  surfaceSubtle: string
  text: string
  muted: string
  border: string
  accent: string
  accentSoft: string
  codeBg: string
}

export const DEFAULT_LIGHT_THEME_ID = 'pure-white'
export const DEFAULT_DARK_THEME_ID = 'zinc-dark'

export const LIGHT_THEME_PRESETS: readonly ThemePreset[] = [
  {
    id: 'pure-white',
    name: '纯白默认',
    mode: 'light',
    bg: '#fafaf9',
    surface: '#ffffff',
    surfaceSubtle: '#f5f5f4',
    text: '#1c1917',
    muted: '#57534e',
    border: '#e7e5e4',
    accent: '#0d9488',
    accentSoft: 'rgba(13, 148, 136, 0.1)',
    codeBg: '#f4f4f5',
  },
  {
    id: 'rose-paper',
    name: '绯樱粉纸',
    mode: 'light',
    bg: '#faf1f3',
    surface: '#fff8fa',
    surfaceSubtle: '#f4e6ea',
    text: '#362127',
    muted: '#73535b',
    border: '#ebd4db',
    accent: '#c24163',
    accentSoft: 'rgba(194, 65, 99, 0.1)',
    codeBg: '#f4e8eb',
  },
  {
    id: 'warm-sand',
    name: '护眼暖沙',
    mode: 'light',
    bg: '#f4ecd8',
    surface: '#fbf5e6',
    surfaceSubtle: '#ece2ca',
    text: '#3c3024',
    muted: '#6c5a45',
    border: '#dfd2b5',
    accent: '#b45309',
    accentSoft: 'rgba(180, 83, 9, 0.1)',
    codeBg: '#efe5cd',
  },
  {
    id: 'cream-blue',
    name: '晴空象牙',
    mode: 'light',
    bg: '#f2f5f8',
    surface: '#fafcff',
    surfaceSubtle: '#e7eef4',
    text: '#1e2b38',
    muted: '#56687a',
    border: '#d5e0eb',
    accent: '#2563eb',
    accentSoft: 'rgba(37, 99, 235, 0.1)',
    codeBg: '#e9eff5',
  },
  {
    id: 'blush-paper',
    name: '柔桃暖纸',
    mode: 'light',
    bg: '#f7eceb',
    surface: '#fdf5f4',
    surfaceSubtle: '#efdfdd',
    text: '#3a2221',
    muted: '#745350',
    border: '#e5cecb',
    accent: '#c44552',
    accentSoft: 'rgba(196, 69, 82, 0.1)',
    codeBg: '#f1e3e1',
  },
  {
    id: 'soft-amber',
    name: '柔杏奶油',
    mode: 'light',
    bg: '#f8efe2',
    surface: '#fff9f0',
    surfaceSubtle: '#efe3d1',
    text: '#3b2b1a',
    muted: '#735a42',
    border: '#e3d1b7',
    accent: '#c2590a',
    accentSoft: 'rgba(194, 89, 10, 0.1)',
    codeBg: '#f1e6d6',
  },
  {
    id: 'parchment',
    name: '古卷羊皮',
    mode: 'light',
    bg: '#ebe1cd',
    surface: '#f5ecda',
    surfaceSubtle: '#e2d5bc',
    text: '#362a1d',
    muted: '#66533e',
    border: '#d3c2a4',
    accent: '#9a5b13',
    accentSoft: 'rgba(154, 91, 19, 0.12)',
    codeBg: '#e4d8c0',
  },
  {
    id: 'vintage-gold',
    name: '复古流金',
    mode: 'light',
    bg: '#f2ead2',
    surface: '#f9f3df',
    surfaceSubtle: '#e8dec0',
    text: '#3b3319',
    muted: '#6d623b',
    border: '#dcd0a8',
    accent: '#a16207',
    accentSoft: 'rgba(161, 98, 7, 0.11)',
    codeBg: '#ebe2c5',
  },
  {
    id: 'cool-mint',
    name: '清浅薄荷',
    mode: 'light',
    bg: '#eaf5ef',
    surface: '#f5fbf8',
    surfaceSubtle: '#dfefe7',
    text: '#1b3127',
    muted: '#4d6b5d',
    border: '#c9e2d5',
    accent: '#0b7c54',
    accentSoft: 'rgba(11, 124, 84, 0.1)',
    codeBg: '#e1f0e8',
  },
  {
    id: 'slate-mist',
    name: '青石烟岚',
    mode: 'light',
    bg: '#ebf1f2',
    surface: '#f7fbfb',
    surfaceSubtle: '#e0e9eb',
    text: '#202d30',
    muted: '#55676b',
    border: '#ccdadc',
    accent: '#0f7a7c',
    accentSoft: 'rgba(15, 122, 124, 0.1)',
    codeBg: '#e3ecee',
  },
  {
    id: 'olive-paper',
    name: '青苔宣纸',
    mode: 'light',
    bg: '#e6eee6',
    surface: '#f3f8f3',
    surfaceSubtle: '#dae6da',
    text: '#202e22',
    muted: '#526755',
    border: '#c5d7c6',
    accent: '#3b6e38',
    accentSoft: 'rgba(59, 110, 56, 0.1)',
    codeBg: '#dde8dd',
  },
  {
    id: 'sage-light',
    name: '豆沙青瓷',
    mode: 'light',
    bg: '#dfece3',
    surface: '#eef6f0',
    surfaceSubtle: '#d3e4d8',
    text: '#1b3123',
    muted: '#496854',
    border: '#bad2c1',
    accent: '#15803d',
    accentSoft: 'rgba(21, 128, 61, 0.1)',
    codeBg: '#d6e6db',
  },
  {
    id: 'warm-gray',
    name: '微灰素笺',
    mode: 'light',
    bg: '#eceae7',
    surface: '#f7f6f4',
    surfaceSubtle: '#e2dfdb',
    text: '#262523',
    muted: '#5f5c58',
    border: '#d4d0ca',
    accent: '#0f766e',
    accentSoft: 'rgba(15, 118, 110, 0.1)',
    codeBg: '#e5e2de',
  },
  {
    id: 'aqua-tint',
    name: '澄澈水青',
    mode: 'light',
    bg: '#e8f4f6',
    surface: '#f4fbfc',
    surfaceSubtle: '#dceef1',
    text: '#172e34',
    muted: '#49676f',
    border: '#c2dfe4',
    accent: '#0b7e7c',
    accentSoft: 'rgba(11, 126, 124, 0.1)',
    codeBg: '#deeff2',
  },
  {
    id: 'ice-blue',
    name: '冰川淡蓝',
    mode: 'light',
    bg: '#e8f0f9',
    surface: '#f5f9ff',
    surfaceSubtle: '#dce7f5',
    text: '#1b293b',
    muted: '#4e627a',
    border: '#c4d5ea',
    accent: '#1d4ed8',
    accentSoft: 'rgba(29, 78, 216, 0.1)',
    codeBg: '#dfe9f5',
  },
  {
    id: 'blue-gray',
    name: '雾蓝微墨',
    mode: 'light',
    bg: '#e5eaf0',
    surface: '#f3f6fa',
    surfaceSubtle: '#d8e0ea',
    text: '#1f2733',
    muted: '#546072',
    border: '#c2ccd9',
    accent: '#2e5a88',
    accentSoft: 'rgba(46, 90, 136, 0.1)',
    codeBg: '#dce3ec',
  },
]

export const DARK_THEME_PRESETS: readonly ThemePreset[] = [
  {
    id: 'zinc-dark',
    name: '深邃炭灰',
    mode: 'dark',
    bg: '#09090b',
    surface: '#111113',
    surfaceSubtle: '#18181b',
    text: '#f4f4f5',
    muted: '#a1a1aa',
    border: '#27272a',
    accent: '#2dd4bf',
    accentSoft: 'rgba(45, 212, 191, 0.14)',
    codeBg: '#18181b',
  },
  {
    id: 'oled-black',
    name: 'OLED 纯黑',
    mode: 'dark',
    bg: '#000000',
    surface: '#060606',
    surfaceSubtle: '#111111',
    text: '#f5f5f5',
    muted: '#9ca3af',
    border: '#222222',
    accent: '#2dd4bf',
    accentSoft: 'rgba(45, 212, 191, 0.14)',
    codeBg: '#101010',
  },
  {
    id: 'rose-dark',
    name: '暗夜玫瑰',
    mode: 'dark',
    bg: '#1c1216',
    surface: '#24181d',
    surfaceSubtle: '#2e1f25',
    text: '#f8e9ee',
    muted: '#c29da8',
    border: '#3e2931',
    accent: '#fb7185',
    accentSoft: 'rgba(251, 113, 133, 0.15)',
    codeBg: '#2b1c22',
  },
  {
    id: 'espresso-dark',
    name: '醇厚浓咖',
    mode: 'dark',
    bg: '#1b1612',
    surface: '#231c17',
    surfaceSubtle: '#2d241e',
    text: '#f3eae1',
    muted: '#bfa996',
    border: '#3d3128',
    accent: '#f59e0b',
    accentSoft: 'rgba(245, 158, 11, 0.15)',
    codeBg: '#29201a',
  },
  {
    id: 'midnight-orange',
    name: '午夜琥珀',
    mode: 'dark',
    bg: '#141118',
    surface: '#1b1721',
    surfaceSubtle: '#241f2c',
    text: '#f5ede7',
    muted: '#b5a7b8',
    border: '#342c40',
    accent: '#fb923c',
    accentSoft: 'rgba(251, 146, 60, 0.15)',
    codeBg: '#221c29',
  },
  {
    id: 'charcoal-pink',
    name: '炭黑柔粉',
    mode: 'dark',
    bg: '#161416',
    surface: '#1e1b1e',
    surfaceSubtle: '#282428',
    text: '#f6edf2',
    muted: '#baa8b2',
    border: '#383238',
    accent: '#f472b6',
    accentSoft: 'rgba(244, 114, 182, 0.15)',
    codeBg: '#242024',
  },
  {
    id: 'obsidian-mint',
    name: '黑曜薄荷',
    mode: 'dark',
    bg: '#0c1210',
    surface: '#111a17',
    surfaceSubtle: '#172420',
    text: '#e8f5ef',
    muted: '#94b5a7',
    border: '#22352e',
    accent: '#34d399',
    accentSoft: 'rgba(52, 211, 153, 0.15)',
    codeBg: '#14201c',
  },
  {
    id: 'deep-jade',
    name: '深邃翡翠',
    mode: 'dark',
    bg: '#0b1814',
    surface: '#10211c',
    surfaceSubtle: '#162c25',
    text: '#e6f4ee',
    muted: '#8fb8a6',
    border: '#204036',
    accent: '#2dd49c',
    accentSoft: 'rgba(45, 212, 156, 0.15)',
    codeBg: '#142822',
  },
  {
    id: 'slate-mint',
    name: '青石夜雾',
    mode: 'dark',
    bg: '#131a1c',
    surface: '#192225',
    surfaceSubtle: '#212d31',
    text: '#e7f0f2',
    muted: '#97acb2',
    border: '#2c3c41',
    accent: '#2dd4bf',
    accentSoft: 'rgba(45, 212, 191, 0.15)',
    codeBg: '#1d282b',
  },
  {
    id: 'teal-dark',
    name: '深海青黛',
    mode: 'dark',
    bg: '#0d191c',
    surface: '#122226',
    surfaceSubtle: '#182d33',
    text: '#e5f3f6',
    muted: '#8eb2bc',
    border: '#233f47',
    accent: '#26c6be',
    accentSoft: 'rgba(38, 198, 190, 0.15)',
    codeBg: '#16292e',
  },
  {
    id: 'slate-blue',
    name: '石板暮蓝',
    mode: 'dark',
    bg: '#131922',
    surface: '#19212d',
    surfaceSubtle: '#212b3a',
    text: '#e9eff8',
    muted: '#97a7bf',
    border: '#2d3b4e',
    accent: '#60a5fa',
    accentSoft: 'rgba(96, 165, 250, 0.15)',
    codeBg: '#1d2735',
  },
  {
    id: 'olive-dark',
    name: '暗夜橄榄',
    mode: 'dark',
    bg: '#151912',
    surface: '#1c2118',
    surfaceSubtle: '#242b1f',
    text: '#eef2e8',
    muted: '#a3b096',
    border: '#323b2b',
    accent: '#a3e635',
    accentSoft: 'rgba(163, 230, 53, 0.14)',
    codeBg: '#20261b',
  },
  {
    id: 'forest-oled',
    name: '墨绿静夜',
    mode: 'dark',
    bg: '#09110d',
    surface: '#0e1913',
    surfaceSubtle: '#14241b',
    text: '#e6f2eb',
    muted: '#8dad9b',
    border: '#1f3629',
    accent: '#34d399',
    accentSoft: 'rgba(52, 211, 153, 0.15)',
    codeBg: '#111e17',
  },
  {
    id: 'purple-night',
    name: '幽紫星夜',
    mode: 'dark',
    bg: '#151221',
    surface: '#1c182c',
    surfaceSubtle: '#25203a',
    text: '#f0ecfa',
    muted: '#aa9ec8',
    border: '#342d50',
    accent: '#a78bfa',
    accentSoft: 'rgba(167, 139, 250, 0.16)',
    codeBg: '#211c33',
  },
  {
    id: 'magenta-oled',
    name: '紫晶暗调',
    mode: 'dark',
    bg: '#170e1b',
    surface: '#201325',
    surfaceSubtle: '#2a1a31',
    text: '#f6eaf8',
    muted: '#bc9cc4',
    border: '#3d2546',
    accent: '#e879f9',
    accentSoft: 'rgba(232, 121, 249, 0.15)',
    codeBg: '#26172c',
  },
  {
    id: 'navy-gold',
    name: '深海鎏金',
    mode: 'dark',
    bg: '#0f172a',
    surface: '#152038',
    surfaceSubtle: '#1c2a48',
    text: '#eef2f9',
    muted: '#97a8c6',
    border: '#27395d',
    accent: '#fbbf24',
    accentSoft: 'rgba(251, 191, 36, 0.15)',
    codeBg: '#18243f',
  },
]

const LIGHT_MAP = new Map(LIGHT_THEME_PRESETS.map((p) => [p.id, p]))
const DARK_MAP = new Map(DARK_THEME_PRESETS.map((p) => [p.id, p]))

export function getLightPreset(id?: string): ThemePreset {
  return (id && LIGHT_MAP.get(id)) || LIGHT_MAP.get(DEFAULT_LIGHT_THEME_ID)!
}

export function getDarkPreset(id?: string): ThemePreset {
  return (id && DARK_MAP.get(id)) || DARK_MAP.get(DEFAULT_DARK_THEME_ID)!
}

export function getThemePresetById(id?: string): ThemePreset | null {
  if (!id) return null
  return LIGHT_MAP.get(id) ?? DARK_MAP.get(id) ?? null
}

export function resolvePaperPreset(settings: SettingsMap, themeState: ResolvedThemeState): ThemePreset | null {
  if (themeState.eink) return null
  const raw = (settings.reader_paper_theme || '').trim()
  if (!raw) return null
  return getThemePresetById(raw)
}

export interface ResolvedThemeState {
  mode: 'auto' | 'light' | 'dark'
  isDark: boolean
  eink: boolean
  lightPreset: ThemePreset
  darkPreset: ThemePreset
  activePreset: ThemePreset
  nativeTheme: 'auto' | 'light' | 'dark'
  summaryLabel: string
}

export function resolveThemeState(settings: SettingsMap, prefersDark: boolean): ResolvedThemeState {
  const eink = settings.eink_mode === 'true'
  const rawMode = settings.theme_mode
  const legacy = settings.theme
  let mode: 'auto' | 'light' | 'dark' = 'auto'
  if (rawMode === 'auto' || rawMode === 'light' || rawMode === 'dark') {
    mode = rawMode
  } else if (legacy === 'dark') {
    mode = 'dark'
  } else if (legacy === 'light' || legacy === 'sepia') {
    mode = 'light'
  }

  const resolvedLightId =
    settings.light_theme || (legacy === 'sepia' ? 'warm-sand' : DEFAULT_LIGHT_THEME_ID)
  const lightPreset = getLightPreset(resolvedLightId)
  const darkPreset = getDarkPreset(settings.dark_theme)

  if (eink) {
    return {
      mode,
      isDark: false,
      eink: true,
      lightPreset,
      darkPreset,
      activePreset: lightPreset,
      nativeTheme: 'light',
      summaryLabel: '电子墨水屏',
    }
  }

  const isDark = mode === 'dark' || (mode === 'auto' && prefersDark)
  const activePreset = isDark ? darkPreset : lightPreset
  const nativeTheme: 'auto' | 'light' | 'dark' = mode
  const summaryLabel = mode === 'auto' ? `自动 (${activePreset.name})` : activePreset.name

  return {
    mode,
    isDark,
    eink: false,
    lightPreset,
    darkPreset,
    activePreset,
    nativeTheme,
    summaryLabel,
  }
}

let lastAppliedThemeSig = ''

export function applyThemeToDocument(state: ResolvedThemeState): void {
  const sig = `${state.eink ? '1' : '0'}|${state.isDark ? '1' : '0'}|${state.activePreset.id}`
  if (sig === lastAppliedThemeSig) return
  lastAppliedThemeSig = sig

  const root = document.documentElement
  root.classList.remove('sepia')
  root.classList.toggle('eink', state.eink)
  root.classList.toggle('dark', state.isDark)

  const useCustomLight = !state.eink && !state.isDark && state.activePreset.id !== DEFAULT_LIGHT_THEME_ID
  const useCustomDark = !state.eink && state.isDark && state.activePreset.id !== DEFAULT_DARK_THEME_ID
  root.classList.toggle('fw-theme-light', useCustomLight)
  root.classList.toggle('fw-theme-dark', useCustomDark)

  const p = state.activePreset
  root.style.setProperty('--fw-bg', p.bg)
  root.style.setProperty('--fw-surface', p.surface)
  root.style.setProperty('--fw-surface-subtle', p.surfaceSubtle)
  root.style.setProperty('--fw-text', p.text)
  root.style.setProperty('--fw-muted', p.muted)
  root.style.setProperty('--fw-text-primary', p.text)
  root.style.setProperty('--fw-text-secondary', p.muted)
  root.style.setProperty('--fw-text-tertiary', `color-mix(in srgb, ${p.muted} 68%, ${p.bg})`)
  root.style.setProperty('--fw-border', p.border)
  root.style.setProperty('--fw-border-subtle', `color-mix(in srgb, ${p.border} 62%, transparent)`)
  root.style.setProperty('--fw-border-strong', p.border)
  root.style.setProperty('--fw-accent', p.accent)
  root.style.setProperty('--fw-accent-soft', p.accentSoft)
  root.style.setProperty('--fw-code-bg', p.codeBg)
}
