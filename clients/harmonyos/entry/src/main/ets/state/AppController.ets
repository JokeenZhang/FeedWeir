import { common, Want } from '@kit.AbilityKit';
import { pasteboard } from '@kit.BasicServicesKit';
import { systemShare } from '@kit.ShareKit';
import {
  BreakpointType,
  CreateAnnotationPayload,
  createEmptySyncCapabilities,
  Entry,
  EntryAnnotation,
  EntryDataSource,
  Feed,
  FeedDefaultView,
  FeedMarginNotesMode,
  Folder,
  HandoffPrompt,
  LocateQueryParams,
  LocateResult,
  ParsedLocator,
  ProbeResult,
  ReaderTheme,
  ReadingListSource,
  ReadMode,
  RecoveryRequest,
  RefreshStatus,
  ScopeFilter,
  ServerProfile,
  SyncCapabilities,
  SyncMutationOp,
  Tag,
  TokenSession,
  UndoAction,
  UpdateAnnotationPayload,
  UserInfo,
  WorkspaceStateSnapshot
} from '../model/Types';
import { CachedMedia, MediaCache } from '../media/MediaCache';
import { PodcastPlayer } from '../media/PodcastPlayer';
import { TtsController } from '../media/TtsController';
import { ApiClient } from '../network/ApiClient';
import { AccountDatabase } from '../storage/AccountDatabase';
import { SyncEngine } from '../sync/SyncEngine';
import { appLogger } from '../utils/AppLogger';
import { AnnotationStore } from './AnnotationStore';
import { AuthSessionStore, ProfilePatch } from './AuthSessionStore';
import { FeedCatalogStore, RefreshPollCallbacks } from './FeedCatalogStore';
import {
  formatRecoverySummaryText,
  HandoffAndRecoveryStore,
  parseLocatorUrl
} from './HandoffAndRecoveryStore';
import { ReadingQueueStore } from './ReadingQueueStore';

const TAG = 'FeedWeirController';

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
  @Trace lastBatchUndoIds: number[] = [];

  @Trace selectedEntry: Entry | null = null;
  @Trace hydratingSelectedEntry: boolean = false;
  @Trace loadingEntryDetail: boolean = false;
  @Trace loadingStatusText: string = '';
  @Trace syncing: boolean = false;
  @Trace lastSyncError: string = '';

  @Trace capabilities: SyncCapabilities = createEmptySyncCapabilities();
  @Trace serverVersion: string = '';
  @Trace crossFeedDedupEnabled: boolean = false;

  @Trace readerTheme: ReaderTheme = 'auto';
  @Trace fontSize: number = 17;
  @Trace lineHeight: number = 1.75;
  @Trace readMode: ReadMode = 'feed';
  @Trace defaultReadMode: ReadMode = 'feed';
  @Trace readerWidthPx: number = 720;
  @Trace annotationMarginNotes: boolean = true;
  @Trace notesPanelPinned: boolean = false;

  @Trace entryAnnotations: EntryAnnotation[] = [];
  @Trace loadingAnnotations: boolean = false;

  @Trace collapsedFolderIds: number[] = [];
  @Trace highlightFeedId: number = 0;
  @Trace scrollToFeedSeq: number = 0;

  @Trace refreshRunning: boolean = false;
  @Trace refreshTarget: 'sidebar' | 'list' = 'sidebar';
  @Trace refreshCompleted: number = 0;
  @Trace refreshTotal: number = 0;
  @Trace refreshLabel: string = '';

  @Trace recoveryRunning: boolean = false;
  @Trace recoveryPhase: string = 'idle';
  @Trace recoverySummary: string = '';
  @Trace mediaRetrySeq: number = 0;
  @Trace logSizeBytes: number = 0;

  @Trace lightboxImages: string[] = [];
  @Trace lightboxIndex: number = 0;
  @Trace lightboxVisible: boolean = false;

  @Trace pendingShareUrl: string = '';
  @Trace pendingLocatorUrl: string = '';
  @Trace locateFallback: LocateResult | null = null;
  @Trace locateFallbackTitle: string = '';
  @Trace locateFallbackBusy: boolean = false;
  @Trace handoffPrompt: HandoffPrompt | null = null;
  @Trace pendingScrollRatio: number = 0;
  @Trace pendingScrollSeq: number = 0;
  @Trace openReaderSeq: number = 0;
  @Trace toastMessage: string = '';
  @Trace cacheSizeBytes: number = 0;

  readonly entryDataSource: EntryDataSource = new EntryDataSource();
  readonly readLaterDataSource: EntryDataSource = new EntryDataSource();
  readonly scopeDataSource: EntryDataSource = new EntryDataSource();
  readonly podcastPlayer: PodcastPlayer = new PodcastPlayer();
  readonly ttsController: TtsController = new TtsController();

  readonly authStore: AuthSessionStore = new AuthSessionStore();
  readonly catalogStore: FeedCatalogStore = new FeedCatalogStore();
  readonly queueStore: ReadingQueueStore = new ReadingQueueStore();
  readonly annotationStore: AnnotationStore = new AnnotationStore();
  readonly handoffStore: HandoffAndRecoveryStore = new HandoffAndRecoveryStore();

  private appContext: common.UIAbilityContext | null = null;
  private db: AccountDatabase = new AccountDatabase();
  private api: ApiClient = new ApiClient();
  private syncEngine: SyncEngine = new SyncEngine(this.db, this.api);
  private mediaCache: MediaCache = new MediaCache();
  private imageUriCache: Map<string, string> = new Map();

  private entryDetailSeq: number = 0;
  private subScopeSeq: number = 0;
  private mutationSeq: number = 0;
  private toastTimerId: number = -1;
  private deferredReloadTimerId: number = -1;
  private settingsSyncTimerId: number = -1;
  private lastBatchUndoEpoch: number = -1;
  private pendingSettingsPatch: Record<string, string> = {};
  private workspaceRestoredLocalForAccount: string = '';
  private workspaceRestoredRemoteForAccount: string = '';
  private hasUserNavigatedThisSession: boolean = false;

  private refreshPollCallbacks(): RefreshPollCallbacks {
    return {
      isAuthenticated: () => Boolean(this.user && this.connectedUrl && this.api.getToken()),
      onStatus: (st: RefreshStatus) => {
        this.applyRefreshStatus(st);
      },
      onStopped: () => {
        this.refreshRunning = false;
        this.refreshCompleted = 0;
        this.refreshTotal = 0;
        this.refreshLabel = '';
      },
      onNewEntriesToast: (count: number) => {
        this.showToast(`刷新完成，新增 ${count} 篇文章`);
      },
      onSync: () => this.syncNow(false)
    };
  }

  private resetRefreshUi(): void {
    this.refreshRunning = false;
    this.refreshCompleted = 0;
    this.refreshTotal = 0;
    this.refreshLabel = '';
  }

  private cancelPendingSettingsSync(): void {
    if (this.settingsSyncTimerId >= 0) {
      clearTimeout(this.settingsSyncTimerId);
      this.settingsSyncTimerId = -1;
    }
    this.pendingSettingsPatch = {};
  }

  private resetTransientSessionState(): void {
    this.entryDetailSeq += 1;
    this.annotationStore.nextSeq();
    this.queueStore.nextReloadSeq('main');
    this.queueStore.nextReloadSeq('readlater');
    this.queueStore.nextReloadSeq('scope');
    this.cancelDeferredReload();
    this.queueStore.cancelSearchDebounce();
    this.catalogStore.stopRefreshStatusPolling(() => {
      this.resetRefreshUi();
    });
    this.handoffStore.stopRecoveryStatusPolling();
    this.recoveryRunning = false;
    this.recoveryPhase = 'idle';
    this.recoverySummary = '';
    this.cancelPendingSettingsSync();
    this.handoffStore.clearProgressTimer();
    this.handoffStore.lastLocateFallbackLocator = null;
    this.handoffStore.lastReadingRatio = 0;
    this.handoffStore.lastReadingEntryId = 0;
    this.workspaceRestoredLocalForAccount = '';
    this.workspaceRestoredRemoteForAccount = '';
    this.hasUserNavigatedThisSession = false;
    this.locateFallback = null;
    this.locateFallbackTitle = '';
    this.locateFallbackBusy = false;
    this.handoffPrompt = null;
    this.pendingScrollRatio = 0;
    this.entryAnnotations = [];
    this.loadingAnnotations = false;
    this.collapsedFolderIds = [];
    this.highlightFeedId = 0;
    this.hydratingSelectedEntry = false;
    this.loadingEntryDetail = false;
    this.loadingStatusText = '';
    this.lastUndoAction = null;
    this.lastBatchUndoIds = [];
    this.lastBatchUndoEpoch = -1;
    this.syncEngine.resetSessionState();
    this.capabilities = createEmptySyncCapabilities();
    this.serverVersion = '';
    this.crossFeedDedupEnabled = false;
  }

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
    appLogger.init(context);
    let pendingProfileId = '';
    let hasOptimisticSession = false;
    try {
      await this.authStore.vault.init(context);
      await this.handoffStore.initHandoffPrefs(context);
      this.mediaCache.init(context);
      this.podcastPlayer.init(context);
      this.cacheSizeBytes = this.mediaCache.getCacheSizeBytes();
      this.logSizeBytes = appLogger.getLogSizeBytes();

      this.api.setUnauthorizedHandler(() => {
        void this.handleUnauthorized();
      });

      const loaded = await this.authStore.vault.load();
      this.profiles = loaded.profiles;
      this.activeProfileId = loaded.activeProfileId;

      if (this.activeProfileId) {
        pendingProfileId = this.activeProfileId;
        const activeProfile = this.profiles.find((p) => p.id === this.activeProfileId);
        if (activeProfile && activeProfile.token && activeProfile.username) {
          try {
            await this.db.openForAccount(context, activeProfile.id, activeProfile.username);
            const cachedUrl = activeProfile.activeUrl || activeProfile.localUrl || activeProfile.remoteUrl;
            this.connectedUrl = cachedUrl;
            this.api.setConnection(cachedUrl, activeProfile.token);
            this.user = { id: 0, username: activeProfile.username, role: activeProfile.role || 'user' };
            await this.reloadFromLocalDb(false);
            hasOptimisticSession = true;
            appLogger.info(TAG, 'init hydrated cached local session');
          } catch (dbErr) {
            this.connectedUrl = '';
            this.api.setConnection('', '');
            this.user = null;
            appLogger.warn(TAG, `init local cache hydrate failed: ${String(dbErr)}`);
          }
        }
      }
      appLogger.info(TAG, `init ready profiles=${this.profiles.length} optimistic=${hasOptimisticSession}`);
    } catch (err) {
      appLogger.error(TAG, `AppController init failed: ${String(err)}`);
      this.authError = `初始化失败：${String(err)}`;
    } finally {
      this.ready = true;
    }

    if (pendingProfileId) {
      void this.connectProfile(pendingProfileId, hasOptimisticSession);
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
    await this.authStore.saveVault(this.activeProfileId, this.profiles);
  }

  private patchProfile(profileId: string, patch: ProfilePatch): void {
    this.profiles = this.authStore.applyProfilePatch(this.profiles, profileId, patch);
  }

  private getActiveProfile(): ServerProfile | null {
    const found = this.profiles.find((p) => p.id === this.activeProfileId);
    return found ?? null;
  }

  private async handleUnauthorized(): Promise<void> {
    this.authStore.nextConnectSeq();
    const targetId = this.activeProfileId;
    if (targetId) {
      this.patchProfile(targetId, { role: '', token: '' });
      try {
        await this.persistVault();
      } catch (err) {
        appLogger.warn(TAG, `handleUnauthorized persistVault failed: ${String(err)}`);
      }
    }
    this.api.setConnection(this.connectedUrl, '');
    this.pendingLocatorUrl = '';
    this.resetTransientSessionState();
    this.user = null;
    this.selectedEntry = null;
    await this.podcastPlayer.stop();
    this.ttsController.stop();
    this.showToast('登录凭证已过期，请重新登录');
  }

  async probeUrls(localUrl: string, remoteUrl: string): Promise<ProbeResult> {
    return this.authStore.probeUrls(localUrl, remoteUrl);
  }

  async saveProfile(draft: ServerProfile): Promise<void> {
    const existing = this.profiles.find((p) => p.id === draft.id);
    const nextProfile = this.authStore.buildValidatedProfile(draft, existing);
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
      this.authStore.nextConnectSeq();
      this.pendingLocatorUrl = '';
      this.resetTransientSessionState();
      this.connectedUrl = '';
      this.user = null;
      this.selectedEntry = null;
      this.queueStore.resetQueue();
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

  private async resetSessionData(clearConnection: boolean): Promise<void> {
    this.resetTransientSessionState();
    if (clearConnection) {
      this.connectedUrl = '';
      this.api.setConnection('', '');
    }
    this.user = null;
    this.selectedEntry = null;
    this.queueStore.resetQueue();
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
    this.ttsController.stop();
    await this.podcastPlayer.stop();
    try {
      await this.db.close();
    } catch (err) {
      appLogger.warn(TAG, `resetSessionData db.close failed: ${String(err)}`);
    }
  }

  async connectProfile(profileId: string, preserveSessionWhileProbing: boolean = false): Promise<void> {
    const seq = this.authStore.nextConnectSeq();
    const profile = this.profiles.find((p) => p.id === profileId);
    this.activeProfileId = profileId;
    this.authError = '';
    if (!preserveSessionWhileProbing) {
      await this.resetSessionData(true);
    }
    if (!this.authStore.isLatestConnectSeq(seq)) {
      return;
    }
    if (!profile || (!profile.localUrl && !profile.remoteUrl && !profile.activeUrl)) {
      return;
    }

    this.probing = true;
    appLogger.info(TAG, `connectProfile start keepView=${preserveSessionWhileProbing}`);
    try {
      const probed = await this.authStore.probeUrls(profile.localUrl, profile.remoteUrl || profile.activeUrl);
      if (!this.authStore.isLatestConnectSeq(seq)) {
        return;
      }
      this.connectedUrl = probed.url;
      if (profile.activeUrl !== probed.url) {
        this.patchProfile(profile.id, { activeUrl: probed.url });
        await this.persistVault();
        if (!this.authStore.isLatestConnectSeq(seq)) {
          return;
        }
      }

      this.api.setConnection(probed.url, profile.token);
      if (!preserveSessionWhileProbing && profile.token && profile.username && this.appContext) {
        await this.db.openForAccount(this.appContext, profile.id, profile.username);
        if (!this.authStore.isLatestConnectSeq(seq)) {
          return;
        }
        await this.reloadFromLocalDb();
        if (!this.authStore.isLatestConnectSeq(seq)) {
          return;
        }
      }

      const authRes = await this.api.authStatus();
      if (!this.authStore.isLatestConnectSeq(seq)) {
        return;
      }
      this.hasUser = authRes.has_user;
      if (authRes.authenticated && authRes.user) {
        const sameHydratedAccount =
          preserveSessionWhileProbing &&
          profile.username.toLowerCase() === authRes.user.username.toLowerCase();
        if (preserveSessionWhileProbing && !sameHydratedAccount) {
          await this.resetSessionData(false);
          if (!this.authStore.isLatestConnectSeq(seq)) {
            return;
          }
        }
        this.user = authRes.user;
        appLogger.info(TAG, 'connectProfile auth ok, starting sync');
        await this.openAccountAndSync(profile.id, authRes.user, seq, sameHydratedAccount);
      } else {
        appLogger.warn(TAG, 'connectProfile session unauthenticated');
        if (profile.token) {
          this.patchProfile(profile.id, { role: '', token: '' });
          try {
            await this.persistVault();
          } catch (persistErr) {
            appLogger.warn(TAG, `connectProfile clear token persist failed: ${String(persistErr)}`);
          }
          if (!this.authStore.isLatestConnectSeq(seq)) {
            return;
          }
          this.api.setConnection(probed.url, '');
        }
        if (preserveSessionWhileProbing) {
          await this.resetSessionData(false);
          if (!this.authStore.isLatestConnectSeq(seq)) {
            return;
          }
          if (profile.token) {
            this.showToast('登录凭证已过期，请重新登录');
          }
        } else {
          this.user = null;
        }
      }
    } catch (err) {
      if (this.authStore.isLatestConnectSeq(seq)) {
        const errMsg = (err as Error).message || '无法连接 FeedWeir 服务';
        appLogger.warn(TAG, `connectProfile failed: ${errMsg}`);
        if (profile.token && profile.username && this.appContext) {
          if (preserveSessionWhileProbing) {
            this.connectedUrl = '';
            this.api.setConnection('', '');
            this.lastSyncError = errMsg || '离线模式（服务器暂不可达）';
            return;
          }
          try {
            await this.db.openForAccount(this.appContext, profile.id, profile.username);
            if (!this.authStore.isLatestConnectSeq(seq)) {
              return;
            }
            this.user = { id: 0, username: profile.username, role: profile.role || 'user' };
            await this.reloadFromLocalDb(false);
            this.lastSyncError = errMsg || '离线模式（服务器暂不可达）';
            return;
          } catch {
            // fall through to authError
          }
        }
        this.connectedUrl = '';
        this.user = null;
        this.authError = errMsg;
      }
    } finally {
      if (this.authStore.isLatestConnectSeq(seq)) {
        this.probing = false;
      }
    }
  }

  async login(username: string, password: string): Promise<void> {
    const profile = this.getActiveProfile();
    if (!profile || !this.connectedUrl) {
      throw new Error('请先配置并探通可用的服务器地址');
    }
    const targetUrl = this.connectedUrl;
    const seq = this.authStore.nextConnectSeq();
    const startedAt = Date.now();
    this.probing = false;
    appLogger.info(TAG, 'login start');
    const res = await this.api.login(username.trim(), password, 'FeedWeir HarmonyOS');
    if (!this.authStore.isLatestConnectSeq(seq)) {
      return;
    }
    const nextToken = (res.token ?? '').trim();
    if (!nextToken) {
      appLogger.warn(TAG, 'login failed: server returned empty token');
      throw new Error('服务端未返回客户端 Token，请确认服务端已升级到支持多端 Bearer 鉴权的版本');
    }
    this.patchProfile(profile.id, {
      activeUrl: targetUrl,
      username: res.user.username,
      role: res.user.role,
      token: nextToken
    });
    await this.persistVault();
    if (!this.authStore.isLatestConnectSeq(seq)) {
      return;
    }
    this.api.setConnection(targetUrl, nextToken);
    this.user = res.user;
    this.hasUser = true;
    appLogger.info(TAG, `login ok role=${res.user.role} (${Date.now() - startedAt}ms)`);
    await this.openAccountAndSync(profile.id, res.user, seq);
  }

  async logout(): Promise<void> {
    this.authStore.nextConnectSeq();
    appLogger.info(TAG, 'logout start');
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
    this.pendingLocatorUrl = '';
    this.resetTransientSessionState();
    this.user = null;
    this.selectedEntry = null;
    this.queueStore.resetQueue();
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

  private async openAccountAndSync(
    profileId: string,
    u: UserInfo,
    expectedSeq?: number,
    skipInitialReload: boolean = false
  ): Promise<void> {
    if (!this.appContext) {
      return;
    }
    await this.db.openForAccount(this.appContext, profileId, u.username);
    if (expectedSeq !== undefined && !this.authStore.isLatestConnectSeq(expectedSeq)) {
      return;
    }
    if (!skipInitialReload) {
      await this.reloadFromLocalDb();
      if (expectedSeq !== undefined && !this.authStore.isLatestConnectSeq(expectedSeq)) {
        return;
      }
    }
    await this.syncNow(false);
    if (expectedSeq !== undefined && !this.authStore.isLatestConnectSeq(expectedSeq)) {
      return;
    }
    void this.checkInitialRefreshStatus();
  }

  private async checkInitialRefreshStatus(): Promise<void> {
    if (!this.user || !this.connectedUrl || !this.api.getToken()) {
      return;
    }
    try {
      const status = await this.api.getRefreshStatus();
      if (status.running) {
        this.applyRefreshStatus(status);
        this.catalogStore.scheduleNextRefreshPoll(this.api, this.refreshPollCallbacks());
      }
    } catch {
      // ignore offline or unsupported server error
    }
  }

  private applyRefreshStatus(status: RefreshStatus): void {
    this.refreshRunning = status.running;
    this.refreshCompleted = status.completed;
    this.refreshTotal = status.total;
    if (status.running) {
      this.refreshLabel = status.total > 0
        ? `正在刷新订阅 (${status.completed}/${status.total})`
        : '正在刷新订阅...';
    } else {
      this.refreshLabel = '';
    }
  }

  async syncNow(forceBootstrap: boolean = false): Promise<void> {
    if (!this.user || !this.connectedUrl || !this.api.getToken()) {
      return;
    }
    const epoch = this.authStore.connectSeq;
    this.syncing = true;
    this.lastSyncError = '';
    try {
      await this.syncEngine.sync(forceBootstrap);
      if (!this.authStore.isLatestConnectSeq(epoch) || !this.user) {
        return;
      }
      await this.reloadFromLocalDb(true);
    } catch (err) {
      if (this.authStore.isLatestConnectSeq(epoch)) {
        this.lastSyncError = (err as Error).message || '同步失败';
      }
      appLogger.warn(TAG, `Sync failed: ${(err as Error).message || String(err)}`);
    } finally {
      if (this.authStore.isLatestConnectSeq(epoch)) {
        this.syncing = false;
      }
    }
  }

  async refreshAllFeedsAndSync(): Promise<void> {
    try {
      await this.api.refreshAllFeeds();
      this.refreshTarget = 'sidebar';
      this.refreshRunning = true;
      this.refreshCompleted = 0;
      this.refreshTotal = this.feeds.length;
      this.refreshLabel = this.feeds.length > 0 ? `正在刷新订阅 (0/${this.feeds.length})` : '正在刷新订阅...';
      this.catalogStore.scheduleNextRefreshPoll(this.api, this.refreshPollCallbacks());
    } catch (err) {
      this.showToast((err as Error).message || '触发刷新失败');
    }
  }

  private async applyRemoteSettingsFromDb(
    folders: Folder[],
    feeds: Feed[],
    tags: Tag[],
    fromRemoteSync: boolean
  ): Promise<void> {
    const settings = await this.db.getRemoteSettings();
    const keys = Object.keys(settings);
    if (keys.length === 0) {
      return;
    }
    if (settings['collapsed_folder_ids'] !== undefined) {
      try {
        const parsed = JSON.parse(settings['collapsed_folder_ids']) as number[];
        if (Array.isArray(parsed)) {
          const validIds: number[] = [];
          for (let i = 0; i < parsed.length; i++) {
            const id = parsed[i];
            if (typeof id === 'number' && Number.isFinite(id) && id > 0) {
              validIds.push(Math.floor(id));
            }
          }
          this.collapsedFolderIds = validIds;
        }
      } catch {
        // ignore invalid collapsed_folder_ids JSON
      }
    }
    if (settings['annotation_margin_notes'] !== undefined) {
      this.annotationMarginNotes = settings['annotation_margin_notes'] !== 'false';
    }
    if (settings['annotations_panel_pinned'] !== undefined) {
      this.notesPanelPinned = settings['annotations_panel_pinned'] === 'true';
    }
    if (settings['cross_feed_dedup_enabled'] !== undefined) {
      this.crossFeedDedupEnabled = settings['cross_feed_dedup_enabled'] === 'true';
    }
    if (settings['content_width'] !== undefined) {
      const rw = parseInt(settings['content_width'], 10);
      if (!Number.isNaN(rw) && (rw === 0 || (rw >= 560 && rw <= 1200))) {
        this.readerWidthPx = rw;
      }
    }
    const mode = settings['default_read_mode'];
    if (mode === 'feed' || mode === 'fulltext' || mode === 'embed') {
      this.defaultReadMode = mode;
    }
    if (settings['font_size'] !== undefined) {
      const fs = parseInt(settings['font_size'], 10);
      if (!Number.isNaN(fs) && fs >= 14 && fs <= 24) {
        this.fontSize = fs;
      }
    }
    if (settings['line_height'] !== undefined) {
      const lh = parseFloat(settings['line_height']);
      if (!Number.isNaN(lh) && lh >= 1.3 && lh <= 2.4) {
        this.lineHeight = lh;
      }
    }

    const accountKey = `${this.activeProfileId}:${this.user?.username ?? ''}`;
    const alreadyRestored = fromRemoteSync
      ? this.workspaceRestoredRemoteForAccount === accountKey
      : this.workspaceRestoredLocalForAccount === accountKey;
    if (!alreadyRestored && !this.hasUserNavigatedThisSession && this.user) {
      if (fromRemoteSync) {
        this.workspaceRestoredRemoteForAccount = accountKey;
      } else {
        this.workspaceRestoredLocalForAccount = accountKey;
      }
      const startPage = settings['start_page'] ?? '';
      if (startPage === 'last' && settings['last_workspace_state']) {
        try {
          const snap = JSON.parse(settings['last_workspace_state']) as WorkspaceStateSnapshot;
          const restored = this.handoffStore.resolveRestoredScope(snap, folders, feeds, tags);
          if (restored) {
            this.scope = restored;
          }
          if (snap.entry_id > 0 && this.breakpoint !== 'sm') {
            const cachedEntry = await this.db.getEntryById(snap.entry_id);
            if (cachedEntry) {
              void this.loadSelectedEntry(cachedEntry);
            }
          }
        } catch {
          // ignore malformed last_workspace_state
        }
      }
    }
    if (this.user && settings['last_workspace_state']) {
      const prompt = this.handoffStore.evaluateRemoteHandoff(
        settings['last_workspace_state'],
        this.selectedEntry?.id ?? 0
      );
      if (prompt) {
        this.handoffPrompt = prompt;
      }
    }
    if (this.user && this.pendingLocatorUrl) {
      void this.resolvePendingLocator();
    }
  }

  async acceptHandoffPrompt(): Promise<void> {
    const prompt = this.handoffPrompt;
    if (!prompt) {
      return;
    }
    this.handoffStore.saveDismissedHandoffTs(prompt.updatedAt);
    this.handoffPrompt = null;
    try {
      const cached = await this.db.getEntryById(prompt.entryId);
      const target = cached ? cached : await this.api.getEntry(prompt.entryId);
      if (prompt.scrollRatio > 0) {
        this.pendingScrollRatio = prompt.scrollRatio;
        this.pendingScrollSeq += 1;
      }
      await this.loadSelectedEntry(target);
      this.openReaderSeq += 1;
      if (prompt.readMode === 'fulltext' && target.has_fulltext) {
        this.readMode = 'fulltext';
      } else if (prompt.readMode === 'feed') {
        this.readMode = 'feed';
      }
    } catch (err) {
      this.showToast((err as Error).message || '无法打开接续文章');
    }
  }

  dismissHandoffPrompt(): void {
    if (this.handoffPrompt) {
      this.handoffStore.saveDismissedHandoffTs(this.handoffPrompt.updatedAt);
    }
    this.handoffPrompt = null;
  }

  reportReadingProgress(entryId: number, ratio: number): void {
    if (!this.user || entryId <= 0 || typeof ratio !== 'number' || !Number.isFinite(ratio)) {
      return;
    }
    this.handoffStore.recordReadingProgress(entryId, ratio, (id: number) => {
      if (this.user) {
        this.persistWorkspaceState(this.scope, id);
      }
    });
  }

  private queueRemoteSettingPatch(key: string, value: string): void {
    this.pendingSettingsPatch[key] = value;
    const singlePatch: Record<string, string> = {};
    singlePatch[key] = value;
    void this.db.mergeRemoteSettings(singlePatch).catch(() => {
      // ignore local settings cache failure when DB is closed
    });

    if (!this.user || !this.connectedUrl || !this.api.getToken()) {
      return;
    }
    const epoch = this.authStore.connectSeq;
    if (this.settingsSyncTimerId >= 0) {
      clearTimeout(this.settingsSyncTimerId);
    }
    this.settingsSyncTimerId = setTimeout(() => {
      this.settingsSyncTimerId = -1;
      if (!this.authStore.isLatestConnectSeq(epoch) || !this.user) {
        return;
      }
      const batch: Record<string, string> = {};
      const keys = Object.keys(this.pendingSettingsPatch);
      if (keys.length === 0) {
        return;
      }
      for (let i = 0; i < keys.length; i++) {
        batch[keys[i]] = this.pendingSettingsPatch[keys[i]];
      }
      this.pendingSettingsPatch = {};
      void this.api.updateSettings(batch)
        .then((effective) => {
          if (this.authStore.isLatestConnectSeq(epoch)) {
            return this.db.setRemoteSettings(effective);
          }
          return Promise.resolve();
        })
        .catch(() => {
          // keep local copy if offline
        });
    }, 500);
  }

  private persistWorkspaceState(scope: ScopeFilter, entryId: number): void {
    let remoteScope: string = scope.scope;
    let targetId: number = scope.targetId;
    if (scope.scope === 'unread') {
      remoteScope = 'all';
      targetId = 0;
    } else if (scope.scope === 'readlater') {
      remoteScope = 'read_later';
      targetId = 0;
    }
    const snap: Record<string, string | number> = {
      'scope': remoteScope,
      'target_id': targetId,
      'entry_id': entryId,
      'updated_at': Date.now(),
      'scroll_ratio': entryId > 0 && this.handoffStore.lastReadingEntryId === entryId
        ? this.handoffStore.lastReadingRatio
        : 0,
      'read_mode': this.readMode,
      'device_id': this.handoffStore.deviceId,
      'device_label': 'HarmonyOS',
      'entry_title': this.selectedEntry && this.selectedEntry.id === entryId
        ? this.selectedEntry.title.replace(/[\x00-\x1f\x7f]+/g, ' ').replace(/\s+/g, ' ').trim().slice(0, 200)
        : ''
    };
    this.queueRemoteSettingPatch('last_workspace_state', JSON.stringify(snap));
  }

  toggleFolderCollapsed(folderId: number): void {
    if (this.collapsedFolderIds.indexOf(folderId) >= 0) {
      this.collapsedFolderIds = this.collapsedFolderIds.filter((id) => id !== folderId);
    } else {
      this.collapsedFolderIds = [...this.collapsedFolderIds, folderId];
    }
    this.queueRemoteSettingPatch('collapsed_folder_ids', JSON.stringify(this.collapsedFolderIds));
  }

  setAnnotationMarginNotes(enabled: boolean): void {
    this.annotationMarginNotes = enabled;
    this.queueRemoteSettingPatch('annotation_margin_notes', enabled ? 'true' : 'false');
  }

  setNotesPanelPinned(pinned: boolean): void {
    this.notesPanelPinned = pinned;
    this.queueRemoteSettingPatch('annotations_panel_pinned', pinned ? 'true' : 'false');
  }

  currentSessionEpoch(): number {
    return this.authStore.connectSeq;
  }

  async setCrossFeedDedupEnabled(enabled: boolean): Promise<void> {
    if (!this.capabilities.cross_feed_dedup) {
      this.showToast('当前服务端暂不支持跨源严格 URL 去重，请先升级服务端');
      return;
    }
    if (this.crossFeedDedupEnabled === enabled) {
      return;
    }
    if (!this.user || !this.connectedUrl || !this.api.getToken()) {
      this.showToast('离线状态下无法修改服务端跨源去重设置');
      return;
    }
    const prev = this.crossFeedDedupEnabled;
    const epoch = this.authStore.connectSeq;
    this.crossFeedDedupEnabled = enabled;
    try {
      const patch: Record<string, string> = {
        'cross_feed_dedup_enabled': enabled ? 'true' : 'false'
      };
      const effective = await this.api.updateSettings(patch);
      if (!this.authStore.isLatestConnectSeq(epoch)) {
        return;
      }
      await this.db.setRemoteSettings(effective);
      this.showToast(enabled ? '已开启跨源严格 URL 去重' : '已关闭跨源严格 URL 去重');
    } catch (err) {
      if (this.authStore.isLatestConnectSeq(epoch)) {
        this.crossFeedDedupEnabled = prev;
        this.showToast((err as Error).message || '更新跨源去重设置失败，已恢复原状态');
      }
      appLogger.warn(TAG, `update cross_feed_dedup_enabled failed: ${(err as Error).message || String(err)}`);
    }
  }

  setReaderWidthPx(widthPx: number): void {
    const normalized = widthPx === 0 ? 0 : Math.min(1200, Math.max(560, Math.round(widthPx)));
    this.readerWidthPx = normalized;
    this.queueRemoteSettingPatch('content_width', String(normalized));
  }

  setReaderTypography(theme?: ReaderTheme, fontSize?: number, lineHeight?: number): void {
    if (theme !== undefined) {
      this.readerTheme = theme;
    }
    if (fontSize !== undefined) {
      const clampedSize = Math.min(24, Math.max(14, Math.round(fontSize)));
      this.fontSize = clampedSize;
      this.queueRemoteSettingPatch('font_size', String(clampedSize));
    }
    if (lineHeight !== undefined) {
      const clampedLh = Math.round(Math.min(2.4, Math.max(1.3, lineHeight)) * 100) / 100;
      this.lineHeight = clampedLh;
      this.queueRemoteSettingPatch('line_height', clampedLh.toFixed(2));
    }
  }

  effectiveReadModeForEntry(entry: Entry): ReadMode {
    const feed = this.feeds.find((f) => f.id === entry.feed_id);
    if (feed && (feed.default_view === 'feed' || feed.default_view === 'fulltext' || feed.default_view === 'embed')) {
      return feed.default_view as ReadMode;
    }
    return this.defaultReadMode;
  }

  effectiveMarginNotesForEntry(entry: Entry): boolean {
    const feed = this.feeds.find((f) => f.id === entry.feed_id);
    if (feed) {
      if (feed.margin_notes_mode === 'on') {
        return true;
      }
      if (feed.margin_notes_mode === 'off') {
        return false;
      }
    }
    return this.annotationMarginNotes;
  }

  async reloadFromLocalDb(fromRemoteSync: boolean = false): Promise<void> {
    this.cancelDeferredReload();
    const mainSeq = this.queueStore.nextReloadSeq('main');
    const rlSeq = this.queueStore.nextReloadSeq('readlater');
    const scopeSeq = this.queueStore.nextReloadSeq('scope');
    try {
      const caps = await this.db.getCapabilities();
      const srvVer = await this.db.getServerVersion();
      this.capabilities = caps;
      this.serverVersion = srvVer;

      const folders = await this.db.listFolders();
      const feeds = await this.db.listFeeds();
      const tags = await this.db.listTags();
      await this.applyRemoteSettingsFromDb(folders, feeds, tags, fromRemoteSync);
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
      if (this.selectedEntry) {
        const curId = this.selectedEntry.id;
        const latestSel = await this.db.getEntryById(curId);
        const latestAnns = await this.db.listEntryAnnotations(curId);
        if (this.selectedEntry?.id === curId) {
          if (latestSel) {
            this.selectedEntry = latestSel;
          }
          this.entryAnnotations = latestAnns;
        }
      }
      this.folders = folders;
      this.feeds = feeds;
      this.tags = tags;
      this.totalUnread = counts.totalUnread;
      this.readLaterCount = counts.readLaterCount;
      this.totalEntries = counts.totalEntries;
      if (this.queueStore.isLatestReloadSeq('main', mainSeq)) {
        this.entryCount = entries.length;
        this.entryDataSource.replaceAll(entries);
      }
      if (this.queueStore.isLatestReloadSeq('readlater', rlSeq)) {
        this.readLaterListCount = readLaterEntries.length;
        this.readLaterDataSource.replaceAll(readLaterEntries);
      }
      if (this.subScopeActive && this.queueStore.isLatestReloadSeq('scope', scopeSeq)) {
        this.scopeEntryCount = scopeEntries.length;
        this.scopeDataSource.replaceAll(scopeEntries);
      }
    } catch (err) {
      appLogger.error(TAG, `reloadFromLocalDb error: ${String(err)}`);
    }
  }

  private async reloadListSource(source: ReadingListSource): Promise<void> {
    if (source === 'scope' && !this.subScopeActive) {
      return;
    }
    try {
      const seq = this.queueStore.nextReloadSeq(source);
      const rows = source === 'readlater'
        ? await this.db.queryEntries(
            { scope: 'readlater', targetId: 0, label: '稍后阅读' },
            this.readLaterSearchQuery,
            false
          )
        : source === 'scope'
          ? await this.db.queryEntries(this.subScope, this.subScopeSearchQuery, this.subScopeOnlyUnread)
          : await this.db.queryEntries(this.scope, this.searchQuery, this.onlyUnread);
      if (!this.queueStore.isLatestReloadSeq(source, seq)) {
        return;
      }
      if (source === 'scope' && !this.subScopeActive) {
        return;
      }
      if (source === 'readlater') {
        this.readLaterListCount = rows.length;
      } else if (source === 'scope') {
        this.scopeEntryCount = rows.length;
      } else {
        this.entryCount = rows.length;
      }
      this.getDataSourceFor(source).replaceAll(rows);
    } catch (err) {
      appLogger.warn(TAG, `reloadListSource(${source}) error: ${String(err)}`);
    }
  }

  private scheduleListSearch(source: ReadingListSource, rawQuery: string): void {
    this.queueStore.scheduleSearch(source, rawQuery, () => {
      void this.reloadListSource(source);
    });
  }

  async setScopeFilter(next: ScopeFilter): Promise<void> {
    this.hasUserNavigatedThisSession = true;
    this.scope = next;
    this.queueStore.cancelSearchDebounce('main');
    this.persistWorkspaceState(next, this.selectedEntry?.id ?? 0);
    await this.reloadListSource('main');
  }

  async setSearch(q: string): Promise<void> {
    this.searchQuery = q;
    this.scheduleListSearch('main', q);
  }

  async setReadLaterSearch(q: string): Promise<void> {
    this.readLaterSearchQuery = q;
    this.scheduleListSearch('readlater', q);
  }

  async toggleOnlyUnread(): Promise<void> {
    this.onlyUnread = !this.onlyUnread;
    this.queueStore.cancelSearchDebounce('main');
    await this.reloadListSource('main');
  }

  async setSubScopeFilter(next: ScopeFilter): Promise<void> {
    this.hasUserNavigatedThisSession = true;
    const seq = ++this.subScopeSeq;
    this.subScope = next;
    this.subScopeActive = true;
    this.loadingSubScope = true;
    this.subScopeSearchQuery = '';
    this.subScopeOnlyUnread = false;
    this.queueStore.cancelSearchDebounce('scope');
    try {
      await this.reloadListSource('scope');
    } finally {
      if (seq === this.subScopeSeq) {
        this.loadingSubScope = false;
      }
    }
  }

  clearSubScope(): void {
    this.subScopeSeq += 1;
    this.queueStore.nextReloadSeq('scope');
    this.queueStore.cancelSearchDebounce('scope');
    this.loadingSubScope = false;
    this.subScopeActive = false;
    this.scopeDataSource.replaceAll([]);
    this.scopeEntryCount = 0;
  }

  async setSubScopeSearch(q: string): Promise<void> {
    this.subScopeSearchQuery = q;
    this.scheduleListSearch('scope', q);
  }

  async toggleSubScopeOnlyUnread(): Promise<void> {
    this.subScopeOnlyUnread = !this.subScopeOnlyUnread;
    this.queueStore.cancelSearchDebounce('scope');
    await this.reloadListSource('scope');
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
    if (targetIdx < 0 || targetIdx >= this.queueStore.queue.length) {
      return false;
    }
    this.hasUserNavigatedThisSession = true;
    this.readingQueueIndex = targetIdx;
    const nextEntry = this.queueStore.queue[targetIdx];
    await this.loadSelectedEntry(nextEntry);
    this.persistWorkspaceState(this.scope, nextEntry.id);
    return true;
  }

  private updateEntryAcrossSources(entry: Entry): void {
    this.entryDataSource.updateItem(entry.id, () => entry);
    this.readLaterDataSource.updateItem(entry.id, () => entry);
    this.scopeDataSource.updateItem(entry.id, () => entry);
    this.queueStore.updateQueueItem(entry);
  }

  async openEntry(entry: Entry, source: ReadingListSource = 'main'): Promise<void> {
    this.hasUserNavigatedThisSession = true;
    this.activeReadingSource = source;
    const idx = this.queueStore.replaceQueueFromSource(this.getDataSourceFor(source), entry);
    this.readingQueueIndex = idx;
    this.readingQueueLength = this.queueStore.queue.length;
    await this.loadSelectedEntry(entry);
    this.persistWorkspaceState(this.scope, entry.id);
  }

  private async loadSelectedEntry(entry: Entry): Promise<void> {
    const seq = ++this.entryDetailSeq;
    const needsLocalHydrate = !entry.content_html && !entry.fulltext_html;
    this.hydratingSelectedEntry = needsLocalHydrate;
    this.loadingEntryDetail = false;
    this.loadingStatusText = '';
    this.selectedEntry = entry;
    this.readMode = this.effectiveReadModeForEntry(entry);
    this.entryAnnotations = [];

    let active = entry;
    try {
      const localCached = await this.db.getEntryById(entry.id);
      if (seq !== this.entryDetailSeq) {
        return;
      }
      active = localCached ?? entry;
      this.selectedEntry = active;
      this.readMode = this.effectiveReadModeForEntry(active);
    } catch (err) {
      appLogger.warn(TAG, `loadSelectedEntry local hydrate failed: ${String(err)}`);
    } finally {
      if (seq === this.entryDetailSeq) {
        this.hydratingSelectedEntry = false;
      }
    }
    if (seq !== this.entryDetailSeq) {
      return;
    }

    const cachedAnns = await this.db.listEntryAnnotations(active.id);
    if (seq !== this.entryDetailSeq) {
      return;
    }
    this.entryAnnotations = cachedAnns;
    void this.refreshEntryAnnotations(active.id);

    if (!active.is_read) {
      const deferMs = this.breakpoint === 'sm' ? 340 : 0;
      await this.toggleEntryRead(active, true, deferMs);
    }

    const latestLocal = await this.db.getEntryById(active.id);
    if (seq !== this.entryDetailSeq) {
      return;
    }
    let current = latestLocal ?? this.selectedEntry ?? active;
    const targetMode = this.effectiveReadModeForEntry(current);
    const needsDetail = !current.content_html;
    const needsFulltext = targetMode === 'fulltext' && !(current.has_fulltext && current.fulltext_html);

    if ((needsDetail || needsFulltext) && this.connectedUrl && this.api.getToken()) {
      this.loadingEntryDetail = true;
      this.loadingStatusText = needsDetail && needsFulltext
        ? '正在加载并提取全文...'
        : needsFulltext
          ? '正在提取网页全文...'
          : '正在加载正文...';
      try {
        if (needsDetail) {
          const remote = await this.api.getEntry(current.id);
          await this.db.saveEntryContent(remote);
          const merged = (await this.db.getEntryById(current.id)) ?? this.queueStore.mergeEntryContent(current, remote);
          if (seq !== this.entryDetailSeq) {
            return;
          }
          current = merged;
          this.selectedEntry = merged;
          this.updateEntryAcrossSources(merged);
        }
        if (targetMode === 'fulltext' && !(current.has_fulltext && current.fulltext_html)) {
          const ftUpdated = await this.api.fetchFulltext(current.id, false);
          await this.db.saveEntryContent(ftUpdated);
          const ftMerged = (await this.db.getEntryById(current.id)) ?? this.queueStore.mergeEntryContent(current, ftUpdated);
          if (seq !== this.entryDetailSeq) {
            return;
          }
          this.selectedEntry = ftMerged;
          this.updateEntryAcrossSources(ftMerged);
        }
      } catch (err) {
        appLogger.warn(TAG, `Load entry content failed: ${String(err)}`);
      } finally {
        if (seq === this.entryDetailSeq) {
          this.loadingEntryDetail = false;
          this.loadingStatusText = '';
        }
      }
    }
  }

  async fetchFulltextForSelected(force: boolean = false): Promise<void> {
    const cur = this.selectedEntry;
    if (!cur) {
      return;
    }
    const seq = this.entryDetailSeq;
    const targetId = cur.id;
    if (!force && !cur.fulltext_html) {
      try {
        const local = await this.db.getEntryById(targetId);
        if (seq !== this.entryDetailSeq || this.selectedEntry?.id !== targetId) {
          return;
        }
        if (local && local.has_fulltext && local.fulltext_html) {
          this.selectedEntry = local;
          this.readMode = 'fulltext';
          return;
        }
      } catch {
        // fall through to remote fetch
      }
    }
    this.loadingEntryDetail = true;
    this.loadingStatusText = '正在提取网页全文...';
    try {
      const updated = await this.api.fetchFulltext(targetId, force);
      await this.db.saveEntryContent(updated);
      const merged = (await this.db.getEntryById(targetId)) ?? this.queueStore.mergeEntryContent(cur, updated);
      if (seq !== this.entryDetailSeq || this.selectedEntry?.id !== targetId) {
        return;
      }
      this.selectedEntry = merged;
      this.readMode = 'fulltext';
      this.updateEntryAcrossSources(merged);
    } catch (err) {
      this.showToast((err as Error).message || '提取网页全文失败');
    } finally {
      if (seq === this.entryDetailSeq) {
        this.loadingEntryDetail = false;
        this.loadingStatusText = '';
      }
    }
  }

  async copyEntryMarkdown(entryId: number, mode: 'full' | 'highlights' = 'full'): Promise<boolean> {
    if (!this.capabilities.markdown_export) {
      this.showToast('当前服务端暂不支持 Markdown 导出，请先升级服务端');
      return false;
    }
    if (!this.connectedUrl || !this.api.getToken()) {
      this.showToast('当前处于离线模式，无法导出 Markdown');
      return false;
    }
    try {
      const md = await this.queueStore.exportMarkdown(this.api, entryId, mode);
      const data = pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, md);
      await pasteboard.getSystemPasteboard().setData(data);
      this.showToast(mode === 'highlights' ? '已复制划线与笔记 Markdown' : '已复制文章 Markdown');
      return true;
    } catch (err) {
      this.showToast((err as Error).message || '导出 Markdown 失败');
      return false;
    }
  }

  async shareEntryMarkdown(entryId: number, mode: 'full' | 'highlights' = 'full'): Promise<boolean> {
    if (!this.capabilities.markdown_export) {
      this.showToast('当前服务端暂不支持 Markdown 导出，请先升级服务端');
      return false;
    }
    if (!this.connectedUrl || !this.api.getToken()) {
      this.showToast('当前处于离线模式，无法导出 Markdown');
      return false;
    }
    try {
      const md = await this.queueStore.exportMarkdown(this.api, entryId, mode);
      if (!this.appContext) {
        const data = pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, md);
        await pasteboard.getSystemPasteboard().setData(data);
        this.showToast('已复制到剪贴板');
        return true;
      }
      try {
        const shareData = new systemShare.SharedData({
          utd: 'general.plain-text',
          content: md,
          title: this.selectedEntry?.title || 'FeedWeir Markdown'
        });
        const shareController = new systemShare.ShareController(shareData);
        await shareController.show(this.appContext, {
          selectionMode: systemShare.SelectionMode.SINGLE
        });
        return true;
      } catch (shareErr) {
        appLogger.warn(TAG, `system share markdown fallback to clipboard: ${(shareErr as Error).message || String(shareErr)}`);
        const data = pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, md);
        await pasteboard.getSystemPasteboard().setData(data);
        this.showToast('系统分享不可用，已改为复制 Markdown 到剪贴板');
        return true;
      }
    } catch (err) {
      this.showToast((err as Error).message || '导出 Markdown 失败');
      return false;
    }
  }

  async toggleEntryMediaPin(entry: Entry): Promise<void> {
    if (!this.connectedUrl || !this.api.getToken()) {
      this.showToast('当前处于离线模式，无法调整永久归档');
      return;
    }
    const targetId = entry.id;
    const currentlyPinned = Boolean(entry.is_media_pinned);
    try {
      const res = currentlyPinned
        ? await this.api.unarchiveEntryMedia(targetId)
        : await this.api.archiveEntryMedia(targetId);
      const updatedEntry = res.entry;
      await this.db.saveEntryContent(updatedEntry);
      await this.db.updateEntryMediaPin(
        targetId,
        Boolean(updatedEntry.is_media_pinned),
        Boolean(updatedEntry.is_media_archived)
      );
      const reloaded = (await this.db.getEntryById(targetId)) ?? this.queueStore.mergeEntryContent(entry, updatedEntry);
      if (this.selectedEntry && this.selectedEntry.id === targetId) {
        this.selectedEntry = reloaded;
      }
      this.updateEntryAcrossSources(reloaded);
      this.showToast(
        reloaded.is_media_pinned
          ? `已永久离线归档（缓存 ${res.archived_count ?? 0} 个媒体）`
          : '已取消永久离线归档'
      );
    } catch (err) {
      this.showToast((err as Error).message || '操作离线归档失败');
    }
  }

  async refreshEntryAnnotations(entryId: number): Promise<void> {
    if (!this.user || !this.connectedUrl || !this.api.getToken()) {
      return;
    }
    const seq = this.annotationStore.nextSeq();
    this.loadingAnnotations = true;
    try {
      const list = await this.api.listEntryAnnotations(entryId);
      await this.db.replaceEntryAnnotations(entryId, list);
      if (this.annotationStore.isLatestSeq(seq) && this.selectedEntry?.id === entryId) {
        this.entryAnnotations = list;
      }
    } catch {
      // keep local cached annotations on network failure
    } finally {
      if (this.annotationStore.isLatestSeq(seq)) {
        this.loadingAnnotations = false;
      }
    }
  }

  async createAnnotation(entryId: number, payload: CreateAnnotationPayload): Promise<EntryAnnotation | null> {
    try {
      const created = await this.annotationStore.create(this.api, this.db, entryId, payload);
      if (this.selectedEntry?.id === entryId) {
        this.entryAnnotations = await this.db.listEntryAnnotations(entryId);
      }
      return created;
    } catch (err) {
      this.showToast((err as Error).message || '创建笔记失败');
      return null;
    }
  }

  async updateAnnotation(annotationId: number, payload: UpdateAnnotationPayload): Promise<EntryAnnotation | null> {
    try {
      const updated = await this.annotationStore.update(this.api, this.db, annotationId, payload);
      if (this.selectedEntry?.id === updated.entry_id) {
        this.entryAnnotations = await this.db.listEntryAnnotations(updated.entry_id);
      }
      return updated;
    } catch (err) {
      this.showToast((err as Error).message || '更新笔记失败');
      return null;
    }
  }

  async deleteAnnotation(annotationId: number): Promise<boolean> {
    const entryId = this.selectedEntry?.id ?? 0;
    try {
      await this.annotationStore.remove(this.api, this.db, annotationId);
      if (entryId > 0) {
        this.entryAnnotations = await this.db.listEntryAnnotations(entryId);
      }
      return true;
    } catch (err) {
      this.showToast((err as Error).message || '删除笔记失败');
      return false;
    }
  }

  async addAnnotationComment(annotationId: number, content: string): Promise<EntryAnnotation | null> {
    if (!content.trim()) {
      return null;
    }
    try {
      const updated = await this.annotationStore.addComment(this.api, this.db, annotationId, content);
      if (this.selectedEntry?.id === updated.entry_id) {
        this.entryAnnotations = await this.db.listEntryAnnotations(updated.entry_id);
      }
      return updated;
    } catch (err) {
      this.showToast((err as Error).message || '追加评论失败');
      return null;
    }
  }

  async updateAnnotationComment(
    annotationId: number,
    commentId: number,
    content: string
  ): Promise<EntryAnnotation | null> {
    if (!content.trim()) {
      return null;
    }
    try {
      const updated = await this.annotationStore.updateComment(this.api, this.db, annotationId, commentId, content);
      if (this.selectedEntry?.id === updated.entry_id) {
        this.entryAnnotations = await this.db.listEntryAnnotations(updated.entry_id);
      }
      return updated;
    } catch (err) {
      this.showToast((err as Error).message || '修改评论失败');
      return null;
    }
  }

  async deleteAnnotationComment(annotationId: number, commentId: number): Promise<EntryAnnotation | null> {
    try {
      const updated = await this.annotationStore.deleteComment(this.api, this.db, annotationId, commentId);
      if (this.selectedEntry?.id === updated.entry_id) {
        this.entryAnnotations = await this.db.listEntryAnnotations(updated.entry_id);
      }
      return updated;
    } catch (err) {
      this.showToast((err as Error).message || '删除评论失败');
      return null;
    }
  }

  async toggleEntryTag(entry: Entry, tag: Tag): Promise<void> {
    if (!this.connectedUrl || !this.api.getToken()) {
      this.showToast('当前处于离线模式，无法修改标签');
      return;
    }
    const attached = Boolean(entry.tags && entry.tags.some((t) => t.id === tag.id));
    try {
      const merged = await this.annotationStore.toggleEntryTag(this.api, this.db, entry, tag);
      if (this.selectedEntry && this.selectedEntry.id === entry.id) {
        this.selectedEntry = merged;
      }
      this.updateEntryAcrossSources(merged);
      this.showToast(attached ? `已移除标签「${tag.name}」` : `已添加标签「${tag.name}」`);
    } catch (err) {
      this.showToast((err as Error).message || '更新文章标签失败');
    }
  }

  async createFolder(name: string): Promise<Folder | null> {
    try {
      const created = await this.catalogStore.createFolder(this.api, this.db, name);
      await this.reloadFromLocalDb();
      this.showToast(`已创建文件夹「${created.name}」`);
      return created;
    } catch (err) {
      this.showToast((err as Error).message || '创建文件夹失败');
      return null;
    }
  }

  async deleteFolder(folderId: number): Promise<boolean> {
    try {
      await this.catalogStore.deleteFolder(this.api, this.db, folderId);
      if (this.scope.scope === 'folder' && this.scope.targetId === folderId) {
        this.scope = { scope: 'unread', targetId: 0, label: '阅读' };
      }
      if (this.subScope.scope === 'folder' && this.subScope.targetId === folderId) {
        this.subScope = { scope: 'all', targetId: 0, label: '全部文章' };
      }
      await this.reloadFromLocalDb();
      this.showToast('已删除文件夹');
      return true;
    } catch (err) {
      this.showToast((err as Error).message || '删除文件夹失败');
      return false;
    }
  }

  async createTag(name: string, color: string = '#0ea5e9'): Promise<Tag | null> {
    try {
      const created = await this.catalogStore.createTag(this.api, this.db, name, color);
      await this.reloadFromLocalDb();
      this.showToast(`已创建标签「${created.name}」`);
      return created;
    } catch (err) {
      this.showToast((err as Error).message || '创建标签失败');
      return null;
    }
  }

  async deleteTag(tagId: number): Promise<boolean> {
    try {
      await this.catalogStore.deleteTag(this.api, this.db, tagId);
      if (this.scope.scope === 'tag' && this.scope.targetId === tagId) {
        this.scope = { scope: 'unread', targetId: 0, label: '阅读' };
      }
      if (this.subScope.scope === 'tag' && this.subScope.targetId === tagId) {
        this.subScope = { scope: 'all', targetId: 0, label: '全部文章' };
      }
      await this.reloadFromLocalDb();
      this.showToast('已删除标签');
      return true;
    } catch (err) {
      this.showToast((err as Error).message || '删除标签失败');
      return false;
    }
  }

  async refreshSingleFeed(feed: Feed, target: 'sidebar' | 'list' = 'sidebar'): Promise<void> {
    const startedOwnProgress = !this.refreshRunning;
    if (startedOwnProgress) {
      this.refreshTarget = target;
      this.refreshRunning = true;
      this.refreshCompleted = 0;
      this.refreshTotal = 0;
      this.refreshLabel = `正在刷新「${feed.title || feed.feed_url}」...`;
    }
    try {
      await this.api.refreshFeed(feed.id);
      this.showToast(`已刷新「${feed.title}」`);
      await this.syncNow(false);
    } catch (err) {
      this.showToast((err as Error).message || '刷新订阅失败');
    } finally {
      if (startedOwnProgress && this.refreshTotal === 0) {
        this.refreshRunning = false;
        this.refreshLabel = '';
      }
    }
  }

  async toggleFeedPin(feed: Feed): Promise<void> {
    try {
      const updated = await this.catalogStore.updateFeedPin(this.api, this.db, feed);
      await this.reloadFromLocalDb();
      this.showToast(updated.is_pinned ? `已置顶「${updated.title}」` : `已取消置顶「${updated.title}」`);
    } catch (err) {
      this.showToast((err as Error).message || '更新置顶状态失败');
    }
  }

  async updateFeedDefaultView(feed: Feed, view: FeedDefaultView): Promise<Feed | null> {
    try {
      const updated = await this.catalogStore.updateFeedDefaultView(this.api, this.db, feed, view);
      await this.reloadFromLocalDb();
      return updated;
    } catch (err) {
      this.showToast((err as Error).message || '更新阅读模式失败');
      return null;
    }
  }

  async updateFeedMarginNotesMode(feed: Feed, mode: FeedMarginNotesMode): Promise<void> {
    try {
      const updated = await this.catalogStore.updateFeedMarginNotesMode(this.api, this.db, feed, mode);
      await this.reloadFromLocalDb();
      const label = mode === 'on' ? '开启' : mode === 'off' ? '关闭' : '跟随全局';
      this.showToast(`已设置「${updated.title}」侧边备注：${label}`);
    } catch (err) {
      this.showToast((err as Error).message || '更新侧边备注设置失败');
    }
  }

  async backfillFeedFulltext(feed: Feed, limit: number = 30): Promise<void> {
    try {
      const res = await this.api.backfillFeedFulltext(feed.id, limit);
      if (res.already_running) {
        this.showToast(`「${feed.title}」正在补抓全文，请稍候`);
      } else if (res.queued > 0) {
        this.showToast(`已排队为「${feed.title}」补抓 ${res.queued} 篇全文`);
      } else {
        this.showToast(`「${feed.title}」暂无待补抓的历史文章`);
      }
    } catch (err) {
      this.showToast((err as Error).message || '触发补抓全文失败');
    }
  }

  async unsubscribeFeed(feed: Feed): Promise<void> {
    try {
      await this.catalogStore.unsubscribeFeed(this.api, this.db, feed.id);
      if (this.scope.scope === 'feed' && this.scope.targetId === feed.id) {
        this.scope = { scope: 'unread', targetId: 0, label: '阅读' };
      }
      if (this.selectedEntry && this.selectedEntry.feed_id === feed.id) {
        const refreshed = await this.db.getEntryById(this.selectedEntry.id);
        if (refreshed) {
          this.selectedEntry = refreshed;
        } else {
          this.selectedEntry = null;
          this.entryAnnotations = [];
        }
      }
      await this.reloadFromLocalDb();
      this.showToast(`已退订「${feed.title}」`);
      void this.syncNow(false);
    } catch (err) {
      this.showToast((err as Error).message || '退订失败');
    }
  }

  jumpToFeed(feedId: number): void {
    const feed = this.feeds.find((f) => f.id === feedId);
    if (feed && feed.folder_id !== null && this.collapsedFolderIds.indexOf(feed.folder_id) >= 0) {
      this.collapsedFolderIds = this.collapsedFolderIds.filter((id) => id !== feed.folder_id);
      this.queueRemoteSettingPatch('collapsed_folder_ids', JSON.stringify(this.collapsedFolderIds));
    }
    this.highlightFeedId = feedId;
    this.scrollToFeedSeq += 1;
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
      this.selectedEntry = this.queueStore.cloneEntryWithFlags(this.selectedEntry, nextRead, nextReadLater);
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

  async markScopeAllRead(overrideScope?: ScopeFilter): Promise<number[]> {
    const epoch = this.authStore.connectSeq;
    try {
      const res = await this.queueStore.markScopeRead(this.api, overrideScope ?? this.scope);
      if (!this.authStore.isLatestConnectSeq(epoch)) {
        return [];
      }
      const undoIds = this.capabilities.mark_unread && res.undoable && res.marked_entry_ids ? res.marked_entry_ids : [];
      this.lastBatchUndoIds = undoIds;
      this.lastBatchUndoEpoch = epoch;
      await this.syncNow(false);
      if (!this.authStore.isLatestConnectSeq(epoch)) {
        return [];
      }
      const count = res.marked_count ?? 0;
      this.showToast(count > 0 ? `已将 ${count} 篇文章标为已读` : '已全部标为已读');
      return undoIds;
    } catch (err) {
      if (this.authStore.isLatestConnectSeq(epoch)) {
        this.showToast((err as Error).message || '全部标已读失败');
      }
      return [];
    }
  }

  async markScopeReadBefore(publishedBeforeIso: string, overrideScope?: ScopeFilter): Promise<number[]> {
    if (!this.capabilities.mark_read_published_before) {
      this.showToast('当前服务端暂不支持按发布时间标已读，请先升级服务端');
      return [];
    }
    const epoch = this.authStore.connectSeq;
    try {
      const res = await this.queueStore.markScopeRead(this.api, overrideScope ?? this.scope, publishedBeforeIso);
      if (!this.authStore.isLatestConnectSeq(epoch)) {
        return [];
      }
      const undoIds = this.capabilities.mark_unread && res.undoable && res.marked_entry_ids ? res.marked_entry_ids : [];
      this.lastBatchUndoIds = undoIds;
      this.lastBatchUndoEpoch = epoch;
      await this.syncNow(false);
      if (!this.authStore.isLatestConnectSeq(epoch)) {
        return [];
      }
      const count = res.marked_count ?? 0;
      this.showToast(count > 0 ? `已将 ${count} 篇旧文章标为已读` : '该时间前无未读文章');
      return undoIds;
    } catch (err) {
      if (this.authStore.isLatestConnectSeq(epoch)) {
        this.showToast((err as Error).message || '按时间标已读失败');
      }
      return [];
    }
  }

  async undoBatchMarkRead(entryIds?: number[], expectedEpoch?: number): Promise<void> {
    if (expectedEpoch !== undefined && !this.authStore.isLatestConnectSeq(expectedEpoch)) {
      return;
    }
    if (expectedEpoch === undefined && this.lastBatchUndoEpoch !== this.authStore.connectSeq) {
      return;
    }
    const ids = entryIds && entryIds.length > 0 ? entryIds : this.lastBatchUndoIds;
    if (ids.length === 0 || !this.capabilities.mark_unread) {
      return;
    }
    const epoch = this.authStore.connectSeq;
    try {
      const res = await this.queueStore.undoBatchMarkRead(this.api, ids);
      if (!this.authStore.isLatestConnectSeq(epoch)) {
        return;
      }
      this.lastBatchUndoIds = [];
      this.lastBatchUndoEpoch = -1;
      await this.syncNow(false);
      if (!this.authStore.isLatestConnectSeq(epoch)) {
        return;
      }
      this.showToast(`已撤销并恢复 ${res.restored_count ?? ids.length} 篇未读`);
    } catch (err) {
      if (this.authStore.isLatestConnectSeq(epoch)) {
        this.showToast((err as Error).message || '撤销批量已读失败');
      }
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
    const created = await this.catalogStore.subscribeFeedUrl(this.api, feedUrl);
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
    if (!clean || (!clean.startsWith('http://') && !clean.startsWith('https://')) || !this.appContext) {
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
    this.mediaRetrySeq += 1;
    appLogger.info('MediaCache', 'cleared local media cache');
    this.showToast('已清理图片与媒体磁盘缓存');
  }

  refreshLogSize(): void {
    this.logSizeBytes = appLogger.getLogSizeBytes();
  }

  getDiagnosticLogsText(maxLines: number = 400): string {
    const header = appLogger.buildDiagnosticHeader(this.connectedUrl, this.user?.role ?? 'unknown');
    const body = appLogger.readRecentLogs(maxLines);
    return body ? `${header}${body}\n` : `${header}(暂无客户端日志记录)\n`;
  }

  clearClientLogs(): void {
    appLogger.clearLogs();
    this.logSizeBytes = 0;
    this.showToast('已清空客户端日志');
  }

  async refreshRecoveryStatusOnce(): Promise<void> {
    const epoch = this.authStore.connectSeq;
    try {
      const st = await this.api.getRecoveryStatus();
      if (!this.authStore.isLatestConnectSeq(epoch) || !this.user) {
        return;
      }
      this.handoffStore.recoveryPollFailures = 0;
      const wasRunning = this.recoveryRunning;
      this.recoveryRunning = st.running;
      this.recoveryPhase = st.phase;
      this.recoverySummary = formatRecoverySummaryText(st);
      if (st.running) {
        this.handoffStore.scheduleNextRecoveryPoll(1500, () => {
          void this.refreshRecoveryStatusOnce();
        });
      } else if (wasRunning) {
        this.handoffStore.stopRecoveryStatusPolling();
        this.mediaRetrySeq += 1;
        this.showToast(st.phase === 'done' ? '网络恢复与补拉已完成' : (st.last_error || '补拉已结束'));
        await this.syncNow(false);
      }
    } catch (err) {
      if (!this.authStore.isLatestConnectSeq(epoch) || !this.user) {
        return;
      }
      appLogger.warn('Recovery', `poll status failed: ${String(err)}`);
      if (this.recoveryRunning) {
        this.handoffStore.recoveryPollFailures += 1;
        if (this.handoffStore.recoveryPollFailures >= 5) {
          this.handoffStore.stopRecoveryStatusPolling();
          this.recoveryRunning = false;
          this.recoverySummary = '网络异常，已暂停状态轮询，稍后可重新查看';
        } else {
          const waitMs = Math.min(8000, 1500 * this.handoffStore.recoveryPollFailures);
          this.handoffStore.scheduleNextRecoveryPoll(waitMs, () => {
            void this.refreshRecoveryStatusOnce();
          });
        }
      }
    }
  }

  async startRecovery(req: RecoveryRequest): Promise<void> {
    if (!req.refresh_feeds && !req.backfill_media && !req.backfill_fulltext) {
      this.showToast('请至少选择一项补拉操作');
      return;
    }
    const epoch = this.authStore.connectSeq;
    try {
      const res = await this.api.runRecovery(req);
      if (!this.authStore.isLatestConnectSeq(epoch) || !this.user) {
        return;
      }
      this.handoffStore.recoveryPollFailures = 0;
      this.recoveryRunning = res.status.running;
      this.recoveryPhase = res.status.phase;
      this.recoverySummary = formatRecoverySummaryText(res.status);
      this.handoffStore.scheduleNextRecoveryPoll(1500, () => {
        void this.refreshRecoveryStatusOnce();
      });
      this.showToast(res.already_running ? '已有补拉任务在后台运行' : '已在后台启动网络恢复与补拉');
      appLogger.info('Recovery', `started window=${req.window} scope=${req.feed_scope} ignore_cache=${req.ignore_cache}`);
    } catch (err) {
      if (!this.authStore.isLatestConnectSeq(epoch) || !this.user) {
        return;
      }
      const msg = (err as Error).message || '启动补拉失败';
      appLogger.warn('Recovery', `start failed: ${msg}`);
      this.showToast(msg);
    }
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
    return this.authStore.listTokens(this.api);
  }

  async revokeToken(id: number): Promise<void> {
    await this.authStore.revokeToken(this.api, id);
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
    const deepMatch = candidate.match(/feedweir:\/\/(?:open(?:\?[^\s"'<>]+)?|s\/[0-9A-Za-z]{6,16}(?=[?#\s"'<>]|$)|post\/(?:p[0-9A-Za-z]{10}|\d+)(?:\?[^\s"'<>]+)?(?=[#\s"'<>]|$)|feed\/(?:f[0-9A-Za-z]{10}|\d+)(?=[?#\s"'<>]|$))/i);
    if (deepMatch && deepMatch[0]) {
      this.pendingLocatorUrl = deepMatch[0];
      if (this.user && this.connectedUrl && this.api.getToken()) {
        void this.resolvePendingLocator();
      }
      return;
    }
    const match = candidate.match(/https?:\/\/[^\s"'<>]+/i);
    if (match && match[0]) {
      const httpUrl = match[0];
      if (this.handoffStore.isFeedWeirLocatorHttpUrl(httpUrl, this.connectedUrl, this.profiles)) {
        this.pendingLocatorUrl = httpUrl;
        if (this.user && this.connectedUrl && this.api.getToken()) {
          void this.resolvePendingLocator();
        }
        return;
      }
      this.pendingShareUrl = httpUrl;
    }
  }

  async resolvePendingLocator(): Promise<void> {
    const raw = this.pendingLocatorUrl;
    if (!raw) {
      return;
    }
    this.pendingLocatorUrl = '';
    const locator = parseLocatorUrl(raw);
    if (!locator) {
      this.showToast('无效的接续或分享链接');
      return;
    }
    await this.executeLocate(locator);
  }

  private async executeLocate(locator: ParsedLocator): Promise<void> {
    try {
      const params: LocateQueryParams = locator.code ? { code: locator.code } : { type: locator.type };
      if (locator.entryPublicId) {
        params.entry_public_id = locator.entryPublicId;
      } else if (locator.entryId > 0) {
        params.entry_id = locator.entryId;
      }
      if (locator.feedPublicId) {
        params.feed_public_id = locator.feedPublicId;
      } else if (locator.feedId > 0) {
        params.feed_id = locator.feedId;
      }
      if (locator.articleUrl) {
        params.u = locator.articleUrl;
      }
      if (locator.feedUrl) {
        params.f = locator.feedUrl;
      }
      const res = await this.api.locate(params);
      const effectivePos = locator.pos > 0 ? locator.pos : (res.pos ?? 0);
      const effectiveTitle = locator.title || res.title || '';
      if (res.status === 'matched_entry' && res.entry) {
        this.locateFallback = null;
        this.handoffStore.lastLocateFallbackLocator = null;
        if (effectivePos > 0) {
          this.pendingScrollRatio = Math.min(1, effectivePos / 100);
          this.pendingScrollSeq += 1;
        }
        await this.loadSelectedEntry(res.entry);
        this.openReaderSeq += 1;
        this.showToast(res.match_by === 'canonical_url' ? '已按规范链接定位到文章' : '已定位到文章');
        return;
      }
      if (res.status === 'matched_feed' && res.feed) {
        this.locateFallback = null;
        this.handoffStore.lastLocateFallbackLocator = null;
        this.jumpToFeed(res.feed.id);
        this.showToast(`已定位到订阅源「${res.feed.title}」`);
        return;
      }
      this.handoffStore.lastLocateFallbackLocator = locator;
      this.locateFallbackTitle = effectiveTitle || (res.feed ? res.feed.title : '') || res.article_url || res.feed_url || '未命名内容';
      this.locateFallback = res;
    } catch (err) {
      appLogger.warn(TAG, `locate failed: ${(err as Error).message || String(err)}`);
      this.showToast((err as Error).message || '定位链接失败');
    }
  }

  dismissLocateFallback(): void {
    this.locateFallback = null;
    this.locateFallbackTitle = '';
    this.handoffStore.lastLocateFallbackLocator = null;
  }

  async refreshFallbackFeed(): Promise<void> {
    const fb = this.locateFallback;
    const loc = this.handoffStore.lastLocateFallbackLocator;
    if (!fb || !fb.feed || !loc || this.locateFallbackBusy) {
      return;
    }
    this.locateFallbackBusy = true;
    try {
      await this.api.refreshFeed(fb.feed.id);
      await this.syncEngine.sync(false);
      await this.reloadFromLocalDb();
      await this.executeLocate(loc);
    } catch (err) {
      this.showToast((err as Error).message || '刷新失败');
    } finally {
      this.locateFallbackBusy = false;
    }
  }

  async subscribeFallbackFeed(): Promise<void> {
    const fb = this.locateFallback;
    const loc = this.handoffStore.lastLocateFallbackLocator;
    const feedUrl = fb?.feed_url || loc?.feedUrl || '';
    if (!feedUrl || !loc || this.locateFallbackBusy) {
      return;
    }
    this.locateFallbackBusy = true;
    try {
      const created = await this.api.createFeed(feedUrl);
      await this.syncEngine.sync(false);
      await this.reloadFromLocalDb();
      this.showToast(`已订阅「${created.title}」`);
      const nextLoc: ParsedLocator = {
        type: loc.type,
        code: loc.code,
        entryId: loc.entryId,
        entryPublicId: loc.entryPublicId,
        feedId: created.id,
        feedPublicId: loc.feedPublicId,
        articleUrl: loc.articleUrl,
        feedUrl: loc.feedUrl,
        title: loc.title,
        pos: loc.pos,
        quote: loc.quote
      };
      await this.executeLocate(nextLoc);
    } catch (err) {
      this.showToast((err as Error).message || '订阅失败');
    } finally {
      this.locateFallbackBusy = false;
    }
  }

  async clipFallbackArticle(): Promise<void> {
    const fb = this.locateFallback;
    const loc = this.handoffStore.lastLocateFallbackLocator;
    const articleUrl = fb?.article_url || loc?.articleUrl || '';
    if (!articleUrl || this.locateFallbackBusy) {
      return;
    }
    this.locateFallbackBusy = true;
    try {
      const res = await this.api.clipArticle(articleUrl, loc?.title || undefined);
      this.dismissLocateFallback();
      await this.loadSelectedEntry(res.entry);
      this.openReaderSeq += 1;
      this.showToast(res.duplicate ? '已在稍后阅读中找到该文章' : '已剪藏到稍后阅读');
    } catch (err) {
      this.showToast((err as Error).message || '剪藏失败');
    } finally {
      this.locateFallbackBusy = false;
    }
  }

  buildShareLinkForCurrentEntry(): string {
    const cur = this.selectedEntry;
    if (!cur || !this.connectedUrl) {
      return '';
    }
    const base = this.connectedUrl.replace(/\/+$/, '');
    const pct = this.handoffStore.lastReadingEntryId === cur.id && this.handoffStore.lastReadingRatio > 0
      ? Math.round(this.handoffStore.lastReadingRatio * 100)
      : 0;
    const entryRef = cur.public_id ? cur.public_id : String(cur.id);
    return pct > 0 ? `${base}/post/${entryRef}?p=${pct}` : `${base}/post/${entryRef}`;
  }

  async copyShareLinkForCurrentEntry(): Promise<void> {
    const cur = this.selectedEntry;
    if (!cur || !this.connectedUrl) {
      this.showToast('当前无法生成分享链接');
      return;
    }
    const base = this.connectedUrl.replace(/\/+$/, '');
    const pct = this.handoffStore.lastReadingEntryId === cur.id && this.handoffStore.lastReadingRatio > 0
      ? Math.round(this.handoffStore.lastReadingRatio * 100)
      : 0;
    let link = this.buildShareLinkForCurrentEntry();
    let usedShortCode = false;
    try {
      const created = await this.api.createShareLink({
        type: 'entry',
        entry_id: cur.id,
        pos: pct
      });
      if (created && created.code) {
        link = `${base}/s/${created.code}`;
        usedShortCode = true;
      }
    } catch (err) {
      appLogger.warn(TAG, `create share link failed, falling back to /post/:id: ${(err as Error).message || String(err)}`);
    }
    try {
      const data = pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, link);
      await pasteboard.getSystemPasteboard().setData(data);
      this.showToast(usedShortCode ? '已复制短分享链接' : '已复制文章链接（离线回退）');
    } catch (err) {
      appLogger.warn(TAG, `copy share link failed: ${(err as Error).message || String(err)}`);
      this.showToast('复制链接失败');
    }
  }

  clearPendingShareUrl(): void {
    this.pendingShareUrl = '';
  }

  async destroy(): Promise<void> {
    this.cancelDeferredReload();
    this.queueStore.cancelSearchDebounce();
    this.catalogStore.stopRefreshStatusPolling();
    this.handoffStore.stopRecoveryStatusPolling();
    this.cancelPendingSettingsSync();
    this.handoffStore.clearProgressTimer();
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
