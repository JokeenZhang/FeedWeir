import { afterEach, describe, expect, it } from 'vitest'
import {
  applyThemeToDocument,
  DARK_THEME_PRESETS,
  DEFAULT_DARK_THEME_ID,
  DEFAULT_LIGHT_THEME_ID,
  getDarkPreset,
  getLightPreset,
  getThemePresetById,
  LIGHT_THEME_PRESETS,
  resolvePaperPreset,
  resolveThemeState,
} from '../presets'

describe('theme presets', () => {
  afterEach(() => {
    document.documentElement.className = ''
    document.documentElement.removeAttribute('style')
  })

  it('defines 16 unique light and 16 unique dark presets with required tokens', () => {
    expect(LIGHT_THEME_PRESETS.length).toBe(16)
    expect(DARK_THEME_PRESETS.length).toBe(16)
    const ids = new Set([...LIGHT_THEME_PRESETS, ...DARK_THEME_PRESETS].map((p) => p.id))
    expect(ids.size).toBe(32)
    for (const p of [...LIGHT_THEME_PRESETS, ...DARK_THEME_PRESETS]) {
      expect(p.bg).toMatch(/^#/)
      expect(p.surface).toMatch(/^#/)
      expect(p.text).toMatch(/^#/)
      expect(p.accent).toMatch(/^#/)
    }
  })

  it('falls back gracefully for unknown preset ids', () => {
    expect(getLightPreset('missing').id).toBe(DEFAULT_LIGHT_THEME_ID)
    expect(getDarkPreset('missing').id).toBe(DEFAULT_DARK_THEME_ID)
    expect(getThemePresetById('warm-sand')?.id).toBe('warm-sand')
    expect(getThemePresetById('not-exist')).toBeNull()
  })

  it('resolves auto/legacy/eink theme states and independent paper presets', () => {
    const autoDark = resolveThemeState({ theme_mode: 'auto', dark_theme: 'slate-blue' }, true)
    expect(autoDark.isDark).toBe(true)
    expect(autoDark.activePreset.id).toBe('slate-blue')

    const legacySepia = resolveThemeState({ theme: 'sepia' }, true)
    expect(legacySepia.isDark).toBe(false)
    expect(legacySepia.lightPreset.id).toBe('warm-sand')

    const paper = resolvePaperPreset({ reader_paper_theme: 'warm-sand' }, autoDark)
    expect(paper?.id).toBe('warm-sand')

    const eink = resolveThemeState({ eink_mode: 'true', theme_mode: 'dark' }, true)
    expect(eink.eink).toBe(true)
    expect(eink.isDark).toBe(false)
    expect(resolvePaperPreset({ reader_paper_theme: 'warm-sand' }, eink)).toBeNull()

    applyThemeToDocument(autoDark)
    expect(document.documentElement.classList.contains('dark')).toBe(true)
    expect(document.documentElement.classList.contains('eink')).toBe(false)
    expect(document.documentElement.style.getPropertyValue('--fw-accent')).toBe(autoDark.activePreset.accent)

    applyThemeToDocument(eink)
    expect(document.documentElement.classList.contains('eink')).toBe(true)
    expect(document.documentElement.classList.contains('dark')).toBe(false)
  })
})
