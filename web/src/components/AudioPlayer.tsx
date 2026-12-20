import { Pause, Play, RotateCcw, RotateCw, Volume2, X } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import type { PodcastTrack } from '../types'

interface GlobalPodcastBarProps {
  track: PodcastTrack
  playTrigger: number
  onPlayingChange?: (playing: boolean) => void
  onOpenEntry: (entryId: number) => void
  onClose: () => void
}

const SPEEDS = [0.75, 1, 1.25, 1.5, 2]

function formatSec(sec: number): string {
  if (!Number.isFinite(sec) || sec < 0) return '00:00'
  const total = Math.floor(sec)
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  if (h > 0) {
    return `${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
  }
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
}

export function GlobalPodcastBar({ track, playTrigger, onPlayingChange, onOpenEntry, onClose }: GlobalPodcastBarProps) {
  const audioRef = useRef<HTMLAudioElement | null>(null)
  const loadedSrcRef = useRef('')
  const [playing, setPlaying] = useState(false)
  const [buffering, setBuffering] = useState(false)
  const [audioError, setAudioError] = useState('')
  const [current, setCurrent] = useState(0)
  const [duration, setDuration] = useState(0)
  const [speedIdx, setSpeedIdx] = useState(1)

  const lastSecRef = useRef(-1)

  useEffect(() => {
    onPlayingChange?.(playing)
  }, [playing, onPlayingChange])

  useEffect(() => {
    const el = audioRef.current
    if (!el) return
    if (loadedSrcRef.current !== track.src) {
      loadedSrcRef.current = track.src
      lastSecRef.current = 0
      setCurrent(0)
      setDuration(0)
      setAudioError('')
      setBuffering(true)
      el.load()
      void el.play().catch(() => {
        setPlaying(false)
        setBuffering(false)
      })
      return
    }
    if (playTrigger > 0) {
      setAudioError('')
      if (el.paused) {
        void el.play().catch(() => {
          setPlaying(false)
          setAudioError('播放失败，请检查音频地址或网络')
        })
      } else {
        el.pause()
      }
    }
  }, [track.src, playTrigger])

  const togglePlay = () => {
    const el = audioRef.current
    if (!el) return
    if (el.paused) {
      setAudioError('')
      void el.play().catch(() => {
        setPlaying(false)
        setBuffering(false)
        setAudioError('无法播放此音频，请检查网络或打开原文')
      })
    } else {
      el.pause()
    }
  }

  const seekBy = (delta: number) => {
    const el = audioRef.current
    if (!el) return
    el.currentTime = Math.max(0, Math.min(el.duration || 0, el.currentTime + delta))
  }

  const cycleSpeed = () => {
    const next = (speedIdx + 1) % SPEEDS.length
    setSpeedIdx(next)
    if (audioRef.current) {
      audioRef.current.playbackRate = SPEEDS[next]
    }
  }

  return (
    <div className="z-40 shrink-0 border-t border-teal-200/80 bg-white px-4 pb-[max(0.5rem,env(safe-area-inset-bottom))] pt-2 dark:border-zinc-800 dark:bg-zinc-900">
      <audio
        ref={audioRef}
        src={track.src}
        preload="metadata"
        onPlay={() => {
          setPlaying(true)
          setAudioError('')
        }}
        onPause={() => setPlaying(false)}
        onEnded={() => setPlaying(false)}
        onWaiting={() => setBuffering(true)}
        onCanPlay={() => setBuffering(false)}
        onError={() => {
          setPlaying(false)
          setBuffering(false)
          setAudioError('音频加载失败')
        }}
        onTimeUpdate={(e) => {
          const next = e.currentTarget.currentTime
          const sec = Math.floor(next)
          if (sec !== lastSecRef.current) {
            lastSecRef.current = sec
            setCurrent(next)
          }
        }}
        onLoadedMetadata={(e) => {
          setDuration(e.currentTarget.duration)
          e.currentTarget.playbackRate = SPEEDS[speedIdx]
        }}
      />
      <div className="mx-auto flex max-w-5xl flex-wrap items-center gap-3">
        <button
          type="button"
          onClick={togglePlay}
          className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-teal-600 text-white shadow-sm hover:bg-teal-700"
          title={playing ? '暂停' : '播放'}
        >
          {playing ? <Pause className="h-4 w-4" /> : <Play className="ml-0.5 h-4 w-4" />}
        </button>

        <button
          type="button"
          onClick={() => onOpenEntry(track.entryId)}
          className="flex min-w-0 max-w-xs items-center gap-1.5 text-left hover:text-teal-700 dark:hover:text-teal-300"
          title="回到原播客文章"
        >
          <Volume2 className="h-3.5 w-3.5 shrink-0 text-teal-600" />
          <span className="truncate text-xs font-medium">{track.title}</span>
          {track.feedTitle && <span className="hidden truncate text-[11px] text-stone-400 sm:inline">· {track.feedTitle}</span>}
        </button>

        <div className="flex flex-1 items-center gap-2 min-w-[180px]">
          <button
            type="button"
            onClick={() => seekBy(-15)}
            className="rounded px-1.5 py-1 text-xs text-stone-600 hover:bg-stone-100 dark:text-zinc-300 dark:hover:bg-zinc-800"
            title="快退 15 秒"
          >
            <span className="inline-flex items-center gap-0.5">
              <RotateCcw className="h-3.5 w-3.5" />
              15s
            </span>
          </button>
          <input
            type="range"
            aria-label="播客播放进度"
            min={0}
            max={Number.isFinite(duration) && duration > 0 ? duration : 100}
            value={Number.isFinite(current) ? current : 0}
            onChange={(e) => {
              const val = Number(e.target.value)
              setCurrent(val)
              if (audioRef.current) audioRef.current.currentTime = val
            }}
            className="h-1.5 flex-1 cursor-pointer accent-teal-600"
          />
          <span className="min-w-[5.5rem] shrink-0 whitespace-nowrap text-right font-mono text-[11px] tabular-nums text-stone-500 dark:text-zinc-400">
            {audioError ? (
              <span className="text-red-500">{audioError}</span>
            ) : buffering ? (
              '缓冲中…'
            ) : (
              `${formatSec(current)} / ${formatSec(duration)}`
            )}
          </span>
          <button
            type="button"
            onClick={() => seekBy(30)}
            className="rounded px-1.5 py-1 text-xs text-stone-600 hover:bg-stone-100 dark:text-zinc-300 dark:hover:bg-zinc-800"
            title="快进 30 秒"
          >
            <span className="inline-flex items-center gap-0.5">
              30s
              <RotateCw className="h-3.5 w-3.5" />
            </span>
          </button>
        </div>

        <button
          type="button"
          onClick={cycleSpeed}
          className="rounded-md border border-teal-300/80 px-2 py-0.5 font-mono text-xs font-medium text-teal-800 hover:bg-teal-50 dark:border-teal-800 dark:text-teal-300 dark:hover:bg-teal-950/40"
          title="切换播放倍速"
        >
          {SPEEDS[speedIdx]}x
        </button>

        <button
          type="button"
          onClick={onClose}
          className="rounded-lg p-1 text-stone-400 hover:bg-stone-100 hover:text-stone-700 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
          title="关闭播放器"
        >
          <X className="h-4 w-4" />
        </button>
      </div>
    </div>
  )
}
