import { http } from '@kit.NetworkKit';
import { HealthResponse, ProbeResult } from '../model/Types';
import { appLogger } from '../utils/AppLogger';

interface ProbeAttempt {
  ok: boolean;
  result?: ProbeResult;
  error?: string;
}

export function normalizeServerUrl(raw: string): string {
  const trimmed = raw.trim().replace(/\/+$/, '');
  if (!trimmed) {
    return '';
  }
  const lower = trimmed.toLowerCase();
  if (!lower.startsWith('http://') && !lower.startsWith('https://')) {
    return '';
  }
  const schemeEnd = trimmed.indexOf('://');
  const scheme = lower.substring(0, schemeEnd);
  const rest = trimmed.substring(schemeEnd + 3);
  if (!rest || rest.startsWith('/') || /\s/.test(rest)) {
    return '';
  }
  const slashIdx = rest.indexOf('/');
  const hostPort = slashIdx >= 0 ? rest.substring(0, slashIdx) : rest;
  const pathPart = slashIdx >= 0 ? rest.substring(slashIdx).replace(/\/+$/, '') : '';
  if (!hostPort || hostPort.includes('@')) {
    return '';
  }
  return `${scheme}://${hostPort}${pathPart}`;
}

export async function probeHealth(baseUrl: string, timeoutMs: number): Promise<number> {
  const req = http.createHttp();
  const startedAt = Date.now();
  try {
    const resp = await req.request(`${baseUrl}/api/health`, {
      method: http.RequestMethod.GET,
      expectDataType: http.HttpDataType.STRING,
      connectTimeout: timeoutMs,
      readTimeout: timeoutMs
    });
    if (resp.responseCode < 200 || resp.responseCode >= 300) {
      throw new Error(`HTTP ${resp.responseCode}`);
    }
    const rawBody = typeof resp.result === 'string' ? resp.result : '';
    const parsed = JSON.parse(rawBody) as HealthResponse;
    if (parsed.app !== 'feedweir') {
      throw new Error('目标地址不是有效的 FeedWeir 实例');
    }
    return Math.max(1, Date.now() - startedAt);
  } finally {
    req.destroy();
  }
}

interface ProbeErrorLike {
  code?: number;
  message?: string;
}

function formatProbeError(err: Object): string {
  const e = err as ProbeErrorLike;
  const msg = typeof e.message === 'string' ? e.message.trim() : '';
  const code = typeof e.code === 'number' ? e.code : 0;
  if (msg && code) {
    return `网络错误 (${code}): ${msg}`;
  }
  if (msg) {
    return msg;
  }
  if (code) {
    return `网络错误 (${code})`;
  }
  return '探测失败';
}

async function tryProbeEndpoint(baseUrl: string, timeoutMs: number, source: string): Promise<ProbeAttempt> {
  try {
    const ms = await probeHealth(baseUrl, timeoutMs);
    appLogger.info('ServerProbe', `probe ok source=${source} latency_ms=${ms}`);
    return {
      ok: true,
      result: { url: baseUrl, latencyMs: ms, source }
    };
  } catch (err) {
    const msg = formatProbeError(err as Object);
    appLogger.warn('ServerProbe', `probe failed source=${source}: ${msg}`);
    return {
      ok: false,
      error: msg
    };
  }
}

export async function probeServerEndpoints(localUrl: string, remoteUrl: string): Promise<ProbeResult> {
  const local = normalizeServerUrl(localUrl);
  const remote = normalizeServerUrl(remoteUrl);
  if (!local && !remote) {
    throw new Error('请至少填写一个合法的 http:// 或 https:// 服务器地址');
  }
  if (local && !remote) {
    const res = await tryProbeEndpoint(local, 1800, 'local');
    if (res.ok && res.result) {
      return res.result;
    }
    throw new Error(res.error || '内网地址无法连通 FeedWeir 服务');
  }
  if (!local && remote) {
    const res = await tryProbeEndpoint(remote, 5000, 'remote');
    if (res.ok && res.result) {
      return res.result;
    }
    throw new Error(res.error || '外网地址无法连通 FeedWeir 服务');
  }

  // Run LAN (1.8s) and WAN (5s) probes concurrently using non-rejecting wrappers
  // so an early remote failure never produces an unhandled promise rejection.
  const localAttemptPromise = tryProbeEndpoint(local, 1800, 'local');
  const remoteAttemptPromise = tryProbeEndpoint(remote, 5000, 'remote');

  const localRes = await localAttemptPromise;
  if (localRes.ok && localRes.result) {
    return localRes.result;
  }
  const remoteRes = await remoteAttemptPromise;
  if (remoteRes.ok && remoteRes.result) {
    return remoteRes.result;
  }
  throw new Error(remoteRes.error || localRes.error || '内网与外网地址均无法连通 FeedWeir 服务');
}
