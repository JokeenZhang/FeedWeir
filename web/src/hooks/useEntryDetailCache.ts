import { useCallback, useRef, type MutableRefObject } from 'react'
import { api } from '../api/client'
import type { Entry, User } from '../types'

const ENTRY_DETAIL_CACHE_LIMIT = 10
const ENTRY_DETAIL_CACHE_MAX_CHARS = 2_000_000

function entryContentSize(e: Entry): number {
  return (e.content_html?.length ?? 0) + (e.fulltext_html?.length ?? 0)
}

export function useEntryDetailCache(
  sessionEpochRef: MutableRefObject<number>,
  userRef: MutableRefObject<User | null>,
) {
  const entryDetailCacheRef = useRef<Map<number, Entry>>(new Map())
  const entryDetailCacheCharsRef = useRef(0)
  const entryDetailPromiseMapRef = useRef<Map<number, Promise<Entry>>>(new Map())
  const fulltextPromiseMapRef = useRef<Map<number, Promise<Entry>>>(new Map())

  const clearEntryDetailCache = useCallback(() => {
    entryDetailCacheRef.current.clear()
    entryDetailCacheCharsRef.current = 0
  }, [])

  const deleteEntryDetailCacheItem = useCallback((id: number) => {
    const old = entryDetailCacheRef.current.get(id)
    if (!old) return
    entryDetailCacheCharsRef.current = Math.max(0, entryDetailCacheCharsRef.current - entryContentSize(old))
    entryDetailCacheRef.current.delete(id)
  }, [])

  const putEntryDetailCache = useCallback(
    (entry: Entry) => {
      const cache = entryDetailCacheRef.current
      deleteEntryDetailCacheItem(entry.id)
      const nextSize = entryContentSize(entry)
      cache.set(entry.id, entry)
      entryDetailCacheCharsRef.current += nextSize
      while (
        cache.size > 1 &&
        (cache.size > ENTRY_DETAIL_CACHE_LIMIT || entryDetailCacheCharsRef.current > ENTRY_DETAIL_CACHE_MAX_CHARS)
      ) {
        const oldestKey = cache.keys().next().value
        if (oldestKey === undefined) break
        deleteEntryDetailCacheItem(oldestKey)
      }
    },
    [deleteEntryDetailCacheItem],
  )

  const fetchEntryDetailDeduped = useCallback(
    (entryId: number): Promise<Entry> => {
      const existing = entryDetailPromiseMapRef.current.get(entryId)
      if (existing) return existing
      const epoch = sessionEpochRef.current
      const p = api
        .getEntry(entryId)
        .then((detail) => {
          if (sessionEpochRef.current === epoch && userRef.current) {
            putEntryDetailCache(detail)
          }
          return detail
        })
        .finally(() => {
          if (sessionEpochRef.current === epoch) {
            entryDetailPromiseMapRef.current.delete(entryId)
          }
        })
      entryDetailPromiseMapRef.current.set(entryId, p)
      return p
    },
    [putEntryDetailCache, sessionEpochRef, userRef],
  )

  const fetchFulltextDeduped = useCallback(
    (entryId: number, force = false): Promise<Entry> => {
      if (!force) {
        const existing = fulltextPromiseMapRef.current.get(entryId)
        if (existing) return existing
      }
      const epoch = sessionEpochRef.current
      const p = api
        .fetchFulltext(entryId, force)
        .then((updated) => {
          if (sessionEpochRef.current === epoch && userRef.current) {
            putEntryDetailCache(updated)
          }
          return updated
        })
        .finally(() => {
          if (sessionEpochRef.current === epoch && fulltextPromiseMapRef.current.get(entryId) === p) {
            fulltextPromiseMapRef.current.delete(entryId)
          }
        })
      fulltextPromiseMapRef.current.set(entryId, p)
      return p
    },
    [putEntryDetailCache, sessionEpochRef, userRef],
  )

  return {
    entryDetailCacheRef,
    entryDetailPromiseMapRef,
    fulltextPromiseMapRef,
    clearEntryDetailCache,
    deleteEntryDetailCacheItem,
    putEntryDetailCache,
    fetchEntryDetailDeduped,
    fetchFulltextDeduped,
  }
}
