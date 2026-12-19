import { fileIo as fs, fileUri } from '@kit.CoreFileKit';
import { cryptoFramework } from '@kit.CryptoArchitectureKit';
import { http } from '@kit.NetworkKit';
import { util } from '@kit.ArkTS';
import { common } from '@kit.AbilityKit';
import { appLogger } from '../utils/AppLogger';

export interface CachedMedia {
  data: ArrayBuffer;
  mimeType: string;
}

interface CachePathTuple {
  binPath: string;
  ctPath: string;
}

function isValidFeedDirSegment(rawPrefix: string): boolean {
  let decoded = '';
  try {
    decoded = decodeURIComponent(rawPrefix);
  } catch {
    return false;
  }
  if (!decoded || decoded.includes('/') || decoded.includes('\\') || decoded.includes('..') || decoded.includes('\0')) {
    return false;
  }
  // Legacy 2-hex bucket
  if (/^[0-9a-f]{2}$/.test(decoded)) {
    return true;
  }
  // v1.0.1 per-feed bucket: feed-<digits> or feed-<digits>_<slug>
  if (!decoded.startsWith('feed-')) {
    return false;
  }
  const rest = decoded.substring('feed-'.length);
  const usIdx = rest.indexOf('_');
  const idPart = usIdx >= 0 ? rest.substring(0, usIdx) : rest;
  const slugPart = usIdx >= 0 ? rest.substring(usIdx + 1) : '';
  if (!/^[0-9]+$/.test(idPart)) {
    return false;
  }
  if (usIdx >= 0) {
    if (slugPart.length === 0 || slugPart.length > 80) {
      return false;
    }
    // Reject path/control/whitespace/URL-unsafe punctuation while allowing Unicode letters/digits, '_', '-'
    if (/[\s\/\\?#%&+:=@"'<>`{}|^~[\]]/.test(slugPart)) {
      return false;
    }
  }
  return true;
}

export function isValidMediaRelativePath(relPath: string): boolean {
  const trimmed = relPath.trim();
  if (!trimmed || trimmed.includes('\r') || trimmed.includes('\n')) {
    return false;
  }
  const qIdx = trimmed.indexOf('?');
  const pathOnly = qIdx >= 0 ? trimmed.substring(0, qIdx) : trimmed;
  const query = qIdx >= 0 ? trimmed.substring(qIdx + 1) : '';

  if (pathOnly === '/api/media/proxy') {
    return query.split('&').some((pair) => {
      const eq = pair.indexOf('=');
      if (eq < 0) {
        return false;
      }
      return pair.substring(0, eq) === 'url' && pair.substring(eq + 1).trim().length > 0;
    });
  }
  if (pathOnly.startsWith('/api/media/asset/')) {
    const rel = pathOnly.substring('/api/media/asset/'.length);
    const parts = rel.split('/');
    if (parts.length !== 2) {
      return false;
    }
    const prefix = parts[0];
    const filename = parts[1];
    if (!isValidFeedDirSegment(prefix)) {
      return false;
    }
    return /^[0-9a-f]{64}\.[a-z0-9]{1,8}$/.test(filename);
  }
  return false;
}

interface CacheEntryStat {
  key: string;
  mtime: number;
  size: number;
}

export class MediaCache {
  private cacheDir: string = '';
  private encoder = new util.TextEncoder();
  private inFlightMap: Map<string, Promise<CachedMedia | null>> = new Map();
  private writeSeq: number = 0;

  init(context: common.Context): void {
    this.cacheDir = `${context.cacheDir}/media_cache`;
    if (!fs.accessSync(this.cacheDir)) {
      fs.mkdirSync(this.cacheDir, true);
      return;
    }
    try {
      const files = fs.listFileSync(this.cacheDir);
      for (let i = 0; i < files.length; i++) {
        if (files[i].endsWith('.tmp')) {
          try {
            fs.unlinkSync(`${this.cacheDir}/${files[i]}`);
          } catch {
            // ignore individual temp cleanup failure
          }
        }
      }
    } catch {
      // ignore directory listing failure
    }
  }

  private async sha256Hex(key: string): Promise<string> {
    const md = cryptoFramework.createMd('SHA256');
    await md.update({ data: this.encoder.encodeInto(key) });
    const digest = await md.digest();
    let hex = '';
    for (let i = 0; i < digest.data.length; i++) {
      const h = digest.data[i].toString(16);
      hex += h.length < 2 ? `0${h}` : h;
    }
    return hex;
  }

  private async resolveCachePaths(relPath: string): Promise<CachePathTuple> {
    const qIdx = relPath.indexOf('?');
    const pathOnly = qIdx >= 0 ? relPath.substring(0, qIdx) : relPath;
    const keyInput = pathOnly === '/api/media/proxy' ? relPath : pathOnly;
    const keyHex = await this.sha256Hex(keyInput);
    return {
      binPath: `${this.cacheDir}/${keyHex}.bin`,
      ctPath: `${this.cacheDir}/${keyHex}.ct`
    };
  }

  private readFromDisk(paths: CachePathTuple): CachedMedia | null {
    try {
      if (!fs.accessSync(paths.binPath) || !fs.accessSync(paths.ctPath)) {
        return null;
      }
      const stat = fs.statSync(paths.binPath);
      if (stat.size <= 0) {
        return null;
      }
      const buf = new ArrayBuffer(stat.size);
      const file = fs.openSync(paths.binPath, fs.OpenMode.READ_ONLY);
      try {
        fs.readSync(file.fd, buf);
      } finally {
        fs.closeSync(file);
      }
      const mime = fs.readTextSync(paths.ctPath).trim() || 'application/octet-stream';
      return { data: buf, mimeType: mime };
    } catch {
      return null;
    }
  }

  private writeAtomic(paths: CachePathTuple, data: ArrayBuffer, mimeType: string): void {
    if (!this.cacheDir) {
      return;
    }
    if (!fs.accessSync(this.cacheDir)) {
      fs.mkdirSync(this.cacheDir, true);
    }
    this.writeSeq += 1;
    const binTmp = `${paths.binPath}.${this.writeSeq}.tmp`;
    const ctTmp = `${paths.ctPath}.${this.writeSeq}.tmp`;
    const binFile = fs.openSync(binTmp, fs.OpenMode.CREATE | fs.OpenMode.READ_WRITE | fs.OpenMode.TRUNC);
    try {
      fs.writeSync(binFile.fd, data);
    } finally {
      fs.closeSync(binFile);
    }
    const ctFile = fs.openSync(ctTmp, fs.OpenMode.CREATE | fs.OpenMode.READ_WRITE | fs.OpenMode.TRUNC);
    try {
      fs.writeSync(ctFile.fd, mimeType);
    } finally {
      fs.closeSync(ctFile);
    }
    fs.renameSync(binTmp, paths.binPath);
    fs.renameSync(ctTmp, paths.ctPath);
  }

  async getOrFetch(baseUrl: string, token: string, relPath: string): Promise<CachedMedia | null> {
    if (!baseUrl || !isValidMediaRelativePath(relPath)) {
      if (relPath) {
        appLogger.warn('MediaCache', `rejected invalid media path: ${relPath.split('?')[0]}`);
      }
      return null;
    }
    const existing = this.inFlightMap.get(relPath);
    if (existing) {
      return existing;
    }
    const task = this.fetchInternal(baseUrl, token, relPath).finally(() => {
      this.inFlightMap.delete(relPath);
    });
    this.inFlightMap.set(relPath, task);
    return task;
  }

  private async fetchInternal(baseUrl: string, token: string, relPath: string): Promise<CachedMedia | null> {
    const paths = await this.resolveCachePaths(relPath);
    if (this.cacheDir) {
      const hit = this.readFromDisk(paths);
      if (hit) {
        return hit;
      }
    }

    const req = http.createHttp();
    try {
      const headers: Record<string, string> = {};
      if (token.length > 0) {
        headers['Authorization'] = `Bearer ${token}`;
      }
      const resp = await req.request(`${baseUrl}${relPath}`, {
        method: http.RequestMethod.GET,
        header: headers,
        expectDataType: http.HttpDataType.ARRAY_BUFFER,
        connectTimeout: 10000,
        readTimeout: 30000
      });
      if (resp.responseCode !== 200 || !(resp.result instanceof ArrayBuffer)) {
        const pathOnly = relPath.split('?')[0];
        appLogger.warn('MediaCache', `media fetch failed status=${resp.responseCode} path=${pathOnly}`);
        return null;
      }
      const headerMap = resp.header as Record<string, string>;
      const ct = (headerMap['content-type'] ?? headerMap['Content-Type'] ?? 'image/png').split(';')[0].trim();
      if (this.cacheDir && resp.result.byteLength > 0) {
        this.writeAtomic(paths, resp.result, ct || 'application/octet-stream');
        if (this.writeSeq % 25 === 0) {
          this.pruneIfOverLimit();
        }
      }
      return {
        data: resp.result,
        mimeType: ct || 'application/octet-stream'
      };
    } catch (err) {
      const pathOnly = relPath.split('?')[0];
      appLogger.warn('MediaCache', `media fetch error path=${pathOnly}: ${String(err)}`);
      return null;
    } finally {
      req.destroy();
    }
  }

  async getOrCacheFileUri(baseUrl: string, token: string, relPath: string): Promise<string> {
    if (!this.cacheDir || !isValidMediaRelativePath(relPath)) {
      return '';
    }
    const paths = await this.resolveCachePaths(relPath);
    if (!fs.accessSync(paths.binPath)) {
      const fetched = await this.getOrFetch(baseUrl, token, relPath);
      if (!fetched || !fs.accessSync(paths.binPath)) {
        return '';
      }
    }
    return fileUri.getUriFromPath(paths.binPath);
  }

  pruneIfOverLimit(maxBytes: number = 200 * 1024 * 1024): void {
    if (!this.cacheDir || !fs.accessSync(this.cacheDir)) {
      return;
    }
    try {
      const files = fs.listFileSync(this.cacheDir);
      const entries: CacheEntryStat[] = [];
      let total = 0;
      for (let i = 0; i < files.length; i++) {
        const name = files[i];
        const fullPath = `${this.cacheDir}/${name}`;
        if (name.endsWith('.tmp')) {
          try {
            fs.unlinkSync(fullPath);
          } catch {
            // ignore stale tmp cleanup error
          }
          continue;
        }
        const stat = fs.statSync(fullPath);
        total += stat.size;
        if (name.endsWith('.bin')) {
          entries.push({
            key: name.substring(0, name.length - 4),
            mtime: stat.mtime,
            size: stat.size
          });
        }
      }
      if (total <= maxBytes) {
        return;
      }
      const targetBytes = Math.floor(maxBytes * 0.8);
      entries.sort((a, b) => a.mtime - b.mtime);
      for (let i = 0; i < entries.length && total > targetBytes; i++) {
        const item = entries[i];
        try {
          fs.unlinkSync(`${this.cacheDir}/${item.key}.bin`);
          total -= item.size;
        } catch {
          // ignore
        }
        try {
          const ctPath = `${this.cacheDir}/${item.key}.ct`;
          if (fs.accessSync(ctPath)) {
            const ctStat = fs.statSync(ctPath);
            fs.unlinkSync(ctPath);
            total -= ctStat.size;
          }
        } catch {
          // ignore
        }
      }
    } catch {
      // ignore prune errors
    }
  }

  getCacheSizeBytes(): number {
    if (!this.cacheDir || !fs.accessSync(this.cacheDir)) {
      return 0;
    }
    try {
      const files = fs.listFileSync(this.cacheDir);
      let total = 0;
      for (let i = 0; i < files.length; i++) {
        const stat = fs.statSync(`${this.cacheDir}/${files[i]}`);
        total += stat.size;
      }
      return total;
    } catch {
      return 0;
    }
  }

  clearCache(): void {
    if (!this.cacheDir || !fs.accessSync(this.cacheDir)) {
      return;
    }
    try {
      const files = fs.listFileSync(this.cacheDir);
      for (let i = 0; i < files.length; i++) {
        fs.unlinkSync(`${this.cacheDir}/${files[i]}`);
      }
    } catch {
      // ignore individual unlink errors
    }
  }
}
