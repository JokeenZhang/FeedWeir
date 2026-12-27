import { expect, test } from '@playwright/test'
import { setupAdminUI, startFeedWeir } from '../fixtures/feedweirServer'
import { startMockUpstream } from '../fixtures/mockUpstream'

test('07: sync bootstrap capabilities, idempotent mutations, share short link, and handoff state', async ({ page }) => {
  const upstream = await startMockUpstream()
  let fw: Awaited<ReturnType<typeof startFeedWeir>> | undefined
  try {
    fw = await startFeedWeir()
    await setupAdminUI(page, fw.baseUrl, 'admin', 'adminpass123')

    const feedRes = await page.request.post(`${fw.baseUrl}/api/feeds`, {
      data: { feed_url: `${upstream.baseUrl}/rss/alpha.xml`, title: 'Alpha Sync' },
    })
    expect(feedRes.status()).toBe(201)

    const entriesRes = await page.request.get(`${fw.baseUrl}/api/entries`)
    const entry = ((await entriesRes.json()) as { entries: Array<{ id: number; public_id?: string; title: string }> }).entries[0]

    // Login as Bearer client and verify sync bootstrap capabilities.
    const loginRes = await page.request.post(`${fw.baseUrl}/api/auth/login`, {
      data: { username: 'admin', password: 'adminpass123', client_type: 'cli', client_name: 'e2e-sync' },
    })
    expect(loginRes.ok()).toBe(true)
    const token = ((await loginRes.json()) as { token: string }).token
    const authHeaders = { Authorization: `Bearer ${token}` }

    const bootRes = await page.request.get(`${fw.baseUrl}/api/sync/bootstrap`, { headers: authHeaders })
    expect(bootRes.ok()).toBe(true)
    const boot = (await bootRes.json()) as { sync_seq: number; capabilities: Record<string, boolean> }
    expect(boot.capabilities).toEqual({
      mark_read_published_before: true,
      mark_unread: true,
      markdown_export: true,
      cross_feed_dedup: true,
    })

    // Idempotent mutation replay.
    const mutId = `e2e-mut-${Date.now()}`
    const mutBody = {
      mutations: [
        {
          client_mutation_id: mutId,
          op: 'set_read',
          entry_id: entry.id,
          value: true,
          client_ts: new Date().toISOString(),
        },
      ],
    }
    const m1 = await page.request.post(`${fw.baseUrl}/api/sync/mutations`, { headers: authHeaders, data: mutBody })
    expect(m1.ok()).toBe(true)
    const m1Json = (await m1.json()) as { results: Array<{ ok: boolean; sync_seq?: number }> }
    expect(m1Json.results[0].ok).toBe(true)
    const m2 = await page.request.post(`${fw.baseUrl}/api/sync/mutations`, { headers: authHeaders, data: mutBody })
    expect(m2.ok()).toBe(true)
    const m2Json = (await m2.json()) as { results: Array<{ ok: boolean; sync_seq?: number }> }
    expect(m2Json.results[0].ok).toBe(true)
    expect(m2Json.results[0].sync_seq).toBe(m1Json.results[0].sync_seq)

    const chRes = await page.request.get(`${fw.baseUrl}/api/sync/changes?since_seq=${boot.sync_seq}&limit=100`, {
      headers: authHeaders,
    })
    expect(chRes.ok()).toBe(true)
    const ch = (await chRes.json()) as { entries: Array<{ id: number; is_read: boolean }>; next_seq: number }
    expect(ch.entries.some((e) => e.id === entry.id && e.is_read)).toBe(true)

    // Create short share link and navigate to /s/<code> in browser.
    const shareRes = await page.request.post(`${fw.baseUrl}/api/share-links`, {
      data: { type: 'entry', entry_id: entry.id, pos: 25 },
    })
    expect([200, 201]).toContain(shareRes.status())
    const share = (await shareRes.json()) as { code: string; http_path: string }
    expect(share.http_path).toMatch(/^\/s\/[0-9A-Za-z]+$/)

    await page.goto(`${fw.baseUrl}${share.http_path}`)
    await expect(page.locator(`text=${entry.title}`).first()).toBeVisible()

    // Extended last_workspace_state persistence.
    const ws = JSON.stringify({
      scope: 'all',
      target_id: 0,
      entry_id: entry.id,
      updated_at: Date.now(),
      scroll_ratio: 0.42,
      read_mode: 'feed',
      device_id: 'fw-e2e-device',
      device_label: 'Playwright',
      entry_title: entry.title.slice(0, 40),
    })
    const wsRes = await page.request.put(`${fw.baseUrl}/api/settings`, {
      data: { settings: { last_workspace_state: ws } },
    })
    expect(wsRes.ok()).toBe(true)
    const getSet = (await (await page.request.get(`${fw.baseUrl}/api/settings`)).json()) as {
      settings: Record<string, string>
    }
    expect(JSON.parse(getSet.settings.last_workspace_state).scroll_ratio).toBeCloseTo(0.42)
  } finally {
    if (fw) await fw.stop()
    await upstream.close()
  }
})
