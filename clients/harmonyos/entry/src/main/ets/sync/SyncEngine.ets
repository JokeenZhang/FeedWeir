import { PendingMutationRow, SyncMutationItem } from '../model/Types';
import { ApiClient, HttpStatusError } from '../network/ApiClient';
import { AccountDatabase } from '../storage/AccountDatabase';
import { appLogger } from '../utils/AppLogger';

export class SyncEngine {
  private db: AccountDatabase;
  private api: ApiClient;
  private inFlight: Promise<void> | null = null;
  private pendingForceBootstrap: boolean = false;
  private pushInFlight: Promise<void> | null = null;
  private pushDirty: boolean = false;
  private capabilitiesProbedThisSession: boolean = false;
  private sessionGen: number = 0;

  constructor(db: AccountDatabase, api: ApiClient) {
    this.db = db;
    this.api = api;
  }

  resetSessionState(): void {
    this.sessionGen += 1;
    this.capabilitiesProbedThisSession = false;
  }

  async sync(forceBootstrap: boolean = false): Promise<void> {
    if (this.inFlight) {
      if (forceBootstrap) {
        this.pendingForceBootstrap = true;
      }
      return this.inFlight;
    }
    const run = this.runSyncLoop(forceBootstrap).finally(() => {
      this.inFlight = null;
    });
    this.inFlight = run;
    return run;
  }

  private async runSyncLoop(initialForceBootstrap: boolean): Promise<void> {
    let runBootstrap = initialForceBootstrap;
    while (true) {
      try {
        await this.executeSync(runBootstrap);
      } catch (err) {
        if (!this.pendingForceBootstrap) {
          throw err as Error;
        }
      }
      if (!this.pendingForceBootstrap) {
        return;
      }
      this.pendingForceBootstrap = false;
      runBootstrap = true;
    }
  }

  private async executeSync(forceBootstrap: boolean): Promise<void> {
    await this.pushPendingMutations();

    const currentSeq = await this.db.getSyncSeq();
    if (forceBootstrap || currentSeq <= 0) {
      await this.runFullBootstrap();
      return;
    }

    const storedCaps = await this.db.getMeta('server_capabilities');
    if (!this.capabilitiesProbedThisSession || !storedCaps) {
      await this.probeCapabilitiesWithoutReset();
    }

    const mediaBackfilled = await this.db.getMeta('media_cols_backfilled');
    const phase5Backfilled = await this.db.getMeta('phase5_sync_backfilled');
    if (mediaBackfilled !== '1' || phase5Backfilled !== '1') {
      appLogger.info('SyncEngine', `backfill triggered from seq=0 media=${mediaBackfilled} phase5=${phase5Backfilled}`);
      await this.pullChangesFrom(0, false);
      await this.db.setMeta('media_cols_backfilled', '1');
      await this.db.setMeta('phase5_sync_backfilled', '1');
      return;
    }

    await this.pullChangesFrom(currentSeq, true);
  }

  async pushPendingMutations(): Promise<void> {
    this.pushDirty = true;
    if (this.pushInFlight) {
      return this.pushInFlight;
    }
    const run = this.drainPendingMutationsLoop().finally(() => {
      this.pushInFlight = null;
    });
    this.pushInFlight = run;
    return run;
  }

  private async drainPendingMutationsLoop(): Promise<void> {
    while (this.pushDirty) {
      this.pushDirty = false;
      const pending: PendingMutationRow[] = await this.db.listPendingMutations();
      if (pending.length === 0) {
        return;
      }
      const batchSize = 50;
      for (let offset = 0; offset < pending.length; offset += batchSize) {
        const slice = pending.slice(offset, offset + batchSize);
        const items: SyncMutationItem[] = slice.map((row): SyncMutationItem => ({
          client_mutation_id: row.clientMutationId,
          op: row.op,
          entry_id: row.entryId,
          value: row.value,
          client_ts: row.clientTs
        }));
        const resp = await this.api.syncMutations({ mutations: items });
        const doneIds: string[] = [];
        let rejectedCount = 0;
        for (let i = 0; i < resp.results.length; i++) {
          const res = resp.results[i];
          const permanentReject =
            res.error === 'entry not found' ||
            res.error === 'unsupported op' ||
            res.error === 'unsupported scope' ||
            res.error === 'entry_id and value are required' ||
            res.error === 'client_mutation_id exceeds maximum length of 128';
          if (!res.ok) {
            rejectedCount += 1;
          }
          if (res.ok || permanentReject) {
            doneIds.push(res.client_mutation_id);
          }
        }
        if (rejectedCount > 0) {
          appLogger.warn('SyncEngine', `mutations had rejections count=${rejectedCount} batch=${resp.results.length}`);
        }
        await this.db.removePendingMutations(doneIds);
      }
    }
  }

  private async probeCapabilitiesWithoutReset(): Promise<void> {
    const gen = this.sessionGen;
    try {
      const boot = await this.api.bootstrap();
      if (this.sessionGen !== gen) {
        return;
      }
      await this.db.refreshServerCapabilities(boot);
      if (this.sessionGen !== gen) {
        return;
      }
      this.capabilitiesProbedThisSession = true;
      appLogger.info('SyncEngine', `capabilities refreshed server_version=${boot.server_version ?? ''}`);
    } catch (err) {
      if (this.sessionGen !== gen) {
        return;
      }
      if (err instanceof HttpStatusError && err.status === 401) {
        throw err;
      }
      appLogger.warn('SyncEngine', `capabilities probe failed: ${(err as Error).message || String(err)}`);
    }
  }

  private async runFullBootstrap(): Promise<void> {
    appLogger.info('SyncEngine', 'starting full bootstrap sync');
    const boot = await this.api.bootstrap();
    await this.db.applyBootstrapMetadata(boot);
    this.capabilitiesProbedThisSession = true;
    await this.pullChangesFrom(0, false);
    await this.db.setMeta('media_cols_backfilled', '1');
    await this.db.setMeta('phase5_sync_backfilled', '1');
    appLogger.info('SyncEngine', `full bootstrap completed sync_seq=${boot.sync_seq}`);
  }

  private async pullChangesFrom(startSeq: number, allowResetRetry: boolean): Promise<void> {
    const startedAt = Date.now();
    let cursorSeq = startSeq;
    let hasMore = true;
    let pages = 0;
    let appliedEntries = 0;
    while (hasMore && pages < 100) {
      pages += 1;
      const changes = await this.api.syncChanges(cursorSeq, 200, false);
      if (changes.reset_required) {
        appLogger.warn('SyncEngine', `server requested sync reset from cursor=${cursorSeq}`);
        if (allowResetRetry) {
          await this.runFullBootstrap();
        }
        return;
      }
      await this.db.applyChanges(changes);
      appliedEntries += changes.entries?.length ?? 0;
      cursorSeq = changes.has_more ? changes.next_seq : changes.latest_seq;
      hasMore = Boolean(changes.has_more);
    }
    appLogger.info(
      'SyncEngine',
      `pullChanges done start=${startSeq} end=${cursorSeq} pages=${pages} entries=${appliedEntries} has_more=${hasMore} (${Date.now() - startedAt}ms)`
    );
  }
}
