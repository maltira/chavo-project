import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { KeyboardEvent, PointerEvent } from 'react'

import { formatDuration } from '@/entities/message'
import type { MessageAttachment } from '@/entities/message'
import { cn } from '@/shared/lib'
import { Icon } from '@/shared/ui'

import {
    claimPlayback,
    cyclePlaybackRate,
    releasePlayback,
    usePlaybackRate,
} from '../lib/mediaPlayback'
import styles from './VoiceAttachment.module.scss'

interface Props {
    voice: MessageAttachment
    selecting: boolean
    className?: string
}

const TARGET_BARS = 40
const FALLBACK_WAVEFORM = [
    18, 32, 46, 28, 62, 74, 40, 55, 82, 68, 36, 48, 70, 88, 60, 42, 52, 78, 64, 34, 44, 72, 86, 58,
    38, 66, 76, 50, 30, 56, 70, 46, 36, 62, 54, 40, 28, 42, 30, 20,
]

// приводим осциллограмму любой длины к ровно TARGET_BARS столбикам (0..100)
function normalizeBars(raw?: number[]): number[] {
    if (!raw || raw.length === 0) {
        return FALLBACK_WAVEFORM
    }
    if (raw.length === TARGET_BARS) {
        return raw.map((v) => Math.max(8, Math.min(100, Math.round(v))))
    }
    const out: number[] = []
    for (let i = 0; i < TARGET_BARS; i += 1) {
        const start = Math.floor((i * raw.length) / TARGET_BARS)
        const end = Math.max(start + 1, Math.floor(((i + 1) * raw.length) / TARGET_BARS))
        let peak = 0
        for (let j = start; j < end && j < raw.length; j += 1) {
            peak = Math.max(peak, raw[j] ?? 0)
        }
        out.push(Math.max(8, Math.min(100, Math.round(peak))))
    }
    return out
}

// встроенный плеер голосового сообщения: play/pause, перемотка по waveform, скорость 1x/1.5x/2x и автопауза
export function VoiceAttachment({ voice, selecting, className }: Props) {
    const audioRef = useRef<HTMLAudioElement>(null)
    const waveRef = useRef<HTMLDivElement>(null)
    const scrubbingRef = useRef(false)
    const playbackRate = usePlaybackRate()

    const [playing, setPlaying] = useState(false)
    const [currentTime, setCurrentTime] = useState(0)
    const [mediaDuration, setMediaDuration] = useState<number | null>(null)

    const fallbackDuration = (voice.duration_ms ?? 0) / 1000
    const duration =
        mediaDuration !== null && Number.isFinite(mediaDuration) && mediaDuration > 0
            ? mediaDuration
            : fallbackDuration

    const bars = useMemo(() => normalizeBars(voice.waveform), [voice.waveform])

    const pauseSelf = useCallback(() => {
        const el = audioRef.current
        if (el && !el.paused) {
            el.pause()
        }
        setPlaying(false)
    }, [])

    useEffect(() => {
        const el = audioRef.current
        if (el) {
            el.playbackRate = playbackRate
        }
    }, [playbackRate])

    useEffect(
        () => () => {
            releasePlayback(voice.id)
        },
        [voice.id],
    )

    // плавное обновление прогресса на 60fps во время воспроизведения
    useEffect(() => {
        if (!playing) {
            return
        }
        let rafId = 0
        const tick = () => {
            const el = audioRef.current
            if (el) {
                setCurrentTime(el.currentTime)
                if (Number.isFinite(el.duration) && el.duration > 0) {
                    setMediaDuration(el.duration)
                }
            }
            rafId = requestAnimationFrame(tick)
        }
        rafId = requestAnimationFrame(tick)
        return () => cancelAnimationFrame(rafId)
    }, [playing])

    function togglePlay() {
        const el = audioRef.current
        if (!el) {
            return
        }
        if (playing) {
            el.pause()
            setPlaying(false)
            releasePlayback(voice.id)
            return
        }
        el.playbackRate = playbackRate
        claimPlayback(voice.id, pauseSelf)
        void el
            .play()
            .then(() => {
                setPlaying(true)
            })
            .catch(() => {
                setPlaying(false)
                releasePlayback(voice.id)
            })
    }

    function seekToRatio(ratio: number) {
        const clamped = Math.max(0, Math.min(1, ratio))
        const target = duration > 0 ? clamped * duration : 0
        const el = audioRef.current
        if (el && Number.isFinite(target)) {
            el.currentTime = target
        }
        setCurrentTime(target)
    }

    function ratioFromClientX(clientX: number): number {
        const rect = waveRef.current?.getBoundingClientRect()
        if (!rect || rect.width <= 0) {
            return 0
        }
        return (clientX - rect.left) / rect.width
    }

    function handleWavePointerDown(event: PointerEvent<HTMLDivElement>) {
        if (selecting) {
            return
        }
        event.stopPropagation()
        scrubbingRef.current = true
        event.currentTarget.setPointerCapture?.(event.pointerId)
        seekToRatio(ratioFromClientX(event.clientX))
    }

    function handleWavePointerMove(event: PointerEvent<HTMLDivElement>) {
        if (!scrubbingRef.current) {
            return
        }
        event.stopPropagation()
        seekToRatio(ratioFromClientX(event.clientX))
    }

    function handleWavePointerUp(event: PointerEvent<HTMLDivElement>) {
        if (!scrubbingRef.current) {
            return
        }
        event.stopPropagation()
        scrubbingRef.current = false
        event.currentTarget.releasePointerCapture?.(event.pointerId)
    }

    function handleWaveKeyDown(event: KeyboardEvent<HTMLDivElement>) {
        if (duration <= 0) {
            return
        }
        if (event.key === 'ArrowRight' || event.key === 'ArrowUp') {
            event.preventDefault()
            event.stopPropagation()
            seekToRatio((currentTime + 2) / duration)
        } else if (event.key === 'ArrowLeft' || event.key === 'ArrowDown') {
            event.preventDefault()
            event.stopPropagation()
            seekToRatio((currentTime - 2) / duration)
        }
    }

    const progress = duration > 0 ? Math.min(1, Math.max(0, currentTime / duration)) : 0
    const displayMs = playing || currentTime > 0 ? currentTime * 1000 : duration * 1000

    return (
        <div
            className={cn(styles.card, className)}
            aria-label={`Голосовое сообщение, ${formatDuration(duration * 1000)}`}
        >
            <audio
                ref={audioRef}
                src={voice.url}
                preload="metadata"
                onLoadedMetadata={(e) => {
                    const d = e.currentTarget.duration
                    if (Number.isFinite(d) && d > 0) {
                        setMediaDuration(d)
                    }
                }}
                onDurationChange={(e) => {
                    const d = e.currentTarget.duration
                    if (Number.isFinite(d) && d > 0) {
                        setMediaDuration(d)
                    }
                }}
                onPause={() => {
                    setPlaying(false)
                    releasePlayback(voice.id)
                }}
                onEnded={() => {
                    setPlaying(false)
                    setCurrentTime(0)
                    releasePlayback(voice.id)
                }}
            />

            <button
                type="button"
                className={styles.playBtn}
                aria-label={playing ? 'Пауза' : 'Воспроизвести голосовое'}
                onClick={(event) => {
                    if (selecting) {
                        return
                    }
                    event.stopPropagation()
                    togglePlay()
                }}
            >
                <Icon name={playing ? 'pause' : 'play'} size={20} color="currentColor" />
            </button>

            <div className={styles.trackWrap}>
                <div
                    ref={waveRef}
                    role="slider"
                    tabIndex={selecting ? -1 : 0}
                    className={styles.waveform}
                    aria-label="Перемотка голосового сообщения"
                    aria-valuemin={0}
                    aria-valuemax={Math.max(1, Math.round(duration))}
                    aria-valuenow={Math.round(currentTime)}
                    onClick={(event) => event.stopPropagation()}
                    onPointerDown={handleWavePointerDown}
                    onPointerMove={handleWavePointerMove}
                    onPointerUp={handleWavePointerUp}
                    onPointerCancel={handleWavePointerUp}
                    onKeyDown={handleWaveKeyDown}
                >
                    {bars.map((val, idx) => {
                        const barPos = (idx + 0.5) / bars.length
                        const played = progress > 0 && barPos <= progress
                        return (
                            <span
                                key={idx}
                                className={cn(styles.bar, played && styles.barPlayed)}
                                style={{ height: `${Math.max(18, val)}%` }}
                            />
                        )
                    })}
                </div>

                <div className={styles.infoRow}>
                    <span className={styles.duration}>{formatDuration(displayMs)}</span>
                    <button
                        type="button"
                        className={cn(styles.speedBtn, playbackRate !== 1 && styles.speedBtnActive)}
                        aria-label={`Скорость воспроизведения ${playbackRate}x`}
                        title="Скорость воспроизведения"
                        onClick={(event) => {
                            if (selecting) {
                                return
                            }
                            event.stopPropagation()
                            cyclePlaybackRate()
                        }}
                    >
                        {playbackRate}x
                    </button>
                </div>
            </div>
        </div>
    )
}
