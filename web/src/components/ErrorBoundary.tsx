import { Component, type ErrorInfo, type ReactNode } from 'react'
import { isDesktopApp, isMacDesktopApp, readDesktopLogs, saveTextFile } from '../platform/bridge'
import { clientLog, formatClientLogsText } from '../utils/logger'

interface Props {
  children: ReactNode
}

interface State {
  hasError: boolean
  message: string
}

export class ErrorBoundary extends Component<Props, State> {
  state: State = { hasError: false, message: '' }

  static getDerivedStateFromError(error: Error): State {
    return {
      hasError: true,
      message: error?.message || '页面渲染出现异常',
    }
  }

  componentDidCatch(error: Error, info: ErrorInfo): void {
    const stackTop = (info.componentStack || '').trim().split('\n').slice(0, 3).join(' | ')
    clientLog.error('react', `${error?.message || 'Render error'}${stackTop ? ` (${stackTop})` : ''}`)
  }

  private handleExportLogs = async () => {
    const desktopLogs = isDesktopApp() ? await readDesktopLogs(500) : ''
    const content = formatClientLogsText(desktopLogs)
    const ts = new Date().toISOString().replace(/[:.]/g, '-').slice(0, 19)
    await saveTextFile(`feedweir-client-crash-${ts}.log`, content)
  }

  render() {
    if (!this.state.hasError) {
      return this.props.children
    }
    return (
      <div className="relative flex min-h-screen items-center justify-center bg-stone-50 p-6 text-stone-800 dark:bg-zinc-950 dark:text-zinc-100">
        {isMacDesktopApp() && (
          <div data-tauri-drag-region className="fixed inset-x-0 top-0 h-10" />
        )}
        <div className="w-full max-w-md rounded-2xl border border-stone-200 bg-white p-6 shadow-sm dark:border-zinc-800 dark:bg-zinc-900">
          <h1 className="text-base font-semibold">界面出现意外错误</h1>
          <p className="mt-2 break-words text-xs text-stone-500 dark:text-zinc-400">{this.state.message}</p>
          <div className="mt-5 flex flex-wrap gap-2">
            <button
              type="button"
              onClick={() => window.location.reload()}
              className="rounded-lg bg-teal-600 px-3.5 py-2 text-xs font-medium text-white hover:bg-teal-700"
            >
              重新加载页面
            </button>
            <button
              type="button"
              onClick={() => void this.handleExportLogs()}
              className="rounded-lg border border-stone-300 px-3.5 py-2 text-xs font-medium hover:bg-stone-50 dark:border-zinc-700 dark:hover:bg-zinc-800"
            >
              导出客户端日志
            </button>
          </div>
        </div>
      </div>
    )
  }
}
