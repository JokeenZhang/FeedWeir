import { isDesktopApp } from '../platform/bridge'
import { clientLog } from './logger'

const USER_DATA_CACHE_PREFIX = 'feedweir-data-'

// Register the PWA Service Worker only in production web browsers (never inside the Tauri desktop shell).
export function registerServiceWorker(): void {
  if (isDesktopApp() || !import.meta.env.PROD) return
  if (typeof navigator === 'undefined' || !('serviceWorker' in navigator)) return
  window.addEventListener('load', () => {
    void navigator.serviceWorker.register('/sw.js', { scope: '/' }).catch((err) => {
      clientLog.warn('pwa', `service worker registration failed: ${(err as Error)?.message || err}`)
    })
  })
}

// Purge cached per-user API responses on logout, auth expiry, or server switch.
export async function clearOfflineUserCaches(): Promise<void> {
  if (typeof window === 'undefined') return
  try {
    if ('serviceWorker' in navigator) {
      const msg = { type: 'CLEAR_USER_CACHE' }
      navigator.serviceWorker.controller?.postMessage(msg)
      const reg = await navigator.serviceWorker.getRegistration('/')
      reg?.active?.postMessage(msg)
    }
  } catch (err) {
    clientLog.warn('pwa', `failed to notify service worker to clear cache: ${(err as Error)?.message || err}`)
  }

  try {
    if ('caches' in window) {
      const keys = await window.caches.keys()
      await Promise.all(
        keys.filter((k) => k.startsWith(USER_DATA_CACHE_PREFIX)).map((k) => window.caches.delete(k)),
      )
    }
  } catch (err) {
    clientLog.warn('pwa', `failed to delete offline data cache: ${(err as Error)?.message || err}`)
  }
}
