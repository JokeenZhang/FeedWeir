export async function copyTextFromAsync(loadText: () => Promise<string>): Promise<void> {
  let textPromise: Promise<string> | null = null
  const getTextOnce = () => {
    if (!textPromise) {
      textPromise = loadText()
    }
    return textPromise
  }

  // Prefer ClipboardItem with a pending Promise so Safari / WKWebView keep the user activation gesture.
  if (
    typeof navigator !== 'undefined' &&
    typeof ClipboardItem !== 'undefined' &&
    typeof navigator.clipboard?.write === 'function' &&
    (typeof window === 'undefined' || window.isSecureContext !== false)
  ) {
    try {
      const p = getTextOnce()
      const item = new ClipboardItem({
        'text/plain': p.then((txt) => new Blob([txt], { type: 'text/plain;charset=utf-8' })),
      })
      await navigator.clipboard.write([item])
      return
    } catch {
      // Fall through to resolve the cached promise and try writeText / execCommand fallback.
    }
  }

  // If loadText() itself rejected, rethrow immediately instead of masking the network/API error.
  const text = await getTextOnce()
  await copyTextWithFallback(text)
}

export async function copyTextWithFallback(text: string): Promise<void> {
  if (
    typeof navigator !== 'undefined' &&
    typeof navigator.clipboard?.writeText === 'function' &&
    (typeof window === 'undefined' || window.isSecureContext !== false)
  ) {
    try {
      await navigator.clipboard.writeText(text)
      return
    } catch {
      // Fall through to execCommand fallback.
    }
  }
  if (typeof document !== 'undefined' && typeof document.execCommand === 'function') {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.setAttribute('readonly', '')
    ta.style.position = 'fixed'
    ta.style.top = '-9999px'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.focus()
    ta.select()
    ta.setSelectionRange(0, text.length)
    let copied: boolean
    try {
      copied = document.execCommand('copy')
    } finally {
      ta.remove()
    }
    if (copied) {
      return
    }
  }
  throw new Error('当前环境禁止写入剪贴板，请改用「下载 .md」保存')
}

export function extractFilenameFromContentDisposition(headerValue: string | null, fallback: string): string {
  if (!headerValue) return fallback
  const utf8Match = /filename\*\s*=\s*UTF-8''([^;]+)/i.exec(headerValue)
  if (utf8Match && utf8Match[1]) {
    try {
      const decoded = decodeURIComponent(utf8Match[1].trim().replace(/^"|"$/g, ''))
      if (decoded) return decoded
    } catch {
      // Fallback to basic filename parameter below.
    }
  }
  const basicMatch = /filename\s*=\s*"?([^";]+)"?/i.exec(headerValue)
  if (basicMatch && basicMatch[1]) {
    const cleaned = basicMatch[1].trim()
    if (cleaned) return cleaned
  }
  return fallback
}
