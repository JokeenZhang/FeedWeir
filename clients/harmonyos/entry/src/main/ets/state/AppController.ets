import { common, Want } from '@kit.AbilityKit';
import { hilog } from '@kit.PerformanceAnalysisKit';
import {
  BreakpointType,
  Entry,
  EntryDataSource,
  Feed,
  Folder,
  ProbeResult,
  ReaderTheme,
  ReadingListSource,
  ReadMode,
  ScopeFilter,
  ServerProfile,
  SyncMutationOp,
  Tag,
  TokenSession,
  UndoAction,
  UserInfo,
  VaultPayload
} from '../model/Types';
import { ApiClient } from '../network/ApiClient';
import { normalizeServerUrl, probeServerEndpoints } from '../network/ServerProbe';
import { CachedMedia, MediaCache } from '../media/MediaCache';
import { PodcastPlayer } from '../media/PodcastPlayer';
import { TtsController } from '../media/TtsController';
import { AccountDatabase } from '../storage/AccountDatabase';
import { TokenVault } from '../storage/TokenVault';
import { SyncEngine } from '../sync/SyncEngine';

const DOMAIN = 0x0000;
const TAG = 'FeedWeirController';

interface ProfilePatch {
  activeUrl?: string;
  username?: string;
  role?: string;
  token?: string;
}

@ObservedV2
export class AppController {
  @Trace ready: boolean = false;
  @Trace probing: boolean = false;
  @Trace authError: string = '';

  @Trace profiles: ServerProfile[] = [];
  @Trace activeProfileId: string = '';
  @Trace connectedUrl: string = '';
  @Trace user: UserInfo | null = null;
  @Trace hasUser: boolean = true;

  @Trace breakpoint: BreakpointType = 'sm';
  @Trace isDarkMode: boolean = false;
  @Trace topAvoidVp: number = 0;
  @Trace bottomAvoidVp: number = 0;
  @Trace keyboardAvoidVp: number = 0;
  @Trace leftCutoutVp: number = 0;
  @Trace rightCutoutVp: number = 0;

  @Trace folders: Folder[] = [];
  @Trace feeds: Feed[] = [];
  @Trace tags: Tag[] = [];
  @Trace totalUnread: number = 0;
  @Trace readLaterCount: number = 0;
  @Trace totalEntries: number = 0;
  @Trace entryCount: number = 0;

  @Trace scope: ScopeFilter = { scope: 'unread', targetId: 0, label: '阅读' };
  @Trace searchQuery: string = '';
  @Trace onlyUnread: boolean = false;

  @Trace readLaterSearchQuery: string = '';
  @Trace readLaterListCount: number = 0;

  @Trace subScope: ScopeFilter = { scope: 'all', targetId: 0, label: '全部文章' };
  @Trace subScopeActive: boolean = false;
  @Trace subScopeSearchQuery: string = '';
  @Trace subScopeOnlyUnread: boolean = false;
  @Trace scopeEntryCount: number = 0;
  @Trace loadingSubScope: boolean = false;

  @Trace activeReadingSource: ReadingListSource = 'main';
  @Trace readingQueueIndex: number = -1;
  @Trace readingQueueLength: number = 0;
  @Trace lastUndoAction: UndoAction | null = null;
  private readingQueue: Entry[] = [];

  @Trace selectedEntry: Entry | null = null;
  @Trace loadingEntryDetail: boolean = false;
  @Trace syncing: boolean = false;
  @Trace lastSyncError: string = '';

  @Trace readerTheme: ReaderTheme = 'auto';
  @Trace fontSize: number = 17;
  @Trace lineHeight: number = 1.75;
  @Trace readMode: ReadMode = 'feed';

  @Trace lightboxImages: string[] = [];
  @Trace lightboxIndex: number = 0;
  @Trace lightboxVisible: boolean = false;

  @Trace pendingShareUrl: string = '';
  @Trace toastMessage: string = '';
  @Trace cacheSizeBytes: number = 0;

  readonly entryDataSource: EntryDataSource = new EntryDataSource();
  readonly readLaterDataSource: EntryDataSource = new EntryDataSource();
  readonly scopeDataSource: EntryDataSource = new EntryDataSource();
  readonly podcastPlayer: PodcastPlayer = new PodcastPlayer();
  readonly ttsController: TtsController = new TtsController();

  private appContext: common.UIAbilityContext | null = null;
  private vault: TokenVault = new TokenVault();
  private db: AccountDatabase = new AccountDatabase();
  private api: ApiClient = new ApiClient();
  private syncEngine: SyncEngine = new SyncEngine(this.db, this.api);
  private mediaCache: MediaCache = new MediaCache();
  private imageUriCache: Map<string, string> = new Map();

  private connectSeq: number = 0;
  private entryDetailSeq: number = 0;
  private subScopeSeq: number = 0;
  private mutationSeq: number = 0;
  private toastTimerId: number = -1;
  private deferredReloadTimerId: number = -1;

  private cancelDeferredReload(): void {
    if (this.deferredReloadTimerId >= 0) {
      clearTimeout(this.deferredReloadTimerId);
      this.deferredReloadTimerId = -1;
    }
  }

  private scheduleDeferredReload(delayMs: number): void {
    this.cancelDeferredReload();
    this.deferredReloadTimerId = setTimeout(() => {
      this.deferredReloadTimerId = -1;
      void this.reloadFromLocalDb();
    }, delayMs);
  }

  async init(context: common.UIAbilityContext): Promise<void> {
    this.appContext = context;
    try {
      await this.vault.init(context);
      this.mediaCache.init(context);
      this.podcastPlayer.init(context);
      this.cacheSizeBytes = this.mediaCache.getCacheSizeBytes();

      this.api.setUnauthorizedHandler(() => {
        void this.handleUnauthorized();
      });

      const loaded = await this.vault.load();
      this.profiles = loaded.profiles;
      this.activeProfileId = loaded.activeProfileId;

      if (this.activeProfileId) {
        await this.connectProfile(this.activeProfileId);
      }
    } catch (err) {
      hilog.error(DOMAIN, TAG, 'AppController init failed: %{public}s', String(err));
      this.authError = `初始化失败：${String(err)}`;
    } finally {
      this.ready = true;
    }
  }

  getActiveBaseUrl(): string {
    return this.api.getBaseUrl();
  }

  getActiveToken(): string {
    return this.api.getToken();
  }

  updateBreakpointByWidthVp(widthVp: number): void {
    if (widthVp >= 840) {
      this.breakpoint = 'lg';
    } else if (widthVp >= 600) {
      this.breakpoint = 'md';
    } else {
      this.breakpoint = 'sm';
    }
  }

  updateAvoidAreas(
    topVp: number,
    bottomVp: number,
    keyboardVp: number,
    leftVp: number,
    rightVp: number
  ): void {
    this.topAvoidVp = Math.max(0, topVp);
    this.bottomAvoidVp = Math.max(0, bottomVp);
    this.keyboardAvoidVp = Math.max(0, keyboardVp);
    this.leftCutoutVp = Math.max(0, leftVp);
    this.rightCutoutVp = Math.max(0, rightVp);
  }

  showToast(msg: string): void {
    this.toastMessage = msg;
    if (this.toastTimerId >= 0) {
      clearTimeout(this.toastTimerId);
    }
    this.toastTimerId = setTimeout(() => {
      this.toastMessage = '';
      this.toastTimerId = -1;
    }, 3500);
  }

  private async persistVault(): Promise<void> {
    const payload: VaultPayload = {
      activeProfileId: this.activeProfileId,
      profiles: this.profiles
    };
    await this.vault.save(payload);
  }

  private patchProfile(profileId: string, patch: ProfilePatch): void {
    this.profiles = this.profiles.map((p): ServerProfile => {
      if (p.id !== profileId) {
        return p;
      }
      return {
        id: p.id,
        name: p.name,
        localUrl: p.localUrl,
        remoteUrl: p.remoteUrl,
        activeUrl: patch.activeUrl !== undefined ? patch.activeUrl : p.activeUrl,
        username: patch.username !== undefined ? patch.username : p.username,
        role: patch.role !== undefined ? patch.role : p.role,
        token: patch.token !== undefined ? patch.token : p.token
      };
    });
  }

  private getActiveProfile(): ServerProfile | null {
    const found = this.profiles.find((p) => p.id === this.activeProfileId);
    return found ?? null;
  }

  private async handleUnauthorized(): Promise<void> {
    const targetId = this.activeProfileId;
    if (targetId) {
      this.patchProfile(targetId, { role: '', token: '' });
      await this.persistVault();
    }
    this.api.setConnection(this.connectedUrl, '');
    this.user = null;
    this.selectedEntry = null;
    await this.podcastPlayer.stop();
    this.ttsController.stop();
    this.showToast('登录凭证已过期，请重新登录');
  }

  async probeUrls(localUrl: string, remoteUrl: string): Promise<ProbeResult> {
    return probeServerEndpoints(localUrl, remoteUrl);
  }

  async saveProfile(draft: ServerProfile): Promise<void> {
    const normLocal = normalizeServerUrl(draft.localUrl);
    const normRemote = normalizeServerUrl(draft.remoteUrl);
    if (!normLocal && !normRemote) {
      throw new Error('请至少填写一个合法的 http:// 或 https:// 服务器地址');
    }
    const existing = this.profiles.find((p) => p.id === draft.id);
    const nextProfile: ServerProfile = {
      id: draft.id,
      name: draft.name.trim() || normLocal || normRemote,
      localUrl: normLocal,
      remoteUrl: normRemote,
      activeUrl: existing?.activeUrl ?? draft.activeUrl ?? '',
      username: existing?.username ?? draft.username ?? '',
      role: existing?.role ?? draft.role ?? '',
      token: existing?.token ?? draft.token ?? ''
    };
    if (existing) {
      this.profiles = this.profiles.map((p) => (p.id === nextProfile.id ? nextProfile : p));
    } else {
      this.profiles = [...this.profiles, nextProfile];
    }
    this.activeProfileId = nextProfile.id;
    await this.persistVault();
    await this.connectProfile(nextProfile.id);
  }

  async deleteProfile(profileId: string): Promise<void> {
    this.profiles = this.profiles.filter((p) => p.id !== profileId);
    const nextId = this.profiles[0]?.id ?? '';
    this.activeProfileId = nextId;
    await this.persistVault();
    this.imageUriCache.clear();
    if (!nextId) {
      this.connectSeq += 1;
      this.connectedUrl = '';
      this.user = null;
      this.selectedEntry = null;
      this.readingQueue = [];
      this.readingQueueIndex = -1;
      this.readingQueueLength = 0;
      this.api.setConnection('', '');
      await this.db.close();
      this.entryDataSource.replaceAll([]);
      this.readLaterDataSource.replaceAll([]);
      this.scopeDataSource.replaceAll([]);
      this.entryCount = 0;
      this.readLaterListCount = 0;
      this.scopeEntryCount = 0;
      return;
    }
    await this.connectProfile(nextId);
  }

  async connectProfile(profileId: string): Promise<void> {
    const seq = ++this.connectSeq;
    const profile = this.profiles.find((p) => p.id === profileId);
    this.activeProfileId = profileId;
    this.authError = '';
    this.connectedUrl = '';
    this.user = null;
    this.selectedEntry = null;
    this.readingQueue = [];
    this.readingQueueIndex = -1;
    this.readingQueueLength = 0;
    this.imageUriCache.clear();
    this.folders = [];
    this.feeds = [];
    this.tags = [];
    this.totalUnread = 0;
    this.readLaterCount = 0;
    this.totalEntries = 0;
    this.entryDataSource.replaceAll([]);
    this.readLaterDataSource.replaceAll([]);
    this.scopeDataSource.replaceAll([]);
    this.entryCount = 0;
    this.readLaterListCount = 0;
    this.scopeEntryCount = 0;
    this.api.setConnection('', '');
    this.ttsController.stop();
    await this.podcastPlayer.stop();
    await this.db.close();

    if (seq !== this.connectSeq) {
      return;
    }

    if (!profile || (!profile.localUrl && !profile.remoteUrl && !profile.activeUrl)) {
      return;
    }

    this.probing = true;
    try {
      const probed = await probeServerEndpoints(profile.localUrl, profile.remoteUrl || profile.activeUrl);
      if (seq !== this.connectSeq) {
        return;
      }
      this.connectedUrl = probed.url;
      this.patchProfile(profile.id, { activeUrl: probed.url });
      await this.persistVault();
      if (seq !== this.connectSeq) {
        return;
      }

      this.api.setConnection(probed.url, profile.token);
      if (profile.token && profile.username && this.appContext) {
        await this.db.openForAccount(this.appContext, profile.id, profile.username);
        await this.reloadFromLocalDb();
      }

      const authRes = await this.api.authStatus();
      if (seq !== this.connectSeq) {
        return;
      }
      this.hasUser = authRes.has_user;
      if (authRes.authenticated && authRes.user) {
        this.user = authRes.user;
        await this.openAccountAndSync(profile.id, authRes.user);
      } else {
        this.user = null;
        if (profile.token) {
          this.patchProfile(profile.id, { role: '', token: '' });
          await this.persistVault();
          this.api.setConnection(probed.url, '');
        }
      }
    } catch (err) {
      if (seq === this.connectSeq) {
        if (profile.token && profile.username && this.appContext) {
          try {
            await this.db.openForAccount(this.appContext, profile.id, profile.username);
            await this.reloadFromLocalDb();
            this.user = { id: 0, username: profile.username, role: profile.role || 'user' };
            this.lastSyncError = (err as Error).message || '离线模式（服务器暂不可达）';
            return;
          } catch {
            // fall through to authError
          }
        }
        this.connectedUrl = '';
        this.user = null;
        this.authError = (err as Error).message || '无法连接 FeedWeir 服务';
      }
    } finally {
      if (seq === this.connectSeq) {
        this.probing = false;
      }
    }
  }

  async login(username: string, password: string): Promise<void> {
    const profile = this.getActiveProfile();
    if (!profile || !this.connectedUrl) {
      throw new Error('请先配置并探通可用的服务器地址');
    }
    const res = await this.api.login(username.trim(), password, 'FeedWeir HarmonyOS');
    const nextToken = (res.token ?? '').trim();
    if (!nextToken) {
      throw new Error('服务端未返回客户端 Token，请确认服务端已升级到支持多端 Bearer 鉴权的版本');
    }
    this.patchProfile(profile.id, {
      activeUrl: this.connectedUrl,
      username: res.user.username,
      role: res.user.role,
      token: nextToken
    });
    await this.persistVault();
    this.api.setConnection(this.connectedUrl, nextToken);
    this.user = res.user;
    this.hasUser = true;
    await this.openAccountAndSync(profile.id, res.user);
  }

  async logout(): Promise<void> {
    try {
      if (this.connectedUrl && this.api.getToken()) {
        await this.api.logout();
      }
    } catch {
      // always clear local credentials on explicit logout
    }
    const curId = this.activeProfileId;
    if (curId) {
      this.patchProfile(curId, { role: '', token: '' });
      await this.persistVault();
    }
    this.api.setConnection(this.connectedUrl, '');
    this.user = null;
    this.selectedEntry = null;
    this.readingQueue = [];
    this.readingQueueIndex = -1;
    this.readingQueueLength = 0;
    this.imageUriCache.clear();
    this.ttsController.stop();
    await this.podcastPlayer.stop();
    await this.db.close();
    this.entryDataSource.replaceAll([]);
    this.readLaterDataSource.replaceAll([]);
    this.scopeDataSource.replaceAll([]);
    this.entryCount = 0;
    this.readLaterListCount = 0;
    this.scopeEntryCount = 0;
  }

  private async openAccountAndSync(profileId: string, u: UserInfo): Promise<void> {
    if (!this.appContext) {
      return;
    }
    await this.db.openForAccount(this.appContext, profileId, u.username);
    await this.reloadFromLocalDb();
    await this.syncNow(false);
  }

  async syncNow(forceBootstrap: boolean = false): Promise<void> {
    if (!this.user || !this.connectedUrl || !this.api.getToken()) {
      return;
    }
    this.syncing = true;
    this.lastSyncError = '';
    try {
      await this.syncEngine.sync(forceBootstrap);
      await this.reloadFromLocalDb();
    } catch (err) {
      this.lastSyncError = (err as Error).message || '同步失败';
      hilog.warn(DOMAIN, TAG, 'Sync failed: %{public}s', this.lastSyncError);
    } finally {
      this.syncing = false;
    }
  }

  async refreshAllFeedsAndSync(): Promise<void> {
    try {
      await this.api.refreshAllFeeds();
      this.showToast('已触发服务端全量抓取');
    } catch (err) {
      this.showToast((err as Error).message || '触发刷新失败');
    }
    await this.syncNow(false);
  }

  async reloadFromLocalDb(): Promise<void> {
    this.cancelDeferredReload();
    try {
      const folders = await this.db.listFolders();
      const feeds = await this.db.listFeeds();
      const tags = await this.db.listTags();
      const counts = await this.db.getCounts();
      const entries = await this.db.queryEntries(this.scope, this.searchQuery, this.onlyUnread);
      const readLaterEntries = await this.db.queryEntries(
        { scope: 'readlater', targetId: 0, label: '稍后阅读' },
        this.readLaterSearchQuery,
        false
      );
      const scopeEntries = this.subScopeActive
        ? await this.db.queryEntries(this.subScope, this.subScopeSearchQuery, this.subScopeOnlyUnread)
        : [];
      this.folders = folders;
      this.feeds = feeds;
      this.tags = tags;
      this.totalUnread = counts.totalUnread;
      this.readLaterCount = counts.readLaterCount;
      this.totalEntries = counts.totalEntries;
      this.entryCount = entries.length;
      this.readLaterListCount = readLaterEntries.length;
      this.scopeEntryCount = scopeEntries.length;
      this.entryDataSource.replaceAll(entries);
      this.readLaterDataSource.replaceAll(readLaterEntries);
      if (this.subScopeActive) {
        this.scopeDataSource.replaceAll(scopeEntries);
      }
    } catch (err) {
      hilog.error(DOMAIN, TAG, 'reloadFromLocalDb error: %{public}s', String(err));
    }
  }

  async setScopeFilter(next: ScopeFilter): Promise<void> {
    this.scope = next;
    await this.reloadFromLocalDb();
  }

  async setSearch(q: string): Promise<void> {
    this.searchQuery = q;
    await this.reloadFromLocalDb();
  }

  async setReadLaterSearch(q: string): Promise<void> {
    this.readLaterSearchQuery = q;
    await this.reloadFromLocalDb();
  }

  async toggleOnlyUnread(): Promise<void> {
    this.onlyUnread = !this.onlyUnread;
    await this.reloadFromLocalDb();
  }

  async setSubScopeFilter(next: ScopeFilter): Promise<void> {
    const seq = ++this.subScopeSeq;
    this.subScope = next;
    this.subScopeActive = true;
    this.loadingSubScope = true;
    this.subScopeSearchQuery = '';
    this.subScopeOnlyUnread = false;
    try {
      await this.reloadFromLocalDb();
    } finally {
      if (seq === this.subScopeSeq) {
        this.loadingSubScope = false;
      }
    }
  }

  clearSubScope(): void {
    this.subScopeSeq += 1;
    this.loadingSubScope = false;
    this.subScopeActive = false;
    this.scopeDataSource.replaceAll([]);
    this.scopeEntryCount = 0;
  }

  async setSubScopeSearch(q: string): Promise<void> {
    this.subScopeSearchQuery = q;
    await this.reloadFromLocalDb();
  }

  async toggleSubScopeOnlyUnread(): Promise<void> {
    this.subScopeOnlyUnread = !this.subScopeOnlyUnread;
    await this.reloadFromLocalDb();
  }

  private getDataSourceFor(source: ReadingListSource): EntryDataSource {
    if (source === 'readlater') {
      return this.readLaterDataSource;
    }
    if (source === 'scope') {
      return this.scopeDataSource;
    }
    return this.entryDataSource;
  }

  canOpenAdjacentEntry(delta: number): boolean {
    if (this.readingQueueLength <= 0 || this.readingQueueIndex < 0) {
      return false;
    }
    const target = this.readingQueueIndex + delta;
    return target >= 0 && target < this.readingQueueLength;
  }

  async openAdjacentEntry(delta: number): Promise<boolean> {
    if (this.readingQueueLength <= 0 || this.readingQueueIndex < 0) {
      return false;
    }
    const targetIdx = this.readingQueueIndex + delta;
    if (targetIdx < 0 || targetIdx >= this.readingQueue.length) {
      return false;
    }
    this.readingQueueIndex = targetIdx;
    await this.loadSelectedEntry(this.readingQueue[targetIdx]);
    return true;
  }

  private updateEntryAcrossSources(entry: Entry): void {
    this.entryDataSource.updateItem(entry.id, () => entry);
    this.readLaterDataSource.updateItem(entry.id, () => entry);
    this.scopeDataSource.updateItem(entry.id, () => entry);
    const qIdx = this.readingQueue.findIndex((item) => item.id === entry.id);
    if (qIdx >= 0) {
      this.readingQueue[qIdx] = entry;
    }
  }

  async openEntry(entry: Entry, source: ReadingListSource = 'main'): Promise<void> {
    this.activeReadingSource = source;
    const snapshot = this.getDataSourceFor(source).getAll().slice();
    const idx = snapshot.findIndex((item) => item.id === entry.id);
    if (idx >= 0) {
      this.readingQueue = snapshot;
      this.readingQueueIndex = idx;
      this.readingQueueLength = snapshot.length;
    } else {
      this.readingQueue = [entry];
      this.readingQueueIndex = 0;
      this.readingQueueLength = 1;
    }
    await this.loadSelectedEntry(entry);
  }

  private mergeEntryContent(base: Entry, remote: Entry): Entry {
    return {
      id: base.id,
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
      published_at: base.published_at || remote.published_at,
      created_at: base.created_at || remote.created_at,
      updated_at: remote.updated_at || base.updated_at,
      sync_seq: Math.max(base.sync_seq, remote.sync_seq),
      tags: base.tags
    };
  }

  private async loadSelectedEntry(entry: Entry): Promise<void> {
    const seq = ++this.entryDetailSeq;
    this.selectedEntry = entry;
    const localCached = await this.db.getEntryById(entry.id);
    if (seq !== this.entryDetailSeq) {
      return;
    }
    const active = localCached ?? entry;
    this.selectedEntry = active;

    if (!active.is_read) {
      const deferMs = this.breakpoint === 'sm' ? 340 : 0;
      await this.toggleEntryRead(active, true, deferMs);
    }

    const latestLocal = await this.db.getEntryById(active.id);
    if (seq !== this.entryDetailSeq) {
      return;
    }
    const current = latestLocal ?? this.selectedEntry ?? active;
    if (!current.content_html && this.connectedUrl && this.api.getToken()) {
      this.loadingEntryDetail = true;
      try {
        const remote = await this.api.getEntry(current.id);
        await this.db.saveEntryContent(remote);
        const merged = (await this.db.getEntryById(current.id)) ?? this.mergeEntryContent(current, remote);
        if (seq === this.entryDetailSeq) {
          this.selectedEntry = merged;
          this.updateEntryAcrossSources(merged);
        }
      } catch (err) {
        hilog.warn(DOMAIN, TAG, 'Load entry content failed: %{public}s', String(err));
      } finally {
        if (seq === this.entryDetailSeq) {
          this.loadingEntryDetail = false;
        }
      }
    }
  }

  async fetchFulltextForSelected(): Promise<void> {
    const cur = this.selectedEntry;
    if (!cur) {
      return;
    }
    this.loadingEntryDetail = true;
    try {
      const updated = await this.api.fetchFulltext(cur.id, false);
      await this.db.saveEntryContent(updated);
      const merged = (await this.db.getEntryById(cur.id)) ?? this.mergeEntryContent(cur, updated);
      this.selectedEntry = merged;
      this.readMode = 'fulltext';
      this.updateEntryAcrossSources(merged);
    } catch (err) {
      this.showToast((err as Error).message || '提取网页全文失败');
    } finally {
      this.loadingEntryDetail = false;
    }
  }

  private async mutateEntryFlag(
    entry: Entry,
    op: SyncMutationOp,
    value: boolean,
    nextRead: boolean,
    nextReadLater: boolean,
    deferReloadMs: number = 0
  ): Promise<void> {
    await this.db.updateEntryLocalState(entry.id, nextRead, nextReadLater);
    this.mutationSeq += 1;
    const mutId = `hm_${Date.now()}_${this.mutationSeq}`;
    await this.db.enqueueMutation(
      mutId,
      op,
      entry.id,
      value,
      new Date().toISOString()
    );
    if (this.selectedEntry && this.selectedEntry.id === entry.id) {
      this.selectedEntry = this.cloneEntryWithFlags(this.selectedEntry, nextRead, nextReadLater);
    }
    if (deferReloadMs > 0) {
      this.scheduleDeferredReload(deferReloadMs);
    } else {
      await this.reloadFromLocalDb();
    }
    void this.tryFlushMutations();
  }

  async toggleEntryRead(entry: Entry, targetRead?: boolean, deferReloadMs: number = 0): Promise<void> {
    const nextRead = targetRead !== undefined ? targetRead : !entry.is_read;
    if (entry.is_read === nextRead) {
      return;
    }
    await this.mutateEntryFlag(entry, 'set_read', nextRead, nextRead, entry.is_read_later, deferReloadMs);
  }

  async toggleEntryReadLater(entry: Entry): Promise<void> {
    const nextLater = !entry.is_read_later;
    await this.mutateEntryFlag(entry, 'set_read_later', nextLater, entry.is_read, nextLater);
  }

  async toggleEntryReadWithUndo(entry: Entry): Promise<UndoAction> {
    const prevRead = entry.is_read;
    const prevReadLater = entry.is_read_later;
    const nextRead = !prevRead;
    await this.mutateEntryFlag(entry, 'set_read', nextRead, nextRead, prevReadLater);
    const action: UndoAction = {
      entryId: entry.id,
      op: 'read',
      prevRead,
      prevReadLater,
      message: nextRead ? '已标为已读' : '已标为未读'
    };
    this.lastUndoAction = action;
    return action;
  }

  async toggleEntryReadLaterWithUndo(entry: Entry): Promise<UndoAction> {
    const prevRead = entry.is_read;
    const prevReadLater = entry.is_read_later;
    const nextLater = !prevReadLater;
    await this.mutateEntryFlag(entry, 'set_read_later', nextLater, prevRead, nextLater);
    const action: UndoAction = {
      entryId: entry.id,
      op: 'readlater',
      prevRead,
      prevReadLater,
      message: nextLater ? '已加入稍后阅读' : '已移出稍后阅读'
    };
    this.lastUndoAction = action;
    return action;
  }

  async executeUndo(action?: UndoAction): Promise<void> {
    const target = action ?? this.lastUndoAction;
    if (!target) {
      return;
    }
    this.lastUndoAction = null;
    const entry = await this.db.getEntryById(target.entryId);
    if (!entry) {
      return;
    }
    if (target.op === 'read') {
      await this.mutateEntryFlag(entry, 'set_read', target.prevRead, target.prevRead, entry.is_read_later);
    } else {
      await this.mutateEntryFlag(entry, 'set_read_later', target.prevReadLater, entry.is_read, target.prevReadLater);
    }
  }

  private cloneEntryWithFlags(src: Entry, isRead: boolean, isReadLater: boolean): Entry {
    return {
      id: src.id,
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
      published_at: src.published_at,
      created_at: src.created_at,
      updated_at: src.updated_at,
      sync_seq: src.sync_seq,
      tags: src.tags
    };
  }

  private async tryFlushMutations(): Promise<void> {
    if (!this.connectedUrl || !this.api.getToken()) {
      return;
    }
    try {
      await this.syncEngine.pushPendingMutations();
    } catch {
      // keep in SQLite queue for next online sync
    }
  }

  async markScopeAllRead(overrideScope?: ScopeFilter): Promise<void> {
    try {
      const activeScope = overrideScope ?? this.scope;
      let backendScope = activeScope.scope as string;
      let targetId = activeScope.targetId;
      if (backendScope === 'unread') {
        backendScope = 'all';
        targetId = 0;
      } else if (backendScope === 'readlater') {
        backendScope = 'read_later';
        targetId = 0;
      }
      await this.api.markAllRead(backendScope, targetId);
      await this.syncNow(false);
      this.showToast('已全部标为已读');
    } catch (err) {
      this.showToast((err as Error).message || '全部标已读失败');
    }
  }

  async resolveCachedImageUri(rawUrl: string, refererUrl?: string): Promise<string> {
    const clean = (rawUrl ?? '').trim();
    if (!clean) {
      return '';
    }
    const cacheKey = `${this.activeProfileId}|${clean}|${refererUrl ?? ''}`;
    const memHit = this.imageUriCache.get(cacheKey);
    if (memHit !== undefined) {
      return memHit;
    }
    let relPath = '';
    if (clean.startsWith('/api/media/')) {
      relPath = clean;
    } else if (clean.startsWith('http://') || clean.startsWith('https://')) {
      const refPart = refererUrl ? `&ref=${encodeURIComponent(refererUrl)}` : '';
      relPath = `/api/media/proxy?url=${encodeURIComponent(clean)}${refPart}`;
    } else {
      return '';
    }
    const uri = await this.mediaCache.getOrCacheFileUri(
      this.api.getBaseUrl(),
      this.api.getToken(),
      relPath
    );
    if (this.imageUriCache.size >= 400) {
      this.imageUriCache.clear();
    }
    if (uri) {
      this.imageUriCache.set(cacheKey, uri);
    }
    this.cacheSizeBytes = this.mediaCache.getCacheSizeBytes();
    return uri;
  }

  async subscribeFeedUrl(feedUrl: string): Promise<void> {
    const created = await this.api.createFeed(feedUrl.trim());
    this.showToast(`已订阅「${created.title || created.feed_url}」`);
    await this.syncNow(false);
  }

  async fetchCachedMedia(relPath: string): Promise<CachedMedia | null> {
    const res = await this.mediaCache.getOrFetch(this.api.getBaseUrl(), this.api.getToken(), relPath);
    this.cacheSizeBytes = this.mediaCache.getCacheSizeBytes();
    return res;
  }

  async openLightboxFromReader(rawSources: string[], index: number): Promise<void> {
    if (rawSources.length === 0) {
      return;
    }
    const resolved: string[] = [];
    for (let i = 0; i < rawSources.length; i++) {
      let src = rawSources[i].trim();
      const mediaPos = src.indexOf('/api/media/');
      if (mediaPos >= 0) {
        const rel = src.substring(mediaPos);
        const filePathUri = await this.mediaCache.getOrCacheFileUri(
          this.api.getBaseUrl(),
          this.api.getToken(),
          rel
        );
        if (filePathUri) {
          src = filePathUri;
        }
      }
      if (src) {
        resolved.push(src);
      }
    }
    this.cacheSizeBytes = this.mediaCache.getCacheSizeBytes();
    this.openLightbox(resolved, index);
  }

  openExternalUrl(rawUrl: string): void {
    const clean = rawUrl.trim();
    if (!clean || (!clean.startsWith('http://') && !clean.startsWith('https://'))) {
      return;
    }
    if (!this.appContext) {
      return;
    }
    const want: Want = {
      action: 'ohos.want.action.viewData',
      entities: ['entity.system.browsable'],
      uri: clean
    };
    void this.appContext.startAbility(want).catch((err: Error) => {
      this.showToast(`无法调用系统浏览器：${err.message}`);
    });
  }

  openLightbox(images: string[], index: number): void {
    if (images.length === 0) {
      return;
    }
    this.lightboxImages = images;
    this.lightboxIndex = Math.max(0, Math.min(index, images.length - 1));
    this.lightboxVisible = true;
  }

  closeLightbox(): void {
    this.lightboxVisible = false;
  }

  clearMediaCache(): void {
    this.imageUriCache.clear();
    this.mediaCache.clearCache();
    this.cacheSizeBytes = 0;
    this.showToast('已清理图片与媒体磁盘缓存');
  }

  async playPodcastForEntry(entry: Entry): Promise<void> {
    let url = entry.enclosure_url;
    if (!url) {
      return;
    }
    if (url.startsWith('/api/media/')) {
      const signed = await this.api.signMediaPath(url);
      if (signed) {
        url = signed;
      }
    }
    await this.podcastPlayer.playTrack({
      entryId: entry.id,
      title: entry.title,
      feedTitle: entry.feed_title,
      url
    });
  }

  async listTokens(): Promise<TokenSession[]> {
    const res = await this.api.listTokens();
    return res.tokens;
  }

  async revokeToken(id: number): Promise<void> {
    await this.api.revokeToken(id);
  }

  handleIncomingWant(want: Want): void {
    let candidate = want.uri ?? '';
    if (!candidate && want.parameters) {
      const params = want.parameters;
      const textVal = params['ohos.extra.param.KEY_SHARE_TEXT'] ?? params['ability.params.stream'];
      if (typeof textVal === 'string') {
        candidate = textVal;
      }
    }
    if (!candidate) {
      return;
    }
    const match = candidate.match(/https?:\/\/[^\s"'<>]+/i);
    if (match && match[0]) {
      this.pendingShareUrl = match[0];
    }
  }

  clearPendingShareUrl(): void {
    this.pendingShareUrl = '';
  }

  async destroy(): Promise<void> {
    this.cancelDeferredReload();
    if (this.toastTimerId >= 0) {
      clearTimeout(this.toastTimerId);
      this.toastTimerId = -1;
    }
    this.ttsController.release();
    await this.podcastPlayer.release();
    await this.db.close();
  }
}

export const appController: AppController = new AppController();
