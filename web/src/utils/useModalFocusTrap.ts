import { type RefObject, useEffect } from 'react'

const FOCUSABLE_SELECTOR = [
  'a[href]',
  'button:not([disabled])',
  'input:not([disabled]):not([type="hidden"])',
  'select:not([disabled])',
  'textarea:not([disabled])',
  '[tabindex]:not([tabindex="-1"])',
].join(', ')

function getFocusableElements(container: HTMLElement): HTMLElement[] {
  return Array.from(container.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)).filter(
    (el) => el.offsetParent !== null || el === document.activeElement,
  )
}

interface TrapEntry {
  token: symbol
  prevFocused: HTMLElement | null
  fallbackFocused: HTMLElement | null
  openedViaKeyboard: boolean
  fallbackOpenedViaKeyboard: boolean
}

const activeTraps: TrapEntry[] = []

// Track whether the most recent user interaction was keyboard-driven so
// mouse-triggered modals do not leave a stale :focus-visible ring on icon buttons.
let lastInputWasKeyboard = false
let inputModalityListenersBound = false

function ensureInputModalityTracking(): void {
  if (inputModalityListenersBound || typeof document === 'undefined') return
  inputModalityListenersBound = true
  document.addEventListener(
    'keydown',
    (e) => {
      if (e.key === 'Shift' || e.key === 'Control' || e.key === 'Alt' || e.key === 'Meta') return
      lastInputWasKeyboard = true
    },
    true,
  )
  const markPointer = () => {
    lastInputWasKeyboard = false
  }
  document.addEventListener('pointerdown', markPointer, true)
  document.addEventListener('mousedown', markPointer, true)
}

export function useModalFocusTrap(ref: RefObject<HTMLElement | null>, active: boolean): void {
  useEffect(() => {
    ensureInputModalityTracking()
    if (!active) return
    const token = Symbol('modal-trap')
    const prevFocused = document.activeElement instanceof HTMLElement ? document.activeElement : null
    let prevHadVisibleFocus = false
    try {
      prevHadVisibleFocus = Boolean(prevFocused?.matches(':focus-visible'))
    } catch {
      // ignore if :focus-visible selector is unsupported
    }
    const openedViaKeyboard = lastInputWasKeyboard || prevHadVisibleFocus
    const entry: TrapEntry = {
      token,
      prevFocused,
      fallbackFocused: null,
      openedViaKeyboard,
      fallbackOpenedViaKeyboard: false,
    }
    activeTraps.push(entry)
    const container = ref.current

    const raf = window.requestAnimationFrame(() => {
      if (activeTraps[activeTraps.length - 1]?.token !== token) return
      const root = ref.current
      if (!root) return
      if (!root.contains(document.activeElement)) {
        const focusables = getFocusableElements(root)
        if (focusables.length > 0) {
          focusables[0].focus()
        } else {
          if (!root.hasAttribute('tabindex')) {
            root.setAttribute('tabindex', '-1')
          }
          root.focus()
        }
      }
    })

    const onKeyDown = (e: KeyboardEvent) => {
      if (activeTraps[activeTraps.length - 1]?.token !== token) return
      if (e.key !== 'Tab' || !ref.current) return
      const root = ref.current
      const focusables = getFocusableElements(root)
      if (focusables.length === 0) {
        e.preventDefault()
        return
      }
      const first = focusables[0]
      const last = focusables[focusables.length - 1]
      const activeEl = document.activeElement
      if (e.shiftKey) {
        if (!activeEl || !root.contains(activeEl) || activeEl === first) {
          e.preventDefault()
          last.focus()
        }
      } else if (!activeEl || !root.contains(activeEl) || activeEl === last) {
        e.preventDefault()
        first.focus()
      }
    }

    document.addEventListener('keydown', onKeyDown, true)
    return () => {
      window.cancelAnimationFrame(raf)
      document.removeEventListener('keydown', onKeyDown, true)
      const idx = activeTraps.findIndex((t) => t.token === token)
      if (idx !== -1) {
        activeTraps.splice(idx, 1)
      }
      const activeEl = document.activeElement
      const shouldRestore =
        activeTraps.length === 0 ||
        !activeEl ||
        activeEl === document.body ||
        Boolean(container && container.contains(activeEl))
      const usePrevTarget = Boolean(prevFocused && prevFocused.isConnected && container !== prevFocused)
      const useFallbackTarget =
        !usePrevTarget &&
        Boolean(entry.fallbackFocused && entry.fallbackFocused.isConnected && container !== entry.fallbackFocused)
      const restoreTarget = usePrevTarget ? prevFocused : useFallbackTarget ? entry.fallbackFocused : null
      const effectiveOpenedViaKeyboard = usePrevTarget
        ? entry.openedViaKeyboard
        : useFallbackTarget
          ? entry.fallbackOpenedViaKeyboard
          : false
      if (!shouldRestore && activeTraps.length > 0 && restoreTarget) {
        const nextTop = activeTraps[activeTraps.length - 1]
        if (!nextTop.fallbackFocused) {
          nextTop.fallbackFocused = restoreTarget
          nextTop.fallbackOpenedViaKeyboard = effectiveOpenedViaKeyboard
        }
      }
      const allowFocusRestore = effectiveOpenedViaKeyboard && lastInputWasKeyboard
      if (shouldRestore && restoreTarget && allowFocusRestore) {
        try {
          restoreTarget.focus()
        } catch {
          // ignore if element cannot receive focus
        }
      } else if (restoreTarget && restoreTarget === document.activeElement) {
        restoreTarget.blur()
      }
    }
  }, [ref, active])
}
