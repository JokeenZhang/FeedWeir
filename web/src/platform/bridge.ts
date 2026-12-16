export interface ServerProfile {
  id: string
  name: string
  localUrl: string
  remoteUrl: string
  activeUrl: string
  username: string
  token: string
}

export interface DesktopConfig {
  activeProfileId: string
  profiles: ServerProfile[]
}

export interface ProbeResult {
  url: string
  latencyMs: number
  source: 'local' | 'remote'
}

interface TauriInternals {
  invoke?: <T>(cmd: string, args?: Record<string, unknown>) => Promise<T>
}

interface DesktopHttpResponse {
  status: number
  body: string
  contentType: string
}

let activeBaseURL = ''
let activeToken = ''
let onDownloadUnauthorized: (() => void) | null = null

export function setDownloadUnauthorizedHandler(cb: (() => void) | null): void {
  onDownloadUnauthorized = cb
}

function getTauriInvoke(): (<T>(cmd: string, args?: Record<string, unknown>) => Promise<T>) | null {
  if (typeof window === 'undefined') return null
  const internals = (window as unknown as { __TAURI_INTERNALS__?: TauriInternals }).__TAURI_INTERNALS__
  return typeof internals?.invoke === 'function' ? internals.invoke : null
}

export function isDesktopApp(): boolean {
  return getTauriInvoke() !== null
}

export function isMacDesktopApp(): boolean {
  if (!isDesktopApp() || typeof navigator === 'undefined') return false
  return /mac/i.test(navigator.platform || navigator.userAgent || '')
}

async function invokeTauri<T>(cmd: string, args?: Record<string, unknown>): Promise<T> {
  const fn = getTauriInvoke()
  if (!fn) {
    throw new Error('当前不在桌面端运行环境')
  }
  return fn<T>(cmd, args)
}

export function normalizeServerURL(raw: string): string {
  const trimmed = raw.trim().replace(/\/+$/, '')
  if (!trimmed) return ''
  try {
    const u = new URL(trimmed)
    if (u.protocol === 'http:' || u.protocol === 'https:') {
      return `${u.protocol}//${u.host}${u.pathname === '/' ? '' : u.pathname}`.replace(/\/+$/, '')
    }
  } catch {
    // invalid URL
  }
  return ''
}

export function getActiveConnection(): { baseUrl: string; token: string } {
  return { baseUrl: activeBaseURL, token: activeToken }
}

export async function syncActiveConnection(baseUrl: string, token: string): Promise<void> {
  activeBaseURL = normalizeServerURL(baseUrl)
  activeToken = token.trim()
  if (isDesktopApp()) {
    await invokeTauri('set_active_connection', {
      baseUrl: activeBaseURL,
      token: activeToken,
    })
  }
}

export async function loadDesktopConfig(): Promise<DesktopConfig> {
  if (!isDesktopApp()) {
    return { activeProfileId: '', profiles: [] }
  }
  try {
    window.localStorage.removeItem('feedweir_desktop_config_v1')
  } catch {
    // ignore storage cleanup failure
  }
  const cfg = await invokeTauri<DesktopConfig>('load_desktop_config')
  if (cfg && Array.isArray(cfg.profiles)) {
    return cfg
  }
  return { activeProfileId: '', profiles: [] }
}

export async function saveDesktopConfig(cfg: DesktopConfig): Promise<void> {
  if (!isDesktopApp()) return
  await invokeTauri('save_desktop_config', { config: cfg })
}

export async function probeServer(localUrl: string, remoteUrl: string): Promise<ProbeResult> {
  return invokeTauri<ProbeResult>('desktop_probe_server', {
    localUrl: normalizeServerURL(localUrl),
    remoteUrl: normalizeServerURL(remoteUrl),
  })
}

export function getDesktopClientName(): string {
  if (typeof navigator === 'undefined') return 'FeedWeir Desktop'
  const plat = (navigator.platform || '').trim()
  return plat ? `FeedWeir Desktop (${plat})` : 'FeedWeir Desktop'
}

function arrayBufferToBase64(buf: ArrayBuffer): string {
  const bytes = new Uint8Array(buf)
  const chunkSize = 0x8000
  let binary = ''
  for (let i = 0; i < bytes.length; i += chunkSize) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunkSize))
  }
  return btoa(binary)
}

const textDecoder = new TextDecoder()

function decodeDesktopHttpFrame(raw: ArrayBuffer | Uint8Array | DesktopHttpResponse): {
  status: number
  contentType: string
  bodyBytes: Uint8Array | string
} {
  if (!(raw instanceof ArrayBuffer) && !(raw instanceof Uint8Array)) {
    return {
      status: raw.status,
      contentType: raw.contentType,
      bodyBytes: raw.body,
    }
  }
  const bytes = raw instanceof Uint8Array ? raw : new Uint8Array(raw)
  if (bytes.byteLength < 4) {
    throw new Error('桌面端响应帧格式无效')
  }
  const headerLen =
    ((bytes[0] << 24) >>> 0) + (bytes[1] << 16) + (bytes[2] << 8) + bytes[3]
  if (4 + headerLen > bytes.byteLength) {
    throw new Error('桌面端响应头长度越界')
  }
  const header = JSON.parse(textDecoder.decode(bytes.subarray(4, 4 + headerLen))) as {
    status: number
    contentType?: string
  }
  return {
    status: header.status,
    contentType: header.contentType ?? '',
    bodyBytes: bytes.subarray(4 + headerLen),
  }
}

export async function desktopFetch(path: string, init?: RequestInit): Promise<Response> {
  if (!activeBaseURL) {
    throw new Error('请先配置并连接 FeedWeir 服务器')
  }
  const method = (init?.method || 'GET').toUpperCase()
  const headers: Record<string, string> = {}
  if (init?.headers) {
    if (init.headers instanceof Headers) {
      init.headers.forEach((v, k) => {
        headers[k] = v
      })
    } else if (Array.isArray(init.headers)) {
      for (const [k, v] of init.headers) {
        headers[k] = v
      }
    } else {
      Object.assign(headers, init.headers as Record<string, string>)
    }
  }

  let bodyStr: string | undefined
  let uploadFile: { fieldName: string; fileName: string; contentType: string; base64: string } | undefined

  if (init?.body instanceof FormData) {
    for (const [k, v] of init.body.entries()) {
      if (v instanceof File) {
        const ab = await v.arrayBuffer()
        uploadFile = {
          fieldName: k,
          fileName: v.name || 'upload.opml',
          contentType: v.type || 'application/octet-stream',
          base64: arrayBufferToBase64(ab),
        }
        break
      }
    }
  } else if (typeof init?.body === 'string') {
    bodyStr = init.body
  }

  const rawResp = await invokeTauri<ArrayBuffer | Uint8Array | DesktopHttpResponse>('desktop_http_request', {
    request: {
      path,
      method,
      headers,
      body: bodyStr ?? null,
      uploadFile: uploadFile ?? null,
    },
  })
  const res = decodeDesktopHttpFrame(rawResp)

  if (res.status === 204 || res.status === 304) {
    return new Response(null, { status: res.status })
  }
  const bodyInit: BodyInit =
    typeof res.bodyBytes === 'string'
      ? res.bodyBytes
      : (res.bodyBytes.slice().buffer as ArrayBuffer)
  return new Response(bodyInit, {
    status: res.status,
    headers: res.contentType ? { 'Content-Type': res.contentType } : undefined,
  })
}

export function isRelativeMediaPath(path: string): boolean {
  return path.startsWith('/api/media/asset/') || path.startsWith('/api/media/proxy?')
}

export function isInternalMediaProtocolURL(url: string): boolean {
  const lower = url.trim().toLowerCase()
  return (
    lower.startsWith('feedweir-media://') ||
    lower.startsWith('http://feedweir-media.localhost/') ||
    lower.startsWith('https://feedweir-media.localhost/') ||
    isRelativeMediaPath(lower)
  )
}

export function resolveMediaURL(path: string): string {
  if (!path || !isDesktopApp()) {
    return path
  }
  if (!isRelativeMediaPath(path)) {
    return path
  }
  const isWindows = typeof navigator !== 'undefined' && /windows/i.test(navigator.userAgent || '')
  return isWindows ? `http://feedweir-media.localhost${path}` : `feedweir-media://localhost${path}`
}

export function openExternalURL(url: string): void {
  if (!url) return
  if (isDesktopApp()) {
    void invokeTauri('desktop_open_external', { url }).catch(() => {
      window.open(url, '_blank', 'noopener,noreferrer')
    })
    return
  }
  window.open(url, '_blank', 'noopener,noreferrer')
}

export function handleExternalAnchorClick(
  e: { preventDefault: () => void; stopPropagation?: () => void },
  url: string,
): void {
  if (isDesktopApp() && url) {
    e.preventDefault()
    e.stopPropagation?.()
    openExternalURL(url)
  }
}

export async function downloadAuthenticatedFile(path: string, suggestedFilename: string): Promise<boolean> {
  if (!isDesktopApp()) return false
  try {
    return await invokeTauri<boolean>('desktop_download_file', {
      path,
      suggestedFilename,
    })
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err)
    if (msg.includes('HTTP 401')) {
      onDownloadUnauthorized?.()
    }
    throw err
  }
}

export function updateUnreadBadge(count: number): void {
  const safeCount = Math.max(0, Math.floor(count || 0))
  document.title = safeCount > 0 ? `(${safeCount}) 讯堰 FeedWeir` : '讯堰 FeedWeir'
  if (isDesktopApp()) {
    void invokeTauri('desktop_set_badge', { count: safeCount }).catch(() => {
      // ignore tray/badge errors
    })
  }
}

export function syncNativeTheme(theme: string): void {
  if (isDesktopApp()) {
    void invokeTauri('desktop_set_theme', { theme }).catch(() => {
      // ignore window theme sync errors
    })
  }
}
