import { useEffect, useRef } from 'react'

import { formatDuration } from '@/entities/message'
import { cn } from '@/shared/lib'
import { Icon } from '@/shared/ui'

import { MAX_VIDEO_NOTE_DURATION_MS } from '../model/useMediaRecorder'
import styles from './VideoNoteRecorder.module.scss'

interface Props {
    previewStream: MediaStream | null
    elapsedMs: number
    paused: boolean
    sending: boolean
    onTogglePause: () => void
    onCancel: () => void
    onSend: () => void
}

const PREVIEW_SIZE = 240
const RING_STROKE = 4
const RING_RADIUS = (PREVIEW_SIZE - RING_STROKE) / 2
const RING_CIRCUMFERENCE = 2 * Math.PI * RING_RADIUS

// плавающее круглое превью записи видеокружка 1:1 с кольцом прогресса (максимум 60 секунд)
export function VideoNoteRecorder({
    previewStream,
    elapsedMs,
    paused,
    sending,
    onTogglePause,
    onCancel,
    onSend,
}: Props) {
    const videoRef = useRef<HTMLVideoElement>(null)

    useEffect(() => {
        const el = videoRef.current
        if (!el) {
            return
        }
        el.srcObject = previewStream
        if (previewStream) {
            void el.play().catch(() => {})
        }
        return () => {
            el.srcObject = null
        }
    }, [previewStream])

    const progress = Math.min(1, Math.max(0, elapsedMs / MAX_VIDEO_NOTE_DURATION_MS))
    const dashOffset = RING_CIRCUMFERENCE * (1 - progress)

    return (
        <div className={styles.overlay} role="dialog" aria-label="Запись видеокружка">
            <div className={styles.card}>
                <div className={styles.circle}>
                    <video
                        ref={videoRef}
                        muted
                        playsInline
                        autoPlay
                        className={styles.video}
                    />
                    <svg
                        className={styles.ring}
                        viewBox={`0 0 ${PREVIEW_SIZE} ${PREVIEW_SIZE}`}
                        aria-hidden="true"
                    >
                        <circle
                            className={styles.ringTrack}
                            cx={PREVIEW_SIZE / 2}
                            cy={PREVIEW_SIZE / 2}
                            r={RING_RADIUS}
                            fill="none"
                            strokeWidth={RING_STROKE}
                        />
                        <circle
                            className={styles.ringProgress}
                            cx={PREVIEW_SIZE / 2}
                            cy={PREVIEW_SIZE / 2}
                            r={RING_RADIUS}
                            fill="none"
                            strokeWidth={RING_STROKE}
                            strokeLinecap="round"
                            strokeDasharray={RING_CIRCUMFERENCE}
                            strokeDashoffset={dashOffset}
                        />
                    </svg>
                    <span className={styles.timerPill}>
                        <span
                            className={cn(styles.dot, paused && styles.dotPaused)}
                            aria-hidden="true"
                        />
                        {formatDuration(elapsedMs)} / 1:00
                    </span>
                </div>

                <div className={styles.actions}>
                    <button
                        type="button"
                        className={cn(styles.actionBtn, styles.cancelBtn)}
                        aria-label="Отменить запись видеокружка"
                        title="Отменить"
                        disabled={sending}
                        onClick={onCancel}
                    >
                        <Icon name="trash" size={20} color="currentColor" />
                    </button>
                    <button
                        type="button"
                        className={styles.actionBtn}
                        aria-label={paused ? 'Продолжить запись' : 'Приостановить запись'}
                        title={paused ? 'Продолжить' : 'Пауза'}
                        disabled={sending}
                        onClick={onTogglePause}
                    >
                        <Icon name={paused ? 'play' : 'pause'} size={20} color="currentColor" />
                    </button>
                    <button
                        type="button"
                        className={cn(styles.actionBtn, styles.sendBtn)}
                        aria-label="Отправить видеокружок"
                        title="Отправить"
                        disabled={sending}
                        onClick={onSend}
                    >
                        <Icon name="send" size={20} color="#fff" />
                    </button>
                </div>
            </div>
        </div>
    )
}
