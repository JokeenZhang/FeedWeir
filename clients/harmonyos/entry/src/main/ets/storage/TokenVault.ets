import { huks } from '@kit.UniversalKeystoreKit';
import { cryptoFramework } from '@kit.CryptoArchitectureKit';
import { preferences } from '@kit.ArkData';
import { util } from '@kit.ArkTS';
import { common } from '@kit.AbilityKit';
import { VaultPayload } from '../model/Types';
import { appLogger } from '../utils/AppLogger';

const TAG = 'FeedWeirTokenVault';
const KEY_ALIAS = 'feedweir_vault_aes256_v1';
const PREF_NAME = 'feedweir_secure_vault_pref';
const PAYLOAD_KEY = 'encrypted_vault_v1';
const AAD_TEXT = 'FeedWeirVaultV1';

interface EncryptedEnvelope {
  iv: string;
  cipher: string;
}

export class TokenVault {
  private pref: preferences.Preferences | null = null;
  private textEncoder = new util.TextEncoder();
  private textDecoder = util.TextDecoder.create('utf-8');
  private base64 = new util.Base64Helper();

  async init(context: common.Context): Promise<void> {
    this.pref = await preferences.getPreferences(context, PREF_NAME);
    await this.ensureHuksKey();
  }

  private async ensureHuksKey(): Promise<void> {
    const checkOptions: huks.HuksOptions = { properties: [] };
    const exists = await huks.hasKeyItem(KEY_ALIAS, checkOptions);
    if (exists) {
      return;
    }
    const genProps: huks.HuksParam[] = [
      { tag: huks.HuksTag.HUKS_TAG_ALGORITHM, value: huks.HuksKeyAlg.HUKS_ALG_AES },
      { tag: huks.HuksTag.HUKS_TAG_KEY_SIZE, value: huks.HuksKeySize.HUKS_AES_KEY_SIZE_256 },
      {
        tag: huks.HuksTag.HUKS_TAG_PURPOSE,
        value: huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_ENCRYPT | huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_DECRYPT
      },
      { tag: huks.HuksTag.HUKS_TAG_BLOCK_MODE, value: huks.HuksCipherMode.HUKS_MODE_GCM },
      { tag: huks.HuksTag.HUKS_TAG_PADDING, value: huks.HuksKeyPadding.HUKS_PADDING_NONE }
    ];
    await huks.generateKeyItem(KEY_ALIAS, { properties: genProps });
    appLogger.info(TAG, 'generated new HUKS vault key');
  }

  private async abortSafely(handle: number): Promise<void> {
    try {
      await huks.abortSession(handle, { properties: [] });
    } catch {
      // ignore abort failure after primary error
    }
  }

  private async encryptBytes(plainBytes: Uint8Array): Promise<EncryptedEnvelope> {
    await this.ensureHuksKey();
    const rand = cryptoFramework.createRandom();
    const ivBlob = rand.generateRandomSync(12);
    const iv = ivBlob.data;
    const aad = this.textEncoder.encodeInto(AAD_TEXT);

    const encProps: huks.HuksParam[] = [
      { tag: huks.HuksTag.HUKS_TAG_ALGORITHM, value: huks.HuksKeyAlg.HUKS_ALG_AES },
      { tag: huks.HuksTag.HUKS_TAG_KEY_SIZE, value: huks.HuksKeySize.HUKS_AES_KEY_SIZE_256 },
      { tag: huks.HuksTag.HUKS_TAG_PURPOSE, value: huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_ENCRYPT },
      { tag: huks.HuksTag.HUKS_TAG_BLOCK_MODE, value: huks.HuksCipherMode.HUKS_MODE_GCM },
      { tag: huks.HuksTag.HUKS_TAG_PADDING, value: huks.HuksKeyPadding.HUKS_PADDING_NONE },
      { tag: huks.HuksTag.HUKS_TAG_NONCE, value: iv },
      { tag: huks.HuksTag.HUKS_TAG_ASSOCIATED_DATA, value: aad }
    ];

    const session = await huks.initSession(KEY_ALIAS, { properties: encProps });
    try {
      const res = await huks.finishSession(session.handle, {
        properties: encProps,
        inData: plainBytes
      });
      const outData = res.outData ?? new Uint8Array(0);
      return {
        iv: this.base64.encodeToStringSync(iv),
        cipher: this.base64.encodeToStringSync(outData)
      };
    } catch (err) {
      await this.abortSafely(session.handle);
      throw err as Error;
    }
  }

  private async decryptBytes(envelope: EncryptedEnvelope): Promise<Uint8Array> {
    await this.ensureHuksKey();
    const iv = this.base64.decodeSync(envelope.iv);
    const fullCipher = this.base64.decodeSync(envelope.cipher);
    if (fullCipher.length <= 16) {
      throw new Error('Encrypted payload is truncated');
    }
    const cipherOnly = fullCipher.slice(0, fullCipher.length - 16);
    const aeTag = fullCipher.slice(fullCipher.length - 16);
    const aad = this.textEncoder.encodeInto(AAD_TEXT);

    const decProps: huks.HuksParam[] = [
      { tag: huks.HuksTag.HUKS_TAG_ALGORITHM, value: huks.HuksKeyAlg.HUKS_ALG_AES },
      { tag: huks.HuksTag.HUKS_TAG_KEY_SIZE, value: huks.HuksKeySize.HUKS_AES_KEY_SIZE_256 },
      { tag: huks.HuksTag.HUKS_TAG_PURPOSE, value: huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_DECRYPT },
      { tag: huks.HuksTag.HUKS_TAG_BLOCK_MODE, value: huks.HuksCipherMode.HUKS_MODE_GCM },
      { tag: huks.HuksTag.HUKS_TAG_PADDING, value: huks.HuksKeyPadding.HUKS_PADDING_NONE },
      { tag: huks.HuksTag.HUKS_TAG_NONCE, value: iv },
      { tag: huks.HuksTag.HUKS_TAG_ASSOCIATED_DATA, value: aad },
      { tag: huks.HuksTag.HUKS_TAG_AE_TAG, value: aeTag }
    ];

    const session = await huks.initSession(KEY_ALIAS, { properties: decProps });
    try {
      const res = await huks.finishSession(session.handle, {
        properties: decProps,
        inData: cipherOnly
      });
      return res.outData ?? new Uint8Array(0);
    } catch (err) {
      await this.abortSafely(session.handle);
      throw err as Error;
    }
  }

  async load(): Promise<VaultPayload> {
    if (!this.pref) {
      return { activeProfileId: '', profiles: [] };
    }
    const raw = await this.pref.get(PAYLOAD_KEY, '') as string;
    if (!raw) {
      return { activeProfileId: '', profiles: [] };
    }
    try {
      const envelope = JSON.parse(raw) as EncryptedEnvelope;
      const plainBytes = await this.decryptBytes(envelope);
      const jsonStr = this.textDecoder.decodeToString(plainBytes);
      const parsed = JSON.parse(jsonStr) as VaultPayload;
      if (parsed && Array.isArray(parsed.profiles)) {
        appLogger.info(TAG, `loaded vault profiles=${parsed.profiles.length} hasActive=${Boolean(parsed.activeProfileId)}`);
        return parsed;
      }
      appLogger.warn(TAG, 'vault payload parsed without profiles array');
    } catch (err) {
      appLogger.error(TAG, `Failed to decrypt vault payload: ${String(err)}`);
    }
    return { activeProfileId: '', profiles: [] };
  }

  async save(payload: VaultPayload): Promise<void> {
    if (!this.pref) {
      throw new Error('TokenVault not initialized');
    }
    const jsonStr = JSON.stringify(payload);
    const plainBytes = this.textEncoder.encodeInto(jsonStr);
    const envelope = await this.encryptBytes(plainBytes);
    await this.pref.put(PAYLOAD_KEY, JSON.stringify(envelope));
    await this.pref.flush();
  }
}
