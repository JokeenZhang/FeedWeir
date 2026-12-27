import { expect, test } from '@playwright/test'
import { setupAdminUI, startFeedWeir } from '../fixtures/feedweirServer'
import { startMockUpstream } from '../fixtures/mockUpstream'

test('02: feed discovery, OPML 4-state preview/import/export, and outage recovery', async ({ page }) => {
  const upstream = await startMockUpstream()
  let fw: Awaited<ReturnType<typeof startFeedWeir>> | undefined
  try {
    fw = await startFeedWeir()
    await setupAdminUI(page, fw.baseUrl)

    // Discover RSS feed from mock HTML site.
    const discRes = await page.request.post(`${fw.baseUrl}/api/feeds/discover`, {
      data: { url: `${upstream.baseUrl}/site` },
    })
    expect(discRes.ok()).toBe(true)
    const disc = (await discRes.json()) as { feeds: Array<{ feed_url: string }> }
    expect(disc.feeds.some((f) => f.feed_url.endsWith('/rss/alpha.xml'))).toBe(true)

    // Subscribe Alpha via API and verify in sidebar.
    const addRes = await page.request.post(`${fw.baseUrl}/api/feeds`, {
      data: { feed_url: `${upstream.baseUrl}/rss/alpha.xml`, title: 'Alpha RSS' },
    })
    expect(addRes.status()).toBe(201)
    const alphaFeed = (await addRes.json()) as { id: number }

    // OPML preview: 1 existing (alpha) + 1 new (beta).
    const opmlXml = `<?xml version="1.0" encoding="UTF-8"?>
<opml version="2.0"><head><title>E2E Export</title></head><body>
  <outline text="Tech" title="Tech">
    <outline type="rss" text="Alpha RSS" xmlUrl="${upstream.baseUrl}/rss/alpha.xml" htmlUrl="${upstream.baseUrl}/site"/>
    <outline type="rss" text="Beta RSS" xmlUrl="${upstream.baseUrl}/rss/beta.xml" htmlUrl="${upstream.baseUrl}/site"/>
  </outline>
</body></opml>`

    const previewRes = await page.request.post(`${fw.baseUrl}/api/opml/preview`, {
      multipart: {
        file: {
          name: 'subscriptions.opml',
          mimeType: 'application/xml',
          buffer: Buffer.from(opmlXml, 'utf8'),
        },
      },
    })
    expect(previewRes.ok()).toBe(true)
    const preview = (await previewRes.json()) as { items: Array<{ feed_url: string; status: string }> }
    expect(preview.items.some((i) => i.feed_url.endsWith('/rss/alpha.xml') && i.status === 'active')).toBe(true)
    expect(preview.items.some((i) => i.feed_url.endsWith('/rss/beta.xml') && i.status === 'new')).toBe(true)

    const importSel = await page.request.post(`${fw.baseUrl}/api/opml/import-selected`, {
      data: {
        items: [{ feed_url: `${upstream.baseUrl}/rss/beta.xml`, title: 'Beta RSS', site_url: `${upstream.baseUrl}/site`, folder_name: 'Tech' }],
      },
    })
    expect(importSel.ok()).toBe(true)

    // Export OPML contains both feeds.
    const exportRes = await page.request.get(`${fw.baseUrl}/api/opml/export`)
    expect(exportRes.ok()).toBe(true)
    const exportedXml = await exportRes.text()
    expect(exportedXml).toContain('/rss/alpha.xml')
    expect(exportedXml).toContain('/rss/beta.xml')

    // Simulate outage on alpha -> refresh records error.
    upstream.setFeedFail('alpha', true)
    const failRefresh = await page.request.post(`${fw.baseUrl}/api/feeds/${alphaFeed.id}/refresh`)
    expect(failRefresh.ok()).toBe(false)

    // Restore alpha with a new item -> run network recovery -> verify recovery succeeds & item ingested.
    upstream.setFeedFail('alpha', false)
    upstream.setFeedExtraItem(
      'alpha',
      `<item><guid>alpha-recovered</guid><title>恢复后新增文章</title><link>${upstream.baseUrl}/article/alpha-recovered</link><pubDate>${new Date().toUTCString()}</pubDate><description>Recovered OK</description></item>`,
    )
    const recRun = await page.request.post(`${fw.baseUrl}/api/recovery/run`, {
      data: {
        feed_scope: 'failed',
        refresh_feeds: true,
        backfill_media: true,
        backfill_fulltext: false,
      },
    })
    expect(recRun.ok()).toBe(true)

    await expect
      .poll(async () => {
        const stRes = await page.request.get(`${fw.baseUrl}/api/recovery/status`)
        const st = (await stRes.json()) as { running: boolean }
        return st.running
      })
      .toBe(false)

    await page.reload()
    await expect(page.locator('text=恢复后新增文章').first()).toBeVisible()
  } finally {
    if (fw) await fw.stop()
    await upstream.close()
  }
})
