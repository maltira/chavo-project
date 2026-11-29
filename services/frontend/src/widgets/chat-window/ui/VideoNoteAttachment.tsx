import { useCallback, useEffect, useRef, useState } from 'react'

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
import styles from './VideoNoteAttachment.module.scss'

interface Props {
    note: MessageAttachment
    selecting: boolean
}

const CIRCLE_SIZE = 220
const RING_STROKE = 3.5
const RING_RADIUS = (CIRCLE_SIZE - RING_STROKE) / 2
const RING_CIRCUMFERENCE = 2 * Math.PI * RING_RADIUS

// круглый видеоплеер для видеокружков (как в Telegram): круговой прогресс, скорость и автопауза других медиа
export function VideoNoteAttachment({ note, selecting }: Props) {
    const videoRef = useRef<HTMLVideoElement>(null)
    const playbackRate = usePlaybackRate()

    const [playing, setPlaying] = useState(false)
    const [muted, setMuted] = useState(false)
    const [currentTime, setCurrentTime] = useState(0)
    const [mediaDuration, setMediaDuration] = useState<number | null>(null)

    const fallbackDuration = (note.duration_ms ?? 0) / 1000
    const duration =
        mediaDuration !== null && Number.isFinite(mediaDuration) && mediaDuration > 0
            ? mediaDuration
            : fallbackDuration

    const pauseSelf = useCallback(() => {
        const el = videoRef.current
        if (el && !el.paused) {
            el.pause()
        }
        setPlaying(false)
    }, [])

    useEffect(() => {
        const el = videoRef.current
        if (el) {
            el.playbackRate = playbackRate
        }
    }, [playbackRate])

    useEffect(
        () => () => {
            releasePlayback(note.id)
        },
        [note.id],
    )

    useEffect(() => {
        if (!playing) {
            return
        }
        let rafId = 0
        const tick = () => {
            const el = videoRef.current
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
        const el = videoRef.current
        if (!el) {
            return
        }
        if (playing) {
            el.pause()
            setPlaying(false)
            releasePlayback(note.id)
            return
        }
        el.playbackRate = playbackRate
        el.muted = muted
        claimPlayback(note.id, pauseSelf)
        void el
            .play()
            .then(() => {
                setPlaying(true)
            })
            .catch(() => {
                setPlaying(false)
                releasePlayback(note.id)
            })
    }

    function toggleMute() {
        const el = videoRef.current
        const next = !muted
        setMuted(next)
        if (el) {
            el.muted = next
        }
    }

    const progress = duration > 0 ? Math.min(1, Math.max(0, currentTime / duration)) : 0
    const dashOffset = RING_CIRCUMFERENCE * (1 - progress)
    const remainingMs = playing
        ? Math.max(0, (duration - currentTime) * 1000)
        : duration * 1000

    return (
        <div
            className={styles.wrap}
            aria-label={`Видеосообщение, ${formatDuration(duration * 1000)}`}
        >
            <div className={styles.circle}>
                <video
                    ref={videoRef}
                    src={note.url}
                    playsInline
                    muted={muted}
                    preload="metadata"
                    className={styles.video}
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
                        releasePlayback(note.id)
                    }}
                    onEnded={() => {
                        setPlaying(false)
                        setCurrentTime(0)
                        if (videoRef.current) {
                            videoRef.current.currentTime = 0
                        }
                        releasePlayback(note.id)
                    }}
                />

                <button
                    type="button"
                    className={cn(styles.hitArea, playing && styles.hitAreaPlaying)}
                    aria-label={playing ? 'Поставить видеосообщение на паузу' : 'Воспроизвести видеосообщение'}
                    onClick={(event) => {
                        if (selecting) {
                            return
                        }
                        event.stopPropagation()
                        togglePlay()
                    }}
                >
                    <span className={cn(styles.playBadge, playing && styles.playBadgeHidden)}>
                        <Icon name="play" size={26} color="#fff" />
                    </span>
                </button>

                <svg
                    className={styles.ring}
                    viewBox={`0 0 ${CIRCLE_SIZE} ${CIRCLE_SIZE}`}
                    aria-hidden="true"
                >
                    <circle
                        className={styles.ringTrack}
                        cx={CIRCLE_SIZE / 2}
                        cy={CIRCLE_SIZE / 2}
                        r={RING_RADIUS}
                        fill="none"
                        strokeWidth={RING_STROKE}
                    />
                    {progress > 0 && (
                        <circle
                            className={styles.ringProgress}
                            cx={CIRCLE_SIZE / 2}
                            cy={CIRCLE_SIZE / 2}
                            r={RING_RADIUS}
                            fill="none"
                            strokeWidth={RING_STROKE}
                            strokeLinecap="round"
                            strokeDasharray={RING_CIRCUMFERENCE}
                            strokeDashoffset={dashOffset}
                        />
                    )}
                </svg>

                <div className={styles.overlayControls}>
                    <span className={styles.durationPill}>{formatDuration(remainingMs)}</span>
                    {playing && (
                        <>
                            <button
                                type="button"
                                className={styles.ctrlBtn}
                                aria-label={muted ? 'Включить звук' : 'Выключить звук'}
                                onClick={(event) => {
                                    if (selecting) {
                                        return
                                    }
                                    event.stopPropagation()
                                    toggleMute()
                                }}
                            >
                                <Icon
                                    name={muted ? 'volume-off' : 'volume-on'}
                                    size={14}
                                    color="#fff"
                                />
                            </button>
                            <button
                                type="button"
                                className={styles.ctrlBtn}
                                aria-label={`Скорость воспроизведения ${playbackRate}x`}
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
                        </>
                    )}
                </div>
            </div>
        </div>
    )
}
