import { useEffect, useState } from 'react'

import {
    formatTransferProgress,
    getCachedMediaUrl,
    loadMediaWithProgress,
} from '@/entities/message'
import { cn } from '@/shared/lib'
import { Icon } from '@/shared/ui'

import styles from './ProgressivePhoto.module.scss'
import { SpoilerParticles } from './SpoilerParticles'

interface Props {
    src: string
    cacheKey?: string
    blurData?: string
    // запасной полный размер в байтах, если Content-Length не пришёл
    sizeBytes?: number
    alt: string
    // показывать плашку «M / N» и вращающийся лоадер прогресса (в ленте чата - да, в «Вложения» - только блюр)
    showProgress?: boolean
    // фото скрыто под спойлером до клика пользователя
    spoiler?: boolean
    // растянуть обёртку на родителя с aspect-ratio (absolute inset: 0)
    fill?: boolean
    imgClassName?: string
}

const RADIUS = 7.5
const CIRCUMFERENCE = 2 * Math.PI * RADIUS

// фото с прогрессивным размытым превью (LQIP), спойлер-вуалью и опциональным счётчиком «M / N» + круглым лоадером
export function ProgressivePhoto({
    src,
    cacheKey,
    blurData,
    sizeBytes,
    alt,
    showProgress = false,
    spoiler = false,
    fill = false,
    imgClassName,
}: Props) {
    const requestKey = `${src}|${cacheKey ?? ''}|${showProgress ? 1 : 0}`
    const cached = getCachedMediaUrl(src, cacheKey)

    const [fetched, setFetched] = useState<{ key: string; url: string } | null>(null)
    const [loadedKey, setLoadedKey] = useState<string | null>(null)
    const [progressState, setProgressState] = useState<{
        key: string
        loaded: number
        total: number
    } | null>(null)

    useEffect(() => {
        if (cached || !showProgress) {
            return
        }

        const controller = new AbortController()
        void loadMediaWithProgress(src, {
            cacheKey,
            fallbackTotal: sizeBytes,
            signal: controller.signal,
            onProgress: (loaded, total) => setProgressState({ key: requestKey, loaded, total }),
        })
            .then((objectUrl) => {
                if (!controller.signal.aborted) {
                    setFetched({ key: requestKey, url: objectUrl })
                }
            })
            .catch((err: unknown) => {
                if (controller.signal.aborted) {
                    return
                }
                if (err instanceof DOMException && err.name === 'AbortError') {
                    return
                }
                // при сбое fetch откатываемся на прямой src, чтобы браузер всё равно попробовал загрузить картинку
                setFetched({ key: requestKey, url: src })
            })

        return () => controller.abort()
    }, [cached, src, cacheKey, sizeBytes, showProgress, requestKey])

    const resolvedSrc = cached ?? (fetched?.key === requestKey ? fetched.url : showProgress ? null : src)
    const imgLoaded = Boolean(cached) || loadedKey === requestKey
    const progress =
        progressState?.key === requestKey
            ? progressState
            : { loaded: 0, total: sizeBytes ?? 0 }

    const loading = !imgLoaded
    const ratio =
        progress.total > 0 ? Math.min(1, Math.max(0, progress.loaded / progress.total)) : 0
    // минимальная дуга 18% всегда видна и крутится; по мере скачивания заполняется до 100%
    const dashOffset = CIRCUMFERENCE * (1 - (0.18 + ratio * 0.82))
    const label = formatTransferProgress(progress.loaded, progress.total)

    return (
        <span className={cn(styles.wrap, fill && styles.fill)}>
            {blurData && (
                <img
                    src={blurData}
                    alt=""
                    aria-hidden="true"
                    className={cn(styles.blur, imgLoaded && styles.blurHidden)}
                />
            )}
            {resolvedSrc && (
                <img
                    src={resolvedSrc}
                    alt={alt}
                    loading={showProgress ? undefined : 'lazy'}
                    className={cn(
                        styles.img,
                        imgLoaded && styles.imgLoaded,
                        spoiler && styles.imgSpoiler,
                        imgClassName,
                    )}
                    onLoad={() => setLoadedKey(requestKey)}
                    onError={() => setLoadedKey(requestKey)}
                />
            )}
            {spoiler && (
                <span className={styles.spoilerVeil} aria-hidden="true">
                    <SpoilerParticles />
                    <span className={styles.spoilerPill}>
                        <Icon name="eye-closed" size={18} color="#fff" />
                    </span>
                </span>
            )}
            {showProgress && loading && (
                <span className={styles.badge} aria-label="Загрузка фото">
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
        </span>
    )
}
