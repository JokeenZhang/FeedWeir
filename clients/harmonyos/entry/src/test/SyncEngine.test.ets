import { describe, expect, it } from '@ohos/hypium';
import {
  BootstrapResponse,
  PendingMutationRow,
  resolveSyncCapabilities,
  SyncCapabilities,
  SyncChangesResponse,
  SyncMutationItem,
  SyncMutationResult,
  SyncMutationsRequest,
  SyncMutationsResponse
} from '../main/ets/model/Types';
import { ApiClient } from '../main/ets/network/ApiClient';
import { AccountDatabase } from '../main/ets/storage/AccountDatabase';
import { SyncEngine } from '../main/ets/sync/SyncEngine';

class FakeDb extends AccountDatabase {
  syncSeq: number = 0;
  meta: Map<string, string> = new Map();
  pending: PendingMutationRow[] = [];
  bootstrapCalls: number = 0;
  appliedChangesCount: number = 0;
  removedMutationIds: string[] = [];

  override getSyncSeq(): Promise<number> {
    return Promise.resolve(this.syncSeq);
  }

  override getMeta(key: string): Promise<string> {
    return Promise.resolve(this.meta.get(key) ?? '');
  }

  override setMeta(key: string, value: string): Promise<void> {
    this.meta.set(key, value);
    return Promise.resolve();
  }

  override listPendingMutations(): Promise<PendingMutationRow[]> {
    return Promise.resolve(this.pending.slice());
  }

  override removePendingMutations(ids: string[]): Promise<void> {
    this.removedMutationIds = this.removedMutationIds.concat(ids);
    this.pending = this.pending.filter((row) => ids.indexOf(row.clientMutationId) < 0);
    return Promise.resolve();
  }

  override applyBootstrapMetadata(resp: BootstrapResponse): Promise<void> {
    this.bootstrapCalls += 1;
    this.syncSeq = 0;
    this.meta.set('server_version', resp.server_version ?? '');
    this.meta.set('server_capabilities', JSON.stringify(resolveSyncCapabilities(resp.capabilities)));
    return Promise.resolve();
  }

  override refreshServerCapabilities(resp: BootstrapResponse): Promise<void> {
    this.meta.set('server_version', resp.server_version ?? '');
    this.meta.set('server_capabilities', JSON.stringify(resolveSyncCapabilities(resp.capabilities)));
    return Promise.resolve();
  }

  override applyChanges(resp: SyncChangesResponse): Promise<void> {
    this.appliedChangesCount += 1;
    this.syncSeq = resp.has_more ? resp.next_seq : resp.latest_seq;
    return Promise.resolve();
  }
}

class FakeApi extends ApiClient {
  bootstrapCount: number = 0;
  mutationBatches: number[] = [];
  changesCursors: number[] = [];
  triggerResetOnce: boolean = false;
  paginateOnce: boolean = false;

  override bootstrap(): Promise<BootstrapResponse> {
    this.bootstrapCount += 1;
    const caps: SyncCapabilities = {
      mark_read_published_before: true,
      mark_unread: true,
      markdown_export: true,
      cross_feed_dedup: true
    };
    const resp: BootstrapResponse = {
      server_version: 'v1.2.3',
      sync_seq: 10,
      total_unread: 0,
      read_later_count: 0,
      folders: [],
      feeds: [],
      tags: [],
      capabilities: caps
    };
    return Promise.resolve(resp);
  }

  override syncChanges(sinceSeq: number, _limit?: number, _includeContent?: boolean): Promise<SyncChangesResponse> {
    this.changesCursors.push(sinceSeq);
    if (this.triggerResetOnce) {
      this.triggerResetOnce = false;
      const resetResp: SyncChangesResponse = {
        entries: [],
        deleted_entry_ids: [],
        has_more: false,
        next_seq: 0,
        latest_seq: 10,
        reset_required: true
      };
      return Promise.resolve(resetResp);
    }
    if (this.paginateOnce && sinceSeq === 0) {
      this.paginateOnce = false;
      const page1: SyncChangesResponse = {
        entries: [],
        deleted_entry_ids: [],
        has_more: true,
        next_seq: 5,
        latest_seq: 10,
        reset_required: false
      };
      return Promise.resolve(page1);
    }
    const done: SyncChangesResponse = {
      entries: [],
      deleted_entry_ids: [],
      has_more: false,
      next_seq: 10,
      latest_seq: 10,
      reset_required: false
    };
    return Promise.resolve(done);
  }

  override syncMutations(reqBody: SyncMutationsRequest): Promise<SyncMutationsResponse> {
    this.mutationBatches.push(reqBody.mutations.length);
    const results: SyncMutationResult[] = reqBody.mutations.map((m: SyncMutationItem): SyncMutationResult => {
      if (m.client_mutation_id === 'perm_err') {
        const errRes: SyncMutationResult = { client_mutation_id: m.client_mutation_id, ok: false, error: 'entry not found' };
        return errRes;
      }
      if (m.client_mutation_id === 'temp_err') {
        const tmpRes: SyncMutationResult = { client_mutation_id: m.client_mutation_id, ok: false, error: 'server busy' };
        return tmpRes;
      }
      const okRes: SyncMutationResult = { client_mutation_id: m.client_mutation_id, ok: true };
      return okRes;
    });
    const resp: SyncMutationsResponse = { results, sync_seq: 10 };
    return Promise.resolve(resp);
  }
}

export default function syncEngineTest(): void {
  describe('SyncEngine', () => {
    it('runs full bootstrap and paginated changes on fresh db', 0, async (done: Function) => {
      const db = new FakeDb();
      const api = new FakeApi();
      api.paginateOnce = true;
      const engine = new SyncEngine(db, api);

      await engine.sync(false);
      expect(db.bootstrapCalls).assertEqual(1);
      expect(api.bootstrapCount).assertEqual(1);
      expect(api.changesCursors.length).assertEqual(2);
      expect(api.changesCursors[0]).assertEqual(0);
      expect(api.changesCursors[1]).assertEqual(5);
      expect(db.syncSeq).assertEqual(10);
      expect(db.meta.get('media_cols_backfilled') ?? '').assertEqual('1');
      expect(db.meta.get('phase5_sync_backfilled') ?? '').assertEqual('1');
      done();
    });

    it('retries full bootstrap when server signals reset_required', 0, async (done: Function) => {
      const db = new FakeDb();
      db.syncSeq = 4;
      db.meta.set('media_cols_backfilled', '1');
      db.meta.set('phase5_sync_backfilled', '1');
      const api = new FakeApi();
      api.triggerResetOnce = true;
      const engine = new SyncEngine(db, api);

      await engine.sync(false);
      expect(db.bootstrapCalls).assertEqual(1);
      expect(db.syncSeq).assertEqual(10);
      done();
    });

    it('batches pending mutations up to 50 and retains transient failures', 0, async (done: Function) => {
      const db = new FakeDb();
      for (let i = 0; i < 55; i++) {
        db.pending.push({
          id: i + 1,
          clientMutationId: `m_${i}`,
          op: 'set_read',
          entryId: i + 1,
          value: true,
          clientTs: '2026-12-27T00:00:00Z'
        });
      }
      db.pending.push({
        id: 56,
        clientMutationId: 'perm_err',
        op: 'set_read',
        entryId: 999,
        value: true,
        clientTs: '2026-12-27T00:00:00Z'
      });
      db.pending.push({
        id: 57,
        clientMutationId: 'temp_err',
        op: 'set_read',
        entryId: 1000,
        value: true,
        clientTs: '2026-12-27T00:00:00Z'
      });
      const api = new FakeApi();
      const engine = new SyncEngine(db, api);

      await engine.pushPendingMutations();
      expect(api.mutationBatches.length).assertEqual(2);
      expect(api.mutationBatches[0]).assertEqual(50);
      expect(api.mutationBatches[1]).assertEqual(7);
      expect(db.removedMutationIds.indexOf('perm_err') >= 0).assertTrue();
      expect(db.removedMutationIds.indexOf('temp_err') < 0).assertTrue();
      expect(db.pending.length).assertEqual(1);
      expect(db.pending[0].clientMutationId).assertEqual('temp_err');
      done();
    });

    it('coalesces concurrent forceBootstrap into follow-up bootstrap', 0, async (done: Function) => {
      const db = new FakeDb();
      db.syncSeq = 10;
      db.meta.set('media_cols_backfilled', '1');
      db.meta.set('phase5_sync_backfilled', '1');
      const api = new FakeApi();
      const engine = new SyncEngine(db, api);

      const p1 = engine.sync(false);
      const p2 = engine.sync(true);
      await Promise.all([p1, p2]);
      expect(db.bootstrapCalls).assertEqual(1);
      done();
    });

    it('probes capabilities without resetting sync_seq on incremental sync', 0, async (done: Function) => {
      const db = new FakeDb();
      db.syncSeq = 10;
      db.meta.set('media_cols_backfilled', '1');
      db.meta.set('phase5_sync_backfilled', '1');
      const api = new FakeApi();
      const engine = new SyncEngine(db, api);

      await engine.sync(false);
      expect(api.bootstrapCount).assertEqual(1);
      expect(db.bootstrapCalls).assertEqual(0);
      expect(db.syncSeq).assertEqual(10);
      expect(api.changesCursors.length).assertEqual(1);
      expect(api.changesCursors[0]).assertEqual(10);
      expect(db.meta.get('server_version')).assertEqual('v1.2.3');
      const rawCaps = db.meta.get('server_capabilities') ?? '';
      expect(rawCaps.indexOf('"markdown_export":true') >= 0).assertTrue();

      // Second sync in same session skips redundant capability probe.
      await engine.sync(false);
      expect(api.bootstrapCount).assertEqual(1);
      done();
    });
  });
}
