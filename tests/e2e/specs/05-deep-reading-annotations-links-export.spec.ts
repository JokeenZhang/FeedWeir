import { expect, test } from '@playwright/test'
import { setupAdminUI, startFeedWeir } from '../fixtures/feedweirServer'
import { startMockUpstream } from '../fixtures/mockUpstream'

test('05: fulltext extraction, annotations, comments, entry links, and Markdown export', async ({ page }) => {
  const upstream = await startMockUpstream()
  let fw: Awaited<ReturnType<typeof startFeedWeir>> | undefined
  try {
    fw = await startFeedWeir()
    await setupAdminUI(page, fw.baseUrl)

    const feedRes = await page.request.post(`${fw.baseUrl}/api/feeds`, {
      data: { feed_url: `${upstream.baseUrl}/rss/alpha.xml`, title: 'Alpha' },
    })
    expect(feedRes.status()).toBe(201)

    const entriesRes = await page.request.get(`${fw.baseUrl}/api/entries`)
    const entries = ((await entriesRes.json()) as { entries: Array<{ id: number; public_id?: string; title: string }> }).entries
    const e1 = entries.find((e) => e.title.includes('SQLite'))!
    const e2 = entries.find((e) => e.id !== e1.id)!

    // Fetch fulltext using query parameter ?force=true per backend contract.
    const ftRes = await page.request.post(`${fw.baseUrl}/api/entries/${e1.id}/fulltext?force=true`)
    expect(ftRes.ok()).toBe(true)
    const ftEntry = (await ftRes.json()) as { has_fulltext: boolean; fulltext_html: string }
    expect(ftEntry.has_fulltext).toBe(true)
    expect(ftEntry.fulltext_html).toContain('Readability')

    // Create annotation + comment timeline + bidirectional entry link.
    const annRes = await page.request.post(`${fw.baseUrl}/api/entries/${e1.id}/annotations`, {
      data: {
        view_mode: 'feed',
        quote_text: 'SQLite WAL',
        color: 'green',
        note: '核心架构笔记',
      },
    })
    expect(annRes.status()).toBe(201)
    const ann = (await annRes.json()) as { id: number }

    const commentRes = await page.request.post(`${fw.baseUrl}/api/annotations/${ann.id}/comments`, {
      data: { content: '后续补充：读写分离评估' },
    })
    expect(commentRes.status()).toBe(201)

    const linkRes = await page.request.post(`${fw.baseUrl}/api/entries/${e1.id}/links`, {
      data: { target_entry_id: e2.id, note: '延伸阅读' },
    })
    expect(linkRes.status()).toBe(201)

    // Open article in browser and verify highlight <mark> renders in DOM.
    await page.goto(`${fw.baseUrl}/post/${e1.public_id || e1.id}`)
    await expect(page.locator('mark.fw-hl').first()).toBeVisible()

    // Single entry Markdown export (full + highlights) with Content-Disposition.
    const mdFullRes = await page.request.get(`${fw.baseUrl}/api/entries/${e1.public_id || e1.id}/markdown?mode=full&download=1`)
    expect(mdFullRes.ok()).toBe(true)
    expect(mdFullRes.headers()['content-type']).toContain('text/markdown')
    expect(mdFullRes.headers()['content-disposition']).toContain('attachment')
    const mdFull = await mdFullRes.text()
    expect(mdFull).toContain('---')
    expect(mdFull).toContain('SQLite WAL')

    const mdHlRes = await page.request.get(`${fw.baseUrl}/api/entries/${e1.id}/markdown?mode=highlights`)
    expect(mdHlRes.ok()).toBe(true)
    const mdHl = await mdHlRes.text()
    expect(mdHl).toContain('核心架构笔记')
    expect(mdHl).toContain('读写分离评估')

    // Aggregated annotations export.
    const annExpRes = await page.request.get(`${fw.baseUrl}/api/annotations/export?format=markdown`)
    expect(annExpRes.ok()).toBe(true)
    const annExp = await annExpRes.text()
    expect(annExp).toContain('SQLite WAL')
  } finally {
    if (fw) await fw.stop()
    await upstream.close()
  }
})
