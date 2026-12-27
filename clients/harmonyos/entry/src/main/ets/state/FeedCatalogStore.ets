import {
  Feed,
  FeedDefaultView,
  FeedMarginNotesMode,
  Folder,
  RefreshStatus,
  Tag,
  UpdateFeedPayload
} from '../model/Types';
import { ApiClient } from '../network/ApiClient';
import { AccountDatabase } from '../storage/AccountDatabase';
import { appLogger } from '../utils/AppLogger';

export interface RefreshPollCallbacks {
  isAuthenticated: () => boolean;
  onStatus: (status: RefreshStatus) => void;
  onStopped: () => void;
  onNewEntriesToast: (count: number) => void;
  onSync: () => Promise<void>;
}

export class FeedCatalogStore {
  private refreshPollTimerId: number = -1;

  stopRefreshStatusPolling(onReset?: () => void): void {
    if (this.refreshPollTimerId >= 0) {
      clearTimeout(this.refreshPollTimerId);
      this.refreshPollTimerId = -1;
    }
    if (onReset) {
      onReset();
    }
  }

  scheduleNextRefreshPoll(api: ApiClient, cb: RefreshPollCallbacks, delayMs: number = 1200): void {
    if (this.refreshPollTimerId >= 0) {
      clearTimeout(this.refreshPollTimerId);
      this.refreshPollTimerId = -1;
    }
    this.refreshPollTimerId = setTimeout(() => {
      this.refreshPollTimerId = -1;
      void this.pollRefreshStatusTick(api, cb);
    }, delayMs);
  }

  private async pollRefreshStatusTick(api: ApiClient, cb: RefreshPollCallbacks): Promise<void> {
    if (!cb.isAuthenticated()) {
      this.stopRefreshStatusPolling(cb.onStopped);
      return;
    }
    try {
      const status = await api.getRefreshStatus();
      if (status.running) {
        cb.onStatus(status);
        this.scheduleNextRefreshPoll(api, cb);
        return;
      }
      this.stopRefreshStatusPolling(cb.onStopped);
      if (status.new_entries > 0) {
        cb.onNewEntriesToast(status.new_entries);
      }
      await cb.onSync();
    } catch (err) {
      appLogger.warn('FeedCatalogStore', `refresh status poll failed: ${(err as Error).message || String(err)}`);
      this.stopRefreshStatusPolling(cb.onStopped);
    }
  }

  async createFolder(api: ApiClient, db: AccountDatabase, name: string, sortOrder: number = 0): Promise<Folder> {
    const clean = name.trim();
    if (!clean) {
      throw new Error('文件夹名称不能为空');
    }
    const created = await api.createFolder(clean, sortOrder);
    await db.upsertFolderLocal(created);
    return created;
  }

  async deleteFolder(api: ApiClient, db: AccountDatabase, folderId: number): Promise<void> {
    await api.deleteFolder(folderId);
    await db.deleteFolderLocal(folderId);
  }

  async createTag(api: ApiClient, db: AccountDatabase, name: string, color: string = '#0ea5e9'): Promise<Tag> {
    const clean = name.trim();
    if (!clean) {
      throw new Error('标签名称不能为空');
    }
    const created = await api.createTag(clean, color);
    await db.upsertTagLocal(created);
    return created;
  }

  async deleteTag(api: ApiClient, db: AccountDatabase, tagId: number): Promise<void> {
    await api.deleteTag(tagId);
    await db.deleteTagLocal(tagId);
  }

  async updateFeedPin(api: ApiClient, db: AccountDatabase, feed: Feed): Promise<Feed> {
    const patch: UpdateFeedPayload = { is_pinned: !feed.is_pinned };
    const updated = await api.updateFeed(feed.id, patch);
    await db.upsertFeed(updated);
    return updated;
  }

  async updateFeedDefaultView(api: ApiClient, db: AccountDatabase, feed: Feed, view: FeedDefaultView): Promise<Feed> {
    const patch: UpdateFeedPayload = {
      default_view: view,
      auto_fulltext: view === 'fulltext'
    };
    const updated = await api.updateFeed(feed.id, patch);
    await db.upsertFeed(updated);
    return updated;
  }

  async updateFeedMarginNotesMode(
    api: ApiClient,
    db: AccountDatabase,
    feed: Feed,
    mode: FeedMarginNotesMode
  ): Promise<Feed> {
    const patch: UpdateFeedPayload = { margin_notes_mode: mode };
    const updated = await api.updateFeed(feed.id, patch);
    await db.upsertFeed(updated);
    return updated;
  }

  async unsubscribeFeed(api: ApiClient, db: AccountDatabase, feedId: number): Promise<void> {
    await api.deleteFeed(feedId, 'unprotected');
    await db.deleteFeedLocal(feedId);
  }

  async subscribeFeedUrl(api: ApiClient, feedUrl: string): Promise<Feed> {
    return api.createFeed(feedUrl.trim());
  }
}
