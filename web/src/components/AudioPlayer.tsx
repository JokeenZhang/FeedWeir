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
const PODCAST_PROGRESS_KEY = 'feedweir.podcast_progress_v1'
const MAX_PODCAST_PROGRESS_ENTRIES = 30

interface PodcastProgressEntry {
  pos: number
  ts: number
}

function readPodcastProgressMap(): Record<string, PodcastProgressEntry> {
  try {
    const raw = window.localStorage.getItem(PODCAST_PROGRESS_KEY)
    if (!raw) return {}
    const parsed = JSON.parse(raw) as unknown
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {}
    return parsed as Record<string, PodcastProgressEntry>
  } catch {
    return {}
  }
}

function loadPodcastProgress(entryId: number): number {
  const rec = readPodcastProgressMap()[String(entryId)]
  if (!rec || typeof rec.pos !== 'number' || !Number.isFinite(rec.pos) || rec.pos <= 0) {
    return 0
  }
  return rec.pos
}

function savePodcastProgress(entryId: number, sec: number): void {
  if (!Number.isFinite(sec) || sec <= 0) return
  try {
    const map = readPodcastProgressMap()
    map[String(entryId)] = { pos: sec, ts: Date.now() }
    const keys = Object.keys(map)
    if (keys.length > MAX_PODCAST_PROGRESS_ENTRIES) {
      keys.sort((a, b) => (map[a]?.ts || 0) - (map[b]?.ts || 0))
      const toDrop = keys.length - MAX_PODCAST_PROGRESS_ENTRIES
      for (let i = 0; i < toDrop; i += 1) {
        delete map[keys[i]]
      }
    }
    window.localStorage.setItem(PODCAST_PROGRESS_KEY, JSON.stringify(map))
  } catch {
    // ignore storage quota or privacy-mode errors
  }
}

function clearPodcastProgress(entryId: number): void {
  try {
    const map = readPodcastProgressMap()
    if (String(entryId) in map) {
      delete map[String(entryId)]
      window.localStorage.setItem(PODCAST_PROGRESS_KEY, JSON.stringify(map))
    }
  } catch {
    // ignore storage errors
  }
}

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
  const lastSavedSecRef = useRef(-1)
  const lastKnownProgressRef = useRef<{ entryId: number; pos: number } | null>(null)
  const activeTrackRef = useRef<{ entryId: number; src: string }>({ entryId: track.entryId, src: track.src })

  useEffect(() => {
    onPlayingChange?.(playing)
  }, [playing, onPlayingChange])

  useEffect(() => {
    activeTrackRef.current = { entryId: track.entryId, src: track.src }
    const entryId = track.entryId
    return () => {
      // Persist the last event-recorded position instead of reading audioRef (already nulled on unmount or rebound on src swap).
      const snap = lastKnownProgressRef.current
      if (snap && snap.entryId === entryId && Number.isFinite(snap.pos) && snap.pos > 5) {
        savePodcastProgress(entryId, snap.pos)
      }
    }
  }, [track.entryId, track.src])

  useEffect(() => {
    const el = audioRef.current
    if (!el) return
    if (loadedSrcRef.current !== track.src) {
      loadedSrcRef.current = track.src
      lastSecRef.current = 0
      lastSavedSecRef.current = -1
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

  const seekBy = (delta: number) => {
    const el = audioRef.current
    if (!el) return
    const dur = el.duration
    const target = el.currentTime + delta
    el.currentTime = Number.isFinite(dur) && dur > 0 ? Math.max(0, Math.min(dur, target)) : Math.max(0, target)
  }

  useEffect(() => {
    if (typeof navigator === 'undefined' || !('mediaSession' in navigator)) {
      return
    }
    const ms = navigator.mediaSession
    try {
      if (typeof MediaMetadata !== 'undefined') {
        ms.metadata = new MediaMetadata({
          title: track.title,
          artist: track.feedTitle || 'FeedWeir',
        })
      }
    } catch {
      // ignore unsupported MediaMetadata errors
    }
    const setHandler = (action: MediaSessionAction, handler: MediaSessionActionHandler | null) => {
      try {
        ms.setActionHandler(action, handler)
      } catch {
        // ignore unsupported action handlers
      }
    }
    setHandler('play', () => {
      const el = audioRef.current
      if (el && el.paused) {
        setAudioError('')
        void el.play().catch(() => {
          setPlaying(false)
          setAudioError('无法播放此音频，请检查网络或打开原文')
        })
      }
    })
    setHandler('pause', () => {
      audioRef.current?.pause()
    })
    setHandler('seekbackward', (details) => {
      seekBy(-(details?.seekOffset || 15))
    })
    setHandler('seekforward', (details) => {
      seekBy(details?.seekOffset || 30)
    })
    setHandler('seekto', (details) => {
      const el = audioRef.current
      if (!el || typeof details?.seekTime !== 'number' || !Number.isFinite(details.seekTime)) return
      const dur = el.duration
      el.currentTime = Number.isFinite(dur) && dur > 0 ? Math.max(0, Math.min(dur, details.seekTime)) : Math.max(0, details.seekTime)
    })
    return () => {
      setHandler('play', null)
      setHandler('pause', null)
      setHandler('seekbackward', null)
      setHandler('seekforward', null)
      setHandler('seekto', null)
      try {
        ms.metadata = null
      } catch {
        // ignore unsupported metadata clear
      }
    }
  }, [track.entryId, track.title, track.feedTitle, track.src])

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
        onPause={(e) => {
          setPlaying(false)
          if (e.currentTarget.getAttribute('src') !== activeTrackRef.current.src) return
          const pos = e.currentTarget.currentTime
          if (Number.isFinite(pos) && pos > 5) {
            lastKnownProgressRef.current = { entryId: activeTrackRef.current.entryId, pos }
            savePodcastProgress(activeTrackRef.current.entryId, pos)
          }
        }}
        onEnded={(e) => {
          setPlaying(false)
          if (e.currentTarget.getAttribute('src') !== activeTrackRef.current.src) return
          if (lastKnownProgressRef.current?.entryId === activeTrackRef.current.entryId) {
            lastKnownProgressRef.current = null
          }
          clearPodcastProgress(activeTrackRef.current.entryId)
        }}
        onWaiting={() => setBuffering(true)}
        onCanPlay={() => setBuffering(false)}
        onError={() => {
          setPlaying(false)
          setBuffering(false)
          setAudioError('音频加载失败')
        }}
        onTimeUpdate={(e) => {
          if (e.currentTarget.getAttribute('src') !== activeTrackRef.current.src) return
          const next = e.currentTarget.currentTime
          const sec = Math.floor(next)
          if (sec !== lastSecRef.current) {
            lastSecRef.current = sec
            setCurrent(next)
          }
          if (Number.isFinite(next) && next > 5) {
            lastKnownProgressRef.current = { entryId: activeTrackRef.current.entryId, pos: next }
          } else if (Number.isFinite(next) && next <= 5 && lastKnownProgressRef.current?.entryId === activeTrackRef.current.entryId) {
            // Clear saved progress when user scrubs back to the start so cleanup won't restore the old position.
            lastKnownProgressRef.current = null
            lastSavedSecRef.current = -1
            clearPodcastProgress(activeTrackRef.current.entryId)
          }
          if (sec >= 5 && (lastSavedSecRef.current < 0 || Math.abs(sec - lastSavedSecRef.current) >= 5)) {
            lastSavedSecRef.current = sec
            savePodcastProgress(activeTrackRef.current.entryId, next)
          }
        }}
        onLoadedMetadata={(e) => {
          if (e.currentTarget.getAttribute('src') !== activeTrackRef.current.src) return
          const dur = e.currentTarget.duration
          setDuration(dur)
          e.currentTarget.playbackRate = SPEEDS[speedIdx]
          const saved = loadPodcastProgress(activeTrackRef.current.entryId)
          if (saved > 5 && (!Number.isFinite(dur) || dur <= 0 || saved < dur - 5)) {
            e.currentTarget.currentTime = saved
            lastSecRef.current = Math.floor(saved)
            lastSavedSecRef.current = Math.floor(saved)
            lastKnownProgressRef.current = { entryId: activeTrackRef.current.entryId, pos: saved }
            setCurrent(saved)
          } else {
            lastKnownProgressRef.current = null
          }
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
