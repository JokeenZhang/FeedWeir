import {
  Entry,
  EntryDataSource,
  MarkReadRequest,
  MarkReadResponse,
  MarkUnreadResponse,
  ReadingListSource,
  ScopeFilter
} from '../model/Types';
import { ApiClient } from '../network/ApiClient';

const SEARCH_DEBOUNCE_MS = 180;

export class ReadingQueueStore {
  queue: Entry[] = [];
  private searchTimerIds: Map<ReadingListSource, number> = new Map();
  private listReloadSeqs: Map<ReadingListSource, number> = new Map();

  nextReloadSeq(source: ReadingListSource): number {
    const next = (this.listReloadSeqs.get(source) ?? 0) + 1;
    this.listReloadSeqs.set(source, next);
    return next;
  }

  isLatestReloadSeq(source: ReadingListSource, seq: number): boolean {
    return (this.listReloadSeqs.get(source) ?? 0) === seq;
  }

  cancelSearchDebounce(source?: ReadingListSource): void {
    if (source !== undefined) {
      const id = this.searchTimerIds.get(source);
      if (id !== undefined && id >= 0) {
        clearTimeout(id);
        this.searchTimerIds.delete(source);
      }
      return;
    }
    this.searchTimerIds.forEach((id: number) => {
      if (id >= 0) {
        clearTimeout(id);
      }
    });
    this.searchTimerIds.clear();
  }

  scheduleSearch(source: ReadingListSource, rawQuery: string, onFire: () => void): void {
    this.cancelSearchDebounce(source);
    if (rawQuery.trim().length === 0) {
      onFire();
      return;
    }
    const timerId = setTimeout(() => {
      this.searchTimerIds.delete(source);
      onFire();
    }, SEARCH_DEBOUNCE_MS);
    this.searchTimerIds.set(source, timerId);
  }

  resetQueue(): void {
    this.queue = [];
  }

  replaceQueueFromSource(source: EntryDataSource, entry: Entry): number {
    const snapshot = source.getAll().slice();
    const idx = snapshot.findIndex((item) => item.id === entry.id);
    if (idx >= 0) {
      this.queue = snapshot;
      return idx;
    }
    this.queue = [entry];
    return 0;
  }

  updateQueueItem(entry: Entry): void {
    const idx = this.queue.findIndex((item) => item.id === entry.id);
    if (idx >= 0) {
      this.queue[idx] = entry;
    }
  }

  mergeEntryContent(base: Entry, remote: Entry): Entry {
    return {
      id: base.id,
      public_id: base.public_id ?? remote.public_id,
      feed_id: base.feed_id,
      feed_title: base.feed_title || remote.feed_title,
      feed_icon_url: base.feed_icon_url || remote.feed_icon_url,
      title: base.title || remote.title,
      url: base.url || remote.url,
      author: base.author || remote.author,
      summary: base.summary || remote.summary,
      content_html: remote.content_html || base.content_html,
      fulltext_html: remote.fulltext_html || base.fulltext_html,
      has_fulltext: remote.has_fulltext || base.has_fulltext,
      thumbnail_url: base.thumbnail_url || remote.thumbnail_url,
      enclosure_url: base.enclosure_url || remote.enclosure_url,
      enclosure_type: base.enclosure_type || remote.enclosure_type,
      is_read: base.is_read,
      is_read_later: base.is_read_later,
      is_media_archived: remote.is_media_archived !== undefined ? remote.is_media_archived : base.is_media_archived,
      is_media_pinned: remote.is_media_pinned !== undefined ? remote.is_media_pinned : base.is_media_pinned,
      published_at: base.published_at || remote.published_at,
      created_at: base.created_at || remote.created_at,
      updated_at: remote.updated_at || base.updated_at,
      sync_seq: Math.max(base.sync_seq, remote.sync_seq),
      tags: base.tags
    };
  }

  cloneEntryWithFlags(src: Entry, isRead: boolean, isReadLater: boolean): Entry {
    return {
      id: src.id,
      public_id: src.public_id,
      feed_id: src.feed_id,
      feed_title: src.feed_title,
      feed_icon_url: src.feed_icon_url,
      title: src.title,
      url: src.url,
      author: src.author,
      summary: src.summary,
      content_html: src.content_html,
      fulltext_html: src.fulltext_html,
      has_fulltext: src.has_fulltext,
      thumbnail_url: src.thumbnail_url,
      enclosure_url: src.enclosure_url,
      enclosure_type: src.enclosure_type,
      is_read: isRead,
      is_read_later: isReadLater,
      is_media_archived: src.is_media_archived,
      is_media_pinned: src.is_media_pinned,
      published_at: src.published_at,
      created_at: src.created_at,
      updated_at: src.updated_at,
      sync_seq: src.sync_seq,
      tags: src.tags
    };
  }

  async markScopeRead(
    api: ApiClient,
    activeScope: ScopeFilter,
    publishedBeforeIso?: string
  ): Promise<MarkReadResponse> {
    let backendScope: string = activeScope.scope;
    let targetId = activeScope.targetId;
    if (backendScope === 'unread') {
      backendScope = 'all';
      targetId = 0;
    } else if (backendScope === 'readlater') {
      backendScope = 'read_later';
      targetId = 0;
    }
    const payload: MarkReadRequest = {
      scope: backendScope,
      target_id: targetId
    };
    if (publishedBeforeIso && publishedBeforeIso.trim().length > 0) {
      payload.published_before = publishedBeforeIso.trim();
    }
    return api.markRead(payload);
  }

  async undoBatchMarkRead(api: ApiClient, entryIds: number[]): Promise<MarkUnreadResponse> {
    return api.markUnread(entryIds);
  }

  async exportMarkdown(api: ApiClient, entryId: number, mode: 'full' | 'highlights'): Promise<string> {
    return api.exportEntryMarkdown(entryId, mode);
  }
}
