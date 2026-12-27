import { describe, expect, it } from '@ohos/hypium';
import { Entry, EntryDataSource, resolveSyncCapabilities, SyncCapabilities } from '../main/ets/model/Types';
import { HttpStatusError } from '../main/ets/network/ApiClient';

function makeEntry(id: number, title: string, isRead: boolean): Entry {
  return {
    id,
    feed_id: 1,
    feed_title: 'Feed',
    title,
    url: `https://example.com/${id}`,
    author: 'Author',
    summary: 'Summary',
    content_html: '',
    fulltext_html: '',
    has_fulltext: false,
    enclosure_url: '',
    enclosure_type: '',
    is_read: isRead,
    is_read_later: false,
    published_at: '2026-12-27T00:00:00Z',
    created_at: '2026-12-27T00:00:00Z',
    updated_at: '2026-12-27T00:00:00Z',
    sync_seq: id,
    tags: []
  };
}

class RecordingListener implements DataChangeListener {
  reloads: number = 0;
  changes: number[] = [];

  onDataReloaded(): void {
    this.reloads += 1;
  }

  onDataAdd(_index: number): void {}
  onDataAdded(_index: number): void {}
  onDataMove(_from: number, _to: number): void {}
  onDataMoved(_from: number, _to: number): void {}
  onDataDelete(_index: number): void {}
  onDataDeleted(_index: number): void {}
  onDataChange(index: number): void {
    this.changes.push(index);
  }
  onDataChanged(_index: number): void {}
  onDatasetChange(_dataOperations: DataOperation[]): void {}
}

export default function capabilitiesAndModelsTest(): void {
  describe('CapabilitiesAndModels', () => {
    it('falls back to all-false capabilities on legacy server', 0, () => {
      const capsNull = resolveSyncCapabilities(null);
      const capsUndef = resolveSyncCapabilities(undefined);
      expect(capsNull.mark_read_published_before).assertFalse();
      expect(capsNull.mark_unread).assertFalse();
      expect(capsNull.markdown_export).assertFalse();
      expect(capsNull.cross_feed_dedup).assertFalse();
      expect(capsUndef.markdown_export).assertFalse();
    });

    it('preserves full and partial server capabilities', 0, () => {
      const full: SyncCapabilities = {
        mark_read_published_before: true,
        mark_unread: true,
        markdown_export: true,
        cross_feed_dedup: true
      };
      const resolved = resolveSyncCapabilities(full);
      expect(resolved.mark_read_published_before).assertTrue();
      expect(resolved.mark_unread).assertTrue();
      expect(resolved.markdown_export).assertTrue();
      expect(resolved.cross_feed_dedup).assertTrue();
    });

    it('manages EntryDataSource updates and listeners', 0, () => {
      const ds = new EntryDataSource();
      const listener = new RecordingListener();
      ds.registerDataChangeListener(listener);

      ds.replaceAll([makeEntry(1, 'First', false), makeEntry(2, 'Second', false)]);
      expect(ds.totalCount()).assertEqual(2);
      expect(listener.reloads).assertEqual(1);

      ds.updateItem(2, (cur: Entry): Entry => makeEntry(cur.id, cur.title, true));
      expect(ds.getData(1).is_read).assertTrue();
      expect(listener.changes.length).assertEqual(1);
      expect(listener.changes[0]).assertEqual(1);

      ds.unregisterDataChangeListener(listener);
      ds.replaceAll([]);
      expect(ds.totalCount()).assertEqual(0);
      expect(listener.reloads).assertEqual(1);
    });

    it('constructs HttpStatusError with status and message', 0, () => {
      const err = new HttpStatusError(404, 'entry not found');
      expect(err.status).assertEqual(404);
      expect(err.message).assertEqual('entry not found');
    });
  });
}
