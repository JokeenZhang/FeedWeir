import { common } from '@kit.AbilityKit';
import { preferences } from '@kit.ArkData';
import {
  Feed,
  Folder,
  HandoffPrompt,
  ParsedLocator,
  RecoveryStatus,
  ScopeFilter,
  ServerProfile,
  Tag,
  WorkspaceStateSnapshot
} from '../model/Types';
import { appLogger } from '../utils/AppLogger';

const TAG = 'HandoffAndRecoveryStore';

function safeDecodeParam(raw: string): string {
  try {
    return decodeURIComponent(raw.replace(/\+/g, '%20'));
  } catch {
    return raw;
  }
}

export function extractOrigin(raw: string): string {
  const m = raw.trim().match(/^(https?:\/\/[^/?#]+)/i);
  return m && m[1] ? m[1].toLowerCase() : '';
}

export function parseLocatorUrl(raw: string): ParsedLocator | null {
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
    const k = safeDecodeParam(pair.slice(0, eqIdx)).toLowerCase();
    const v = safeDecodeParam(pair.slice(eqIdx + 1));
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
  const locType: 'entry' | 'feed' =
    rawType === 'feed' || (rawType !== 'entry' && entryId === 0 && !entryPublicId && !articleUrl && (feedId > 0 || Boolean(feedPublicId) || feedUrl !== ''))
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

export function formatRecoverySummaryText(st: RecoveryStatus): string {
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

export class HandoffAndRecoveryStore {
  deviceId: string = '';
  dismissedHandoffTs: number = 0;
  lastReadingRatio: number = 0;
  lastReadingEntryId: number = 0;
  lastLocateFallbackLocator: ParsedLocator | null = null;
  recoveryPollFailures: number = 0;

  private handoffPrefs: preferences.Preferences | null = null;
  private lastProgressPersistTs: number = 0;
  private progressFlushTimerId: number = -1;
  private progressFlushEntryId: number = 0;
  private recoveryPollTimerId: number = -1;

  async initHandoffPrefs(context: common.UIAbilityContext): Promise<void> {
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

  saveDismissedHandoffTs(ts: number): void {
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

  clearProgressTimer(): void {
    if (this.progressFlushTimerId >= 0) {
      clearTimeout(this.progressFlushTimerId);
      this.progressFlushTimerId = -1;
    }
    this.progressFlushEntryId = 0;
  }

  recordReadingProgress(entryId: number, ratio: number, onPersist: (id: number) => void): void {
    const clamped = Math.max(0, Math.min(1, Math.round(ratio * 100) / 100));
    this.lastReadingEntryId = entryId;
    this.lastReadingRatio = clamped;
    const nowTs = Date.now();
    const elapsed = nowTs - this.lastProgressPersistTs;
    if (elapsed >= 2500) {
      this.clearProgressTimer();
      this.lastProgressPersistTs = nowTs;
      onPersist(entryId);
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
      if (flushId <= 0 || this.lastReadingEntryId !== flushId) {
        return;
      }
      this.lastProgressPersistTs = Date.now();
      onPersist(flushId);
    }, waitMs);
  }

  stopRecoveryStatusPolling(): void {
    if (this.recoveryPollTimerId >= 0) {
      clearTimeout(this.recoveryPollTimerId);
      this.recoveryPollTimerId = -1;
    }
  }

  scheduleNextRecoveryPoll(delayMs: number, onTick: () => void): void {
    this.stopRecoveryStatusPolling();
    this.recoveryPollTimerId = setTimeout(() => {
      this.recoveryPollTimerId = -1;
      onTick();
    }, delayMs);
  }

  isKnownFeedWeirOrigin(raw: string, connectedUrl: string, profiles: ServerProfile[]): boolean {
    const targetOrigin = extractOrigin(raw);
    if (!targetOrigin) {
      return false;
    }
    if (connectedUrl && extractOrigin(connectedUrl) === targetOrigin) {
      return true;
    }
    for (let i = 0; i < profiles.length; i++) {
      const p = profiles[i];
      if (
        (p.activeUrl && extractOrigin(p.activeUrl) === targetOrigin) ||
        (p.localUrl && extractOrigin(p.localUrl) === targetOrigin) ||
        (p.remoteUrl && extractOrigin(p.remoteUrl) === targetOrigin)
      ) {
        return true;
      }
    }
    return false;
  }

  isFeedWeirLocatorHttpUrl(raw: string, connectedUrl: string, profiles: ServerProfile[]): boolean {
    if (this.isKnownFeedWeirOrigin(raw, connectedUrl, profiles)) {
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

  evaluateRemoteHandoff(rawWs: string, selectedEntryId: number): HandoffPrompt | null {
    try {
      const snap = JSON.parse(rawWs) as WorkspaceStateSnapshot;
      if (!snap || !snap.device_id || snap.device_id === this.deviceId) {
        return null;
      }
      if (!snap.entry_id || snap.entry_id <= 0) {
        return null;
      }
      const updatedAt = snap.updated_at ?? 0;
      if (updatedAt <= 0 || updatedAt <= this.dismissedHandoffTs) {
        return null;
      }
      const remoteRatio = typeof snap.scroll_ratio === 'number' && Number.isFinite(snap.scroll_ratio)
        ? Math.max(0, Math.min(1, snap.scroll_ratio))
        : 0;
      if (selectedEntryId === snap.entry_id && Math.abs(remoteRatio - this.lastReadingRatio) < 0.08) {
        return null;
      }
      return {
        entryId: snap.entry_id,
        entryTitle: snap.entry_title ? snap.entry_title : '未命名文章',
        deviceLabel: snap.device_label ? snap.device_label : '其他设备',
        scrollRatio: remoteRatio,
        readMode: snap.read_mode ? snap.read_mode : 'feed',
        updatedAt: updatedAt
      };
    } catch {
      return null;
    }
  }

  resolveRestoredScope(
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
}
