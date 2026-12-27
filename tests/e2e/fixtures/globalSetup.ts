import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
export const REPO_ROOT = path.resolve(__dirname, '../../..')
export const E2E_TMP_DIR = path.resolve(__dirname, '../.tmp')
export const E2E_BINARY = path.join(E2E_TMP_DIR, process.platform === 'win32' ? 'feedweir-e2e.exe' : 'feedweir-e2e')

export default async function globalSetup(): Promise<void> {
  fs.mkdirSync(E2E_TMP_DIR, { recursive: true })
  const distIndex = path.join(REPO_ROOT, 'internal/webui/dist/index.html')
  if (!fs.existsSync(distIndex) || process.env.PW_REBUILD_WEB === '1') {
    execFileSync('npm', ['run', 'build'], {
      cwd: path.join(REPO_ROOT, 'web'),
      stdio: 'inherit',
    })
  }
  execFileSync(
    'go',
    [
      'build',
      '-ldflags=-X github.com/feedweir/feedweir/internal/version.Version=1.0.9-e2e -X github.com/feedweir/feedweir/internal/version.Commit=e2e000000000',
      '-o',
      E2E_BINARY,
      './cmd/feedweir',
    ],
    {
      cwd: REPO_ROOT,
      stdio: 'inherit',
      env: { ...process.env, CGO_ENABLED: '0' },
    },
  )
}
