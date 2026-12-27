import { useState } from 'react'
import type { ActionDialogConfig } from '../components/ActionDialog'
import type { GlobalSearchTab } from '../components/GlobalSearchModal'
import type { LocateFallbackState } from '../components/LocateFallbackModal'
import type { ShareHandoffModalState } from '../components/ShareHandoffModal'
import type { Feed } from '../types'

export function useModalCoordinator() {
  const [globalSearch, setGlobalSearch] = useState<{ open: boolean; tab: GlobalSearchTab }>({
    open: false,
    tab: 'all',
  })
  const [shareHandoffModal, setShareHandoffModal] = useState<ShareHandoffModalState>(null)
  const [locateFallback, setLocateFallback] = useState<LocateFallbackState | null>(null)
  const [locateFallbackBusy, setLocateFallbackBusy] = useState<'refresh' | 'subscribe' | 'clip' | null>(null)
  const [shortcutsOpen, setShortcutsOpen] = useState(false)
  const [feedbackOpen, setFeedbackOpen] = useState(false)
  const [addFeedOpen, setAddFeedOpen] = useState(false)
  const [addFeedInitialTab, setAddFeedInitialTab] = useState<'feed' | 'clip' | 'opml'>('feed')
  const [editingFeed, setEditingFeed] = useState<Feed | null>(null)
  const [archiveRulesFeed, setArchiveRulesFeed] = useState<Feed | null>(null)
  const [feedHealthOpen, setFeedHealthOpen] = useState(false)
  const [ingestRulesOpen, setIngestRulesOpen] = useState(false)
  const [unsubscribingFeed, setUnsubscribingFeed] = useState<Feed | null>(null)
  const [readerOverlayOpen, setReaderOverlayOpen] = useState(false)
  const [actionDialog, setActionDialog] = useState<ActionDialogConfig | null>(null)

  const hasBlockingModal = Boolean(
    feedbackOpen ||
      globalSearch.open ||
      shareHandoffModal ||
      locateFallback ||
      unsubscribingFeed ||
      editingFeed ||
      archiveRulesFeed ||
      feedHealthOpen ||
      ingestRulesOpen ||
      shortcutsOpen ||
      addFeedOpen ||
      readerOverlayOpen ||
      actionDialog,
  )

  const resetAllModals = () => {
    setGlobalSearch({ open: false, tab: 'all' })
    setShareHandoffModal(null)
    setLocateFallback(null)
    setLocateFallbackBusy(null)
    setShortcutsOpen(false)
    setFeedbackOpen(false)
    setAddFeedOpen(false)
    setAddFeedInitialTab('feed')
    setEditingFeed(null)
    setArchiveRulesFeed(null)
    setFeedHealthOpen(false)
    setIngestRulesOpen(false)
    setUnsubscribingFeed(null)
    setReaderOverlayOpen(false)
    setActionDialog(null)
  }

  return {
    globalSearch,
    setGlobalSearch,
    shareHandoffModal,
    setShareHandoffModal,
    locateFallback,
    setLocateFallback,
    locateFallbackBusy,
    setLocateFallbackBusy,
    shortcutsOpen,
    setShortcutsOpen,
    feedbackOpen,
    setFeedbackOpen,
    addFeedOpen,
    setAddFeedOpen,
    addFeedInitialTab,
    setAddFeedInitialTab,
    editingFeed,
    setEditingFeed,
    archiveRulesFeed,
    setArchiveRulesFeed,
    feedHealthOpen,
    setFeedHealthOpen,
    ingestRulesOpen,
    setIngestRulesOpen,
    unsubscribingFeed,
    setUnsubscribingFeed,
    readerOverlayOpen,
    setReaderOverlayOpen,
    actionDialog,
    setActionDialog,
    hasBlockingModal,
    resetAllModals,
  }
}
