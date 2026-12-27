import { expect, test } from '@playwright/test'
import { setupAdminUI, startFeedWeir } from '../fixtures/feedweirServer'
import { startMockUpstream } from '../fixtures/mockUpstream'

test('03: three view layouts, keyboard shortcuts, published_before mark-read, and undo', async ({ page }) => {
  const upstream = await startMockUpstream()
  let fw: Awaited<ReturnType<typeof startFeedWeir>> | undefined
  try {
    fw = await startFeedWeir()
    await setupAdminUI(page, fw.baseUrl)

    const feedRes = await page.request.post(`${fw.baseUrl}/api/feeds`, {
      data: { feed_url: `${upstream.baseUrl}/rss/alpha.xml`, title: 'Alpha' },
    })
    expect(feedRes.status()).toBe(201)
    const feed = (await feedRes.json()) as { id: number }

    // Switch through all 3 supported layouts and verify actual DOM structure changes.
    for (const layout of ['list', 'magazine', 'grid'] as const) {
      const upd = await page.request.put(`${fw.baseUrl}/api/settings`, {
        data: { settings: { view_desktop_global: JSON.stringify({ layout }) } },
      })
      expect(upd.ok()).toBe(true)
      await page.reload()
      await expect(page.locator('text=Alpha 深度文章：SQLite 与自托管').first()).toBeVisible()
      if (layout === 'grid') {
        await expect(page.locator('div.grid.gap-2\\.5')).toBeVisible()
      } else {
        await expect(page.locator('div.grid.gap-2\\.5')).toHaveCount(0)
      }
    }

    // Keyboard triage: J selects next entry, M toggles read state.
    await page.keyboard.press('j')
    await page.keyboard.press('m')
    await expect
      .poll(async () => {
        const res = await page.request.get(`${fw.baseUrl}/api/entries?scope=feed&target_id=${feed.id}`)
        const json = (await res.json()) as { entries: Array<{ is_read: boolean }> }
        return json.entries.some((e) => e.is_read)
      })
      .toBe(true)

    // Reset all back to unread, then verify published_before marks only older entry.
    const allRes = await page.request.get(`${fw.baseUrl}/api/entries?scope=feed&target_id=${feed.id}`)
    const allEntries = ((await allRes.json()) as { entries: Array<{ id: number; title: string }> }).entries
    const unreadRes = await page.request.post(`${fw.baseUrl}/api/entries/mark-unread`, {
      data: { entry_ids: allEntries.map((e) => e.id) },
    })
    expect(unreadRes.ok()).toBe(true)

    const cutoff = new Date(Date.now() - 24 * 3600_000).toISOString()
    const mrRes = await page.request.post(`${fw.baseUrl}/api/entries/mark-read`, {
      data: { scope: 'feed', target_id: feed.id, published_before: cutoff },
    })
    expect(mrRes.ok()).toBe(true)
    const mr = (await mrRes.json()) as { marked_count: number; undoable: boolean; marked_entry_ids: number[] }
    expect(mr.marked_count).toBe(1)
    expect(mr.undoable).toBe(true)
    expect(mr.marked_entry_ids.length).toBe(1)

    // Undo restores unread state.
    const undoRes = await page.request.post(`${fw.baseUrl}/api/entries/mark-unread`, {
      data: { entry_ids: mr.marked_entry_ids },
    })
    expect(undoRes.ok()).toBe(true)
    const undo = (await undoRes.json()) as { restored_count: number }
    expect(undo.restored_count).toBe(1)

    const afterUndo = await page.request.get(`${fw.baseUrl}/api/entries?scope=feed&target_id=${feed.id}&only_unread=true`)
    const unreadAfter = ((await afterUndo.json()) as { entries: unknown[] }).entries
    expect(unreadAfter.length).toBe(2)
  } finally {
    if (fw) await fw.stop()
    await upstream.close()
  }
})
