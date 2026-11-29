import { useRef, useState } from 'react'
import { createPortal } from 'react-dom'

import { cn } from '@/shared/lib'

import { Icon } from '../Icon'
import styles from './Status.module.scss'

interface Props {
    icon: string
    text: string
    background: string
    foreground: string
    expiresAt?: string | null
    // плавное разворачивание из круга 36x36 в полную пилюлю с текстом
    animate?: boolean
    className?: string
}

interface TooltipPos {
    left: number
    top: number
    above: boolean
}

const TOOLTIP_MAX_W = 300
const VIEWPORT_PAD = 8

// плашка статуса пользователя или группы; если текст обрезан, при наведении показывает полный в тултипе
export function Status({
    icon,
    text,
    background,
    foreground,
    expiresAt,
    animate = false,
    className,
}: Props) {
    const rootRef = useRef<HTMLDivElement>(null)
    const textRef = useRef<HTMLSpanElement>(null)
    const [tooltip, setTooltip] = useState<TooltipPos | null>(null)

    if (expiresAt && new Date(expiresAt) <= new Date()) {
        return null
    }

    function showTooltip() {
        const root = rootRef.current
        const textEl = textRef.current
        if (!root || !textEl) {
            return
        }
        // тултип нужен, только если текст действительно не поместился в плашку
        if (textEl.scrollWidth <= textEl.clientWidth + 1) {
            return
        }
        const rect = root.getBoundingClientRect()
        const maxLeft = Math.max(VIEWPORT_PAD, window.innerWidth - TOOLTIP_MAX_W - VIEWPORT_PAD)
        const left = Math.max(VIEWPORT_PAD, Math.min(rect.left, maxLeft))
        const above = window.innerHeight - rect.bottom < 72 && rect.top > 72
        setTooltip({
            left,
            top: above ? rect.top - 8 : rect.bottom + 8,
            above,
        })
    }

    return (
        <>
            <div
                ref={rootRef}
                className={cn(styles.root, animate && styles.animated, className)}
                style={{ backgroundColor: background, color: foreground }}
                onMouseEnter={showTooltip}
                onMouseLeave={() => setTooltip(null)}
                onFocus={showTooltip}
                onBlur={() => setTooltip(null)}
            >
                <Icon name={`shape-${icon}`} size={24} color="inherit" />
                <span ref={textRef} className={styles.text}>
                    {text}
                </span>
            </div>
            {tooltip &&
                createPortal(
                    <div
                        role="tooltip"
                        className={cn(styles.tooltip, tooltip.above && styles.tooltipAbove)}
                        style={{ left: tooltip.left, top: tooltip.top }}
                    >
                        {text}
                    </div>,
                    document.body,
                )}
        </>
    )
}
