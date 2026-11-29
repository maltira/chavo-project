import { useEffect, useRef } from 'react'

import { formatDuration } from '@/entities/message'
import { cn } from '@/shared/lib'
import { Icon, IconButton } from '@/shared/ui'

import styles from './VoiceRecorderBar.module.scss'

interface Props {
    elapsedMs: number
    paused: boolean
    liveLevel: number
    sending: boolean
    onTogglePause: () => void
    onCancel: () => void
    onSend: () => void
}

const HISTORY_LEN = 240
const BAR_WIDTH = 3
const BAR_STEP = 6
const SAMPLE_INTERVAL_SEC = 0.065

// панель записи голосового сообщения: минималистичный × отмены, таймер и бегущая 3px лента на canvas
export function VoiceRecorderBar({
    elapsedMs,
    paused,
    liveLevel,
    sending,
    onTogglePause,
    onCancel,
    onSend,
}: Props) {
    const canvasRef = useRef<HTMLCanvasElement>(null)
    const levelRef = useRef(liveLevel)
    const pausedRef = useRef(paused)

    useEffect(() => {
        levelRef.current = liveLevel
    }, [liveLevel])

    useEffect(() => {
        pausedRef.current = paused
    }, [paused])

    useEffect(() => {
        const canvas = canvasRef.current
        if (!canvas) {
            return
        }
        const ctx = canvas.getContext('2d')
        if (!ctx) {
            return
        }

        const reducedMotion =
            typeof window.matchMedia === 'function' &&
            window.matchMedia('(prefers-reduced-motion: reduce)').matches

        const history = new Array<number>(HISTORY_LEN).fill(0.05)
        let smooth = 0.05
        let accum = 0
        let scrollOffset = 0
        let lastTime = performance.now()
        let rafId = 0

        const draw = () => {
            const rect = canvas.getBoundingClientRect()
            const w = Math.max(1, Math.round(rect.width))
            const h = Math.max(1, Math.round(rect.height))
            const dpr = Math.min(window.devicePixelRatio || 1, 2)
            const targetW = Math.round(w * dpr)
            const targetH = Math.round(h * dpr)
            if (canvas.width !== targetW || canvas.height !== targetH) {
                canvas.width = targetW
                canvas.height = targetH
            }
            ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
            ctx.clearRect(0, 0, w, h)

            const barColor = getComputedStyle(canvas).color || '#8a8f98'
            const count = Math.ceil(w / BAR_STEP) + 2
            const startIdx = Math.max(0, history.length - count)
            const midY = h / 2

            ctx.fillStyle = barColor
            for (let i = 0; i < count; i += 1) {
                const val = history[startIdx + i] ?? 0.05
                const x = w - (count - 1 - i) * BAR_STEP - scrollOffset * BAR_STEP
                if (x < -BAR_WIDTH || x > w) {
                    continue
                }
                const bh = Math.max(3, Math.min(h - 4, val * (h - 4)))
                const fresh = Math.max(0.32, Math.min(1, x / w + 0.15))
                ctx.globalAlpha = 0.35 + fresh * 0.58
                if (typeof ctx.roundRect === 'function') {
                    ctx.beginPath()
                    ctx.roundRect(x, midY - bh / 2, BAR_WIDTH, bh, 999)
                    ctx.fill()
                } else {
                    ctx.fillRect(x, midY - bh / 2, BAR_WIDTH, bh)
                }
            }
            ctx.globalAlpha = 1
        }

        draw()

        if (reducedMotion) {
            const timer = window.setInterval(() => {
                if (!pausedRef.current) {
                    history.push(Math.max(0.05, levelRef.current))
                    if (history.length > HISTORY_LEN) {
                        history.shift()
                    }
                    draw()
                }
            }, 120)
            return () => window.clearInterval(timer)
        }

        const tick = (now: number) => {
            const dt = Math.min(0.05, Math.max(0, (now - lastTime) / 1000))
            lastTime = now

            if (!pausedRef.current) {
                const raw = Math.max(0.04, levelRef.current)
                smooth += (raw - smooth) * (raw > smooth ? 0.32 : 0.16)
                accum += dt
                while (accum >= SAMPLE_INTERVAL_SEC) {
                    accum -= SAMPLE_INTERVAL_SEC
                    history.push(smooth)
                    if (history.length > HISTORY_LEN) {
                        history.shift()
                    }
                }
                scrollOffset = accum / SAMPLE_INTERVAL_SEC
            }

            draw()
            rafId = requestAnimationFrame(tick)
        }
        rafId = requestAnimationFrame(tick)

        return () => cancelAnimationFrame(rafId)
    }, [])

    return (
        <div className={styles.bar} role="region" aria-label="Запись голосового сообщения">
            <button
                type="button"
                className={styles.cancelBtn}
                aria-label="Отменить запись"
                title="Отменить запись"
                disabled={sending}
                onClick={onCancel}
            >
                <Icon name="stop" size={18} color="currentColor" />
            </button>

            <div className={styles.status}>
                <span className={cn(styles.dot, paused && styles.dotPaused)} aria-hidden="true" />
                <span className={styles.timer}>{formatDuration(elapsedMs)}</span>
                <canvas ref={canvasRef} className={styles.waveCanvas} aria-hidden="true" />
            </div>

            <IconButton
                icon={paused ? 'mic' : 'pause'}
                aria-label={paused ? 'Продолжить запись' : 'Приостановить запись'}
                title={paused ? 'Продолжить' : 'Пауза'}
                disabled={sending}
                onClick={onTogglePause}
            />

            <button
                type="button"
                className={styles.sendBtn}
                aria-label="Отправить голосовое"
                title="Отправить голосовое"
                disabled={sending}
                onClick={onSend}
            >
                <Icon name="send" size={20} color="#fff" />
            </button>
        </div>
    )
}
