import type { MutableRefObject } from 'react'
import type { Entry, EntryAnnotation, EntryLinksResult, ReadMode, SettingsMap } from '../../types'
import type { TocItem } from '../../utils/articleToc'
import { ReaderSidePanelBody, type ReaderSidePanelTab } from '../ReaderSidePanel'

export interface ReaderTocDrawerProps {
  mode: 'docked' | 'floating'
  effectiveSidePanelTab: ReaderSidePanelTab | null
  isDockedPanel: boolean
  panelWidth: number
  savedPanelWidth: number
  panelResizeCleanupRef: MutableRefObject<(() => void) | null>
  setDragPanelWidth: (w: number | null) => void
  onUpdateReadingStyle: (patch: SettingsMap) => void
  effectiveTocEnabled: boolean
  tocEnabled: boolean
  tocItems: TocItem[]
  activeTocId: string | null
  activeAnnotationId: number | null
  entry: Entry
  readMode: ReadMode
  settings: SettingsMap
  annotations: EntryAnnotation[]
  annotationsLoadErr: string
  otherModeAnnotations: EntryAnnotation[]
  otherModeKey: 'feed' | 'fulltext'
  canPinPanel: boolean
  isPanelPinned: boolean
  savingAnnotation: boolean
  entryLinks: EntryLinksResult
  linksLoadErr: string
  savingLink: boolean
  markdownExportState?: { disabled: boolean; reason: string }
  onCopyEntryMarkdown?: (mode: 'full' | 'highlights', readMode: ReadMode) => Promise<boolean> | void
  onTogglePanelPin: () => void
  updateSidePanelTab: (tab: ReaderSidePanelTab | null) => void
  handleSelectTocItem: (item: TocItem) => void
  handleJumpToAnnotation: (ann: EntryAnnotation) => void
  openEditModalForAnnotation: (ann: EntryAnnotation) => void
  handleDeleteAnnotation: (id: number) => Promise<void>
  handleAddAnnotationComment: (annId: number, content: string) => Promise<boolean>
  handleUpdateAnnotationComment: (annId: number, commentId: number, content: string) => Promise<boolean>
  handleDeleteAnnotationComment: (annId: number, commentId: number) => Promise<void>
  loadAnnotationsForEntry: (entryId: number, mode?: 'feed' | 'fulltext') => void
  onChangeReadMode: (mode: ReadMode) => void
  onFetchFulltext: () => void
  handleCreateEntryLink: (targetEntryId: number, note: string) => Promise<boolean>
  handleDeleteEntryLink: (linkId: number) => Promise<void>
  loadLinksForEntry: (entryId: number) => void
  onOpenLinkedEntry?: (entryId: number) => void
}

export function ReaderTocDrawer(props: ReaderTocDrawerProps) {
  const {
    mode,
    effectiveSidePanelTab,
    isDockedPanel,
    panelWidth,
    savedPanelWidth,
    panelResizeCleanupRef,
    setDragPanelWidth,
    onUpdateReadingStyle,
    effectiveTocEnabled,
    tocItems,
    activeTocId,
    activeAnnotationId,
    entry,
    readMode,
    settings,
    annotations,
    annotationsLoadErr,
    otherModeAnnotations,
    otherModeKey,
    canPinPanel,
    isPanelPinned,
    savingAnnotation,
    entryLinks,
    linksLoadErr,
    savingLink,
    markdownExportState,
    onCopyEntryMarkdown,
    onTogglePanelPin,
    updateSidePanelTab,
    handleSelectTocItem,
    handleJumpToAnnotation,
    openEditModalForAnnotation,
    handleDeleteAnnotation,
    handleAddAnnotationComment,
    handleUpdateAnnotationComment,
    handleDeleteAnnotationComment,
    loadAnnotationsForEntry,
    onChangeReadMode,
    onFetchFulltext,
    handleCreateEntryLink,
    handleDeleteEntryLink,
    loadLinksForEntry,
    onOpenLinkedEntry,
  } = props
  if (mode === 'docked') {
    return (
      <>
          {isDockedPanel && effectiveSidePanelTab && (
            <aside
              style={{ width: `${panelWidth}px` }}
              className="relative flex h-full shrink-0 flex-col border-l border-stone-200 bg-white dark:border-zinc-800 dark:bg-zinc-900"
            >
              <div
                role="separator"
                aria-orientation="vertical"
                aria-label="拖拽调整侧栏宽度"
                title="拖拽调整宽度（260~480px）"
                onMouseDown={(e) => {
                  if (e.button !== 0) return
                  e.preventDefault()
                  panelResizeCleanupRef.current?.()
                  const startX = e.clientX
                  const startW = panelWidth
                  let latestW = startW
                  let rafId: number | null = null
                  const prevUserSelect = document.body.style.userSelect
                  const prevCursor = document.body.style.cursor
                  document.body.style.userSelect = 'none'
                  document.body.style.cursor = 'col-resize'
                  const onMove = (ev: MouseEvent) => {
                    latestW = Math.max(260, Math.min(480, Math.round(startW + (startX - ev.clientX))))
                    if (rafId === null) {
                      rafId = window.requestAnimationFrame(() => {
                        rafId = null
                        setDragPanelWidth(latestW)
                      })
                    }
                  }
                  const onUp = () => {
                    cleanup()
                    setDragPanelWidth(null)
                    if (latestW !== savedPanelWidth) {
                      onUpdateReadingStyle({ annotations_panel_width: String(latestW) })
                    }
                  }
                  const cleanup = () => {
                    if (rafId !== null) {
                      window.cancelAnimationFrame(rafId)
                      rafId = null
                    }
                    window.removeEventListener('mousemove', onMove)
                    window.removeEventListener('mouseup', onUp)
                    window.removeEventListener('blur', onUp)
                    document.body.style.userSelect = prevUserSelect
                    document.body.style.cursor = prevCursor
                    panelResizeCleanupRef.current = null
                  }
                  panelResizeCleanupRef.current = cleanup
                  window.addEventListener('mousemove', onMove)
                  window.addEventListener('mouseup', onUp)
                  window.addEventListener('blur', onUp)
                }}
                className="absolute bottom-0 left-0 top-0 z-10 w-1.5 -ml-0.5 cursor-col-resize select-none transition-colors hover:bg-teal-500/40"
              />
              <ReaderSidePanelBody
                activeTab={effectiveSidePanelTab}
                tocEnabled={effectiveTocEnabled}
                tocItems={tocItems}
                activeTocId={activeTocId}
                activeAnnotationId={activeAnnotationId}
                entry={entry}
                annotations={annotations}
                annotationsLoadErr={annotationsLoadErr}
                entryLinks={entryLinks}
                linksLoadErr={linksLoadErr}
                savingLink={savingLink}
                vectorAvailable={settings.vector_available === 'true'}
                otherModeAnnotationsCount={otherModeAnnotations.length}
                otherModeKey={otherModeKey}
                savingAnnotation={savingAnnotation}
                canPinPanel={canPinPanel}
                isPanelPinned={isPanelPinned}
                onSelectTab={(tab) => updateSidePanelTab(tab)}
                onSelectTocItem={handleSelectTocItem}
                onRetryLoad={() => loadAnnotationsForEntry(entry.id)}
                onRetryLinks={() => loadLinksForEntry(entry.id)}
                onSwitchOtherMode={() => {
                  if (otherModeKey === 'fulltext' && !entry.has_fulltext) {
                    onFetchFulltext()
                  } else {
                    onChangeReadMode(otherModeKey)
                  }
                }}
                onTogglePin={onTogglePanelPin}
                onClose={() => updateSidePanelTab(null)}
                onJump={handleJumpToAnnotation}
                onOpenEdit={openEditModalForAnnotation}
                onDelete={(annId) => void handleDeleteAnnotation(annId)}
                onAddComment={handleAddAnnotationComment}
                onUpdateComment={handleUpdateAnnotationComment}
                onDeleteComment={handleDeleteAnnotationComment}
                onCreateLink={handleCreateEntryLink}
                onDeleteLink={handleDeleteEntryLink}
                onOpenLinkedEntry={onOpenLinkedEntry}
                markdownExportState={markdownExportState}
                onCopyHighlightsMarkdown={
                  onCopyEntryMarkdown
                    ? async () => Boolean(await onCopyEntryMarkdown('highlights', readMode))
                    : undefined
                }
              />
            </aside>
          )}
      </>
    )
  }
  return (
    <>
      {/* Unified Floating Drawer (TOC / Annotations mutually exclusive) */}
      {effectiveSidePanelTab && !isDockedPanel && (
        <aside className="absolute bottom-3 right-3 top-14 z-30 flex w-80 max-w-[calc(100vw-1.5rem)] flex-col rounded-2xl border border-stone-200 bg-white shadow-2xl dark:border-zinc-700 dark:bg-zinc-900">
          <ReaderSidePanelBody
            activeTab={effectiveSidePanelTab}
            tocEnabled={effectiveTocEnabled}
            tocItems={tocItems}
            activeTocId={activeTocId}
            activeAnnotationId={activeAnnotationId}
            entry={entry}
            annotations={annotations}
            annotationsLoadErr={annotationsLoadErr}
            entryLinks={entryLinks}
            linksLoadErr={linksLoadErr}
            savingLink={savingLink}
            vectorAvailable={settings.vector_available === 'true'}
            otherModeAnnotationsCount={otherModeAnnotations.length}
            otherModeKey={otherModeKey}
            savingAnnotation={savingAnnotation}
            canPinPanel={canPinPanel && readMode !== 'embed'}
            isPanelPinned={isPanelPinned}
            onSelectTab={(tab) => updateSidePanelTab(tab)}
            onSelectTocItem={handleSelectTocItem}
            onRetryLoad={() => loadAnnotationsForEntry(entry.id)}
            onRetryLinks={() => loadLinksForEntry(entry.id)}
            onSwitchOtherMode={() => {
              if (otherModeKey === 'fulltext' && !entry.has_fulltext) {
                onFetchFulltext()
              } else {
                onChangeReadMode(otherModeKey)
              }
            }}
            onTogglePin={onTogglePanelPin}
            onClose={() => updateSidePanelTab(null)}
            onJump={handleJumpToAnnotation}
            onOpenEdit={openEditModalForAnnotation}
            onDelete={(annId) => void handleDeleteAnnotation(annId)}
            onAddComment={handleAddAnnotationComment}
            onUpdateComment={handleUpdateAnnotationComment}
            onDeleteComment={handleDeleteAnnotationComment}
            onCreateLink={handleCreateEntryLink}
            onDeleteLink={handleDeleteEntryLink}
            onOpenLinkedEntry={onOpenLinkedEntry}
            markdownExportState={markdownExportState}
            onCopyHighlightsMarkdown={
              onCopyEntryMarkdown
                ? async () => Boolean(await onCopyEntryMarkdown('highlights', readMode))
                : undefined
            }
          />
        </aside>
      )}
    </>
  )
}
