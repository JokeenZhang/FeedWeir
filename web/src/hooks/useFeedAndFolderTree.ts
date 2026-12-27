import { useCallback, useRef, useState } from 'react'
import type { Feed, Folder, RefreshStatus, Tag } from '../types'

export function useFeedAndFolderTree() {
  const [folders, setFolders] = useState<Folder[]>([])
  const [feeds, setFeeds] = useState<Feed[]>([])
  const [tags, setTags] = useState<Tag[]>([])
  const [totalUnread, setTotalUnread] = useState(0)
  const [pinnedUnread, setPinnedUnread] = useState(0)
  const [readLaterCount, setReadLaterCount] = useState(0)
  const [annotationsCount, setAnnotationsCount] = useState(0)
  const annotationsCountRef = useRef(annotationsCount)
  annotationsCountRef.current = annotationsCount
  const [focusFeedRequest, setFocusFeedRequest] = useState<{ seq: number; feedId: number } | null>(null)
  const pendingAutoOpenFeedIdRef = useRef<number | null>(null)
  const [refreshStatus, setRefreshStatus] = useState<RefreshStatus | null>(null)
  const refreshStatusRef = useRef<RefreshStatus | null>(null)
  refreshStatusRef.current = refreshStatus
  const [refreshSummary, setRefreshSummary] = useState<{ text: string; target: 'sidebar' | 'list' } | null>(null)
  const [singleRefreshTarget, setSingleRefreshTarget] = useState<'sidebar' | 'list' | null>(null)
  const refreshPollTimerRef = useRef<number | null>(null)
  const refreshSummaryTimerRef = useRef<number | null>(null)
  const refreshLastSyncCompletedRef = useRef(0)
  const refreshLastSyncNewEntriesRef = useRef(0)
  const refreshPollSeqRef = useRef(0)
  const refreshBootCheckedRef = useRef(false)

  const clearRefreshProgressTimers = useCallback(() => {
    refreshPollSeqRef.current += 1
    if (refreshPollTimerRef.current !== null) {
      window.clearTimeout(refreshPollTimerRef.current)
      refreshPollTimerRef.current = null
    }
    if (refreshSummaryTimerRef.current !== null) {
      window.clearTimeout(refreshSummaryTimerRef.current)
      refreshSummaryTimerRef.current = null
    }
  }, [])

  const showRefreshSummary = useCallback((text: string, target: 'sidebar' | 'list' = 'sidebar') => {
    if (refreshSummaryTimerRef.current !== null) {
      window.clearTimeout(refreshSummaryTimerRef.current)
    }
    setRefreshSummary({ text, target })
    refreshSummaryTimerRef.current = window.setTimeout(() => {
      refreshSummaryTimerRef.current = null
      setRefreshSummary(null)
    }, 3500)
  }, [])

  return {
    folders,
    setFolders,
    feeds,
    setFeeds,
    tags,
    setTags,
    totalUnread,
    setTotalUnread,
    pinnedUnread,
    setPinnedUnread,
    readLaterCount,
    setReadLaterCount,
    annotationsCount,
    setAnnotationsCount,
    annotationsCountRef,
    focusFeedRequest,
    setFocusFeedRequest,
    pendingAutoOpenFeedIdRef,
    refreshStatus,
    setRefreshStatus,
    refreshStatusRef,
    refreshSummary,
    setRefreshSummary,
    singleRefreshTarget,
    setSingleRefreshTarget,
    refreshPollTimerRef,
    refreshSummaryTimerRef,
    refreshLastSyncCompletedRef,
    refreshLastSyncNewEntriesRef,
    refreshPollSeqRef,
    refreshBootCheckedRef,
    clearRefreshProgressTimers,
    showRefreshSummary,
  }
}
