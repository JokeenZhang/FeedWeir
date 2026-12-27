import { relationalStore, ValuesBucket } from '@kit.ArkData';
import { cryptoFramework } from '@kit.CryptoArchitectureKit';
import { util } from '@kit.ArkTS';
import { common } from '@kit.AbilityKit';
import { appLogger } from '../utils/AppLogger';
import {
  AnnotationColor,
  AnnotationComment,
  BootstrapResponse,
  DbCounts,
  Entry,
  EntryAnnotation,
  Feed,
  FeedMarginNotesMode,
  Folder,
  PendingMutationRow,
  resolveSyncCapabilities,
  ScopeFilter,
  SyncCapabilities,
  SyncChangesResponse,
  SyncMutationOp,
  Tag
} from '../model/Types';

export class AccountDatabase {
  private store: relationalStore.RdbStore | null = null;
  private currentDbName: string = '';
  private txChain: Promise<void> = Promise.resolve();

  private runSerialized<T>(task: () => Promise<T>): Promise<T> {
    const next = this.txChain.then(task, task);
    this.txChain = next.then(
      () => {},
      () => {}
    );
    return next;
  }

  static async buildAccountDbName(serverId: string, username: string): Promise<string> {
    const encoder = new util.TextEncoder();
    const raw = `${serverId}:${username.toLowerCase()}`;
    const md = cryptoFramework.createMd('SHA256');
    await md.update({ data: encoder.encodeInto(raw) });
    const digest = await md.digest();
    let hex = '';
    for (let i = 0; i < 8 && i < digest.data.length; i++) {
      const b = digest.data[i].toString(16);
      hex += b.length < 2 ? `0${b}` : b;
    }
    return `feedweir_${hex}.db`;
  }

  openForAccount(context: common.Context, serverId: string, username: string): Promise<void> {
    return this.runSerialized(async (): Promise<void> => {
      const dbName = await AccountDatabase.buildAccountDbName(serverId, username);
      if (this.store && this.currentDbName === dbName) {
        return;
      }
      const startedAt = Date.now();
      if (this.store) {
        await this.store.close();
        this.store = null;
        this.currentDbName = '';
      }
      const config: relationalStore.StoreConfig = {
        name: dbName,
        securityLevel: relationalStore.SecurityLevel.S1
      };
      this.store = await relationalStore.getRdbStore(context, config);
      this.currentDbName = dbName;
      await this.createSchema(this.store);
      appLogger.info('AccountDB', `opened db=${dbName} (${Date.now() - startedAt}ms)`);
    });
  }

  close(): Promise<void> {
    return this.runSerialized(async (): Promise<void> => {
      if (this.store) {
        const closedName = this.currentDbName;
        await this.store.close();
        this.store = null;
        this.currentDbName = '';
        appLogger.info('AccountDB', `closed db=${closedName}`);
      }
    });
  }

  private requireStore(): relationalStore.RdbStore {
    if (!this.store) {
      throw new Error('数据库尚未初始化');
    }
    return this.store;
  }

  private async ensureColumn(
    rdb: relationalStore.RdbStore,
    table: string,
    colName: string,
    colDef: string
  ): Promise<void> {
    const rs = await rdb.querySql(`PRAGMA table_info(${table})`);
    let exists = false;
    try {
      while (rs.goToNextRow()) {
        if (rs.getString(1) === colName) {
          exists = true;
          break;
        }
      }
    } finally {
      rs.close();
    }
    if (!exists) {
      await rdb.executeSql(`ALTER TABLE ${table} ADD COLUMN ${colDef}`);
    }
  }

  private async createSchema(rdb: relationalStore.RdbStore): Promise<void> {
    await rdb.executeSql(`
      CREATE TABLE IF NOT EXISTS folders (
        id INTEGER PRIMARY KEY,
        name TEXT NOT NULL,
        sort_order INTEGER NOT NULL DEFAULT 0
      )
    `);
    await rdb.executeSql(`
      CREATE TABLE IF NOT EXISTS feeds (
        id INTEGER PRIMARY KEY,
        folder_id INTEGER,
        title TEXT NOT NULL,
        feed_url TEXT NOT NULL DEFAULT '',
        site_url TEXT NOT NULL DEFAULT '',
        description TEXT NOT NULL DEFAULT '',
        icon_url TEXT NOT NULL DEFAULT '',
        default_view TEXT NOT NULL DEFAULT 'feed',
        margin_notes_mode TEXT NOT NULL DEFAULT 'global',
        auto_fulltext INTEGER NOT NULL DEFAULT 0,
        use_proxy INTEGER NOT NULL DEFAULT 0,
        refresh_interval_min INTEGER NOT NULL DEFAULT 0,
        unread_count INTEGER NOT NULL DEFAULT 0,
        is_pinned INTEGER NOT NULL DEFAULT 0,
        last_error TEXT NOT NULL DEFAULT ''
      )
    `);
    await rdb.executeSql(`
      CREATE TABLE IF NOT EXISTS entries (
        id INTEGER PRIMARY KEY,
        feed_id INTEGER NOT NULL,
        feed_title TEXT NOT NULL DEFAULT '',
        feed_icon_url TEXT NOT NULL DEFAULT '',
        title TEXT NOT NULL DEFAULT '',
        url TEXT NOT NULL DEFAULT '',
        author TEXT NOT NULL DEFAULT '',
        summary TEXT NOT NULL DEFAULT '',
        content_html TEXT NOT NULL DEFAULT '',
        fulltext_html TEXT NOT NULL DEFAULT '',
        has_fulltext INTEGER NOT NULL DEFAULT 0,
        thumbnail_url TEXT NOT NULL DEFAULT '',
        enclosure_url TEXT NOT NULL DEFAULT '',
        enclosure_type TEXT NOT NULL DEFAULT '',
        is_read INTEGER NOT NULL DEFAULT 0,
        is_read_later INTEGER NOT NULL DEFAULT 0,
        is_media_archived INTEGER NOT NULL DEFAULT 0,
        is_media_pinned INTEGER NOT NULL DEFAULT 0,
        published_at TEXT NOT NULL DEFAULT '',
        created_at TEXT NOT NULL DEFAULT '',
        updated_at TEXT NOT NULL DEFAULT '',
        sync_seq INTEGER NOT NULL DEFAULT 0
      )
    `);
    await this.ensureColumn(rdb, 'feeds', 'icon_url', "icon_url TEXT NOT NULL DEFAULT ''");
    await this.ensureColumn(rdb, 'feeds', 'margin_notes_mode', "margin_notes_mode TEXT NOT NULL DEFAULT 'global'");
    await this.ensureColumn(rdb, 'feeds', 'use_proxy', 'use_proxy INTEGER NOT NULL DEFAULT 0');
    await this.ensureColumn(rdb, 'feeds', 'refresh_interval_min', 'refresh_interval_min INTEGER NOT NULL DEFAULT 0');
    await this.ensureColumn(rdb, 'entries', 'feed_icon_url', "feed_icon_url TEXT NOT NULL DEFAULT ''");
    await this.ensureColumn(rdb, 'entries', 'thumbnail_url', "thumbnail_url TEXT NOT NULL DEFAULT ''");
    await this.ensureColumn(rdb, 'entries', 'is_media_archived', 'is_media_archived INTEGER NOT NULL DEFAULT 0');
    await this.ensureColumn(rdb, 'entries', 'is_media_pinned', 'is_media_pinned INTEGER NOT NULL DEFAULT 0');
    await rdb.executeSql('CREATE INDEX IF NOT EXISTS idx_entries_feed ON entries(feed_id)');
    await rdb.executeSql('CREATE INDEX IF NOT EXISTS idx_entries_pub ON entries(published_at DESC, id DESC)');
    await rdb.executeSql('CREATE INDEX IF NOT EXISTS idx_entries_unread ON entries(is_read, published_at DESC, id DESC)');
    await rdb.executeSql('CREATE INDEX IF NOT EXISTS idx_entries_read_later ON entries(is_read_later, published_at DESC, id DESC)');
    await rdb.executeSql(`
      CREATE TABLE IF NOT EXISTS tags (
        id INTEGER PRIMARY KEY,
        name TEXT NOT NULL,
        color TEXT NOT NULL DEFAULT ''
      )
    `);
    await rdb.executeSql(`
      CREATE TABLE IF NOT EXISTS entry_tags (
        entry_id INTEGER NOT NULL,
        tag_id INTEGER NOT NULL,
        PRIMARY KEY (entry_id, tag_id)
      )
    `);
    await rdb.executeSql('CREATE INDEX IF NOT EXISTS idx_entry_tags_tag ON entry_tags(tag_id, entry_id)');
    await rdb.executeSql(`
      CREATE TABLE IF NOT EXISTS annotations (
        id INTEGER PRIMARY KEY,
        user_id INTEGER NOT NULL DEFAULT 0,
        entry_id INTEGER NOT NULL,
        view_mode TEXT NOT NULL DEFAULT 'feed',
        quote_text TEXT NOT NULL DEFAULT '',
        prefix_context TEXT NOT NULL DEFAULT '',
        suffix_context TEXT NOT NULL DEFAULT '',
        color TEXT NOT NULL DEFAULT 'yellow',
        note TEXT NOT NULL DEFAULT '',
        comments_json TEXT NOT NULL DEFAULT '[]',
        sync_seq INTEGER NOT NULL DEFAULT 0,
        created_at TEXT NOT NULL DEFAULT '',
        updated_at TEXT NOT NULL DEFAULT ''
      )
    `);
    await rdb.executeSql('CREATE INDEX IF NOT EXISTS idx_annotations_entry ON annotations(entry_id, updated_at DESC)');
    await rdb.executeSql(`
      CREATE TABLE IF NOT EXISTS pending_mutations (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        client_mutation_id TEXT NOT NULL UNIQUE,
        op TEXT NOT NULL,
        entry_id INTEGER NOT NULL,
        value INTEGER NOT NULL DEFAULT 0,
        client_ts TEXT NOT NULL DEFAULT ''
      )
    `);
    await rdb.executeSql(`
      CREATE TABLE IF NOT EXISTS sync_meta (
        key TEXT PRIMARY KEY,
        value TEXT NOT NULL
      )
    `);
  }

  getMeta(key: string): Promise<string> {
    return this.runSerialized(async (): Promise<string> => {
      const rdb = this.requireStore();
      const rs = await rdb.querySql('SELECT value FROM sync_meta WHERE key = ?', [key]);
      try {
        if (rs.goToFirstRow()) {
          return rs.getString(0);
        }
        return '';
      } finally {
        rs.close();
      }
    });
  }

  setMeta(key: string, value: string): Promise<void> {
    return this.runSerialized(async (): Promise<void> => {
      const rdb = this.requireStore();
      await rdb.executeSql(
        'INSERT OR REPLACE INTO sync_meta(key, value) VALUES (?, ?)',
        [key, value]
      );
    });
  }

  getSyncSeq(): Promise<number> {
    return this.runSerialized(async (): Promise<number> => {
      const rdb = this.requireStore();
      const rs = await rdb.querySql('SELECT value FROM sync_meta WHERE key = ?', ['last_sync_seq']);
      try {
        if (rs.goToFirstRow()) {
          const raw = rs.getString(0);
          const parsed = parseInt(raw, 10);
          return Number.isNaN(parsed) ? 0 : parsed;
        }
        return 0;
      } finally {
        rs.close();
      }
    });
  }

  applyBootstrapMetadata(resp: BootstrapResponse): Promise<void> {
    return this.runSerialized(async (): Promise<void> => {
      const rdb = this.requireStore();
      rdb.beginTransaction();
      try {
        await rdb.executeSql('DELETE FROM annotations');
        await rdb.executeSql('DELETE FROM entry_tags');
        await rdb.executeSql('DELETE FROM entries');
        await rdb.executeSql('DELETE FROM feeds');
        await rdb.executeSql('DELETE FROM folders');
        await rdb.executeSql('DELETE FROM tags');

        await this.upsertFolders(rdb, resp.folders ?? []);
        await this.upsertFeeds(rdb, resp.feeds ?? []);
        await this.upsertTags(rdb, resp.tags ?? []);
        if (resp.settings !== undefined) {
          await rdb.executeSql(
            'INSERT OR REPLACE INTO sync_meta(key, value) VALUES (?, ?)',
            ['remote_settings_json', JSON.stringify(resp.settings)]
          );
        }
        await rdb.executeSql(
          'INSERT OR REPLACE INTO sync_meta(key, value) VALUES (?, ?)',
          ['server_capabilities', JSON.stringify(resolveSyncCapabilities(resp.capabilities))]
        );
        await rdb.executeSql(
          'INSERT OR REPLACE INTO sync_meta(key, value) VALUES (?, ?)',
          ['server_version', resp.server_version ?? '']
        );
        await rdb.executeSql(
          'INSERT OR REPLACE INTO sync_meta(key, value) VALUES (?, ?)',
          ['last_sync_seq', '0']
        );
        rdb.commit();
      } catch (err) {
        rdb.rollBack();
        throw err as Error;
      }
    });
  }

  applyChanges(resp: SyncChangesResponse): Promise<void> {
    return this.runSerialized(async (): Promise<void> => {
      const rdb = this.requireStore();
      rdb.beginTransaction();
      try {
        if (resp.folders !== undefined) {
          await rdb.executeSql('DELETE FROM folders');
          if (resp.folders.length > 0) {
            await this.upsertFolders(rdb, resp.folders);
          }
        }
        if (resp.feeds !== undefined) {
          await rdb.executeSql('DELETE FROM feeds');
          if (resp.feeds.length > 0) {
            await this.upsertFeeds(rdb, resp.feeds);
          }
        }
        if (resp.tags !== undefined) {
          await rdb.executeSql('DELETE FROM tags');
          if (resp.tags.length > 0) {
            await this.upsertTags(rdb, resp.tags);
          }
        }
        if (resp.entries && resp.entries.length > 0) {
          await this.upsertEntries(rdb, resp.entries);
        }
        if (resp.deleted_entry_ids && resp.deleted_entry_ids.length > 0) {
          for (let i = 0; i < resp.deleted_entry_ids.length; i++) {
            const id = resp.deleted_entry_ids[i];
            await rdb.executeSql('DELETE FROM annotations WHERE entry_id = ?', [id]);
            await rdb.executeSql('DELETE FROM entry_tags WHERE entry_id = ?', [id]);
            await rdb.executeSql('DELETE FROM entries WHERE id = ?', [id]);
          }
        }
        if (resp.annotations && resp.annotations.length > 0) {
          await this.upsertAnnotationsTx(rdb, resp.annotations);
        }
        if (resp.deleted_annotation_ids && resp.deleted_annotation_ids.length > 0) {
          for (let i = 0; i < resp.deleted_annotation_ids.length; i++) {
            await rdb.executeSql('DELETE FROM annotations WHERE id = ?', [resp.deleted_annotation_ids[i]]);
          }
        }
        if (resp.settings !== undefined) {
          await rdb.executeSql(
            'INSERT OR REPLACE INTO sync_meta(key, value) VALUES (?, ?)',
            ['remote_settings_json', JSON.stringify(resp.settings)]
          );
        }
        const savedSeq = Math.max(0, resp.has_more ? resp.next_seq : resp.latest_seq);
        await rdb.executeSql(
          'INSERT OR REPLACE INTO sync_meta(key, value) VALUES (?, ?)',
          ['last_sync_seq', String(savedSeq)]
        );
        rdb.commit();
      } catch (err) {
        rdb.rollBack();
        throw err as Error;
      }
    });
  }

  private async upsertFolders(rdb: relationalStore.RdbStore, folders: Folder[]): Promise<void> {
    for (let i = 0; i < folders.length; i++) {
      const f = folders[i];
      await rdb.executeSql(
        'INSERT OR REPLACE INTO folders(id, name, sort_order) VALUES (?, ?, ?)',
        [f.id, f.name ?? '', f.sort_order ?? 0]
      );
    }
  }

  private normalizeMarginNotesMode(raw: string | undefined): FeedMarginNotesMode {
    if (raw === 'on' || raw === 'off' || raw === 'global') {
      return raw;
    }
    return 'global';
  }

  private normalizeAnnotationColor(raw: string | undefined): AnnotationColor {
    if (raw === 'green' || raw === 'blue' || raw === 'pink' || raw === 'yellow') {
      return raw;
    }
    return 'yellow';
  }

  private async upsertFeeds(rdb: relationalStore.RdbStore, feeds: Feed[]): Promise<void> {
    for (let i = 0; i < feeds.length; i++) {
      const f = feeds[i];
      await rdb.executeSql(
        `INSERT OR REPLACE INTO feeds(
          id, folder_id, title, feed_url, site_url, description, icon_url, default_view,
          margin_notes_mode, auto_fulltext, use_proxy, refresh_interval_min,
          unread_count, is_pinned, last_error
        ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
        [
          f.id,
          f.folder_id ?? null,
          f.title ?? '',
          f.feed_url ?? '',
          f.site_url ?? '',
          f.description ?? '',
          f.icon_url ?? '',
          f.default_view ?? 'feed',
          this.normalizeMarginNotesMode(f.margin_notes_mode),
          f.auto_fulltext ? 1 : 0,
          f.use_proxy ? 1 : 0,
          f.refresh_interval_min ?? 0,
          f.unread_count ?? 0,
          f.is_pinned ? 1 : 0,
          f.last_error ?? ''
        ]
      );
    }
  }

  private async upsertTags(rdb: relationalStore.RdbStore, tags: Tag[]): Promise<void> {
    for (let i = 0; i < tags.length; i++) {
      const t = tags[i];
      await rdb.executeSql(
        'INSERT OR REPLACE INTO tags(id, name, color) VALUES (?, ?, ?)',
        [t.id, t.name ?? '', t.color ?? '']
      );
    }
  }

  private async upsertAnnotationsTx(rdb: relationalStore.RdbStore, items: EntryAnnotation[]): Promise<void> {
    for (let i = 0; i < items.length; i++) {
      const ann = items[i];
      const commentsJson = JSON.stringify(ann.comments ?? []);
      await rdb.executeSql(
        `INSERT OR REPLACE INTO annotations(
          id, user_id, entry_id, view_mode, quote_text, prefix_context, suffix_context,
          color, note, comments_json, sync_seq, created_at, updated_at
        ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
        [
          ann.id,
          ann.user_id ?? 0,
          ann.entry_id,
          ann.view_mode === 'fulltext' ? 'fulltext' : 'feed',
          ann.quote_text ?? '',
          ann.prefix_context ?? '',
          ann.suffix_context ?? '',
          this.normalizeAnnotationColor(ann.color),
          ann.note ?? '',
          commentsJson,
          ann.sync_seq ?? 0,
          ann.created_at ?? '',
          ann.updated_at ?? ''
        ]
      );
    }
  }

  private async upsertEntries(rdb: relationalStore.RdbStore, entries: Entry[]): Promise<void> {
    for (let i = 0; i < entries.length; i++) {
      const e = entries[i];
      let cachedContent = e.content_html ?? '';
      let cachedFulltext = e.fulltext_html ?? '';
      let cachedThumb = e.thumbnail_url ?? '';
      let cachedFeedIcon = e.feed_icon_url ?? '';
      if (!cachedContent || !cachedFulltext || !cachedThumb || !cachedFeedIcon) {
        const rs = await rdb.querySql(
          'SELECT content_html, fulltext_html, thumbnail_url, feed_icon_url FROM entries WHERE id = ?',
          [e.id]
        );
        try {
          if (rs.goToFirstRow()) {
            if (!cachedContent) {
              cachedContent = rs.getString(0);
            }
            if (!cachedFulltext) {
              cachedFulltext = rs.getString(1);
            }
            if (!cachedThumb) {
              cachedThumb = rs.getString(2);
            }
            if (!cachedFeedIcon) {
              cachedFeedIcon = rs.getString(3);
            }
          }
        } finally {
          rs.close();
        }
      }
      await rdb.executeSql(
        `INSERT OR REPLACE INTO entries(
          id, feed_id, feed_title, feed_icon_url, title, url, author, summary,
          content_html, fulltext_html, has_fulltext, thumbnail_url, enclosure_url, enclosure_type,
          is_read, is_read_later, is_media_archived, is_media_pinned, published_at, created_at, updated_at, sync_seq
        ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
        [
          e.id,
          e.feed_id,
          e.feed_title ?? '',
          cachedFeedIcon,
          e.title ?? '',
          e.url ?? '',
          e.author ?? '',
          e.summary ?? '',
          cachedContent,
          cachedFulltext,
          e.has_fulltext ? 1 : 0,
          cachedThumb,
          e.enclosure_url ?? '',
          e.enclosure_type ?? '',
          e.is_read ? 1 : 0,
          e.is_read_later ? 1 : 0,
          e.is_media_archived ? 1 : 0,
          e.is_media_pinned ? 1 : 0,
          e.published_at ?? '',
          e.created_at ?? '',
          e.updated_at ?? '',
          e.sync_seq ?? 0
        ]
      );
      await rdb.executeSql('DELETE FROM entry_tags WHERE entry_id = ?', [e.id]);
      if (e.tags && e.tags.length > 0) {
        for (let j = 0; j < e.tags.length; j++) {
          await rdb.executeSql(
            'INSERT OR REPLACE INTO entry_tags(entry_id, tag_id) VALUES (?, ?)',
            [e.id, e.tags[j].id]
          );
        }
      }
    }
  }

  saveEntryContent(entry: Entry): Promise<void> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      await rdb.executeSql(
        `UPDATE entries
         SET content_html = ?, fulltext_html = ?, has_fulltext = ?, is_media_archived = ?, is_media_pinned = ?
         WHERE id = ?`,
        [
          entry.content_html ?? '',
          entry.fulltext_html ?? '',
          entry.has_fulltext ? 1 : 0,
          entry.is_media_archived ? 1 : 0,
          entry.is_media_pinned ? 1 : 0,
          entry.id
        ]
      );
    });
  }

  updateEntryMediaPin(entryId: number, pinned: boolean, archived: boolean): Promise<void> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      await rdb.executeSql(
        'UPDATE entries SET is_media_pinned = ?, is_media_archived = ? WHERE id = ?',
        [pinned ? 1 : 0, archived ? 1 : 0, entryId]
      );
    });
  }

  setEntryTagLocal(entryId: number, tagId: number, attached: boolean): Promise<void> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      if (attached) {
        await rdb.executeSql(
          'INSERT OR REPLACE INTO entry_tags(entry_id, tag_id) VALUES (?, ?)',
          [entryId, tagId]
        );
      } else {
        await rdb.executeSql(
          'DELETE FROM entry_tags WHERE entry_id = ? AND tag_id = ?',
          [entryId, tagId]
        );
      }
    });
  }

  upsertFeed(feed: Feed): Promise<void> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      await this.upsertFeeds(rdb, [feed]);
    });
  }

  deleteFeedLocal(feedId: number): Promise<void> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      rdb.beginTransaction();
      try {
        // Mirror server unprotected unsubscribe: keep read-later, pinned, tagged, and annotated entries intact.
        await rdb.executeSql(
          `DELETE FROM entries
           WHERE feed_id = ?
             AND is_read_later = 0
             AND is_media_pinned = 0
             AND id NOT IN (SELECT entry_id FROM entry_tags)
             AND id NOT IN (SELECT entry_id FROM annotations)`,
          [feedId]
        );
        // Detach preserved entries from the removed feed and backfill feed_title snapshot before deleting the feed row.
        await rdb.executeSql(
          `UPDATE entries
           SET feed_title = COALESCE(NULLIF(feed_title, ''), (SELECT title FROM feeds WHERE id = ?), ''),
               feed_id = 0
           WHERE feed_id = ?`,
          [feedId, feedId]
        );
        await rdb.executeSql('DELETE FROM feeds WHERE id = ?', [feedId]);
        rdb.commit();
      } catch (err) {
        rdb.rollBack();
        throw err as Error;
      }
    });
  }

  listEntryAnnotations(entryId: number): Promise<EntryAnnotation[]> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      const rs = await rdb.querySql(
        `SELECT id, user_id, entry_id, view_mode, quote_text, prefix_context, suffix_context,
                color, note, comments_json, sync_seq, created_at, updated_at
         FROM annotations
         WHERE entry_id = ?
         ORDER BY created_at ASC, id ASC`,
        [entryId]
      );
      const out: EntryAnnotation[] = [];
      try {
        while (rs.goToNextRow()) {
          let comments: AnnotationComment[] = [];
          const rawComments = rs.getString(9);
          if (rawComments) {
            try {
              const parsed = JSON.parse(rawComments) as AnnotationComment[];
              if (Array.isArray(parsed)) {
                comments = parsed;
              }
            } catch {
              comments = [];
            }
          }
          out.push({
            id: rs.getLong(0),
            user_id: rs.getLong(1),
            entry_id: rs.getLong(2),
            view_mode: rs.getString(3) === 'fulltext' ? 'fulltext' : 'feed',
            quote_text: rs.getString(4),
            prefix_context: rs.getString(5),
            suffix_context: rs.getString(6),
            color: this.normalizeAnnotationColor(rs.getString(7)),
            note: rs.getString(8),
            comments,
            sync_seq: rs.getLong(10),
            created_at: rs.getString(11),
            updated_at: rs.getString(12)
          });
        }
        return out;
      } finally {
        rs.close();
      }
    });
  }

  replaceEntryAnnotations(entryId: number, items: EntryAnnotation[]): Promise<void> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      rdb.beginTransaction();
      try {
        await rdb.executeSql('DELETE FROM annotations WHERE entry_id = ?', [entryId]);
        if (items.length > 0) {
          await this.upsertAnnotationsTx(rdb, items);
        }
        rdb.commit();
      } catch (err) {
        rdb.rollBack();
        throw err as Error;
      }
    });
  }

  upsertAnnotation(ann: EntryAnnotation): Promise<void> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      await this.upsertAnnotationsTx(rdb, [ann]);
    });
  }

  deleteAnnotation(id: number): Promise<void> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      await rdb.executeSql('DELETE FROM annotations WHERE id = ?', [id]);
    });
  }

  getRemoteSettings(): Promise<Record<string, string>> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      const rs = await rdb.querySql('SELECT value FROM sync_meta WHERE key = ?', ['remote_settings_json']);
      try {
        if (!rs.goToFirstRow()) {
          return {};
        }
        const raw = rs.getString(0);
        if (!raw) {
          return {};
        }
        const parsed = JSON.parse(raw) as Record<string, string>;
        return parsed ?? {};
      } catch {
        return {};
      } finally {
        rs.close();
      }
    });
  }

  setRemoteSettings(settings: Record<string, string>): Promise<void> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      await rdb.executeSql(
        'INSERT OR REPLACE INTO sync_meta(key, value) VALUES (?, ?)',
        ['remote_settings_json', JSON.stringify(settings)]
      );
    });
  }

  mergeRemoteSettings(patch: Record<string, string>): Promise<void> {
    const patchKeys = Object.keys(patch);
    if (patchKeys.length === 0) {
      return Promise.resolve();
    }
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      const merged: Record<string, string> = {};
      const rs = await rdb.querySql('SELECT value FROM sync_meta WHERE key = ?', ['remote_settings_json']);
      try {
        if (rs.goToFirstRow()) {
          const raw = rs.getString(0);
          if (raw) {
            const parsed = JSON.parse(raw) as Record<string, string>;
            if (parsed) {
              const curKeys = Object.keys(parsed);
              for (let i = 0; i < curKeys.length; i++) {
                merged[curKeys[i]] = parsed[curKeys[i]];
              }
            }
          }
        }
      } catch {
        // ignore invalid cached JSON and rewrite merged keys
      } finally {
        rs.close();
      }
      for (let i = 0; i < patchKeys.length; i++) {
        merged[patchKeys[i]] = patch[patchKeys[i]];
      }
      await rdb.executeSql(
        'INSERT OR REPLACE INTO sync_meta(key, value) VALUES (?, ?)',
        ['remote_settings_json', JSON.stringify(merged)]
      );
    });
  }

  updateEntryLocalState(entryId: number, isRead: boolean, isReadLater: boolean): Promise<void> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      await rdb.executeSql(
        'UPDATE entries SET is_read = ?, is_read_later = ? WHERE id = ?',
        [isRead ? 1 : 0, isReadLater ? 1 : 0, entryId]
      );
    });
  }

  enqueueMutation(
    clientMutationId: string,
    op: SyncMutationOp,
    entryId: number,
    value: boolean,
    clientTs: string
  ): Promise<void> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      const bucket: ValuesBucket = {
        client_mutation_id: clientMutationId,
        op,
        entry_id: entryId,
        value: value ? 1 : 0,
        client_ts: clientTs
      };
      await rdb.insert('pending_mutations', bucket);
    });
  }

  listPendingMutations(): Promise<PendingMutationRow[]> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      const rs = await rdb.querySql(
        'SELECT id, client_mutation_id, op, entry_id, value, client_ts FROM pending_mutations ORDER BY id ASC'
      );
      const out: PendingMutationRow[] = [];
      try {
        while (rs.goToNextRow()) {
          out.push({
            id: rs.getLong(0),
            clientMutationId: rs.getString(1),
            op: rs.getString(2) as SyncMutationOp,
            entryId: rs.getLong(3),
            value: rs.getLong(4) === 1,
            clientTs: rs.getString(5)
          });
        }
        return out;
      } finally {
        rs.close();
      }
    });
  }

  removePendingMutations(clientMutationIds: string[]): Promise<void> {
    if (clientMutationIds.length === 0) {
      return Promise.resolve();
    }
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      for (let i = 0; i < clientMutationIds.length; i++) {
        await rdb.executeSql(
          'DELETE FROM pending_mutations WHERE client_mutation_id = ?',
          [clientMutationIds[i]]
        );
      }
    });
  }

  listFolders(): Promise<Folder[]> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      const rs = await rdb.querySql('SELECT id, name, sort_order FROM folders ORDER BY sort_order ASC, id ASC');
      const out: Folder[] = [];
      try {
        while (rs.goToNextRow()) {
          out.push({
            id: rs.getLong(0),
            name: rs.getString(1),
            sort_order: rs.getLong(2)
          });
        }
        return out;
      } finally {
        rs.close();
      }
    });
  }

  listFeeds(): Promise<Feed[]> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      const rs = await rdb.querySql(
        `SELECT f.id, f.folder_id, f.title, f.feed_url, f.site_url, f.description, f.icon_url,
                f.default_view, f.margin_notes_mode, f.auto_fulltext, f.use_proxy, f.refresh_interval_min,
                (SELECT COUNT(1) FROM entries e WHERE e.feed_id = f.id AND e.is_read = 0) AS local_unread,
                f.is_pinned, f.last_error
         FROM feeds f ORDER BY f.is_pinned DESC, f.title COLLATE NOCASE ASC, f.id ASC`
      );
      const out: Feed[] = [];
      try {
        while (rs.goToNextRow()) {
          out.push({
            id: rs.getLong(0),
            folder_id: rs.isColumnNull(1) ? null : rs.getLong(1),
            title: rs.getString(2),
            feed_url: rs.getString(3),
            site_url: rs.getString(4),
            description: rs.getString(5),
            icon_url: rs.getString(6),
            default_view: rs.getString(7),
            margin_notes_mode: this.normalizeMarginNotesMode(rs.getString(8)),
            auto_fulltext: rs.getLong(9) === 1,
            use_proxy: rs.getLong(10) === 1,
            refresh_interval_min: rs.getLong(11),
            unread_count: rs.getLong(12),
            is_pinned: rs.getLong(13) === 1,
            last_error: rs.getString(14)
          });
        }
        return out;
      } finally {
        rs.close();
      }
    });
  }

  listTags(): Promise<Tag[]> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      const rs = await rdb.querySql('SELECT id, name, color FROM tags ORDER BY name ASC');
      const out: Tag[] = [];
      try {
        while (rs.goToNextRow()) {
          out.push({
            id: rs.getLong(0),
            name: rs.getString(1),
            color: rs.getString(2)
          });
        }
        return out;
      } finally {
        rs.close();
      }
    });
  }

  getCounts(): Promise<DbCounts> {
    return this.runSerialized(async (): Promise<DbCounts> => {
      const rdb = this.requireStore();
      const rs = await rdb.querySql(
        `SELECT
          COALESCE(SUM(CASE WHEN is_read = 0 THEN 1 ELSE 0 END), 0),
          COALESCE(SUM(CASE WHEN is_read_later = 1 THEN 1 ELSE 0 END), 0),
          COUNT(1)
         FROM entries`
      );
      try {
        if (rs.goToFirstRow()) {
          const result: DbCounts = {
            totalUnread: rs.getLong(0),
            readLaterCount: rs.getLong(1),
            totalEntries: rs.getLong(2)
          };
          return result;
        }
        const empty: DbCounts = { totalUnread: 0, readLaterCount: 0, totalEntries: 0 };
        return empty;
      } finally {
        rs.close();
      }
    });
  }

  private readEntryFromRow(rs: relationalStore.ResultSet): Entry {
    return {
      id: rs.getLong(0),
      feed_id: rs.getLong(1),
      feed_title: rs.getString(2),
      feed_icon_url: rs.getString(3),
      title: rs.getString(4),
      url: rs.getString(5),
      author: rs.getString(6),
      summary: rs.getString(7),
      content_html: rs.getString(8),
      fulltext_html: rs.getString(9),
      has_fulltext: rs.getLong(10) === 1,
      thumbnail_url: rs.getString(11),
      enclosure_url: rs.getString(12),
      enclosure_type: rs.getString(13),
      is_read: rs.getLong(14) === 1,
      is_read_later: rs.getLong(15) === 1,
      is_media_archived: rs.getLong(16) === 1,
      is_media_pinned: rs.getLong(17) === 1,
      published_at: rs.getString(18),
      created_at: rs.getString(19),
      updated_at: rs.getString(20),
      sync_seq: rs.getLong(21),
      tags: []
    };
  }

  private async loadTagsForEntryIds(
    rdb: relationalStore.RdbStore,
    entryIds: number[]
  ): Promise<Map<number, Tag[]>> {
    const out: Map<number, Tag[]> = new Map();
    if (entryIds.length === 0) {
      return out;
    }
    const placeholders: string[] = [];
    const args: relationalStore.ValueType[] = [];
    for (let i = 0; i < entryIds.length; i++) {
      placeholders.push('?');
      args.push(entryIds[i]);
    }
    const rs = await rdb.querySql(
      `SELECT et.entry_id, t.id, t.name, t.color
       FROM entry_tags et
       INNER JOIN tags t ON t.id = et.tag_id
       WHERE et.entry_id IN (${placeholders.join(',')})
       ORDER BY t.name ASC`,
      args
    );
    try {
      while (rs.goToNextRow()) {
        const entryId = rs.getLong(0);
        const tag: Tag = {
          id: rs.getLong(1),
          name: rs.getString(2),
          color: rs.getString(3)
        };
        const existing = out.get(entryId);
        if (existing) {
          existing.push(tag);
        } else {
          out.set(entryId, [tag]);
        }
      }
    } finally {
      rs.close();
    }
    return out;
  }

  queryEntries(scope: ScopeFilter, query: string, onlyUnread: boolean): Promise<Entry[]> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      const where: string[] = [];
      const args: relationalStore.ValueType[] = [];

      if (scope.scope === 'unread') {
        where.push('e.is_read = 0');
      } else if (scope.scope === 'readlater') {
        where.push('e.is_read_later = 1');
      } else if (scope.scope === 'feed') {
        where.push('e.feed_id = ?');
        args.push(scope.targetId);
      } else if (scope.scope === 'folder') {
        where.push('e.feed_id IN (SELECT id FROM feeds WHERE folder_id = ?)');
        args.push(scope.targetId);
      } else if (scope.scope === 'tag') {
        where.push('e.id IN (SELECT entry_id FROM entry_tags WHERE tag_id = ?)');
        args.push(scope.targetId);
      }

      if (onlyUnread) {
        where.push('e.is_read = 0');
      }

      const q = query.trim();
      if (q.length > 0) {
        where.push('(e.title LIKE ? OR e.summary LIKE ?)');
        const like = `%${q}%`;
        args.push(like, like);
      }

      const whereClause = where.length > 0 ? `WHERE ${where.join(' AND ')}` : '';
      // Omit heavy content_html/fulltext_html blobs from list queries; reader loads full row via getEntryById.
      const sql = `
        SELECT e.id, e.feed_id, COALESCE(NULLIF(e.feed_title, ''), f.title, ''),
               COALESCE(NULLIF(e.feed_icon_url, ''), f.icon_url, ''),
               e.title, e.url,
               e.author, e.summary, '', '', e.has_fulltext,
               e.thumbnail_url, e.enclosure_url, e.enclosure_type, e.is_read, e.is_read_later,
               e.is_media_archived, e.is_media_pinned, e.published_at, e.created_at, e.updated_at, e.sync_seq
        FROM entries e
        LEFT JOIN feeds f ON f.id = e.feed_id
        ${whereClause}
        ORDER BY e.published_at DESC, e.id DESC
        LIMIT 300
      `;
      const rs = await rdb.querySql(sql, args);
      const out: Entry[] = [];
      const ids: number[] = [];
      try {
        while (rs.goToNextRow()) {
          const item = this.readEntryFromRow(rs);
          out.push(item);
          ids.push(item.id);
        }
      } finally {
        rs.close();
      }
      if (ids.length > 0) {
        const tagMap = await this.loadTagsForEntryIds(rdb, ids);
        for (let i = 0; i < out.length; i++) {
          const attached = tagMap.get(out[i].id);
          if (attached) {
            out[i].tags = attached;
          }
        }
      }
      return out;
    });
  }

  getEntryById(entryId: number): Promise<Entry | null> {
    return this.runSerialized(async () => {
      const rdb = this.requireStore();
      const rs = await rdb.querySql(
        `SELECT e.id, e.feed_id, COALESCE(NULLIF(e.feed_title, ''), f.title, ''),
                COALESCE(NULLIF(e.feed_icon_url, ''), f.icon_url, ''),
                e.title, e.url,
                e.author, e.summary, e.content_html, e.fulltext_html, e.has_fulltext,
                e.thumbnail_url, e.enclosure_url, e.enclosure_type, e.is_read, e.is_read_later,
                e.is_media_archived, e.is_media_pinned, e.published_at, e.created_at, e.updated_at, e.sync_seq
         FROM entries e
         LEFT JOIN feeds f ON f.id = e.feed_id
         WHERE e.id = ?`,
        [entryId]
      );
      let entry: Entry | null = null;
      try {
        if (!rs.goToFirstRow()) {
          return null;
        }
        entry = this.readEntryFromRow(rs);
      } finally {
        rs.close();
      }
      const tagMap = await this.loadTagsForEntryIds(rdb, [entry.id]);
      entry.tags = tagMap.get(entry.id) ?? [];
      return entry;
    });
  }

  async getCapabilities(): Promise<SyncCapabilities> {
    const raw = await this.getMeta('server_capabilities');
    if (!raw) {
      return resolveSyncCapabilities(null);
    }
    try {
      const parsed = JSON.parse(raw) as SyncCapabilities;
      return resolveSyncCapabilities(parsed);
    } catch {
      return resolveSyncCapabilities(null);
    }
  }

  getServerVersion(): Promise<string> {
    return this.getMeta('server_version');
  }

  refreshServerCapabilities(resp: BootstrapResponse): Promise<void> {
    return this.runSerialized(async (): Promise<void> => {
      const rdb = this.requireStore();
      await rdb.executeSql(
        'INSERT OR REPLACE INTO sync_meta(key, value) VALUES (?, ?)',
        ['server_capabilities', JSON.stringify(resolveSyncCapabilities(resp.capabilities))]
      );
      await rdb.executeSql(
        'INSERT OR REPLACE INTO sync_meta(key, value) VALUES (?, ?)',
        ['server_version', resp.server_version ?? '']
      );
    });
  }

  upsertFolderLocal(folder: Folder): Promise<void> {
    return this.runSerialized(async (): Promise<void> => {
      const rdb = this.requireStore();
      await this.upsertFolders(rdb, [folder]);
    });
  }

  deleteFolderLocal(folderId: number): Promise<void> {
    return this.runSerialized(async (): Promise<void> => {
      const rdb = this.requireStore();
      await rdb.executeSql('UPDATE feeds SET folder_id = NULL WHERE folder_id = ?', [folderId]);
      await rdb.executeSql('DELETE FROM folders WHERE id = ?', [folderId]);
    });
  }

  upsertTagLocal(tag: Tag): Promise<void> {
    return this.runSerialized(async (): Promise<void> => {
      const rdb = this.requireStore();
      await this.upsertTags(rdb, [tag]);
    });
  }

  deleteTagLocal(tagId: number): Promise<void> {
    return this.runSerialized(async (): Promise<void> => {
      const rdb = this.requireStore();
      await rdb.executeSql('DELETE FROM entry_tags WHERE tag_id = ?', [tagId]);
      await rdb.executeSql('DELETE FROM tags WHERE id = ?', [tagId]);
    });
  }
}
