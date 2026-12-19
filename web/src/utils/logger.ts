export type ClientLogLevel = 'debug' | 'info' | 'warn' | 'error'

export interface ClientLogEntry {
  ts: string
  level: ClientLogLevel
  scope: string
  message: string
  reqId?: string
}

const MAX_LOG_ENTRIES = 500
const buffer: ClientLogEntry[] = []
let handlersInstalled = false

const SENSITIVE_KEY_PATTERN =
  '[a-z0-9_.-]*(?:password|passwd|pwd|secret|token|api[_-]?key|apikey|cookie|authorization|sig|signature|session|username|raw_?query|feedweir_session)'

function redactEmbeddedUrl(match: string): string {
  const m = /^((?:https?|socks5h?|socks4a?):\/\/)([^/?#\s"'<>)]+)/i.exec(match)
  if (!m) return '[redacted-url]'
  const scheme = m[1].toLowerCase()
  const authority = m[2]
  const atIdx = authority.lastIndexOf('@')
  const host = atIdx >= 0 ? authority.slice(atIdx + 1) : authority
  if (!host) return '[redacted-url]'
  return `${scheme}${host}`
}

export function redactClientText(raw: string): string {
  if (!raw) return ''
  let out = raw
  // Reduce embedded http(s)/socks URLs to scheme://host (strips userinfo, path, query, fragment).
  out = out.replace(/\b(?:https?|socks5h?|socks4a?):\/\/[^\s"'<>)]+/gi, (match) => {
    const clean = match.replace(/[.,;:}\]]+$/, '')
    const suffix = match.slice(clean.length)
    return `${redactEmbeddedUrl(clean)}${suffix}`
  })
  // Redact Authorization schemes.
  out = out.replace(/\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]+/gi, '$1 [REDACTED]')
  // Redact Cookie / Set-Cookie headers.
  out = out.replace(/\b((?:set-)?cookie)\s*:\s*([^\r\n,"']+)/gi, '$1: [REDACTED]')
  // Redact JSON quoted sensitive keys.
  out = out.replace(new RegExp(`"(${SENSITIVE_KEY_PATTERN})"\\s*:\\s*"([^"]*)"`, 'gi'), '"$1":"[REDACTED]"')
  // Redact quoted and unquoted key=value / key:value pairs.
  out = out.replace(
    new RegExp(`\\b(${SENSITIVE_KEY_PATTERN})\\s*([=:])\\s*(?:"[^"]*"|'[^']*'|[^\\s,;"'&})]+)`, 'gi'),
    '$1$2[REDACTED]',
  )
  out = out.replace(/\bfeedweir_session=[^\s;,"')]+/gi, 'feedweir_session=[REDACTED]')
  return out.length > 1000 ? `${out.slice(0, 1000)}...(truncated)` : out
}

function push(level: ClientLogLevel, scope: string, message: string, reqId?: string): void {
  const entry: ClientLogEntry = {
    ts: new Date().toISOString(),
    level,
    scope: scope || 'app',
    message: redactClientText(message),
    ...(reqId ? { reqId } : {}),
  }
  buffer.push(entry)
  if (buffer.length > MAX_LOG_ENTRIES) {
    buffer.splice(0, buffer.length - MAX_LOG_ENTRIES)
  }
}

export const clientLog = {
  debug: (scope: string, message: string, reqId?: string) => push('debug', scope, message, reqId),
  info: (scope: string, message: string, reqId?: string) => push('info', scope, message, reqId),
  warn: (scope: string, message: string, reqId?: string) => push('warn', scope, message, reqId),
  error: (scope: string, message: string, reqId?: string) => push('error', scope, message, reqId),
}

export function installGlobalErrorHandlers(): void {
  if (handlersInstalled || typeof window === 'undefined') return
  handlersInstalled = true
  window.addEventListener('error', (event) => {
    const loc = event.filename ? ` @ ${redactClientText(event.filename)}` : ''
    clientLog.error('window', `${event.message || 'Unhandled error'}${loc}`)
  })
  window.addEventListener('unhandledrejection', (event) => {
    const reason = event.reason
    const msg = reason instanceof Error ? reason.message : String(reason ?? 'Unhandled rejection')
    clientLog.error('promise', msg)
  })
}

export function getClientLogs(): ClientLogEntry[] {
  return buffer.slice()
}

export function clearClientLogs(): void {
  buffer.length = 0
}

export function formatClientLogsText(extraDesktopLogs?: string): string {
  const header = [
    `# FeedWeir Client Logs (${new Date().toISOString()})`,
    `# User-Agent: ${typeof navigator !== 'undefined' ? navigator.userAgent : 'unknown'}`,
    `# Viewport: ${typeof window !== 'undefined' ? `${window.innerWidth}x${window.innerHeight}` : 'unknown'}`,
    '',
  ]
  const lines = buffer.map((item) => {
    const reqPart = item.reqId ? ` req_id=${item.reqId}` : ''
    return `${item.ts} [${item.level.toUpperCase()}] [${item.scope}]${reqPart} ${item.message}`
  })
  if (lines.length === 0) {
    lines.push('(no frontend log entries)')
  }
  const sections = [...header, '=== Web/UI Buffer ===', ...lines]
  if (extraDesktopLogs && extraDesktopLogs.trim()) {
    sections.push('', '=== Desktop Host (Rust) Logs ===', extraDesktopLogs.trim())
  }
  return `${sections.join('\n')}\n`
}

export function formatRecentErrorsSummary(maxItems = 10): string {
  const errors = buffer.filter((item) => item.level === 'error' || item.level === 'warn')
  if (errors.length === 0) return ''
  return errors
    .slice(-maxItems)
    .map((item) => {
      const reqPart = item.reqId ? ` (req_id=${item.reqId})` : ''
      return `- [${item.ts}] [${item.level.toUpperCase()}/${item.scope}]${reqPart} ${item.message}`
    })
    .join('\n')
}
