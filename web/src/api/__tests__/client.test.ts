import { afterEach, describe, expect, it, vi } from 'vitest'
import { clearClientLogs } from '../../utils/logger'
import { api, setUnauthorizedHandler } from '../client'

describe('api client', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    setUnauthorizedHandler(null)
    clearClientLogs()
  })

  it('supports bootstrap responses both with and without capabilities (old server)', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            server_version: '1.0',
            sync_seq: 12,
            total_unread: 1,
            read_later_count: 0,
            pinned_unread: 0,
            annotations_count: 0,
            folders: [],
            feeds: [],
            tags: [],
            settings: {},
            capabilities: {
              mark_read_published_before: true,
              mark_unread: true,
              markdown_export: true,
              cross_feed_dedup: true,
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ).mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            server_version: '0.9',
            sync_seq: 5,
            total_unread: 0,
            read_later_count: 0,
            pinned_unread: 0,
            annotations_count: 0,
            folders: [],
            feeds: [],
            tags: [],
            settings: {},
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    )

    const newer = await api.syncBootstrap()
    expect(newer.capabilities?.markdown_export).toBe(true)

    const older = await api.syncBootstrap()
    expect(older.capabilities).toBeUndefined()
  })

  it('triggers unauthorized handler on protected 401 but not on public login 401', async () => {
    const onUnauth = vi.fn()
    setUnauthorizedHandler(onUnauth)

    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(new Response(JSON.stringify({ error: 'bad creds' }), { status: 401 }))
        .mockResolvedValueOnce(new Response(JSON.stringify({ error: 'unauthorized' }), { status: 401 })),
    )

    await expect(api.login('alice', 'wrong')).rejects.toThrow('bad creds')
    expect(onUnauth).toHaveBeenCalledTimes(0)

    await expect(api.listFeeds()).rejects.toThrow('unauthorized')
    expect(onUnauth).toHaveBeenCalledTimes(1)
  })

  it('preserves X-Export-Truncated and Content-Disposition on Markdown exports', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          new Response('# Title\n', {
            status: 200,
            headers: {
              'Content-Type': 'text/markdown; charset=utf-8',
              'Content-Disposition': 'attachment; filename="entry.md"',
            },
          }),
        )
        .mockResolvedValueOnce(
          new Response('# Highlights\n', {
            status: 200,
            headers: {
              'Content-Type': 'text/markdown; charset=utf-8',
              'X-Export-Truncated': 'true',
            },
          }),
        ),
    )

    const single = await api.exportEntryMarkdown('p1234567890', { mode: 'full', download: true })
    expect(single.text).toBe('# Title\n')
    expect(single.headers.get('Content-Disposition')).toContain('entry.md')

    const anns = await api.exportAnnotationsMarkdown('SQLite')
    expect(anns.text).toBe('# Highlights\n')
    expect(anns.headers.get('X-Export-Truncated')).toBe('true')
  })
})
