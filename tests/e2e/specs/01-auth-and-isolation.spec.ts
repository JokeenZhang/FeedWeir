import { expect, test } from '@playwright/test'
import { setupAdminUI, startFeedWeir } from '../fixtures/feedweirServer'
import { startMockUpstream } from '../fixtures/mockUpstream'

test('01: auth setup, multi-user strict isolation, and token revocation', async ({ browser }) => {
  const upstream = await startMockUpstream()
  let fw: Awaited<ReturnType<typeof startFeedWeir>> | undefined
  try {
    fw = await startFeedWeir()
    const adminCtx = await browser.newContext()
    const adminPage = await adminCtx.newPage()
    await setupAdminUI(adminPage, fw.baseUrl, 'admin', 'adminpass123')

    // Admin adds Alpha feed via API within authenticated browser context.
    const createFeed = await adminPage.request.post(`${fw.baseUrl}/api/feeds`, {
      data: { feed_url: `${upstream.baseUrl}/rss/alpha.xml`, title: 'Admin Alpha' },
    })
    expect(createFeed.status()).toBe(201)

    // Reload and verify feed + entry appear in UI.
    await adminPage.reload()
    await expect(adminPage.locator('text=Alpha 深度文章：SQLite 与自托管').first()).toBeVisible()

    // Wait for background media localization so we can test cross-user asset isolation too.
    let adminEntryId = 0
    let adminAssetPath = ''
    await expect
      .poll(async () => {
        const res = await adminPage.request.get(`${fw.baseUrl}/api/entries`)
        const json = (await res.json()) as { entries: Array<{ id: number; content_html: string }> }
        if (json.entries.length < 2) return false
        adminEntryId = json.entries[0].id
        for (const e of json.entries) {
          const m = e.content_html.match(/\/api\/media\/asset\/[a-zA-Z0-9_/-]+\.[a-z0-9]+/)
          if (m) {
            adminAssetPath = m[0]
            return true
          }
        }
        return false
      })
      .toBe(true)

    // Create regular user bob.
    const bobCreate = await adminPage.request.post(`${fw.baseUrl}/api/admin/users`, {
      data: { username: 'bob', password: 'bobpassword123', role: 'user' },
    })
    expect(bobCreate.status()).toBe(201)
    const bobUser = (await bobCreate.json()) as { user: { id: number } }

    // Issue a Bearer token for bob.
    const bobLoginAPI = await adminPage.request.post(`${fw.baseUrl}/api/auth/login`, {
      data: { username: 'bob', password: 'bobpassword123', client_type: 'cli', client_name: 'e2e-cli' },
    })
    expect(bobLoginAPI.ok()).toBe(true)
    const bobBearer = ((await bobLoginAPI.json()) as { token: string }).token
    expect(bobBearer.length).toBeGreaterThan(10)

    // Separate browser context logs in as bob.
    const bobCtx = await browser.newContext()
    const bobPage = await bobCtx.newPage()
    await bobPage.goto(fw.baseUrl)
    await bobPage.fill('#fw-auth-username', 'bob')
    await bobPage.fill('#fw-auth-password', 'bobpassword123')
    await bobPage.getByRole('button', { name: '登录讯堰' }).click()
    await expect(bobPage.getByRole('heading', { name: '欢迎来到讯堰（FeedWeir）' }).first()).toBeVisible()

    // Strict isolation checks: bob cannot read admin entry, asset, sign URL, or list admin users.
    const bobList = await bobPage.request.get(`${fw.baseUrl}/api/entries`)
    expect(((await bobList.json()) as { entries: unknown[] }).entries.length).toBe(0)

    const bobCrossEntry = await bobPage.request.get(`${fw.baseUrl}/api/entries/${adminEntryId}`)
    expect(bobCrossEntry.status()).toBe(404)

    const bobCrossAsset = await bobPage.request.get(`${fw.baseUrl}${adminAssetPath}`)
    expect(bobCrossAsset.status()).toBe(404)

    const bobCrossSign = await bobPage.request.post(`${fw.baseUrl}/api/media/sign`, {
      data: { paths: [adminAssetPath] },
    })
    expect(bobCrossSign.status()).toBe(403)

    const bobAdminUsers = await bobPage.request.get(`${fw.baseUrl}/api/admin/users`)
    expect(bobAdminUsers.status()).toBe(403)

    // Disable bob -> both Cookie session and Bearer token must stop working immediately.
    const disableRes = await adminPage.request.patch(`${fw.baseUrl}/api/admin/users/${bobUser.user.id}`, {
      data: { disabled: true },
    })
    expect(disableRes.ok()).toBe(true)

    const bobAfterDisableCookie = await bobPage.request.get(`${fw.baseUrl}/api/feeds`)
    expect(bobAfterDisableCookie.status()).toBe(401)

    const bobAfterDisableBearer = await adminPage.request.get(`${fw.baseUrl}/api/feeds`, {
      headers: { Authorization: `Bearer ${bobBearer}` },
    })
    expect(bobAfterDisableBearer.status()).toBe(401)

    await bobCtx.close()
    await adminCtx.close()
  } finally {
    if (fw) await fw.stop()
    await upstream.close()
  }
})
