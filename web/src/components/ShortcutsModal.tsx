import { X } from 'lucide-react'
import { useEffect, useMemo, useRef } from 'react'
import { isDesktopApp } from '../platform/bridge'
import { useModalFocusTrap } from '../utils/useModalFocusTrap'

interface Props {
  open: boolean
  onClose: () => void
}

export function ShortcutsModal({ open, onClose }: Props) {
  const cardRef = useRef<HTMLDivElement | null>(null)
  useModalFocusTrap(cardRef, open)
  const desktop = isDesktopApp()
  const groups = useMemo(
    () => [
      {
        title: '全局导航',
        items: [
          ['?', '打开 / 关闭快捷键说明'],
          ['Cmd/Ctrl + K', '打开命令面板与全局搜索（支持 > 快捷命令与源直达）'],
          ['/', '在当前列表中筛选搜索'],
          ['A', '添加订阅'],
          ['J / K', '下一篇 / 上一篇列表条目'],
          ['H / L 或 ← / →', '在侧栏、列表与正文间跳转'],
          ['O / Enter', '打开当前选中文章'],
          ['S', '折叠 / 展开左侧订阅栏'],
          ['U', '切换阅读区全屏'],
          ['Esc', '退出全屏 / 关闭当前弹窗'],
          ...(desktop
            ? [
                ['Cmd/Ctrl + ,', '打开系统设置'],
                ['Cmd/Ctrl + R', '刷新当前订阅源 / 全部刷新'],
              ]
            : []),
        ],
      },
      {
        title: '文章列表',
        items: [
          ['R', '刷新当前订阅源 / 全部刷新'],
          ['B', '切换「仅显示未读」'],
          ['M', '标记选中项及以上为已读'],
          ['Shift + M', '当前列表全部标记为已读'],
          [',', '切换当前文章已读 / 未读'],
          ['Y', '切换「稍后阅读」标记'],
          ['E', '折叠 / 恢复当前文章（低噪隐藏）'],
          ['F', '切换「永久珍藏」（免自动清理 · 本地存图）'],
          ['Shift + V', desktop ? '用默认浏览器批量打开前 10 篇未读' : '批量打开前 10 篇未读原文'],
        ],
      },
      {
        title: '文章正文',
        items: [
          ['N / P', '下一篇 / 上一篇文章'],
          ['Space / Shift + Space', '正文向下 / 向上翻页（到底自动下一篇）'],
          ['I', '加载网页全文 / 切换 Feed 原文'],
          ['V', desktop ? '在默认浏览器打开源网页' : '在新标签页打开源网页'],
          ['T', '切换语音朗读 (TTS)'],
          ['= / -', '增大 / 减小正文字号'],
          ['Shift + C', '复制原文链接'],
        ],
      },
    ],
    [desktop],
  )

  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.isComposing) return
      const target = e.target as HTMLElement | null
      const tag = target?.tagName
      const isEditable =
        tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || Boolean(target?.isContentEditable)
      if (e.key === 'Escape' || (!isEditable && !e.metaKey && !e.ctrlKey && !e.altKey && (e.key === '?' || (e.shiftKey && e.key === '/')))) {
        e.preventDefault()
        e.stopPropagation()
        e.stopImmediatePropagation()
        onClose()
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [open, onClose])

  if (!open) return null
  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="键盘快捷键"
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose()
      }}
    >
      <div
        ref={cardRef}
        className="max-h-[85vh] w-full max-w-2xl overflow-y-auto rounded-2xl border border-stone-200 bg-white p-6 shadow-xl dark:border-zinc-800 dark:bg-zinc-900"
      >
        <div className="mb-4 flex items-center justify-between">
          <h2 className="text-lg font-semibold">键盘快捷键</h2>
          <button
            type="button"
            onClick={onClose}
            aria-label="关闭快捷键说明"
            className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 dark:hover:bg-zinc-800"
          >
            <X className="h-5 w-5" />
          </button>
        </div>
        <div className="grid gap-5 md:grid-cols-2">
          {groups.map((g) => (
            <div key={g.title} className="space-y-2">
              <h3 className="text-xs font-semibold uppercase tracking-wider text-teal-600 dark:text-teal-400">
                {g.title}
              </h3>
              <div className="divide-y divide-stone-100 rounded-xl border border-stone-200/80 dark:divide-zinc-800 dark:border-zinc-800">
                {g.items.map(([key, desc]) => (
                  <div key={key} className="flex items-center justify-between gap-2 px-3 py-2 text-sm">
                    <span className="text-stone-700 dark:text-zinc-300">{desc}</span>
                    <kbd className="shrink-0 rounded bg-stone-100 px-2 py-0.5 font-mono text-xs font-medium text-stone-800 dark:bg-zinc-800 dark:text-zinc-200">
                      {key}
                    </kbd>
                  </div>
                ))}
              </div>
            </div>
          ))}
        </div>
      </div>
    </div>
  )
}
