import type { ReactNode } from 'react'

import { cn, notify } from '@/shared/lib'

import { Icon } from '../Icon'
import styles from './InfoList.module.scss'

export interface InfoItem {
    icon: string
    label: string
    value: ReactNode
    // текст для копирования при клике по иконке (если не задан - берётся строковое value)
    copyValue?: string
    // действие справа строки, выровненное по вертикальному центру всего блока
    action?: ReactNode
}

interface Props {
    items: InfoItem[]
    className?: string
}

async function copyInfoValue(text: string) {
    try {
        await navigator.clipboard.writeText(text)
        notify({ id: 'info-copied', icon: 'check', title: 'Скопировано' })
    } catch {
        notify({ id: 'info-copy-failed', icon: 'warn', title: 'Не удалось скопировать' })
    }
}

// карточка сведений: иконка в плитке (клик копирует значение), подпись и значение (профиль, группа)
export function InfoList({ items, className }: Props) {
    return (
        <dl className={cn(styles.root, className)}>
            {items.map((item) => {
                const copyText =
                    item.copyValue ??
                    (typeof item.value === 'string' || typeof item.value === 'number'
                        ? String(item.value)
                        : null)
                return (
                    <div key={item.label} className={styles.row}>
                        {copyText ? (
                            <button
                                type="button"
                                className={cn(styles.icon, styles.iconButton)}
                                aria-label={`Скопировать: ${item.label}`}
                                onClick={() => void copyInfoValue(copyText)}
                            >
                                <Icon name={item.icon} size={22} color="inherit" />
                            </button>
                        ) : (
                            <span className={styles.icon}>
                                <Icon name={item.icon} size={22} color="inherit" />
                            </span>
                        )}
                        <div className={styles.texts}>
                            <dt className={styles.label}>{item.label}</dt>
                            <dd className={styles.value}>{item.value}</dd>
                        </div>
                        {item.action && <div className={styles.action}>{item.action}</div>}
                    </div>
                )
            })}
        </dl>
    )
}
