// FeedWeir PWA Service Worker: offline app shell + generation-gated multi-user-isolated read-only cache.
const SHELL_CACHE = 'feedweir-shell-v1'
const DATA_CACHE = 'feedweir-data-v1'
const SHELL_ASSETS = [
  '/',
  '/index.html',
  '/manifest.webmanifest',
  '/icon.svg',
  '/icon-192.png',
  '/icon-512.png',
]

// Monotonically incremented whenever auth changes or cache is purged so in-flight responses
// from a previous session can never repopulate DATA_CACHE after logout/account switch.
let cacheEpoch = 0

async function purgeUserDataCache() {
  cacheEpoch += 1
  await caches.delete(DATA_CACHE)
}

function isReadOnlyCacheableAPI(pathname) {
  if (pathname === '/api/sync/bootstrap') return true
  if (pathname === '/api/entries') return true
  if (/^\/api\/entries\/\d+$/.test(pathname)) return true
  if (pathname === '/api/feeds') return true
  if (pathname === '/api/folders') return true
  if (pathname === '/api/tags') return true
  if (pathname.startsWith('/api/media/asset/')) return true
  return false
}

self.addEventListener('install', (event) => {
  event.waitUntil(
    caches
      .open(SHELL_CACHE)
      .then((cache) => cache.addAll(SHELL_ASSETS))
      .then(() => self.skipWaiting()),
  )
})

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) =>
        Promise.all(
          keys
            .filter((k) => k.startsWith('feedweir-') && k !== SHELL_CACHE && k !== DATA_CACHE)
            .map((k) => caches.delete(k)),
        ),
      )
      .then(() => self.clients.claim()),
  )
})

self.addEventListener('message', (event) => {
  if (event.data && event.data.type === 'CLEAR_USER_CACHE') {
    event.waitUntil(purgeUserDataCache())
  }
})

self.addEventListener('fetch', (event) => {
  const req = event.request

  let url
  try {
    url = new URL(req.url)
  } catch {
    return
  }
  if (url.origin !== self.location.origin) return

  // Always purge per-user cached data on login/logout/setup mutations (including cross-tab account switches).
  if (
    req.method !== 'GET' &&
    (url.pathname === '/api/auth/logout' ||
      url.pathname === '/api/auth/login' ||
      url.pathname === '/api/auth/setup')
  ) {
    event.respondWith(
      (async () => {
        await purgeUserDataCache()
        return fetch(req)
      })(),
    )
    return
  }

  if (req.method !== 'GET') return

  // Immutable Vite build assets: cache-first
  if (url.pathname.startsWith('/assets/')) {
    event.respondWith(
      caches.open(SHELL_CACHE).then(async (cache) => {
        const cached = await cache.match(req)
        if (cached) return cached
        const res = await fetch(req)
        if (res.ok) {
          cache.put(req, res.clone())
        }
        return res
      }),
    )
    return
  }

  // SPA navigation / HTML shell: network-first with offline fallback
  if (req.mode === 'navigate' || url.pathname === '/' || url.pathname === '/index.html') {
    event.respondWith(
      fetch(req)
        .then(async (res) => {
          if (res.ok) {
            const cache = await caches.open(SHELL_CACHE)
            cache.put('/index.html', res.clone())
          }
          return res
        })
        .catch(async () => {
          const cache = await caches.open(SHELL_CACHE)
          return (await cache.match('/index.html')) || (await cache.match('/')) || Response.error()
        }),
    )
    return
  }

  // Auth status is never cached, but an explicit authenticated:false response purges stale user data.
  if (url.pathname === '/api/auth/status') {
    event.respondWith(
      fetch(req).then(async (res) => {
        if (res.ok) {
          try {
            const data = await res.clone().json()
            if (data && data.authenticated === false) {
              await purgeUserDataCache()
            }
          } catch {
            // ignore non-JSON responses
          }
        }
        return res
      }),
    )
    return
  }

  // Allowlisted read-only user API GET endpoints only; settings/exports/backups/mcp are never intercepted.
  if (url.pathname.startsWith('/api/')) {
    if (!isReadOnlyCacheableAPI(url.pathname)) return
    const reqEpoch = cacheEpoch
    event.respondWith(
      fetch(req)
        .then(async (res) => {
          if (res.status === 401 || res.status === 403) {
            await purgeUserDataCache()
            return res
          }
          if (res.ok && reqEpoch === cacheEpoch) {
            const cache = await caches.open(DATA_CACHE)
            if (reqEpoch === cacheEpoch) {
              await cache.put(req, res.clone())
            }
          }
          return res
        })
        .catch(async () => {
          const cache = await caches.open(DATA_CACHE)
          const cached = await cache.match(req)
          if (cached) return cached
          return new Response(JSON.stringify({ error: '当前离线且无本地缓存' }), {
            status: 503,
            headers: { 'Content-Type': 'application/json; charset=utf-8' },
          })
        }),
    )
  }
})
