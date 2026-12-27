import { describe, expect, it } from '@ohos/hypium';
import { normalizeServerUrl } from '../main/ets/network/ServerProbe';

export default function serverProbeTest(): void {
  describe('ServerProbe', () => {
    it('normalizes valid http and https urls', 0, () => {
      expect(normalizeServerUrl('https://rss.example.com///')).assertEqual('https://rss.example.com');
      expect(normalizeServerUrl('HTTP://192.168.1.10:8080/feedweir/')).assertEqual('http://192.168.1.10:8080/feedweir');
      expect(normalizeServerUrl('  https://demo.feedweir.app  ')).assertEqual('https://demo.feedweir.app');
    });

    it('rejects invalid schemes, spaces, and embedded credentials', 0, () => {
      expect(normalizeServerUrl('')).assertEqual('');
      expect(normalizeServerUrl('rss.example.com')).assertEqual('');
      expect(normalizeServerUrl('javascript:alert(1)')).assertEqual('');
      expect(normalizeServerUrl('https://user:pass@rss.example.com')).assertEqual('');
      expect(normalizeServerUrl('https://rss.example.com/has space')).assertEqual('');
      expect(normalizeServerUrl('https:///no-host')).assertEqual('');
    });
  });
}
