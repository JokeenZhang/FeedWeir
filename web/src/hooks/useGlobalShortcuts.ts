import { useEffect, useRef } from 'react'

/**
 * Registers a window keydown handler whose latest closure is read via ref
 * so listeners are attached once without stale-closure drift.
 */
export function useGlobalShortcuts(handler: (e: KeyboardEvent) => void): void {
  const handlerRef = useRef(handler)
  handlerRef.current = handler

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => handlerRef.current(e)
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [])
}
