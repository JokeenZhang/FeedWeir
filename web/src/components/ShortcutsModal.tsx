import { X } from 'lucide-react'
import { useEffect } from 'react'

interface Props {
  open: boolean
  onClose: () => void
}

const GROUPS = [
  {
    title: '全局导航',
    items: [
      ['?', '打开 / 关闭快捷键说明'],
      ['A', '添加订阅'],
      ['J / K 或 ↓ / ↑', '下一篇 / 上一篇列表条目'],
      ['H / L 或 ← / →', '在侧栏、列表与正文间跳转'],
      ['O / Enter', '打开当前选中文章'],
      ['S', '折叠 / 展开左侧订阅栏'],
      ['U', '切换阅读区全屏'],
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
      ['Shift + V', '批量打开前 10 篇未读原文'],
    ],
  },
  {
    title: '文章正文',
    items: [
      ['N / P', '下一篇 / 上一篇文章'],
      ['I', '加载网页全文 / 切换 Feed 原文'],
      ['V', '在新标签页打开源网页'],
      ['T', '切换语音朗读 (TTS)'],
      ['= / -', '增大 / 减小正文字号'],
      ['Shift + C', '复制原文链接'],
    ],
  },
]

export function ShortcutsModal({ open, onClose }: Props) {
  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing) {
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
        className="max-h-[85vh] w-full max-w-2xl overflow-y-auto rounded-2xl border border-stone-200 bg-white p-6 shadow-xl dark:border-zinc-800 dark:bg-zinc-900"
      >
        <div className="mb-4 flex items-center justify-between">
          <h2 className="text-lg font-semibold">键盘快捷键</h2>
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 dark:hover:bg-zinc-800"
          >
            <X className="h-5 w-5" />
          </button>
        </div>
        <div className="grid gap-5 md:grid-cols-2">
          {GROUPS.map((g) => (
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
