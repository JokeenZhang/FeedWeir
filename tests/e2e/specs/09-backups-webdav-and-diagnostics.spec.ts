import zlib from 'node:zlib'
import { expect, test } from '@playwright/test'
import { setupAdminUI, startFeedWeir } from '../fixtures/feedweirServer'
import { startMockUpstream } from '../fixtures/mockUpstream'

function readZipEntries(zipBuf: Buffer): Map<string, Buffer> {
  const out = new Map<string, Buffer>()
  let offset = 0
  while (offset + 30 <= zipBuf.length) {
    const sig = zipBuf.readUInt32LE(offset)
    if (sig !== 0x04034b50) break
    const method = zipBuf.readUInt16LE(offset + 8)
    const compSize = zipBuf.readUInt32LE(offset + 18)
    const nameLen = zipBuf.readUInt16LE(offset + 26)
    const extraLen = zipBuf.readUInt16LE(offset + 28)
    const name = zipBuf.subarray(offset + 30, offset + 30 + nameLen).toString('utf8')
    const dataStart = offset + 30 + nameLen + extraLen
    // Go archive/zip uses data descriptor (bit 3) so compSize can be 0 in local header; fall back to central directory.
    if (compSize === 0 && (zipBuf.readUInt16LE(offset + 6) & 0x08) !== 0) {
      return readZipEntriesFromCentralDir(zipBuf)
    }
    const raw = zipBuf.subarray(dataStart, dataStart + compSize)
    out.set(name, method === 8 ? zlib.inflateRawSync(raw) : raw)
    offset = dataStart + compSize
  }
  return out
}

function readZipEntriesFromCentralDir(zipBuf: Buffer): Map<string, Buffer> {
  const out = new Map<string, Buffer>()
  let eocd = -1
  for (let i = zipBuf.length - 22; i >= Math.max(0, zipBuf.length - 65557); i -= 1) {
    if (zipBuf.readUInt32LE(i) === 0x06054b50) {
      eocd = i
      break
    }
  }
  if (eocd < 0) return out
  const total = zipBuf.readUInt16LE(eocd + 10)
  let cdOff = zipBuf.readUInt32LE(eocd + 16)
  for (let i = 0; i < total && cdOff + 46 <= zipBuf.length; i += 1) {
    if (zipBuf.readUInt32LE(cdOff) !== 0x02014b50) break
    const method = zipBuf.readUInt16LE(cdOff + 10)
    const compSize = zipBuf.readUInt32LE(cdOff + 20)
    const nameLen = zipBuf.readUInt16LE(cdOff + 28)
    const extraLen = zipBuf.readUInt16LE(cdOff + 30)
    const commentLen = zipBuf.readUInt16LE(cdOff + 32)
    const localOff = zipBuf.readUInt32LE(cdOff + 42)
    const name = zipBuf.subarray(cdOff + 46, cdOff + 46 + nameLen).toString('utf8')
    const lNameLen = zipBuf.readUInt16LE(localOff + 26)
    const lExtraLen = zipBuf.readUInt16LE(localOff + 28)
    const dataStart = localOff + 30 + lNameLen + lExtraLen
    const raw = zipBuf.subarray(dataStart, dataStart + compSize)
    out.set(name, method === 8 ? zlib.inflateRawSync(raw) : raw)
    cdOff += 46 + nameLen + extraLen + commentLen
  }
  return out
}

test('09: SQLite hot backup, WebDAV profile/full backup & restore, and redacted diagnostics bundle', async ({ page }) => {
  const upstream = await startMockUpstream()
  let fw: Awaited<ReturnType<typeof startFeedWeir>> | undefined
  try {
    fw = await startFeedWeir()
    await setupAdminUI(page, fw.baseUrl, 'admin', 'SuperSecretAdminPwd!99')

    const feedRes = await page.request.post(`${fw.baseUrl}/api/feeds`, {
      data: { feed_url: `${upstream.baseUrl}/rss/alpha.xml`, title: 'Alpha Backup' },
    })
    expect(feedRes.status()).toBe(201)

    // 1. SQLite hot backup creation & download header check.
    const bkpRes = await page.request.post(`${fw.baseUrl}/api/backups`)
    expect(bkpRes.status()).toBe(201)
    const bkp = (await bkpRes.json()) as { filename: string }
    const dlRes = await page.request.get(`${fw.baseUrl}/api/backups/${encodeURIComponent(bkp.filename)}/download`)
    expect(dlRes.ok()).toBe(true)
    const buf = await dlRes.body()
    expect(buf.subarray(0, 16).toString('utf8')).toBe('SQLite format 3\u0000')

    // 2. Mock WebDAV config using exact backend keys (path, mode) -> test -> profile & full backup -> restore both.
    const cfgRes = await page.request.put(`${fw.baseUrl}/api/webdav/config`, {
      data: {
        enabled: true,
        url: upstream.webdavUrl,
        username: 'davuser',
        password: 'davpass',
        path: '/feedweir-e2e',
        mode: 'profile',
        asset_scope: 'protected',
      },
    })
    expect(cfgRes.ok()).toBe(true)
    const savedCfg = (await cfgRes.json()) as { config: { path: string; mode: string } }
    expect(savedCfg.config.path).toContain('feedweir-e2e')
    expect(savedCfg.config.mode).toBe('profile')

    const testDav = await page.request.post(`${fw.baseUrl}/api/webdav/test`, { data: {} })
    expect(testDav.ok()).toBe(true)

    const runProfile = await page.request.post(`${fw.baseUrl}/api/webdav/backup`, {
      data: { mode: 'profile' },
    })
    expect(runProfile.ok()).toBe(true)

    const runFull = await page.request.post(`${fw.baseUrl}/api/webdav/backup`, {
      data: { mode: 'full', asset_scope: 'protected' },
    })
    expect(runFull.ok()).toBe(true)

    // Verify files actually landed in configured WebDAV path.
    const storedFiles = upstream.getWebdavFiles()
    expect(storedFiles.some((f) => f.includes('/feedweir-e2e/') && f.endsWith('.json'))).toBe(true)
    expect(storedFiles.some((f) => f.includes('/feedweir-e2e/') && f.endsWith('.zip'))).toBe(true)

    const listDav = await page.request.get(`${fw.baseUrl}/api/webdav/backups`)
    expect(listDav.ok()).toBe(true)
    const davFiles = ((await listDav.json()) as { files: Array<{ name: string; mode: string }> }).files
    expect(davFiles.length).toBeGreaterThanOrEqual(2)

    const profileFile = davFiles.find((f) => f.name.endsWith('.json'))!
    const restoreProfile = await page.request.post(`${fw.baseUrl}/api/webdav/restore`, {
      data: { filename: profileFile.name },
    })
    expect(restoreProfile.ok()).toBe(true)

    const fullFile = davFiles.find((f) => f.name.endsWith('.zip'))!
    const restoreFull = await page.request.post(`${fw.baseUrl}/api/webdav/restore`, {
      data: { filename: fullFile.name },
    })
    expect(restoreFull.ok()).toBe(true)

    // 3. Diagnostics log level toggle & redacted bundle deep verification.
    const lvlRes = await page.request.put(`${fw.baseUrl}/api/admin/diagnostics/log-level`, {
      data: { level: 'debug', ttl_minutes: 10 },
    })
    expect(lvlRes.ok()).toBe(true)

    const logsRes = await page.request.get(`${fw.baseUrl}/api/admin/diagnostics/logs?lines=100`)
    expect(logsRes.ok()).toBe(true)
    const logsJson = (await logsRes.json()) as { level: string; lines: string[] }
    expect(logsJson.level).toBe('debug')
    expect(logsJson.lines.length).toBeGreaterThan(0)
    const joinedLogs = logsJson.lines.join('\n')
    expect(joinedLogs).not.toContain('SuperSecretAdminPwd!99')
    expect(joinedLogs).not.toContain('davpass')

    const bundleRes = await page.request.get(`${fw.baseUrl}/api/admin/diagnostics/bundle`)
    expect(bundleRes.ok()).toBe(true)
    expect(bundleRes.headers()['content-type']).toContain('application/zip')
    const zipBuf = await bundleRes.body()
    expect(zipBuf.readUInt32LE(0)).toBe(0x04034b50)

    const zipEntries = readZipEntries(zipBuf)
    expect(zipEntries.has('summary.json')).toBe(true)
    expect(zipEntries.has('server.log')).toBe(true)
    const summary = JSON.parse(zipEntries.get('summary.json')!.toString('utf8')) as {
      app_version?: string
      commit?: string
    }
    expect(summary.app_version).toBe('1.0.9-e2e')
    expect(summary.commit).toBe('e2e000000000')
    const serverLog = zipEntries.get('server.log')!.toString('utf8')
    expect(serverLog.length).toBeGreaterThan(0)
    expect(serverLog).not.toContain('SuperSecretAdminPwd!99')
    expect(serverLog).not.toContain('davpass')
  } finally {
    if (fw) await fw.stop()
    await upstream.close()
  }
})
