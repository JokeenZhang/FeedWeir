import { useCallback, useRef, useState } from 'react'

export interface ToastState {
  kind: 'error' | 'info'
  message: string
}

export interface UndoToastState {
  token: number
  message: string
  entryIds: number[]
  expectedCount: number
  undoing: boolean
  error?: string
}

export function useToastAndUndo() {
  const [toast, setToast] = useState<ToastState | null>(null)
  const toastTimerRef = useRef<number | null>(null)
  const [undoToast, setUndoToast] = useState<UndoToastState | null>(null)
  const undoToastRef = useRef<UndoToastState | null>(null)
  undoToastRef.current = undoToast
  const undoToastTimerRef = useRef<number | null>(null)
  const undoToastStartedAtRef = useRef(0)
  const undoToastRemainingRef = useRef(8000)
  const undoToastPausedRef = useRef(false)
  const undoToastTokenRef = useRef(0)

  const clearToastTimer = useCallback(() => {
    if (toastTimerRef.current !== null) {
      window.clearTimeout(toastTimerRef.current)
      toastTimerRef.current = null
    }
  }, [])

  const clearUndoToastTimer = useCallback(() => {
    if (undoToastTimerRef.current !== null) {
      window.clearTimeout(undoToastTimerRef.current)
      undoToastTimerRef.current = null
    }
  }, [])

  const dismissUndoToast = useCallback(() => {
    clearUndoToastTimer()
    undoToastPausedRef.current = false
    undoToastRemainingRef.current = 8000
    setUndoToast(null)
  }, [clearUndoToastTimer])

  const scheduleUndoToastTimer = useCallback(
    (token: number, durationMs: number) => {
      clearUndoToastTimer()
      undoToastStartedAtRef.current = Date.now()
      undoToastRemainingRef.current = durationMs
      undoToastTimerRef.current = window.setTimeout(() => {
        undoToastTimerRef.current = null
        undoToastPausedRef.current = false
        setUndoToast((cur) => (cur && cur.token === token && !cur.undoing ? null : cur))
      }, durationMs)
    },
    [clearUndoToastTimer],
  )

  const openUndoToast = useCallback(
    (entryIds: number[], message: string) => {
      const token = ++undoToastTokenRef.current
      undoToastPausedRef.current = false
      setUndoToast({
        token,
        message,
        entryIds,
        expectedCount: entryIds.length,
        undoing: false,
      })
      scheduleUndoToastTimer(token, 8000)
    },
    [scheduleUndoToastTimer],
  )

  const pauseUndoToast = useCallback(() => {
    if (undoToastPausedRef.current || undoToastTimerRef.current === null) return
    const elapsed = Date.now() - undoToastStartedAtRef.current
    undoToastRemainingRef.current = Math.max(0, undoToastRemainingRef.current - elapsed)
    undoToastPausedRef.current = true
    clearUndoToastTimer()
  }, [clearUndoToastTimer])

  const resumeUndoToast = useCallback(() => {
    if (!undoToastPausedRef.current) return
    undoToastPausedRef.current = false
    const token = undoToastTokenRef.current
    const rem = undoToastRemainingRef.current
    if (rem <= 0) {
      setUndoToast((cur) => (cur && cur.token === token && !cur.undoing ? null : cur))
      return
    }
    const cur = undoToastRef.current
    if (cur && cur.token === token && !cur.undoing) {
      scheduleUndoToastTimer(token, rem)
    }
  }, [scheduleUndoToastTimer])

  const showToast = useCallback(
    (kind: 'error' | 'info', message: string, durationMs: number) => {
      clearToastTimer()
      setToast({ kind, message })
      toastTimerRef.current = window.setTimeout(() => {
        toastTimerRef.current = null
        setToast((cur) => (cur && cur.kind === kind && cur.message === message ? null : cur))
      }, durationMs)
    },
    [clearToastTimer],
  )

  const notifyError = useCallback(
    (err: unknown) => {
      const msg = err instanceof Error ? err.message : String(err)
      showToast('error', msg, 5500)
    },
    [showToast],
  )

  const notifyInfo = useCallback(
    (msg: string) => {
      showToast('info', msg, 3500)
    },
    [showToast],
  )

  return {
    toast,
    setToast,
    clearToastTimer,
    undoToast,
    setUndoToast,
    undoToastRef,
    undoToastTokenRef,
    undoToastPausedRef,
    clearUndoToastTimer,
    dismissUndoToast,
    scheduleUndoToastTimer,
    openUndoToast,
    pauseUndoToast,
    resumeUndoToast,
    showToast,
    notifyError,
    notifyInfo,
  }
}
