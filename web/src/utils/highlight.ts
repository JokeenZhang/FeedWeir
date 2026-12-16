import type { HLJSApi, LanguageFn } from 'highlight.js'

const LANGUAGE_LOADERS: Record<string, () => Promise<{ default: LanguageFn }>> = {
  bash: () => import('highlight.js/lib/languages/bash'),
  sh: () => import('highlight.js/lib/languages/bash'),
  shell: () => import('highlight.js/lib/languages/bash'),
  c: () => import('highlight.js/lib/languages/c'),
  cpp: () => import('highlight.js/lib/languages/cpp'),
  css: () => import('highlight.js/lib/languages/css'),
  diff: () => import('highlight.js/lib/languages/diff'),
  dockerfile: () => import('highlight.js/lib/languages/dockerfile'),
  go: () => import('highlight.js/lib/languages/go'),
  golang: () => import('highlight.js/lib/languages/go'),
  java: () => import('highlight.js/lib/languages/java'),
  javascript: () => import('highlight.js/lib/languages/javascript'),
  js: () => import('highlight.js/lib/languages/javascript'),
  json: () => import('highlight.js/lib/languages/json'),
  kotlin: () => import('highlight.js/lib/languages/kotlin'),
  markdown: () => import('highlight.js/lib/languages/markdown'),
  md: () => import('highlight.js/lib/languages/markdown'),
  python: () => import('highlight.js/lib/languages/python'),
  py: () => import('highlight.js/lib/languages/python'),
  rust: () => import('highlight.js/lib/languages/rust'),
  sql: () => import('highlight.js/lib/languages/sql'),
  typescript: () => import('highlight.js/lib/languages/typescript'),
  ts: () => import('highlight.js/lib/languages/typescript'),
  xml: () => import('highlight.js/lib/languages/xml'),
  html: () => import('highlight.js/lib/languages/xml'),
  yaml: () => import('highlight.js/lib/languages/yaml'),
  yml: () => import('highlight.js/lib/languages/yaml'),
}

const FALLBACK_LANGUAGES = ['javascript', 'typescript', 'bash', 'json', 'python', 'go', 'xml', 'css']

let hljsPromise: Promise<HLJSApi> | null = null
const registeredLanguages = new Set<string>()
const loadingLanguages = new Map<string, Promise<void>>()

async function getHljsCore(): Promise<HLJSApi> {
  if (!hljsPromise) {
    hljsPromise = import('highlight.js/lib/core').then((m) => m.default)
  }
  try {
    return await hljsPromise
  } catch (err) {
    hljsPromise = null
    throw err
  }
}

async function ensureLanguage(hljs: HLJSApi, lang: string): Promise<void> {
  const key = lang.toLowerCase()
  if (registeredLanguages.has(key)) return
  const loader = LANGUAGE_LOADERS[key]
  if (!loader) return
  let pending = loadingLanguages.get(key)
  if (!pending) {
    pending = loader()
      .then((mod) => {
        hljs.registerLanguage(key, mod.default)
        registeredLanguages.add(key)
      })
      .finally(() => {
        loadingLanguages.delete(key)
      })
    loadingLanguages.set(key, pending)
  }
  await pending
}

function detectBlockLanguage(el: HTMLElement): string | null {
  for (const cls of el.classList) {
    if (cls.startsWith('language-')) return cls.slice('language-'.length).toLowerCase()
    if (cls.startsWith('lang-')) return cls.slice('lang-'.length).toLowerCase()
  }
  return null
}

/**
 * Lazily loads highlight.js and needed languages, then highlights unhighlighted code blocks
 * in <=8ms time slices so long technical articles do not freeze the main thread.
 * Returns a cancellation callback to abort pending work when switching articles.
 */
export function highlightCodeBlocks(container: HTMLElement | null, onComplete?: () => void): () => void {
  if (!container) return () => {}
  const blocks = Array.from(container.querySelectorAll<HTMLElement>('pre code')).filter(
    (el) => el.dataset.highlighted !== 'yes',
  )
  if (blocks.length === 0) return () => {}

  let cancelled = false
  let timerId: number | null = null

  const langsNeeded = new Set<string>()
  let needsFallback = false
  for (const el of blocks) {
    const lang = detectBlockLanguage(el)
    if (lang && LANGUAGE_LOADERS[lang]) {
      langsNeeded.add(lang)
    } else if (!lang) {
      needsFallback = true
    }
  }
  if (needsFallback) {
    for (const fl of FALLBACK_LANGUAGES) langsNeeded.add(fl)
  }

  void (async () => {
    const hljs = await getHljsCore()
    if (cancelled) return
    await Promise.allSettled(Array.from(langsNeeded).map((lang) => ensureLanguage(hljs, lang)))
    if (cancelled) return

    let idx = 0
    let highlightedAny = false
    const processChunk = () => {
      timerId = null
      if (cancelled) return
      const deadline = performance.now() + 8
      while (idx < blocks.length) {
        if (cancelled) return
        const el = blocks[idx++]
        if (el.dataset.highlighted === 'yes' || !el.isConnected) continue
        try {
          hljs.highlightElement(el)
          highlightedAny = true
        } catch {
          // ignore unhighlightable blocks
        }
        if (idx < blocks.length && performance.now() >= deadline) {
          timerId = window.setTimeout(processChunk, 0)
          return
        }
      }
      if (!cancelled && highlightedAny) {
        onComplete?.()
      }
    }

    processChunk()
  })().catch(() => {
    // ignore lazy highlight loading errors
  })

  return () => {
    cancelled = true
    if (timerId !== null) {
      window.clearTimeout(timerId)
      timerId = null
    }
  }
}
