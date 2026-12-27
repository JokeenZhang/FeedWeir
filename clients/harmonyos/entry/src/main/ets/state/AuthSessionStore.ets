import {
  ProbeResult,
  ServerProfile,
  TokenSession,
  VaultPayload
} from '../model/Types';
import { ApiClient } from '../network/ApiClient';
import { normalizeServerUrl, probeServerEndpoints } from '../network/ServerProbe';
import { TokenVault } from '../storage/TokenVault';

export interface ProfilePatch {
  activeUrl?: string;
  username?: string;
  role?: string;
  token?: string;
}

export class AuthSessionStore {
  readonly vault: TokenVault = new TokenVault();
  connectSeq: number = 0;

  nextConnectSeq(): number {
    this.connectSeq += 1;
    return this.connectSeq;
  }

  isLatestConnectSeq(seq: number): boolean {
    return this.connectSeq === seq;
  }

  async probeUrls(localUrl: string, remoteUrl: string): Promise<ProbeResult> {
    return probeServerEndpoints(localUrl, remoteUrl);
  }

  buildValidatedProfile(draft: ServerProfile, existing?: ServerProfile): ServerProfile {
    const normLocal = normalizeServerUrl(draft.localUrl);
    const normRemote = normalizeServerUrl(draft.remoteUrl);
    if (!normLocal && !normRemote) {
      throw new Error('请至少填写一个合法的 http:// 或 https:// 服务器地址');
    }
    return {
      id: draft.id,
      name: draft.name.trim() || normLocal || normRemote,
      localUrl: normLocal,
      remoteUrl: normRemote,
      activeUrl: existing?.activeUrl ?? draft.activeUrl ?? '',
      username: existing?.username ?? draft.username ?? '',
      role: existing?.role ?? draft.role ?? '',
      token: existing?.token ?? draft.token ?? ''
    };
  }

  applyProfilePatch(profiles: ServerProfile[], id: string, patch: ProfilePatch): ServerProfile[] {
    return profiles.map((p) => {
      if (p.id !== id) {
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

  async saveVault(activeProfileId: string, profiles: ServerProfile[]): Promise<void> {
    const payload: VaultPayload = {
      activeProfileId,
      profiles
    };
    await this.vault.save(payload);
  }

  async listTokens(api: ApiClient): Promise<TokenSession[]> {
    const res = await api.listTokens();
    return res.tokens;
  }

  async revokeToken(api: ApiClient, id: number): Promise<void> {
    await api.revokeToken(id);
  }
}
