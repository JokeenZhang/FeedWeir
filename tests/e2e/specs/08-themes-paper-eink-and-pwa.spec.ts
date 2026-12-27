import { expect, test } from '@playwright/test'
import { setupAdminUI, startFeedWeir } from '../fixtures/feedweirServer'
import { startMockUpstream } from '../fixtures/mockUpstream'

test('08: dark shell warm paper, eink mode, mobile viewport, and PWA assets/cache headers', async ({ page }) => {
  const upstream = await startMockUpstream()
  let fw: Awaited<ReturnType<typeof startFeedWeir>> | undefined
  try {
    fw = await startFeedWeir()
    await setupAdminUI(page, fw.baseUrl, 'admin', 'adminpass123')

    // Add feed so article reader mounts and paper theme attribute is active.
    const feedRes = await page.request.post(`${fw.baseUrl}/api/feeds`, {
      data: { feed_url: `${upstream.baseUrl}/rss/alpha.xml`, title: 'Alpha Theme' },
    })
    expect(feedRes.status()).toBe(201)
    const entries = ((await (await page.request.get(`${fw.baseUrl}/api/entries`)).json()) as {
      entries: Array<{ id: number; public_id?: string }>
    }).entries
    const first = entries[0]

    // Dark shell + warm-sand independent paper.
    const setDarkWarm = await page.request.put(`${fw.baseUrl}/api/settings`, {
      data: {
        settings: {
          theme_mode: 'dark',
          dark_theme: 'zinc-dark',
          reader_paper_theme: 'warm-sand',
          eink_mode: 'false',
        },
      },
    })
    expect(setDarkWarm.ok()).toBe(true)

    await page.goto(`${fw.baseUrl}/post/${first.public_id || first.id}`)
    await expect(page.locator('html')).toHaveClass(/dark/)
    await expect(page.locator('[data-fw-paper="custom"]').first()).toBeVisible()

    // E-ink mode disables custom paper and switches html.eink on.
    const setEink = await page.request.put(`${fw.baseUrl}/api/settings`, {
      data: { settings: { eink_mode: 'true' } },
    })
    expect(setEink.ok()).toBe(true)
    await page.reload()
    await expect(page.locator('html')).toHaveClass(/eink/)
    await expect(page.locator('[data-fw-paper="custom"]')).toHaveCount(0)

    // Mobile viewport renders cleanly without runtime errors (list view is shown on narrow screens).
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto(fw.baseUrl)
    await expect(page.locator('text=Alpha 深度文章：SQLite 与自托管').first()).toBeVisible()

    // Verify PWA service worker & manifest headers and Web CSP header.
    const swRes = await page.request.get(`${fw.baseUrl}/sw.js`)
    expect(swRes.ok()).toBe(true)
    expect(swRes.headers()['cache-control']).toBe('no-cache')
    expect(swRes.headers()['content-security-policy']).toContain("default-src 'self'")

    const manifestRes = await page.request.get(`${fw.baseUrl}/manifest.webmanifest`)
    expect(manifestRes.ok()).toBe(true)
    expect(manifestRes.headers()['cache-control']).toBe('no-cache')
    const manifest = (await manifestRes.json()) as { name?: string }
    expect(manifest.name).toBeTruthy()
  } finally {
    if (fw) await fw.stop()
    await upstream.close()
  }
})
