import { spawn, type ChildProcess } from 'node:child_process'
import fs from 'node:fs'
import net from 'node:net'
import os from 'node:os'
import path from 'node:path'
import { E2E_BINARY } from './globalSetup'

export interface FeedWeirInstance {
  baseUrl: string
  dataDir: string
  logs: string[]
  stop(): Promise<void>
}

async function allocateFreePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = net.createServer()
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address()
      const port = typeof addr === 'object' && addr ? addr.port : 0
      srv.close(() => (port > 0 ? resolve(port) : reject(new Error('failed to allocate free port'))))
    })
    srv.on('error', reject)
  })
}

export async function startFeedWeir(): Promise<FeedWeirInstance> {
  const port = await allocateFreePort()
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'feedweir-e2e-'))
  const baseUrl = `http://127.0.0.1:${port}`
  const logs: string[] = []

  const proc: ChildProcess = spawn(E2E_BINARY, [], {
    env: {
      ...process.env,
      FEEDWEIR_ADDR: `127.0.0.1:${port}`,
      FEEDWEIR_DATA_DIR: dataDir,
      FEEDWEIR_ALLOW_PRIVATE_FEEDS: 'true',
      FEEDWEIR_LOG_LEVEL: 'info',
      FEEDWEIR_LOG_FORMAT: 'text',
      FEEDWEIR_LOG_MAX_SIZE_MB: '5',
    },
    stdio: ['ignore', 'pipe', 'pipe'],
  })

  proc.stdout?.on('data', (d: Buffer) => logs.push(d.toString('utf8')))
  proc.stderr?.on('data', (d: Buffer) => logs.push(d.toString('utf8')))

  const waitForExit = (timeoutMs: number): Promise<void> => {
    if (proc.exitCode !== null) return Promise.resolve()
    return new Promise<void>((resolve) => {
      const timer = setTimeout(() => {
        if (proc.exitCode === null) proc.kill('SIGKILL')
        proc.once('exit', () => resolve())
      }, timeoutMs)
      proc.once('exit', () => {
        clearTimeout(timer)
        resolve()
      })
    })
  }

  const cleanup = async (): Promise<void> => {
    if (proc.exitCode === null) {
      proc.kill('SIGTERM')
      await waitForExit(5_000)
    }
    fs.rmSync(dataDir, { recursive: true, force: true })
  }

  const deadline = Date.now() + 15_000
  while (Date.now() < deadline) {
    if (proc.exitCode !== null) {
      fs.rmSync(dataDir, { recursive: true, force: true })
      throw new Error(`FeedWeir exited early (code=${proc.exitCode}):\n${logs.join('')}`)
    }
    try {
      const r = await fetch(`${baseUrl}/api/health`)
      if (r.ok) break
    } catch {
      // retry until ready
    }
    await new Promise((r) => setTimeout(r, 100))
  }

  const check = await fetch(`${baseUrl}/api/health`).catch(() => null)
  if (!check || !check.ok) {
    if (proc.exitCode === null) {
      proc.kill('SIGKILL')
      await waitForExit(2_000)
    }
    fs.rmSync(dataDir, { recursive: true, force: true })
    throw new Error(`FeedWeir health check timed out:\n${logs.join('')}`)
  }

  return {
    baseUrl,
    dataDir,
    logs,
    stop: cleanup,
  }
}

export async function setupAdminUI(
  page: import('@playwright/test').Page,
  baseUrl: string,
  username = 'admin',
  password = 'adminpassword123',
): Promise<void> {
  await page.goto(baseUrl)
  await page.fill('#fw-auth-username', username)
  await page.fill('#fw-auth-password', password)
  await page.fill('#fw-auth-confirm', password)
  await page.getByRole('button', { name: '创建账号并进入' }).click()
  await page.waitForSelector('text=今日')
}
