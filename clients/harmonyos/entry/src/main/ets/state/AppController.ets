import { common, Want } from '@kit.AbilityKit';
import { preferences } from '@kit.ArkData';
import { pasteboard } from '@kit.BasicServicesKit';
import {
  AnnotationColor,
  BreakpointType,
  CreateAnnotationPayload,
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
  RecoveryStatus,
  RefreshStatus,
  ScopeFilter,
  ScopeType,
  ServerProfile,
  SyncMutationOp,
  Tag,
  TokenSession,
  UndoAction,
  UpdateAnnotationPayload,
  UpdateFeedPayload,
  UserInfo,
  VaultPayload,
  WorkspaceStateSnapshot
} from '../model/Types';
import { ApiClient } from '../network/ApiClient';
import { normalizeServerUrl, probeServerEndpoints } from '../network/ServerProbe';
import { CachedMedia, MediaCache } from '../media/MediaCache';
import { PodcastPlayer } from '../media/PodcastPlayer';
import { TtsController } from '../media/TtsController';
import { AccountDatabase } from '../storage/AccountDatabase';
import { TokenVault } from '../storage/TokenVault';
import { SyncEngine } from '../sync/SyncEngine';
import { appLogger } from '../utils/AppLogger';

const TAG = 'FeedWeirController';
const SEARCH_DEBOUNCE_MS = 180;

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
  @Trace hydratingSelectedEntry: boolean = false;
  @Trace loadingEntryDetail: boolean = false;
  @Trace loadingStatusText: string = '';
  @Trace syncing: boolean = false;
  @Trace lastSyncError: string = '';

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

  private appContext: common.UIAbilityContext | null = null;
  private vault: TokenVault = new TokenVault();
  private db: AccountDatabase = new AccountDatabase();
  private api: ApiClient = new ApiClient();
  private syncEngine: SyncEngine = new SyncEngine(this.db, this.api);
  private mediaCache: MediaCache = new MediaCache();
  private imageUriCache: Map<string, string> = new Map();

  private connectSeq: number = 0;
  private entryDetailSeq: number = 0;
  private annotationsSeq: number = 0;
  private subScopeSeq: number = 0;
  private mutationSeq: number = 0;
  private toastTimerId: number = -1;
  private deferredReloadTimerId: number = -1;
  private searchTimerIds: Map<ReadingListSource, number> = new Map();
  private listReloadSeqs: Map<ReadingListSource, number> = new Map();
  private refreshPollTimerId: number = -1;
  private recoveryPollTimerId: number = -1;
  private recoveryPollFailures: number = 0;
  private settingsSyncTimerId: number = -1;
  private pendingSettingsPatch: Record<string, string> = {};
  private workspaceRestoredLocalForAccount: string = '';
  private workspaceRestoredRemoteForAccount: string = '';
  private hasUserNavigatedThisSession: boolean = false;
  private deviceId: string = '';
  private handoffPrefs: preferences.Preferences | null = null;
  private lastReadingRatio: number = 0;
  private lastReadingEntryId: number = 0;
  private lastProgressPersistTs: number = 0;
  private progressFlushTimerId: number = -1;
  private progressFlushEntryId: number = 0;
  private dismissedHandoffTs: number = 0;
  private lastLocateFallbackLocator: ParsedLocator | null = null;

  private stopRefreshStatusPolling(resetState: boolean = true): void {
    if (this.refreshPollTimerId >= 0) {
      clearTimeout(this.refreshPollTimerId);
      this.refreshPollTimerId = -1;
    }
    if (resetState) {
      this.refreshRunning = false;
      this.refreshCompleted = 0;
      this.refreshTotal = 0;
      this.refreshLabel = '';
    }
  }

  private cancelPendingSettingsSync(): void {
    if (this.settingsSyncTimerId >= 0) {
      clearTimeout(this.settingsSyncTimerId);
      this.settingsSyncTimerId = -1;
    }
    this.pendingSettingsPatch = {};
  }

  private stopRecoveryStatusPolling(): void {
    if (this.recoveryPollTimerId >= 0) {
      clearTimeout(this.recoveryPollTimerId);
      this.recoveryPollTimerId = -1;
    }
  }

  private nextListReloadSeq(source: ReadingListSource): number {
    const next = (this.listReloadSeqs.get(source) ?? 0) + 1;
    this.listReloadSeqs.set(source, next);
    return next;
  }

  private isLatestListReloadSeq(source: ReadingListSource, seq: number): boolean {
    return (this.listReloadSeqs.get(source) ?? 0) === seq;
  }

  private cancelSearchDebounce(source?: ReadingListSource): void {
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

  private resetTransientSessionState(): void {
    this.entryDetailSeq += 1;
    this.annotationsSeq += 1;
    this.nextListReloadSeq('main');
    this.nextListReloadSeq('readlater');
    this.nextListReloadSeq('scope');
    this.cancelDeferredReload();
    this.cancelSearchDebounce();
    this.stopRefreshStatusPolling(true);
    this.stopRecoveryStatusPolling();
    this.recoveryRunning = false;
    this.recoveryPhase = 'idle';
    this.recoverySummary = '';
    this.cancelPendingSettingsSync();
    if (this.progressFlushTimerId >= 0) {
      clearTimeout(this.progressFlushTimerId);
      this.progressFlushTimerId = -1;
    }
    this.progressFlushEntryId = 0;
    this.workspaceRestoredLocalForAccount = '';
    this.workspaceRestoredRemoteForAccount = '';
    this.hasUserNavigatedThisSession = false;
    this.locateFallback = null;
    this.locateFallbackTitle = '';
    this.locateFallbackBusy = false;
    this.handoffPrompt = null;
    this.pendingScrollRatio = 0;
    this.lastLocateFallbackLocator = null;
    this.lastReadingRatio = 0;
    this.lastReadingEntryId = 0;
    this.entryAnnotations = [];
    this.loadingAnnotations = false;
    this.collapsedFolderIds = [];
    this.highlightFeedId = 0;
    this.hydratingSelectedEntry = false;
    this.loadingEntryDetail = false;
    this.loadingStatusText = '';
    this.lastUndoAction = null;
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
      await this.vault.init(context);
      await this.initHandoffPrefs(context);
      this.mediaCache.init(context);
      this.podcastPlayer.init(context);
      this.cacheSizeBytes = this.mediaCache.getCacheSizeBytes();
      this.logSizeBytes = appLogger.getLogSizeBytes();

      this.api.setUnauthorizedHandler(() => {
        void this.handleUnauthorized();
      });

      const loaded = await this.vault.load();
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

    // Probe server, validate token, and sync after dismissing splash so slow/offline networks never block startup.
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
    this.connectSeq += 1;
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
      this.pendingLocatorUrl = '';
      this.resetTransientSessionState();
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

  private async resetSessionData(clearConnection: boolean): Promise<void> {
    this.resetTransientSessionState();
    if (clearConnection) {
      this.connectedUrl = '';
      this.api.setConnection('', '');
    }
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
    this.ttsController.stop();
    await this.podcastPlayer.stop();
    try {
      await this.db.close();
    } catch (err) {
      appLogger.warn(TAG, `resetSessionData db.close failed: ${String(err)}`);
    }
  }

  async connectProfile(profileId: string, preserveSessionWhileProbing: boolean = false): Promise<void> {
    const seq = ++this.connectSeq;
    const profile = this.profiles.find((p) => p.id === profileId);
    this.activeProfileId = profileId;
    this.authError = '';
    if (!preserveSessionWhileProbing) {
      await this.resetSessionData(true);
    }

    if (seq !== this.connectSeq) {
      return;
    }

    if (!profile || (!profile.localUrl && !profile.remoteUrl && !profile.activeUrl)) {
      return;
    }

    this.probing = true;
    appLogger.info(TAG, `connectProfile start keepView=${preserveSessionWhileProbing}`);
    try {
      const probed = await probeServerEndpoints(profile.localUrl, profile.remoteUrl || profile.activeUrl);
      if (seq !== this.connectSeq) {
        return;
      }
      this.connectedUrl = probed.url;
      if (profile.activeUrl !== probed.url) {
        this.patchProfile(profile.id, { activeUrl: probed.url });
        await this.persistVault();
        if (seq !== this.connectSeq) {
          return;
        }
      }

      this.api.setConnection(probed.url, profile.token);
      if (!preserveSessionWhileProbing && profile.token && profile.username && this.appContext) {
        await this.db.openForAccount(this.appContext, profile.id, profile.username);
        if (seq !== this.connectSeq) {
          return;
        }
        await this.reloadFromLocalDb();
        if (seq !== this.connectSeq) {
          return;
        }
      }

      const authRes = await this.api.authStatus();
      if (seq !== this.connectSeq) {
        return;
      }
      this.hasUser = authRes.has_user;
      if (authRes.authenticated && authRes.user) {
        const sameHydratedAccount =
          preserveSessionWhileProbing &&
          profile.username.toLowerCase() === authRes.user.username.toLowerCase();
        if (preserveSessionWhileProbing && !sameHydratedAccount) {
          await this.resetSessionData(false);
          if (seq !== this.connectSeq) {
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
          if (seq !== this.connectSeq) {
            return;
          }
          this.api.setConnection(probed.url, '');
        }
        if (preserveSessionWhileProbing) {
          await this.resetSessionData(false);
          if (seq !== this.connectSeq) {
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
      if (seq === this.connectSeq) {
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
            if (seq !== this.connectSeq) {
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
    const targetUrl = this.connectedUrl;
    const seq = ++this.connectSeq;
    const startedAt = Date.now();
    this.probing = false;
    appLogger.info(TAG, 'login start');
    const res = await this.api.login(username.trim(), password, 'FeedWeir HarmonyOS');
    if (seq !== this.connectSeq) {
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
    if (seq !== this.connectSeq) {
      return;
    }
    this.api.setConnection(targetUrl, nextToken);
    this.user = res.user;
    this.hasUser = true;
    appLogger.info(TAG, `login ok role=${res.user.role} (${Date.now() - startedAt}ms)`);
    await this.openAccountAndSync(profile.id, res.user, seq);
  }

  async logout(): Promise<void> {
    this.connectSeq += 1;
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
    if (expectedSeq !== undefined && expectedSeq !== this.connectSeq) {
      return;
    }
    if (!skipInitialReload) {
      await this.reloadFromLocalDb();
      if (expectedSeq !== undefined && expectedSeq !== this.connectSeq) {
        return;
      }
    }
    await this.syncNow(false);
    if (expectedSeq !== undefined && expectedSeq !== this.connectSeq) {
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
        this.scheduleNextRefreshPoll();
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

  private scheduleNextRefreshPoll(): void {
    if (this.refreshPollTimerId >= 0) {
      clearTimeout(this.refreshPollTimerId);
      this.refreshPollTimerId = -1;
    }
    this.refreshPollTimerId = setTimeout(() => {
      this.refreshPollTimerId = -1;
      void this.pollRefreshStatusTick();
    }, 1200);
  }

  private async pollRefreshStatusTick(): Promise<void> {
    if (!this.user || !this.connectedUrl || !this.api.getToken()) {
      this.stopRefreshStatusPolling(true);
      return;
    }
    try {
      const status = await this.api.getRefreshStatus();
      if (status.running) {
        this.applyRefreshStatus(status);
        this.scheduleNextRefreshPoll();
        return;
      }
      this.stopRefreshStatusPolling(true);
      if (status.new_entries > 0) {
        this.showToast(`刷新完成，新增 ${status.new_entries} 篇文章`);
      }
      await this.syncNow(false);
    } catch {
      this.stopRefreshStatusPolling(true);
    }
  }

  async syncNow(forceBootstrap: boolean = false): Promise<void> {
    if (!this.user || !this.connectedUrl || !this.api.getToken()) {
      return;
    }
    const epoch = this.connectSeq;
    this.syncing = true;
    this.lastSyncError = '';
    try {
      await this.syncEngine.sync(forceBootstrap);
      if (epoch !== this.connectSeq || !this.user) {
        return;
      }
      await this.reloadFromLocalDb(true);
    } catch (err) {
      if (epoch === this.connectSeq) {
        this.lastSyncError = (err as Error).message || '同步失败';
      }
      appLogger.warn(TAG, `Sync failed: ${(err as Error).message || String(err)}`);
    } finally {
      if (epoch === this.connectSeq) {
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
      this.scheduleNextRefreshPoll();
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
          const restored = this.resolveRestoredScope(snap, folders, feeds, tags);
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
      this.maybeOfferRemoteHandoff(settings['last_workspace_state']);
    }
    if (this.user && this.pendingLocatorUrl) {
      void this.resolvePendingLocator();
    }
  }

  private maybeOfferRemoteHandoff(rawWs: string): void {
    try {
      const snap = JSON.parse(rawWs) as WorkspaceStateSnapshot;
      if (!snap || !snap.device_id || snap.device_id === this.deviceId) {
        return;
      }
      if (!snap.entry_id || snap.entry_id <= 0) {
        return;
      }
      const updatedAt = snap.updated_at ?? 0;
      if (updatedAt <= 0 || updatedAt <= this.dismissedHandoffTs) {
        return;
      }
      const remoteRatio = typeof snap.scroll_ratio === 'number' && Number.isFinite(snap.scroll_ratio)
        ? Math.max(0, Math.min(1, snap.scroll_ratio))
        : 0;
      if (
        this.selectedEntry &&
        this.selectedEntry.id === snap.entry_id &&
        Math.abs(remoteRatio - this.lastReadingRatio) < 0.08
      ) {
        return;
      }
      this.handoffPrompt = {
        entryId: snap.entry_id,
        entryTitle: snap.entry_title ? snap.entry_title : '未命名文章',
        deviceLabel: snap.device_label ? snap.device_label : '其他设备',
        scrollRatio: remoteRatio,
        readMode: snap.read_mode ? snap.read_mode : 'feed',
        updatedAt: updatedAt
      };
    } catch {
      // ignore malformed workspace state JSON
    }
  }

  async acceptHandoffPrompt(): Promise<void> {
    const prompt = this.handoffPrompt;
    if (!prompt) {
      return;
    }
    this.saveDismissedHandoffTs(prompt.updatedAt);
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
      this.saveDismissedHandoffTs(this.handoffPrompt.updatedAt);
    }
    this.handoffPrompt = null;
  }

  private async initHandoffPrefs(context: common.UIAbilityContext): Promise<void> {
    try {
      this.handoffPrefs = await preferences.getPreferences(context, 'feedweir_handoff_prefs');
      const savedId = (await this.handoffPrefs.get('device_id', '')) as string;
      if (savedId && savedId.length <= 64) {
        this.deviceId = savedId;
      } else {
        this.deviceId = `hm-${Date.now().toString(36)}-${Math.floor(Math.random() * 100000).toString(36)}`;
        await this.handoffPrefs.put('device_id', this.deviceId);
        await this.handoffPrefs.flush();
      }
      const savedDismissed = Number((await this.handoffPrefs.get('dismissed_handoff_ts', 0)) as number);
      if (Number.isFinite(savedDismissed) && savedDismissed > 0) {
        this.dismissedHandoffTs = savedDismissed;
      }
    } catch (err) {
      appLogger.warn(TAG, `initHandoffPrefs failed: ${String(err)}`);
      if (!this.deviceId) {
        this.deviceId = `hm-${Date.now().toString(36)}-${Math.floor(Math.random() * 100000).toString(36)}`;
      }
    }
  }

  private saveDismissedHandoffTs(ts: number): void {
    if (!Number.isFinite(ts) || ts <= 0) {
      return;
    }
    this.dismissedHandoffTs = ts;
    if (!this.handoffPrefs) {
      return;
    }
    void this.handoffPrefs.put('dismissed_handoff_ts', ts)
      .then(() => this.handoffPrefs?.flush())
      .catch((err: Error) => {
        appLogger.warn(TAG, `saveDismissedHandoffTs failed: ${String(err)}`);
      });
  }

  reportReadingProgress(entryId: number, ratio: number): void {
    if (!this.user || entryId <= 0 || typeof ratio !== 'number' || !Number.isFinite(ratio)) {
      return;
    }
    const clamped = Math.max(0, Math.min(1, Math.round(ratio * 100) / 100));
    this.lastReadingEntryId = entryId;
    this.lastReadingRatio = clamped;
    const nowTs = Date.now();
    const elapsed = nowTs - this.lastProgressPersistTs;
    if (elapsed >= 2500) {
      if (this.progressFlushTimerId >= 0) {
        clearTimeout(this.progressFlushTimerId);
        this.progressFlushTimerId = -1;
      }
      this.progressFlushEntryId = 0;
      this.lastProgressPersistTs = nowTs;
      this.persistWorkspaceState(this.scope, entryId);
      return;
    }
    // Trailing flush ensures the final scroll position in the throttle window is synced.
    this.progressFlushEntryId = entryId;
    if (this.progressFlushTimerId >= 0) {
      clearTimeout(this.progressFlushTimerId);
    }
    const waitMs = Math.max(300, 2500 - elapsed);
    this.progressFlushTimerId = setTimeout(() => {
      this.progressFlushTimerId = -1;
      const flushId = this.progressFlushEntryId;
      this.progressFlushEntryId = 0;
      if (!this.user || flushId <= 0 || this.lastReadingEntryId !== flushId) {
        return;
      }
      this.lastProgressPersistTs = Date.now();
      this.persistWorkspaceState(this.scope, flushId);
    }, waitMs);
  }

  private resolveRestoredScope(
    snap: WorkspaceStateSnapshot,
    folders: Folder[],
    feeds: Feed[],
    tags: Tag[]
  ): ScopeFilter | null {
    if (!snap || !snap.scope) {
      return null;
    }
    if (snap.scope === 'all') {
      return { scope: 'all', targetId: 0, label: '全部文章' };
    }
    if (snap.scope === 'read_later' || snap.scope === 'readlater') {
      return { scope: 'readlater', targetId: 0, label: '稍后阅读' };
    }
    if (snap.scope === 'feed' && snap.target_id > 0) {
      const foundFeed = feeds.find((f) => f.id === snap.target_id);
      if (foundFeed) {
        return { scope: 'feed', targetId: foundFeed.id, label: foundFeed.title || foundFeed.feed_url };
      }
    }
    if (snap.scope === 'folder' && snap.target_id > 0) {
      const foundFolder = folders.find((f) => f.id === snap.target_id);
      if (foundFolder) {
        return { scope: 'folder', targetId: foundFolder.id, label: foundFolder.name };
      }
    }
    if (snap.scope === 'tag' && snap.target_id > 0) {
      const foundTag = tags.find((t) => t.id === snap.target_id);
      if (foundTag) {
        return { scope: 'tag', targetId: foundTag.id, label: `# ${foundTag.name}` };
      }
    }
    return null;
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
    const epoch = this.connectSeq;
    if (this.settingsSyncTimerId >= 0) {
      clearTimeout(this.settingsSyncTimerId);
    }
    this.settingsSyncTimerId = setTimeout(() => {
      this.settingsSyncTimerId = -1;
      if (epoch !== this.connectSeq || !this.user) {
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
          if (epoch === this.connectSeq) {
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
    const snap: WorkspaceStateSnapshot = {
      scope: remoteScope,
      target_id: targetId,
      entry_id: entryId,
      updated_at: Date.now(),
      scroll_ratio: entryId > 0 && this.lastReadingEntryId === entryId ? this.lastReadingRatio : 0,
      read_mode: this.readMode,
      device_id: this.deviceId,
      device_label: 'HarmonyOS',
      entry_title: this.selectedEntry && this.selectedEntry.id === entryId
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
    const mainSeq = this.nextListReloadSeq('main');
    const rlSeq = this.nextListReloadSeq('readlater');
    const scopeSeq = this.nextListReloadSeq('scope');
    try {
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
      if (this.isLatestListReloadSeq('main', mainSeq)) {
        this.entryCount = entries.length;
        this.entryDataSource.replaceAll(entries);
      }
      if (this.isLatestListReloadSeq('readlater', rlSeq)) {
        this.readLaterListCount = readLaterEntries.length;
        this.readLaterDataSource.replaceAll(readLaterEntries);
      }
      if (this.subScopeActive && this.isLatestListReloadSeq('scope', scopeSeq)) {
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
      const seq = this.nextListReloadSeq(source);
      const rows = source === 'readlater'
        ? await this.db.queryEntries(
            { scope: 'readlater', targetId: 0, label: '稍后阅读' },
            this.readLaterSearchQuery,
            false
          )
        : source === 'scope'
          ? await this.db.queryEntries(this.subScope, this.subScopeSearchQuery, this.subScopeOnlyUnread)
          : await this.db.queryEntries(this.scope, this.searchQuery, this.onlyUnread);
      if (!this.isLatestListReloadSeq(source, seq)) {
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
    this.cancelSearchDebounce(source);
    if (rawQuery.trim().length === 0) {
      void this.reloadListSource(source);
      return;
    }
    const timerId = setTimeout(() => {
      this.searchTimerIds.delete(source);
      void this.reloadListSource(source);
    }, SEARCH_DEBOUNCE_MS);
    this.searchTimerIds.set(source, timerId);
  }

  async setScopeFilter(next: ScopeFilter): Promise<void> {
    this.hasUserNavigatedThisSession = true;
    this.scope = next;
    this.cancelSearchDebounce('main');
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
    this.cancelSearchDebounce('main');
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
    this.cancelSearchDebounce('scope');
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
    this.nextListReloadSeq('scope');
    this.cancelSearchDebounce('scope');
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
    this.cancelSearchDebounce('scope');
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
    if (targetIdx < 0 || targetIdx >= this.readingQueue.length) {
      return false;
    }
    this.hasUserNavigatedThisSession = true;
    this.readingQueueIndex = targetIdx;
    const nextEntry = this.readingQueue[targetIdx];
    await this.loadSelectedEntry(nextEntry);
    this.persistWorkspaceState(this.scope, nextEntry.id);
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
    this.hasUserNavigatedThisSession = true;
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
    this.persistWorkspaceState(this.scope, entry.id);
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
      is_media_archived: remote.is_media_archived !== undefined ? remote.is_media_archived : base.is_media_archived,
      is_media_pinned: remote.is_media_pinned !== undefined ? remote.is_media_pinned : base.is_media_pinned,
      published_at: base.published_at || remote.published_at,
      created_at: base.created_at || remote.created_at,
      updated_at: remote.updated_at || base.updated_at,
      sync_seq: Math.max(base.sync_seq, remote.sync_seq),
      tags: base.tags
    };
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
          const merged = (await this.db.getEntryById(current.id)) ?? this.mergeEntryContent(current, remote);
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
          const ftMerged = (await this.db.getEntryById(current.id)) ?? this.mergeEntryContent(current, ftUpdated);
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
      const merged = (await this.db.getEntryById(targetId)) ?? this.mergeEntryContent(cur, updated);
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
      const reloaded = (await this.db.getEntryById(targetId)) ?? this.mergeEntryContent(entry, updatedEntry);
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
    const seq = ++this.annotationsSeq;
    this.loadingAnnotations = true;
    try {
      const list = await this.api.listEntryAnnotations(entryId);
      await this.db.replaceEntryAnnotations(entryId, list);
      if (seq === this.annotationsSeq && this.selectedEntry?.id === entryId) {
        this.entryAnnotations = list;
      }
    } catch {
      // keep local cached annotations on network failure
    } finally {
      if (seq === this.annotationsSeq) {
        this.loadingAnnotations = false;
      }
    }
  }

  async createAnnotation(entryId: number, payload: CreateAnnotationPayload): Promise<EntryAnnotation | null> {
    try {
      const created = await this.api.createEntryAnnotation(entryId, payload);
      await this.db.upsertAnnotation(created);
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
      const updated = await this.api.updateAnnotation(annotationId, payload);
      await this.db.upsertAnnotation(updated);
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
      await this.api.deleteAnnotation(annotationId);
      await this.db.deleteAnnotation(annotationId);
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
    const clean = content.trim();
    if (!clean) {
      return null;
    }
    try {
      const updated = await this.api.createAnnotationComment(annotationId, clean);
      await this.db.upsertAnnotation(updated);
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
    const clean = content.trim();
    if (!clean) {
      return null;
    }
    try {
      const updated = await this.api.updateAnnotationComment(annotationId, commentId, clean);
      await this.db.upsertAnnotation(updated);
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
      const updated = await this.api.deleteAnnotationComment(annotationId, commentId);
      await this.db.upsertAnnotation(updated);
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
      const updated = attached
        ? await this.api.detachEntryTag(entry.id, tag.id)
        : await this.api.attachEntryTag(entry.id, tag.id);
      await this.db.setEntryTagLocal(entry.id, tag.id, !attached);
      const localUpdated = await this.db.getEntryById(entry.id);
      const merged = localUpdated ?? {
        id: entry.id,
        feed_id: entry.feed_id,
        feed_title: entry.feed_title,
        feed_icon_url: entry.feed_icon_url,
        title: entry.title,
        url: entry.url,
        author: entry.author,
        summary: entry.summary,
        content_html: updated.content_html || entry.content_html,
        fulltext_html: updated.fulltext_html || entry.fulltext_html,
        has_fulltext: updated.has_fulltext || entry.has_fulltext,
        thumbnail_url: entry.thumbnail_url,
        enclosure_url: entry.enclosure_url,
        enclosure_type: entry.enclosure_type,
        is_read: entry.is_read,
        is_read_later: entry.is_read_later,
        is_media_archived: entry.is_media_archived,
        is_media_pinned: entry.is_media_pinned,
        published_at: entry.published_at,
        created_at: entry.created_at,
        updated_at: updated.updated_at || entry.updated_at,
        sync_seq: Math.max(entry.sync_seq, updated.sync_seq),
        tags: updated.tags ?? []
      };
      if (this.selectedEntry && this.selectedEntry.id === entry.id) {
        this.selectedEntry = merged;
      }
      this.updateEntryAcrossSources(merged);
      this.showToast(attached ? `已移除标签「${tag.name}」` : `已添加标签「${tag.name}」`);
    } catch (err) {
      this.showToast((err as Error).message || '更新文章标签失败');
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
    const patch: UpdateFeedPayload = { is_pinned: !feed.is_pinned };
    try {
      const updated = await this.api.updateFeed(feed.id, patch);
      await this.db.upsertFeed(updated);
      await this.reloadFromLocalDb();
      this.showToast(updated.is_pinned ? `已置顶「${updated.title}」` : `已取消置顶「${updated.title}」`);
    } catch (err) {
      this.showToast((err as Error).message || '更新置顶状态失败');
    }
  }

  async updateFeedDefaultView(feed: Feed, view: FeedDefaultView): Promise<Feed | null> {
    const patch: UpdateFeedPayload = {
      default_view: view,
      auto_fulltext: view === 'fulltext'
    };
    try {
      const updated = await this.api.updateFeed(feed.id, patch);
      await this.db.upsertFeed(updated);
      await this.reloadFromLocalDb();
      return updated;
    } catch (err) {
      this.showToast((err as Error).message || '更新阅读模式失败');
      return null;
    }
  }

  async updateFeedMarginNotesMode(feed: Feed, mode: FeedMarginNotesMode): Promise<void> {
    const patch: UpdateFeedPayload = { margin_notes_mode: mode };
    try {
      const updated = await this.api.updateFeed(feed.id, patch);
      await this.db.upsertFeed(updated);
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
      await this.api.deleteFeed(feed.id, 'unprotected');
      await this.db.deleteFeedLocal(feed.id);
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
      is_media_archived: src.is_media_archived,
      is_media_pinned: src.is_media_pinned,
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

  private formatRecoverySummary(st: RecoveryStatus): string {
    const parts: string[] = [];
    if (st.phase === 'feeds') {
      parts.push(`正在重拉订阅源 (${st.feeds_completed}/${st.feeds_total})`);
    } else if (st.phase === 'fulltext') {
      parts.push(`正在补抓全文 (${st.fulltext_completed}/${st.fulltext_total})`);
    } else if (st.phase === 'media') {
      parts.push(`正在补抓图片 (${st.media_entries_completed}/${st.media_entries_total})`);
    } else if (st.phase === 'queued') {
      parts.push('正在排队启动补拉…');
    } else if (st.phase === 'done') {
      parts.push(
        `完成：源 ${st.feeds_succeeded}/${st.feeds_total}（+${st.new_entries} 篇）· 全文 ${st.fulltext_succeeded} 篇 · 补图 ${st.media_images_downloaded} 张`
      );
      if (st.media_images_failed > 0 || st.feeds_failed > 0) {
        parts.push(`（失败 源 ${st.feeds_failed} / 图 ${st.media_images_failed}）`);
      }
    } else if (st.phase === 'failed') {
      parts.push(`补拉未完成：${st.last_error || '任务中断'}`);
    }
    return parts.join('');
  }

  async refreshRecoveryStatusOnce(): Promise<void> {
    const epoch = this.connectSeq;
    try {
      const st = await this.api.getRecoveryStatus();
      if (epoch !== this.connectSeq || !this.user) {
        return;
      }
      this.recoveryPollFailures = 0;
      const wasRunning = this.recoveryRunning;
      this.recoveryRunning = st.running;
      this.recoveryPhase = st.phase;
      this.recoverySummary = this.formatRecoverySummary(st);
      if (st.running) {
        this.scheduleNextRecoveryPoll(1500);
      } else if (wasRunning) {
        this.stopRecoveryStatusPolling();
        this.mediaRetrySeq += 1;
        this.showToast(st.phase === 'done' ? '网络恢复与补拉已完成' : (st.last_error || '补拉已结束'));
        await this.syncNow(false);
      }
    } catch (err) {
      if (epoch !== this.connectSeq || !this.user) {
        return;
      }
      appLogger.warn('Recovery', `poll status failed: ${String(err)}`);
      if (this.recoveryRunning) {
        this.recoveryPollFailures += 1;
        if (this.recoveryPollFailures >= 5) {
          this.stopRecoveryStatusPolling();
          this.recoveryRunning = false;
          this.recoverySummary = '网络异常，已暂停状态轮询，稍后可重新查看';
        } else {
          this.scheduleNextRecoveryPoll(Math.min(8000, 1500 * this.recoveryPollFailures));
        }
      }
    }
  }

  private scheduleNextRecoveryPoll(delayMs: number = 1500): void {
    this.stopRecoveryStatusPolling();
    this.recoveryPollTimerId = setTimeout(() => {
      this.recoveryPollTimerId = -1;
      void this.refreshRecoveryStatusOnce();
    }, delayMs);
  }

  async startRecovery(req: RecoveryRequest): Promise<void> {
    if (!req.refresh_feeds && !req.backfill_media && !req.backfill_fulltext) {
      this.showToast('请至少选择一项补拉操作');
      return;
    }
    const epoch = this.connectSeq;
    try {
      const res = await this.api.runRecovery(req);
      if (epoch !== this.connectSeq || !this.user) {
        return;
      }
      this.recoveryPollFailures = 0;
      this.recoveryRunning = res.status.running;
      this.recoveryPhase = res.status.phase;
      this.recoverySummary = this.formatRecoverySummary(res.status);
      this.scheduleNextRecoveryPoll(1500);
      this.showToast(res.already_running ? '已有补拉任务在后台运行' : '已在后台启动网络恢复与补拉');
      appLogger.info('Recovery', `started window=${req.window} scope=${req.feed_scope} ignore_cache=${req.ignore_cache}`);
    } catch (err) {
      if (epoch !== this.connectSeq || !this.user) {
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
      if (this.isFeedWeirLocatorHttpUrl(httpUrl)) {
        this.pendingLocatorUrl = httpUrl;
        if (this.user && this.connectedUrl && this.api.getToken()) {
          void this.resolvePendingLocator();
        }
        return;
      }
      this.pendingShareUrl = httpUrl;
    }
  }

  private extractOrigin(raw: string): string {
    const m = raw.trim().match(/^(https?:\/\/[^/?#]+)/i);
    return m && m[1] ? m[1].toLowerCase() : '';
  }

  private isKnownFeedWeirOrigin(raw: string): boolean {
    const targetOrigin = this.extractOrigin(raw);
    if (!targetOrigin) {
      return false;
    }
    if (this.connectedUrl && this.extractOrigin(this.connectedUrl) === targetOrigin) {
      return true;
    }
    for (let i = 0; i < this.profiles.length; i++) {
      const p = this.profiles[i];
      if ((p.activeUrl && this.extractOrigin(p.activeUrl) === targetOrigin) ||
        (p.localUrl && this.extractOrigin(p.localUrl) === targetOrigin) ||
        (p.remoteUrl && this.extractOrigin(p.remoteUrl) === targetOrigin)) {
        return true;
      }
    }
    return false;
  }

  private isFeedWeirLocatorHttpUrl(raw: string): boolean {
    // Only treat /s/:code and /post/:id as internal locators when the origin matches a configured FeedWeir server.
    if (this.isKnownFeedWeirOrigin(raw)) {
      if (/^https?:\/\/[^/?#]+\/s\/[0-9A-Za-z]{6,16}\/?(?:[?#].*)?$/i.test(raw)) {
        return true;
      }
      if (/^https?:\/\/[^/?#]+\/post\/(?:p[0-9A-Za-z]{10}|\d+)\/?(?:[?#].*)?$/i.test(raw)) {
        return true;
      }
      if (/^https?:\/\/[^/?#]+\/feeds\/(?:f[0-9A-Za-z]{10}|\d+)\/?(?:[?#].*)?$/i.test(raw)) {
        return true;
      }
    }
    const qIdx = raw.indexOf('?');
    if (qIdx < 0) {
      return false;
    }
    const beforeQuery = raw.slice(0, qIdx).toLowerCase();
    return beforeQuery.endsWith('/open') || beforeQuery.endsWith('/open/');
  }

  private parseLocatorUrl(raw: string): ParsedLocator | null {
    if (/[\x00-\x1f\x7f]/.test(raw)) {
      return null;
    }
    const shortDeep = raw.match(/^feedweir:\/\/s\/([0-9A-Za-z]{6,16})(?:[?#].*)?$/i);
    if (shortDeep && shortDeep[1]) {
      return {
        type: 'entry',
        code: shortDeep[1],
        entryId: 0,
        feedId: 0,
        articleUrl: '',
        feedUrl: '',
        title: '',
        pos: 0,
        quote: ''
      };
    }
    const postDeep = raw.match(/^feedweir:\/\/post\/(p[0-9A-Za-z]{10}|\d+)(?:\?([^#]*))?(?:#.*)?$/i);
    if (postDeep && postDeep[1]) {
      const rawRef = postDeep[1];
      const isPub = /^p[0-9A-Za-z]{10}$/.test(rawRef);
      const pid = isPub ? 0 : parseInt(rawRef, 10);
      if (!isPub && pid <= 0) {
        return null;
      }
      let p = 0;
      if (postDeep[2]) {
        const qp = postDeep[2].match(/(?:^|&)(?:p|pos)=([0-9.]+)/i);
        if (qp && qp[1]) {
          const parsedP = parseFloat(qp[1]);
          if (!Number.isNaN(parsedP) && Number.isFinite(parsedP)) {
            p = Math.max(0, Math.min(100, Math.round(parsedP)));
          }
        }
      }
      return {
        type: 'entry',
        entryId: pid,
        entryPublicId: isPub ? rawRef : undefined,
        feedId: 0,
        articleUrl: '',
        feedUrl: '',
        title: '',
        pos: p,
        quote: ''
      };
    }
    const feedDeep = raw.match(/^feedweir:\/\/feed\/(f[0-9A-Za-z]{10}|\d+)(?:[?#].*)?$/i);
    if (feedDeep && feedDeep[1]) {
      const rawRef = feedDeep[1];
      if (/^f[0-9A-Za-z]{10}$/.test(rawRef)) {
        return {
          type: 'feed',
          entryId: 0,
          feedId: 0,
          feedPublicId: rawRef,
          articleUrl: '',
          feedUrl: '',
          title: '',
          pos: 0,
          quote: ''
        };
      }
      const fid = parseInt(rawRef, 10);
      return fid > 0
        ? { type: 'feed', entryId: 0, feedId: fid, articleUrl: '', feedUrl: '', title: '', pos: 0, quote: '' }
        : null;
    }
    const httpShort = raw.match(/^https?:\/\/[^/?#]+\/s\/([0-9A-Za-z]{6,16})\/?(?:[?#].*)?$/i);
    if (httpShort && httpShort[1]) {
      return {
        type: 'entry',
        code: httpShort[1],
        entryId: 0,
        feedId: 0,
        articleUrl: '',
        feedUrl: '',
        title: '',
        pos: 0,
        quote: ''
      };
    }
    const httpPost = raw.match(/^https?:\/\/[^/?#]+\/post\/(p[0-9A-Za-z]{10}|\d+)\/?(?:\?([^#]*))?(?:#.*)?$/i);
    if (httpPost && httpPost[1]) {
      const rawRef = httpPost[1];
      const isPub = /^p[0-9A-Za-z]{10}$/.test(rawRef);
      const pid = isPub ? 0 : parseInt(rawRef, 10);
      if (!isPub && pid <= 0) {
        return null;
      }
      let p = 0;
      if (httpPost[2]) {
        const qp = httpPost[2].match(/(?:^|&)(?:p|pos)=([0-9.]+)/i);
        if (qp && qp[1]) {
          const parsedP = parseFloat(qp[1]);
          if (!Number.isNaN(parsedP) && Number.isFinite(parsedP)) {
            p = Math.max(0, Math.min(100, Math.round(parsedP)));
          }
        }
      }
      return {
        type: 'entry',
        entryId: pid,
        entryPublicId: isPub ? rawRef : undefined,
        feedId: 0,
        articleUrl: '',
        feedUrl: '',
        title: '',
        pos: p,
        quote: ''
      };
    }
    const httpFeed = raw.match(/^https?:\/\/[^/?#]+\/feeds\/(f[0-9A-Za-z]{10}|\d+)\/?(?:[?#].*)?$/i);
    if (httpFeed && httpFeed[1]) {
      const rawRef = httpFeed[1];
      if (/^f[0-9A-Za-z]{10}$/.test(rawRef)) {
        return {
          type: 'feed',
          entryId: 0,
          feedId: 0,
          feedPublicId: rawRef,
          articleUrl: '',
          feedUrl: '',
          title: '',
          pos: 0,
          quote: ''
        };
      }
      const fid = parseInt(rawRef, 10);
      return fid > 0
        ? { type: 'feed', entryId: 0, feedId: fid, articleUrl: '', feedUrl: '', title: '', pos: 0, quote: '' }
        : null;
    }
    const qIdx = raw.indexOf('?');
    if (qIdx < 0) {
      return null;
    }
    let queryStr = raw.slice(qIdx + 1);
    const hashIdx = queryStr.indexOf('#');
    if (hashIdx >= 0) {
      queryStr = queryStr.slice(0, hashIdx);
    }
    const pairs = queryStr.split('&');
    let rawType = '';
    let entryId = 0;
    let entryPublicId: string | undefined = undefined;
    let feedId = 0;
    let feedPublicId: string | undefined = undefined;
    let articleUrl = '';
    let feedUrl = '';
    let title = '';
    let pos = 0;
    let quote = '';
    for (let i = 0; i < pairs.length; i++) {
      const pair = pairs[i];
      if (!pair) {
        continue;
      }
      const eqIdx = pair.indexOf('=');
      if (eqIdx <= 0) {
        continue;
      }
      const k = this.safeDecodeParam(pair.slice(0, eqIdx)).toLowerCase();
      const v = this.safeDecodeParam(pair.slice(eqIdx + 1));
      if (k === 'type') {
        rawType = v.toLowerCase();
      } else if (k === 'entry' || k === 'entry_id') {
        const trimmedV = v.trim();
        if (/^p[0-9A-Za-z]{10}$/.test(trimmedV)) {
          entryPublicId = trimmedV;
        } else if (/^\d+$/.test(trimmedV)) {
          const parsed = parseInt(trimmedV, 10);
          if (parsed > 0) {
            entryId = parsed;
          }
        }
      } else if (k === 'feed' || k === 'feed_id') {
        const trimmedV = v.trim();
        if (/^f[0-9A-Za-z]{10}$/.test(trimmedV)) {
          feedPublicId = trimmedV;
        } else if (/^\d+$/.test(trimmedV)) {
          const parsed = parseInt(trimmedV, 10);
          if (parsed > 0) {
            feedId = parsed;
          }
        }
      } else if (k === 'u' || k === 'url') {
        if (/^https?:\/\//i.test(v)) {
          articleUrl = v;
        }
      } else if (k === 'f' || k === 'feed_url') {
        if (/^https?:\/\//i.test(v)) {
          feedUrl = v;
        }
      } else if (k === 't' || k === 'title') {
        title = v;
      } else if (k === 'pos') {
        const parsedPos = parseFloat(v);
        if (!Number.isNaN(parsedPos) && Number.isFinite(parsedPos)) {
          pos = Math.max(0, Math.min(100, Math.round(parsedPos)));
        }
      } else if (k === 'quote') {
        quote = v;
      }
    }
    const locType: 'entry' | 'feed' = rawType === 'feed' || (rawType !== 'entry' && entryId === 0 && !entryPublicId && !articleUrl && (feedId > 0 || Boolean(feedPublicId) || feedUrl !== ''))
      ? 'feed'
      : 'entry';
    if (entryId === 0 && !entryPublicId && feedId === 0 && !feedPublicId && !articleUrl && !feedUrl) {
      return null;
    }
    return {
      type: locType,
      entryId,
      entryPublicId,
      feedId,
      feedPublicId,
      articleUrl,
      feedUrl,
      title,
      pos,
      quote
    };
  }

  private safeDecodeParam(raw: string): string {
    try {
      return decodeURIComponent(raw.replace(/\+/g, '%20'));
    } catch {
      return raw;
    }
  }

  async resolvePendingLocator(): Promise<void> {
    const raw = this.pendingLocatorUrl;
    if (!raw) {
      return;
    }
    this.pendingLocatorUrl = '';
    const locator = this.parseLocatorUrl(raw);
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
        this.lastLocateFallbackLocator = null;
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
        this.lastLocateFallbackLocator = null;
        this.jumpToFeed(res.feed.id);
        this.showToast(`已定位到订阅源「${res.feed.title}」`);
        return;
      }
      this.lastLocateFallbackLocator = locator;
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
    this.lastLocateFallbackLocator = null;
  }

  async refreshFallbackFeed(): Promise<void> {
    const fb = this.locateFallback;
    const loc = this.lastLocateFallbackLocator;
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
    const loc = this.lastLocateFallbackLocator;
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
    const loc = this.lastLocateFallbackLocator;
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
    const pct = this.lastReadingEntryId === cur.id && this.lastReadingRatio > 0
      ? Math.round(this.lastReadingRatio * 100)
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
    const pct = this.lastReadingEntryId === cur.id && this.lastReadingRatio > 0
      ? Math.round(this.lastReadingRatio * 100)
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
    this.cancelSearchDebounce();
    this.stopRefreshStatusPolling(false);
    this.stopRecoveryStatusPolling();
    this.cancelPendingSettingsSync();
    if (this.progressFlushTimerId >= 0) {
      clearTimeout(this.progressFlushTimerId);
      this.progressFlushTimerId = -1;
    }
    this.progressFlushEntryId = 0;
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
