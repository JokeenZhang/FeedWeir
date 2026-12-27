import { useCallback, useRef, useState } from 'react'
import type { ReadMode } from '../types'
import { getLocalDeviceIdentity } from '../utils/handoff'

export interface PendingHandoffTarget {
  entryId: number
  ratio?: number
  quote?: string
  seq: number
}

export interface HandoffBannerState {
  entryId: number
  entryTitle: string
  deviceLabel: string
  scrollRatio: number
  readMode?: ReadMode
  updatedAt: number
}

export const HANDOFF_DISMISSED_TS_KEY = 'feedweir.handoff_dismissed_ts'

function loadDismissedHandoffTs(): number {
  try {
    const raw = window.localStorage.getItem(HANDOFF_DISMISSED_TS_KEY)
    const parsed = raw ? Number(raw) : 0
    return Number.isFinite(parsed) && parsed > 0 ? parsed : 0
  } catch {
    return 0
  }
}

export function useReadingProgressAndHandoff() {
  const [pendingHandoffTarget, setPendingHandoffTarget] = useState<PendingHandoffTarget | null>(null)
  const handoffSeqRef = useRef(0)
  const deviceIdentityRef = useRef(getLocalDeviceIdentity())
  const lastReadingProgressRef = useRef<{ entryId: number; ratio: number; mode: ReadMode }>({
    entryId: 0,
    ratio: 0,
    mode: 'feed',
  })
  const dismissedHandoffTsRef = useRef<number>(loadDismissedHandoffTs())
  const [handoffBanner, setHandoffBanner] = useState<HandoffBannerState | null>(null)
  const pendingDeepLinkRef = useRef<string | null>(null)
  const collapsedFoldersTimerRef = useRef<number | null>(null)
  const workspaceSaveTimerRef = useRef<number | null>(null)
  const lastSavedWorkspaceKeyRef = useRef('')

  const clearWorkspaceSyncTimers = useCallback(() => {
    if (collapsedFoldersTimerRef.current !== null) {
      window.clearTimeout(collapsedFoldersTimerRef.current)
      collapsedFoldersTimerRef.current = null
    }
    if (workspaceSaveTimerRef.current !== null) {
      window.clearTimeout(workspaceSaveTimerRef.current)
      workspaceSaveTimerRef.current = null
    }
  }, [])

  return {
    pendingHandoffTarget,
    setPendingHandoffTarget,
    handoffSeqRef,
    deviceIdentityRef,
    lastReadingProgressRef,
    dismissedHandoffTsRef,
    handoffBanner,
    setHandoffBanner,
    pendingDeepLinkRef,
    collapsedFoldersTimerRef,
    workspaceSaveTimerRef,
    lastSavedWorkspaceKeyRef,
    clearWorkspaceSyncTimers,
  }
}
