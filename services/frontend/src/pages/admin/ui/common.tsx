import { useState, type ReactNode } from 'react'

import { request } from '@/shared/api'
import { notify } from '@/shared/lib'
import { Button, Icon, IconButton, Input } from '@/shared/ui'

import styles from './AdminPage.module.scss'

export type Role = 'user' | 'admin' | 'superadmin'
export type Timestamp = { seconds?: number }
export type Page<T> = { items: T[]; total: number }

export const pageSize = 25
export const number = new Intl.NumberFormat('ru')
export const date = new Intl.DateTimeFormat('ru', { dateStyle: 'short', timeStyle: 'short' })

export const timeLabel = (value?: Timestamp) =>
    typeof value?.seconds === 'number' && value.seconds > 0 ? date.format(value.seconds * 1000) : '—'

export const isoFromTimestamp = (value?: Timestamp | string | null): string | null => {
    if (!value) return null
    if (typeof value === 'string') return value
    if (typeof value.seconds === 'number' && value.seconds > 0) {
        return new Date(value.seconds * 1000).toISOString()
    }
    return null
}

export const formatBytes = (bytes?: number) => {
    const value = bytes ?? 0
    if (value < 1024) return `${number.format(value)} Б`
    if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} КБ`
    if (value < 1024 * 1024 * 1024) return `${(value / (1024 * 1024)).toFixed(1)} МБ`
    return `${(value / (1024 * 1024 * 1024)).toFixed(2)} ГБ`
}

export const shortId = (id?: string) => {
    if (!id) return '—'
    if (id.length <= 13) return id
    return `${id.slice(0, 8)}…${id.slice(-4)}`
}

export const roleLabel = (role?: Role | string) => {
    if (role === 'superadmin') return 'Суперадмин'
    if (role === 'admin') return 'Администратор'
    return 'Пользователь'
}

export const errorText = (error: unknown) =>
    error instanceof Error ? error.message : 'Не удалось загрузить данные'

export const get = <T,>(path: string) => request<T>(`/admin${path}`)

export function useSearchDraft(urlQuery: string) {
    const [state, setState] = useState({ url: urlQuery, value: urlQuery })
    const draft = state.url === urlQuery ? state.value : urlQuery
    const setDraft = (value: string) => setState({ url: urlQuery, value })
    return [draft, setDraft] as const
}

export async function copyText(text: string) {
    try {
        await navigator.clipboard.writeText(text)
        notify({ id: 'admin-copied', icon: 'check', title: 'Скопировано' })
    } catch {
        notify({ id: 'admin-copy-failed', icon: 'warn', title: 'Не удалось скопировать' })
    }
}

export type BadgeVariant = 'neutral' | 'accent' | 'online' | 'success' | 'warning' | 'danger'

export function Badge({
    variant = 'neutral',
    dot = false,
    children,
}: {
    variant?: BadgeVariant
    dot?: boolean
    children: ReactNode
}) {
    return (
        <span className={`${styles.pill} ${styles[`pill_${variant}`]}`}>
            {dot && <span className={styles.pillDot} aria-hidden="true" />}
            {children}
        </span>
    )
}

export function CopyIdButton({ id, full = false }: { id: string; full?: boolean }) {
    return (
        <button
            type="button"
            className={styles.copyId}
            title={`Скопировать ID: ${id}`}
            onClick={(e) => {
                e.stopPropagation()
                void copyText(id)
            }}
        >
            <span>{full ? id : shortId(id)}</span>
            <Icon name="copy" size={14} color="currentColor" />
        </button>
    )
}

export function AdminSearchForm({
    value,
    placeholder,
    ariaLabel,
    onChange,
    onSubmit,
    onClear,
}: {
    value: string
    placeholder: string
    ariaLabel: string
    onChange: (next: string) => void
    onSubmit: () => void
    onClear: () => void
}) {
    return (
        <form
            className={styles.searchForm}
            onSubmit={(e) => {
                e.preventDefault()
                onSubmit()
            }}
        >
            <Input
                type="search"
                leftIcon="search"
                rightIcon={value ? 'close' : undefined}
                rightIconLabel="Сбросить поиск"
                onRightIconClick={onClear}
                value={value}
                onChange={(e) => onChange(e.target.value)}
                placeholder={placeholder}
                aria-label={ariaLabel}
                className={styles.searchInput}
            />
            <Button type="submit" className={styles.compactBtn}>
                Найти
            </Button>
        </form>
    )
}

export function Pager({
    offset,
    total,
    change,
}: {
    offset: number
    total: number
    change: (next: number) => void
}) {
    if (total <= pageSize) return null
    const from = offset + 1
    const to = Math.min(total, offset + pageSize)
    const currentPage = Math.floor(offset / pageSize) + 1
    const totalPages = Math.max(1, Math.ceil(total / pageSize))

    return (
        <footer className={styles.pager}>
            <span className={styles.pagerMeta}>
                Показано {number.format(from)}–{number.format(to)} из {number.format(total)}
            </span>
            <div className={styles.pagerControls}>
                <IconButton
                    size={34}
                    icon="arrow-left"
                    disabled={offset === 0}
                    aria-label="Предыдущая страница"
                    onClick={() => change(Math.max(0, offset - pageSize))}
                />
                <span className={styles.pagerPage}>
                    {currentPage} / {totalPages}
                </span>
                <IconButton
                    size={34}
                    icon="arrow-right"
                    disabled={offset + pageSize >= total}
                    aria-label="Следующая страница"
                    onClick={() => change(offset + pageSize)}
                />
            </div>
        </footer>
    )
}
