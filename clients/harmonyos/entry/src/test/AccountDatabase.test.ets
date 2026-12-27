import { describe, expect, it } from '@ohos/hypium';
import { AccountDatabase } from '../main/ets/storage/AccountDatabase';

class MetaStubDatabase extends AccountDatabase {
  storeMap: Map<string, string> = new Map();

  override getMeta(key: string): Promise<string> {
    return Promise.resolve(this.storeMap.get(key) ?? '');
  }

  override setMeta(key: string, value: string): Promise<void> {
    this.storeMap.set(key, value);
    return Promise.resolve();
  }
}

export default function accountDatabaseTest(): void {
  describe('AccountDatabase', () => {
    it('falls back safely when server_capabilities is missing or corrupt', 0, async (done: Function) => {
      const db = new MetaStubDatabase();
      const emptyCaps = await db.getCapabilities();
      expect(emptyCaps.mark_read_published_before).assertFalse();
      expect(emptyCaps.mark_unread).assertFalse();
      expect(emptyCaps.markdown_export).assertFalse();
      expect(emptyCaps.cross_feed_dedup).assertFalse();

      db.storeMap.set('server_capabilities', '{not-valid-json');
      const corruptCaps = await db.getCapabilities();
      expect(corruptCaps.mark_read_published_before).assertFalse();
      expect(corruptCaps.markdown_export).assertFalse();
      done();
    });

    it('parses valid server_capabilities and server_version from sync_meta', 0, async (done: Function) => {
      const db = new MetaStubDatabase();
      db.storeMap.set(
        'server_capabilities',
        JSON.stringify({
          mark_read_published_before: true,
          mark_unread: true,
          markdown_export: false,
          cross_feed_dedup: true
        })
      );
      db.storeMap.set('server_version', 'v2.3.4');

      const caps = await db.getCapabilities();
      expect(caps.mark_read_published_before).assertTrue();
      expect(caps.mark_unread).assertTrue();
      expect(caps.markdown_export).assertFalse();
      expect(caps.cross_feed_dedup).assertTrue();
      expect(await db.getServerVersion()).assertEqual('v2.3.4');
      done();
    });
  });
}
