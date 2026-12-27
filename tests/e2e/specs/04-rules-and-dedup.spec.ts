import { expect, test } from '@playwright/test'
import { setupAdminUI, startFeedWeir } from '../fixtures/feedweirServer'
import { startMockUpstream } from '../fixtures/mockUpstream'

test('04: ingest rules, low-noise archive rules, and cross-feed strict URL dedup', async ({ page }) => {
  const upstream = await startMockUpstream()
  let fw: Awaited<ReturnType<typeof startFeedWeir>> | undefined
  try {
    fw = await startFeedWeir()
    await setupAdminUI(page, fw.baseUrl)

    // Enable cross-feed strict URL dedup.
    const setRes = await page.request.put(`${fw.baseUrl}/api/settings`, {
      data: { settings: { cross_feed_dedup_enabled: 'true' } },
    })
    expect(setRes.ok()).toBe(true)

    // Create global ingest rule: KEEPME -> read_later.
    const ruleRes = await page.request.post(`${fw.baseUrl}/api/rules`, {
      data: {
        name: 'Keep Important',
        scope_type: 'global',
        enabled: true,
        match_field: 'title_summary',
        match_type: 'contains',
        pattern: 'KEEPME',
        action_read_later: true,
      },
    })
    expect(ruleRes.status()).toBe(201)

    // Add Beta then Gamma (Gamma shares two canonical URLs with Beta + 1 NOISEAD item).
    const betaRes = await page.request.post(`${fw.baseUrl}/api/feeds`, {
      data: { feed_url: `${upstream.baseUrl}/rss/beta.xml`, title: 'Beta' },
    })
    expect(betaRes.status()).toBe(201)

    const gammaRes = await page.request.post(`${fw.baseUrl}/api/feeds`, {
      data: { feed_url: `${upstream.baseUrl}/rss/gamma.xml`, title: 'Gamma' },
    })
    expect(gammaRes.status()).toBe(201)
    const gammaFeed = (await gammaRes.json()) as { id: number }

    // Verify dedup behavior: unprotected duplicate marked read, protected KEEPME stays unread & read_later!
    const gammaEntriesRes = await page.request.get(`${fw.baseUrl}/api/entries?scope=feed&target_id=${gammaFeed.id}&include_archived=true`)
    const gammaEntries = ((await gammaEntriesRes.json()) as {
      entries: Array<{ title: string; is_read: boolean; is_read_later: boolean; is_archived: boolean }>
    }).entries

    const plainDup = gammaEntries.find((e) => e.title.includes('Gamma 重复文章（无保护）'))
    const protectedDup = gammaEntries.find((e) => e.title.includes('KEEPME'))
    expect(plainDup).toBeTruthy()
    expect(plainDup!.is_read).toBe(true)
    expect(Boolean(plainDup!.is_archived)).toBe(false)
    expect(protectedDup).toBeTruthy()
    expect(protectedDup!.is_read_later).toBe(true)
    expect(protectedDup!.is_read).toBe(false)

    // Add per-feed low-noise folding rule for NOISEAD, preview & apply.
    const archRuleRes = await page.request.post(`${fw.baseUrl}/api/feeds/${gammaFeed.id}/archive-rules`, {
      data: {
        name: 'Fold Ads',
        enabled: true,
        match_field: 'title',
        match_type: 'keywords',
        pattern: 'NOISEAD',
      },
    })
    expect(archRuleRes.status()).toBe(201)

    // Preview rule match before applying.
    const previewArchRes = await page.request.post(`${fw.baseUrl}/api/feeds/${gammaFeed.id}/archive-rules/preview`, {
      data: {},
    })
    expect(previewArchRes.ok()).toBe(true)
    const previewArch = (await previewArchRes.json()) as { match_count?: number; matched_count?: number; entries?: unknown[] }
    expect(
      (previewArch.match_count ?? previewArch.matched_count ?? previewArch.entries?.length ?? 0),
    ).toBeGreaterThanOrEqual(1)

    const applyRes = await page.request.post(`${fw.baseUrl}/api/feeds/${gammaFeed.id}/archive-rules/apply`, {
      data: {},
    })
    expect(applyRes.ok()).toBe(true)

    const afterFoldRes = await page.request.get(`${fw.baseUrl}/api/entries?scope=feed&target_id=${gammaFeed.id}&include_archived=true`)
    const afterFold = ((await afterFoldRes.json()) as { entries: Array<{ title: string; is_archived: boolean }> }).entries
    const noiseItem = afterFold.find((e) => e.title.includes('NOISEAD'))
    expect(noiseItem?.is_archived).toBe(true)
  } finally {
    if (fw) await fw.stop()
    await upstream.close()
  }
})
