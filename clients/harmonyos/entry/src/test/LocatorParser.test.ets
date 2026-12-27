import { describe, expect, it } from '@ohos/hypium';
import { parseLocatorUrl } from '../main/ets/state/HandoffAndRecoveryStore';

export default function locatorParserTest(): void {
  describe('LocatorParser', () => {
    it('parses deep-link short code, post, and feed locators', 0, () => {
      const s = parseLocatorUrl('feedweir://s/Ab12Cd34');
      expect(s !== null).assertTrue();
      expect(s?.code ?? '').assertEqual('Ab12Cd34');

      const postPub = parseLocatorUrl('feedweir://post/pAb12Cd34Ef?p=42.4');
      expect(postPub?.type ?? '').assertEqual('entry');
      expect(postPub?.entryPublicId ?? '').assertEqual('pAb12Cd34Ef');
      expect(postPub?.pos ?? 0).assertEqual(42);

      const feedNum = parseLocatorUrl('feedweir://feed/77');
      expect(feedNum?.type ?? '').assertEqual('feed');
      expect(feedNum?.feedId ?? 0).assertEqual(77);
    });

    it('parses http short, post, and open query locators', 0, () => {
      const httpShort = parseLocatorUrl('https://rss.example.com/s/Xy98Zw76');
      expect(httpShort?.code ?? '').assertEqual('Xy98Zw76');

      const httpPost = parseLocatorUrl('https://rss.example.com/post/123?pos=150');
      expect(httpPost?.entryId ?? 0).assertEqual(123);
      expect(httpPost?.pos ?? 0).assertEqual(100);

      const openUrl = parseLocatorUrl('https://rss.example.com/open?u=https%3A%2F%2Fblog.example%2Fa&pos=20&t=Hello');
      expect(openUrl?.type ?? '').assertEqual('entry');
      expect(openUrl?.articleUrl ?? '').assertEqual('https://blog.example/a');
      expect(openUrl?.title ?? '').assertEqual('Hello');
      expect(openUrl?.pos ?? 0).assertEqual(20);
    });

    it('rejects control characters and empty locators', 0, () => {
      expect(parseLocatorUrl('feedweir://s/Ab12\nCd34') === null).assertTrue();
      expect(parseLocatorUrl('feedweir://post/0') === null).assertTrue();
      expect(parseLocatorUrl('https://rss.example.com/open?foo=bar') === null).assertTrue();
    });
  });
}
