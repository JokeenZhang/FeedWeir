import { http } from '@kit.NetworkKit';
import { describe, expect, it } from '@ohos/hypium';
import { ApiClient, HttpStatusError, HttpTransport, HttpTransportResponse } from '../main/ets/network/ApiClient';

class MockTransport implements HttpTransport {
  nextResponse: HttpTransportResponse = {
    responseCode: 200,
    result: '{}',
    header: {}
  };
  lastUrl: string = '';
  lastHeaders: Record<string, string> = {};

  request(url: string, options: http.HttpRequestOptions): Promise<HttpTransportResponse> {
    this.lastUrl = url;
    this.lastHeaders = (options.header as Record<string, string>) ?? {};
    return Promise.resolve(this.nextResponse);
  }
}

export default function apiClientTest(): void {
  describe('ApiClient', () => {
    it('triggers onUnauthorized on 401 from protected endpoint', 0, async (done: Function) => {
      const mock = new MockTransport();
      mock.nextResponse = {
        responseCode: 401,
        result: '{"error":"unauthorized"}',
        header: { 'X-Request-Id': 'req-401' }
      };
      const client = new ApiClient(mock);
      client.setConnection('https://feed.example.com', 'tok-secret');
      let unauthCalls = 0;
      client.setUnauthorizedHandler(() => {
        unauthCalls += 1;
      });

      let caughtStatus = 0;
      let caughtMsg = '';
      try {
        await client.bootstrap();
      } catch (err) {
        if (err instanceof HttpStatusError) {
          caughtStatus = err.status;
          caughtMsg = err.message;
        }
      }
      expect(unauthCalls).assertEqual(1);
      expect(caughtStatus).assertEqual(401);
      expect(caughtMsg).assertEqual('unauthorized');
      expect(mock.lastHeaders['Authorization']).assertEqual('Bearer tok-secret');
      done();
    });

    it('does not trigger onUnauthorized on 401 from public auth endpoints', 0, async (done: Function) => {
      const mock = new MockTransport();
      mock.nextResponse = {
        responseCode: 401,
        result: '{"error":"invalid credentials"}',
        header: {}
      };
      const client = new ApiClient(mock);
      client.setConnection('https://feed.example.com', '');
      let unauthCalls = 0;
      client.setUnauthorizedHandler(() => {
        unauthCalls += 1;
      });

      let caughtStatus = 0;
      try {
        await client.login('alice', 'wrong', 'HM');
      } catch (err) {
        if (err instanceof HttpStatusError) {
          caughtStatus = err.status;
        }
      }
      expect(unauthCalls).assertEqual(0);
      expect(caughtStatus).assertEqual(401);
      done();
    });

    it('returns raw markdown text on 200 and parses JSON error on 404', 0, async (done: Function) => {
      const mock = new MockTransport();
      mock.nextResponse = {
        responseCode: 200,
        result: '# Title\n\nBody text',
        header: {}
      };
      const client = new ApiClient(mock);
      client.setConnection('https://feed.example.com', 'tok-md');

      const md = await client.exportEntryMarkdown(42, 'highlights');
      expect(md).assertEqual('# Title\n\nBody text');
      expect(mock.lastUrl.indexOf('/api/entries/42/markdown?mode=highlights') >= 0).assertTrue();

      mock.nextResponse = {
        responseCode: 404,
        result: '{"error":"entry not found"}',
        header: {}
      };
      let errStatus = 0;
      let errMsg = '';
      try {
        await client.exportEntryMarkdown(999, 'full');
      } catch (err) {
        if (err instanceof HttpStatusError) {
          errStatus = err.status;
          errMsg = err.message;
        }
      }
      expect(errStatus).assertEqual(404);
      expect(errMsg).assertEqual('entry not found');
      done();
    });
  });
}
