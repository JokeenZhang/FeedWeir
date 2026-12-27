import http from 'node:http'
import type { AddressInfo } from 'node:net'

// Valid distinct 1x1 PNGs so content-addressed SHA-256 media archiving generates distinct local asset hashes for GC verification.
const TINY_PNG_RED = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==',
  'base64',
)
const TINY_PNG_GREEN = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==',
  'base64',
)
const TINY_PNG_BLUE = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPj/HwADBwIAMCbHYQAAAABJRU5ErkJggg==',
  'base64',
)

export interface MockUpstream {
  baseUrl: string
  webdavUrl: string
  setFeedFail(name: string, fail: boolean): void
  setFeedExtraItem(name: string, xml: string): void
  getWebdavFiles(): string[]
  close(): Promise<void>
}

export async function startMockUpstream(): Promise<MockUpstream> {
  const feedFail = new Map<string, boolean>()
  const feedExtra = new Map<string, string>()
  const webdavStore = new Map<string, Buffer>()
  const webdavDirs = new Set<string>(['/webdav/'])

  const readBody = (req: http.IncomingMessage): Promise<Buffer> =>
    new Promise((resolve, reject) => {
      const chunks: Buffer[] = []
      req.on('data', (c: Buffer) => chunks.push(c))
      req.on('end', () => resolve(Buffer.concat(chunks)))
      req.on('error', reject)
    })

  let baseUrl = ''

  const server = http.createServer(async (req, res) => {
    const rawUrl = req.url || '/'
    const u = new URL(rawUrl, baseUrl || 'http://127.0.0.1')
    const p = u.pathname

    // WebDAV mock endpoint (Basic auth: davuser / davpass).
    if (p === '/webdav' || p.startsWith('/webdav/')) {
      const auth = req.headers.authorization || ''
      const expected = 'Basic ' + Buffer.from('davuser:davpass').toString('base64')
      if (auth !== expected) {
        res.writeHead(401, { 'WWW-Authenticate': 'Basic realm="MockDAV"' })
        res.end('unauthorized')
        return
      }
      const norm = p === '/webdav' ? '/webdav/' : p
      const method = (req.method || 'GET').toUpperCase()
      if (method === 'OPTIONS') {
        res.writeHead(200, { DAV: '1, 2', Allow: 'OPTIONS, PROPFIND, MKCOL, GET, PUT, DELETE, HEAD' })
        res.end()
        return
      }
      if (method === 'MKCOL') {
        webdavDirs.add(norm.endsWith('/') ? norm : `${norm}/`)
        res.writeHead(201)
        res.end()
        return
      }
      if (method === 'PUT') {
        const body = await readBody(req)
        webdavStore.set(norm, body)
        res.writeHead(201)
        res.end()
        return
      }
      if (method === 'GET' || method === 'HEAD') {
        const data = webdavStore.get(norm)
        if (!data) {
          res.writeHead(404)
          res.end()
          return
        }
        res.writeHead(200, { 'Content-Type': 'application/octet-stream', 'Content-Length': String(data.length) })
        if (method === 'GET') res.end(data)
        else res.end()
        return
      }
      if (method === 'DELETE') {
        webdavStore.delete(norm)
        res.writeHead(204)
        res.end()
        return
      }
      if (method === 'PROPFIND') {
        const dir = norm.endsWith('/') ? norm : `${norm}/`
        if (!webdavDirs.has(dir) && !webdavStore.has(norm)) {
          res.writeHead(404)
          res.end()
          return
        }
        const entries: string[] = []
        const addResp = (href: string, isDir: boolean, size: number) => {
          entries.push(
            `<d:response><d:href>${href}</d:href><d:propstat><d:prop>` +
              `<d:displayname>${href.split('/').filter(Boolean).pop() || 'webdav'}</d:displayname>` +
              `<d:getcontentlength>${size}</d:getcontentlength>` +
              `<d:getlastmodified>${new Date().toUTCString()}</d:getlastmodified>` +
              `<d:resourcetype>${isDir ? '<d:collection/>' : ''}</d:resourcetype>` +
              `</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`,
          )
        }
        if (webdavStore.has(norm)) {
          addResp(norm, false, webdavStore.get(norm)!.length)
        } else {
          addResp(dir, true, 0)
          for (const [k, buf] of webdavStore.entries()) {
            if (k.startsWith(dir) && k !== dir) {
              const rest = k.slice(dir.length)
              if (!rest.includes('/')) {
                addResp(k, false, buf.length)
              }
            }
          }
        }
        const xml = `<?xml version="1.0" encoding="utf-8"?><d:multistatus xmlns:d="DAV:">${entries.join('')}</d:multistatus>`
        res.writeHead(207, { 'Content-Type': 'application/xml; charset=utf-8' })
        res.end(xml)
        return
      }
      res.writeHead(405)
      res.end()
      return
    }

    if (p === '/img/a.png' || p === '/img/b.png' || p === '/img/c.png') {
      const imgBuf = p === '/img/a.png' ? TINY_PNG_RED : p === '/img/b.png' ? TINY_PNG_GREEN : TINY_PNG_BLUE
      res.writeHead(200, { 'Content-Type': 'image/png', 'Content-Length': String(imgBuf.length) })
      res.end(imgBuf)
      return
    }

    if (p === '/site') {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' })
      res.end(`<!doctype html><html><head><link rel="alternate" type="application/rss+xml" title="Alpha RSS" href="${baseUrl}/rss/alpha.xml"/></head><body>Site</body></html>`)
      return
    }

    if (p.startsWith('/article/')) {
      const slug = p.slice('/article/'.length)
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' })
      res.end(`<!doctype html><html><head><title>Article ${slug}</title></head><body><article><h1>Article ${slug}</h1><p>这是一篇用于端到端全文抓取与划线批注验证的文章正文。SQLite WAL 模式可以在单容器 NAS 环境下提供稳定可靠的嵌入式数据存储与低内存占用。</p><p>第二段继续阐述自托管 RSS 阅读器的数据安全边界、多用户严格隔离以及无引用本地图片回收机制，确保 Readability 稳定提取主内容。</p><img src="${baseUrl}/img/a.png" alt="sample"/></article></body></html>`)
      return
    }

    const rssMatch = p.match(/^\/rss\/([a-z0-9-]+)\.xml$/)
    if (rssMatch) {
      const name = rssMatch[1]
      if (feedFail.get(name)) {
        res.writeHead(503, { 'Content-Type': 'text/plain' })
        res.end('simulated upstream outage')
        return
      }
      const oldPub = new Date(Date.now() - 48 * 3600_000).toUTCString()
      const recentPub = new Date(Date.now() - 1 * 3600_000).toUTCString()
      const extra = feedExtra.get(name) || ''

      let items = ''
      if (name === 'alpha') {
        items = `
          <item>
            <guid>alpha-1</guid>
            <title>Alpha 深度文章：SQLite 与自托管</title>
            <link>${baseUrl}/article/alpha-1</link>
            <pubDate>${recentPub}</pubDate>
            <description><![CDATA[<p>Alpha 正文包含 SQLite WAL 关键段落，用于划线与全文验证。</p><p><img src="${baseUrl}/img/a.png" alt="alpha-img"/></p>]]></description>
          </item>
          <item>
            <guid>alpha-old</guid>
            <title>Alpha 早期文章：历史归档样本</title>
            <link>${baseUrl}/article/alpha-old</link>
            <pubDate>${oldPub}</pubDate>
            <description><![CDATA[<p>这是发布时间较早的普通文章，不含保护标记。</p><p><img src="${baseUrl}/img/b.png" alt="alpha-old-img"/></p>]]></description>
          </item>
        `
      } else if (name === 'beta') {
        items = `
          <item>
            <guid>beta-dup-plain</guid>
            <title>Beta 重复文章（无保护）</title>
            <link>${baseUrl}/article/shared-plain?utm_source=beta</link>
            <pubDate>${recentPub}</pubDate>
            <description><![CDATA[<p>与 Gamma 共享规范链接的无保护文章。</p>]]></description>
          </item>
          <item>
            <guid>beta-dup-protected</guid>
            <title>Beta 重要精选（命中保护）</title>
            <link>${baseUrl}/article/shared-protected?utm_source=beta</link>
            <pubDate>${recentPub}</pubDate>
            <description><![CDATA[<p>包含关键词 KEEPME 的重要文章。</p>]]></description>
          </item>
        `
      } else if (name === 'gamma') {
        items = `
          <item>
            <guid>gamma-dup-plain</guid>
            <title>Gamma 重复文章（无保护）</title>
            <link>${baseUrl}/article/shared-plain?utm_source=gamma</link>
            <pubDate>${recentPub}</pubDate>
            <description><![CDATA[<p>与 Beta 共享规范链接的无保护文章。</p>]]></description>
          </item>
          <item>
            <guid>gamma-dup-protected</guid>
            <title>Gamma 重要精选 KEEPME</title>
            <link>${baseUrl}/article/shared-protected?utm_source=gamma</link>
            <pubDate>${recentPub}</pubDate>
            <description><![CDATA[<p>命中入库规则 KEEPME，即使跨源重复也不得自动标已读。</p>]]></description>
          </item>
          <item>
            <guid>gamma-noise</guid>
            <title>推广广告 NOISEAD 折扣</title>
            <link>${baseUrl}/article/gamma-noise</link>
            <pubDate>${recentPub}</pubDate>
            <description><![CDATA[<p>低噪折叠规则样本。</p>]]></description>
          </item>
        `
      } else {
        items = `
          <item>
            <guid>${name}-1</guid>
            <title>${name} 样本文章</title>
            <link>${baseUrl}/article/${name}-1</link>
            <pubDate>${recentPub}</pubDate>
            <description><![CDATA[<p>${name} 示例正文</p><p><img src="${baseUrl}/img/c.png" alt="c"/></p>]]></description>
          </item>
        `
      }

      res.writeHead(200, { 'Content-Type': 'application/rss+xml; charset=utf-8' })
      res.end(
        `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>Feed ${name}</title><link>${baseUrl}/site</link><description>Mock RSS ${name}</description>${items}${extra}</channel></rss>`,
      )
      return
    }

    res.writeHead(404)
    res.end('not found')
  })

  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  const port = (server.address() as AddressInfo).port
  baseUrl = `http://127.0.0.1:${port}`

  return {
    baseUrl,
    webdavUrl: `${baseUrl}/webdav/`,
    setFeedFail(name, fail) {
      feedFail.set(name, fail)
    },
    setFeedExtraItem(name, xml) {
      feedExtra.set(name, xml)
    },
    getWebdavFiles() {
      return Array.from(webdavStore.keys()).sort()
    },
    async close() {
      server.closeAllConnections?.()
      await new Promise<void>((resolve) => server.close(() => resolve()))
    },
  }
}
