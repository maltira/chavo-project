import { useState } from 'react'

import { formatTransferProgress } from '@/entities/message'
import type { MessageAttachment } from '@/entities/message'
import { cn } from '@/shared/lib'
import { Icon } from '@/shared/ui'

import { SpoilerParticles } from './SpoilerParticles'
import styles from './VideoAttachment.module.scss'

interface Props {
    video: MessageAttachment
    hiddenBySpoiler: boolean
    selecting: boolean
    onRevealSpoiler: () => void
}

const RADIUS = 7.5
const CIRCUMFERENCE = 2 * Math.PI * RADIUS

// встроенное видео в чате с HTTP Byte-Range стримингом: можно смотреть загруженную часть,
// пока остальное докачивается; сверху слева - прогресс буферизации «M / N» + круглый лоадер
export function VideoAttachment({ video, hiddenBySpoiler, selecting, onRevealSpoiler }: Props) {
    const [bufferedRatio, setBufferedRatio] = useState(0)
    const [buffering, setBuffering] = useState(false)

    function updateBuffered(el: HTMLVideoElement) {
        const dur = el.duration
        if (!Number.isFinite(dur) || dur <= 0 || el.buffered.length === 0) {
            return
        }
        let maxEnd = 0
        for (let i = 0; i < el.buffered.length; i += 1) {
            maxEnd = Math.max(maxEnd, el.buffered.end(i))
        }
        const ratio = Math.min(1, Math.max(0, maxEnd / dur))
        setBufferedRatio(ratio)
        if (ratio >= 0.995) {
            setBuffering(false)
        }
    }

    const showBadge = !hiddenBySpoiler && (buffering || (bufferedRatio > 0 && bufferedRatio < 0.995))
    const loadedBytes = Math.round(video.size_bytes * bufferedRatio)
    const label = formatTransferProgress(loadedBytes, video.size_bytes)
    const dashOffset = CIRCUMFERENCE * (1 - (0.18 + bufferedRatio * 0.82))

    return (
        <div className={styles.card}>
            <video
                src={video.url}
                controls={!hiddenBySpoiler}
                playsInline
                preload={hiddenBySpoiler ? 'none' : 'metadata'}
                className={cn(styles.player, hiddenBySpoiler && styles.playerSpoiler)}
                onClick={(event) => event.stopPropagation()}
                onLoadStart={() => {
                    if (!hiddenBySpoiler) {
                        setBuffering(true)
                    }
                }}
                onProgress={(e) => updateBuffered(e.currentTarget)}
                onLoadedData={(e) => {
                    updateBuffered(e.currentTarget)
                    setBuffering(false)
                }}
                onWaiting={() => setBuffering(true)}
                onPlaying={() => setBuffering(false)}
                onCanPlayThrough={() => {
                    setBufferedRatio(1)
                    setBuffering(false)
                }}
            />

            {showBadge && (
                <span className={styles.badge} aria-label="Буферизация видео">
                    {label && <span className={styles.counter}>{label}</span>}
                    <svg
                        className={styles.ring}
                        viewBox="0 0 20 20"
                        width="16"
                        height="16"
                        aria-hidden="true"
                    >
                        <circle
                            className={styles.ringTrack}
                            cx="10"
                            cy="10"
                            r={RADIUS}
                            fill="none"
                            strokeWidth="2.2"
                        />
                        <circle
                            className={styles.ringArc}
                            cx="10"
                            cy="10"
                            r={RADIUS}
                            fill="none"
                            strokeWidth="2.2"
                            strokeLinecap="round"
                            strokeDasharray={CIRCUMFERENCE}
                            strokeDashoffset={dashOffset}
                        />
                    </svg>
                </span>
            )}

            {hiddenBySpoiler && (
                <button
                    type="button"
                    className={styles.spoilerOverlay}
                    aria-label={`Показать видео под спойлером: ${video.file_name}`}
                    onClick={(event) => {
                        if (selecting) {
                            return
                        }
                        event.stopPropagation()
                        onRevealSpoiler()
                    }}
                >
                    <SpoilerParticles />
                    <span className={styles.spoilerPill}>
                        <Icon name="eye-closed" size={20} color="#fff" />
                        <span>Видео под спойлером</span>
                    </span>
                </button>
            )}
        </div>
    )
}
