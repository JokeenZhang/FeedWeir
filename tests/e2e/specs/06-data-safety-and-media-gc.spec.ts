import { expect, test } from '@playwright/test'
import { setupAdminUI, startFeedWeir } from '../fixtures/feedweirServer'
import { startMockUpstream } from '../fixtures/mockUpstream'

test('06: data safety retention boundary and unreferenced media GC', async ({ page }) => {
  const upstream = await startMockUpstream()
  let fw: Awaited<ReturnType<typeof startFeedWeir>> | undefined
  try {
    fw = await startFeedWeir()
    await setupAdminUI(page, fw.baseUrl)

    // Subscribe Alpha (contains 2 entries with distinct images: a.png & b.png).
    const feedRes = await page.request.post(`${fw.baseUrl}/api/feeds`, {
      data: { feed_url: `${upstream.baseUrl}/rss/alpha.xml`, title: 'Alpha Safety' },
    })
    expect(feedRes.status()).toBe(201)
    const feed = (await feedRes.json()) as { id: number }

    // Wait until background media archiving localizes both entries' images.
    let protectedEntry: { id: number; content_html: string } | undefined
    let plainEntry: { id: number; content_html: string } | undefined
    await expect
      .poll(async () => {
        const res = await page.request.get(`${fw.baseUrl}/api/entries?scope=feed&target_id=${feed.id}`)
        const entries = ((await res.json()) as {
          entries: Array<{ id: number; title: string; content_html: string }>
        }).entries
        protectedEntry = entries.find((e) => e.title.includes('SQLite'))
        plainEntry = entries.find((e) => e.title.includes('早期文章'))
        return (
          Boolean(protectedEntry?.content_html.includes('/api/media/asset/')) &&
          Boolean(plainEntry?.content_html.includes('/api/media/asset/'))
        )
      })
      .toBe(true)

    const extractAsset = (html: string): string => {
      const m = html.match(/\/api\/media\/asset\/[a-zA-Z0-9_/-]+\.[a-z0-9]+/)
      if (!m) throw new Error(`No localized asset found in HTML: ${html}`)
      return m[0]
    }
    const protectedAsset = extractAsset(protectedEntry!.content_html)
    const plainAsset = extractAsset(plainEntry!.content_html)
    expect(protectedAsset).not.toBe(plainAsset)

    // Verify both assets are readable before unsubscribe.
    expect((await page.request.get(`${fw.baseUrl}${protectedAsset}`)).status()).toBe(200)
    expect((await page.request.get(`${fw.baseUrl}${plainAsset}`)).status()).toBe(200)

    // Protect entry A: read_later + permanent media archive.
    const patchRes = await page.request.patch(`${fw.baseUrl}/api/entries/${protectedEntry!.id}`, {
      data: { is_read_later: true },
    })
    expect(patchRes.ok()).toBe(true)
    const pinRes = await page.request.post(`${fw.baseUrl}/api/entries/${protectedEntry!.id}/archive-media`)
    expect(pinRes.ok()).toBe(true)

    // Unsubscribe keeping protected entries and deleting unprotected ones.
    const delRes = await page.request.delete(`${fw.baseUrl}/api/feeds/${feed.id}?cleanup=unprotected`)
    expect(delRes.ok()).toBe(true)

    // Protected entry A and its localized asset MUST survive; unprotected entry B and its asset MUST be gone.
    expect((await page.request.get(`${fw.baseUrl}/api/entries/${protectedEntry!.id}`)).status()).toBe(200)
    expect((await page.request.get(`${fw.baseUrl}${protectedAsset}`)).status()).toBe(200)
    expect((await page.request.get(`${fw.baseUrl}/api/entries/${plainEntry!.id}`)).status()).toBe(404)
    expect((await page.request.get(`${fw.baseUrl}${plainAsset}`)).status()).toBe(404)

    // Explicit personal prune must still preserve protected entry A.
    const pruneRes = await page.request.post(`${fw.baseUrl}/api/me/prune`)
    expect(pruneRes.ok()).toBe(true)
    expect((await page.request.get(`${fw.baseUrl}/api/entries/${protectedEntry!.id}`)).status()).toBe(200)
    expect((await page.request.get(`${fw.baseUrl}${protectedAsset}`)).status()).toBe(200)
  } finally {
    if (fw) await fw.stop()
    await upstream.close()
  }
})
