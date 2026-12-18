import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'

import { formatDate } from '@/shared/lib'
import { Icon, Loader, Segmented, TextLink } from '@/shared/ui'
import type { SegmentedOption } from '@/shared/ui'

import { Badge, errorText, get, number } from './common'
import styles from './AdminPage.module.scss'

type DayPoint = { date: string; count?: number }

type Overview = {
    account_stats?: {
        total_users?: number
        verified_users?: number
        banned_users?: number
        deleted_users?: number
        totp_users?: number
        admin_users?: number
        new_users_24h?: number
        new_users_7d?: number
        active_sessions?: number
        pending_outbox?: number
        failed_outbox?: number
        registrations_by_day?: DayPoint[]
    } | null
    conversation_stats?: {
        total_groups?: number
        public_groups?: number
        private_groups?: number
        total_directs?: number
        total_messages?: number
        messages_24h?: number
        messages_7d?: number
        pending_outbox?: number
        failed_outbox?: number
        messages_by_day?: DayPoint[]
    } | null
    online_users?: number
    ws_connections?: number
    services: { name: string; healthy: boolean }[]
    checked_at: string
}

const serviceLabels: Record<string, string> = {
    'auth-service': 'Сервис авторизации',
    'user-service': 'Сервис профилей',
    'conversation-service': 'Сервис диалогов',
    'PostgreSQL · Auth': 'База данных Auth',
    'PostgreSQL · User': 'База данных профилей',
    'PostgreSQL · Conversation': 'База данных диалогов',
    postgres: 'База данных PostgreSQL',
    redis: 'Кэш Redis',
    Kafka: 'Брокер Kafka',
    MinIO: 'Хранилище S3 / MinIO',
}

function formatDayShort(raw: string): string {
    if (!raw) return '—'
    const parsed = new Date(`${raw}T00:00:00`)
    if (Number.isNaN(parsed.getTime())) return raw.slice(5)
    return parsed.toLocaleDateString('ru', { day: '2-digit', month: 'short' })
}

function RegistrationAreaChart({ points }: { points: DayPoint[] }) {
    const [activeIdx, setActiveIdx] = useState<number | null>(null)
    if (!points.length) {
        return <p className={styles.emptyChart}>Нет данных по регистрациям за выбранный период</p>
    }

    const width = 460
    const height = 148
    const padX = 12
    const padTop = 18
    const padBottom = 18
    const plotW = width - padX * 2
    const plotH = height - padTop - padBottom
    const values = points.map((p) => p.count ?? 0)
    const max = Math.max(1, ...values)

    const coords = points.map((p, i) => {
        const x =
            points.length === 1 ? width / 2 : padX + (i / (points.length - 1)) * plotW
        const y = padTop + plotH - ((p.count ?? 0) / max) * plotH
        return { x, y, point: p, count: p.count ?? 0 }
    })

    const linePath = coords
        .map((c, i) => {
            const prev = coords[i - 1]
            if (i === 0 || !prev) return `M ${c.x} ${c.y}`
            const cx = (prev.x + c.x) / 2
            return `C ${cx} ${prev.y}, ${cx} ${c.y}, ${c.x} ${c.y}`
        })
        .join(' ')

    const baseY = padTop + plotH
    const first = coords[0]
    const last = coords[coords.length - 1]
    if (!first || !last) return null
    const areaPath = `${linePath} L ${last.x} ${baseY} L ${first.x} ${baseY} Z`
    const hovered = (activeIdx !== null ? coords[activeIdx] : undefined) ?? last
    const firstPoint = points[0]
    const midPoint = points[Math.floor(points.length / 2)]
    const lastPoint = points[points.length - 1]

    return (
        <div className={styles.chartBox}>
            <div className={styles.chartTooltip}>
                <span>{formatDayShort(hovered.point.date)}</span>
                <strong>{number.format(hovered.count)} рег.</strong>
            </div>
            <svg
                viewBox={`0 0 ${width} ${height}`}
                className={styles.areaSvg}
                role="img"
                aria-label="График регистраций по дням"
            >
                <defs>
                    <linearGradient id="adminRegGradient" x1="0" y1="0" x2="0" y2="1">
                        <stop offset="0%" stopColor="var(--color-accent)" stopOpacity="0.34" />
                        <stop offset="100%" stopColor="var(--color-accent)" stopOpacity="0.01" />
                    </linearGradient>
                </defs>
                <line
                    x1={padX}
                    y1={baseY}
                    x2={width - padX}
                    y2={baseY}
                    className={styles.chartGridLine}
                />
                <line
                    x1={padX}
                    y1={padTop + plotH / 2}
                    x2={width - padX}
                    y2={padTop + plotH / 2}
                    className={styles.chartGridLine}
                    strokeDasharray="3 4"
                />
                <path d={areaPath} fill="url(#adminRegGradient)" />
                <path d={linePath} fill="none" stroke="var(--color-accent)" strokeWidth="2.4" />
                <line
                    x1={hovered.x}
                    y1={padTop}
                    x2={hovered.x}
                    y2={baseY}
                    stroke="var(--color-accent)"
                    strokeOpacity="0.45"
                    strokeDasharray="3 3"
                />
                {coords.map((c, idx) => {
                    const active = (activeIdx ?? coords.length - 1) === idx
                    return (
                        <g key={c.point.date} onMouseEnter={() => setActiveIdx(idx)}>
                            <circle
                                cx={c.x}
                                cy={c.y}
                                r={active ? 5 : 2.5}
                                fill={active ? 'var(--color-accent)' : 'var(--color-bg-secondary)'}
                                stroke="var(--color-accent)"
                                strokeWidth={active ? 2.5 : 1.5}
                            />
                            <rect
                                x={c.x - Math.max(8, plotW / Math.max(points.length * 2, 2))}
                                y={0}
                                width={Math.max(16, plotW / Math.max(points.length, 1))}
                                height={height}
                                fill="transparent"
                            />
                        </g>
                    )
                })}
            </svg>
            <div className={styles.chartAxis}>
                <span>{firstPoint ? formatDayShort(firstPoint.date) : '—'}</span>
                {points.length > 2 && midPoint && <span>{formatDayShort(midPoint.date)}</span>}
                <span>{lastPoint ? formatDayShort(lastPoint.date) : '—'}</span>
            </div>
        </div>
    )
}

function MessagesBarChart({ points }: { points: DayPoint[] }) {
    const [activeIdx, setActiveIdx] = useState<number | null>(null)
    if (!points.length) {
        return <p className={styles.emptyChart}>Нет данных по сообщениям за выбранный период</p>
    }

    const values = points.map((p) => p.count ?? 0)
    const max = Math.max(1, ...values)
    const firstPoint = points[0]
    const midPoint = points[Math.floor(points.length / 2)]
    const lastPoint = points[points.length - 1]
    const idx = activeIdx ?? points.length - 1
    const activePoint = points[idx] ?? lastPoint
    if (!activePoint) return null

    return (
        <div className={styles.chartBox}>
            <div className={styles.chartTooltip}>
                <span>{formatDayShort(activePoint.date)}</span>
                <strong>{number.format(activePoint.count ?? 0)} сообщ.</strong>
            </div>
            <div className={styles.barPlot} role="img" aria-label="Столбчатая диаграмма сообщений">
                {points.map((point, i) => {
                    const count = point.count ?? 0
                    const pct = count === 0 ? 4 : Math.max(8, Math.round((count / max) * 100))
                    const active = i === idx
                    return (
                        <button
                            key={point.date}
                            type="button"
                            className={`${styles.barCol} ${active ? styles.barColActive : ''}`}
                            aria-label={`${formatDayShort(point.date)}: ${number.format(count)} сообщений`}
                            onMouseEnter={() => setActiveIdx(i)}
                            onFocus={() => setActiveIdx(i)}
                        >
                            <span className={styles.barTrack}>
                                <span
                                    className={`${styles.barFill} ${count === 0 ? styles.barZero : ''}`}
                                    style={{ height: `${pct}%` }}
                                />
                            </span>
                        </button>
                    )
                })}
            </div>
            <div className={styles.chartAxis}>
                <span>{firstPoint ? formatDayShort(firstPoint.date) : '—'}</span>
                {points.length > 2 && midPoint && <span>{formatDayShort(midPoint.date)}</span>}
                <span>{lastPoint ? formatDayShort(lastPoint.date) : '—'}</span>
            </div>
        </div>
    )
}

const periodOptions: SegmentedOption<'7' | '30'>[] = [
    { value: '7', label: '7 дней' },
    { value: '30', label: '30 дней' },
]

export function OverviewPage() {
    const [days, setDays] = useState<'7' | '30'>('7')
    const { data, isPending, isError, error } = useQuery({
        queryKey: ['admin', 'overview', days],
        queryFn: () => get<Overview>(`/overview?days=${days}`),
        refetchInterval: 30_000,
    })

    if (isPending) return <Loader />
    if (isError) return <p className={styles.error}>{errorText(error)}</p>

    const acc = data.account_stats
    const conv = data.conversation_stats
    const regs = acc?.registrations_by_day ?? []
    const msgs = conv?.messages_by_day ?? []

    const totalUsers = acc?.total_users ?? 0
    const pendingOutbox = (acc?.pending_outbox ?? 0) + (conv?.pending_outbox ?? 0)
    const failedOutbox = (acc?.failed_outbox ?? 0) + (conv?.failed_outbox ?? 0)

    const accountBreakdown = [
        {
            label: 'Подтвердили email',
            value: acc?.verified_users ?? 0,
            color: 'var(--color-online)',
            to: '/admin/users?filter=active',
        },
        {
            label: 'Защита 2FA TOTP',
            value: acc?.totp_users ?? 0,
            color: 'var(--color-accent)',
            to: '/admin/users?filter=totp',
        },
        {
            label: 'Заблокированы',
            value: acc?.banned_users ?? 0,
            color: 'var(--color-danger)',
            to: '/admin/users?filter=banned',
        },
        {
            label: 'Удалённые аккаунты',
            value: acc?.deleted_users ?? 0,
            color: '#9e9c95',
            to: '/admin/users?filter=deleted',
        },
        {
            label: 'Администраторы',
            value: acc?.admin_users ?? 0,
            color: '#6ec492',
            to: '/admin/users?filter=admins',
        },
    ]

    return (
        <div className={styles.stack}>
            <div className={styles.toolbar}>
                <Segmented
                    options={periodOptions}
                    value={days}
                    onChange={setDays}
                    aria-label="Период статистики"
                    className={styles.segmented}
                />
                <span className={styles.subtleMeta}>
                    <Icon name="session" size={16} color="currentColor" />
                    Обновлено: {data.checked_at ? formatDate(data.checked_at) : '—'}
                </span>
            </div>

            <div className={styles.heroChartsGrid}>
                <section className={styles.card}>
                    <div className={styles.heroCardHead}>
                        <div className={styles.cardTitleRow}>
                            <Icon name="users" size={18} color="currentColor" />
                            <h2>Регистрации пользователей</h2>
                        </div>
                        <Badge variant="accent">+{number.format(acc?.new_users_24h ?? 0)} за 24ч</Badge>
                    </div>
                    <div className={styles.heroMetricRow}>
                        <div>
                            <strong className={styles.heroMetricValue}>
                                {number.format(totalUsers)}
                            </strong>
                            <p className={styles.heroMetricSub}>
                                +{number.format(acc?.new_users_7d ?? 0)} за неделю, активных
                                сессий: {number.format(acc?.active_sessions ?? 0)}
                            </p>
                        </div>
                    </div>
                    <RegistrationAreaChart points={regs} />
                </section>

                <section className={styles.card}>
                    <div className={styles.heroCardHead}>
                        <div className={styles.cardTitleRow}>
                            <Icon name="message" size={18} color="currentColor" />
                            <h2>Активность сообщений</h2>
                        </div>
                        <Badge variant="online">+{number.format(conv?.messages_24h ?? 0)} за 24ч</Badge>
                    </div>
                    <div className={styles.heroMetricRow}>
                        <div>
                            <strong className={styles.heroMetricValue}>
                                {number.format(conv?.total_messages ?? 0)}
                            </strong>
                            <p className={styles.heroMetricSub}>
                                +{number.format(conv?.messages_7d ?? 0)} за неделю в{' '}
                                {number.format((conv?.total_groups ?? 0) + (conv?.total_directs ?? 0))}{' '}
                                чатах
                            </p>
                        </div>
                    </div>
                    <MessagesBarChart points={msgs} />
                </section>
            </div>

            <div className={styles.metricStrip}>
                <Link to="/admin/users?filter=online" className={styles.metricCell}>
                    <div className={styles.kpiTop}>
                        <span>Онлайн сейчас</span>
                        <Badge variant={(data.online_users ?? 0) > 0 ? 'online' : 'neutral'} dot>
                            Live
                        </Badge>
                    </div>
                    <strong>{number.format(data.online_users ?? 0)}</strong>
                    <small>{number.format(data.ws_connections ?? 0)} активных подключений</small>
                </Link>

                <Link to="/admin/groups" className={styles.metricCell}>
                    <div className={styles.kpiTop}>
                        <span>Группы и чаты</span>
                        <Icon name="message" size={18} color="currentColor" />
                    </div>
                    <strong>{number.format(conv?.total_groups ?? 0)}</strong>
                    <small>
                        {number.format(conv?.public_groups ?? 0)} открытых,{' '}
                        {number.format(conv?.private_groups ?? 0)} закрытых,{' '}
                        {number.format(conv?.total_directs ?? 0)} личных
                    </small>
                </Link>

                <Link to="/admin/users?filter=totp" className={styles.metricCell}>
                    <div className={styles.kpiTop}>
                        <span>Двухфакторная защита</span>
                        <Icon name="protect" size={18} color="currentColor" />
                    </div>
                    <strong>{number.format(acc?.totp_users ?? 0)}</strong>
                    <small>
                        {number.format(acc?.banned_users ?? 0)} в бане,{' '}
                        {number.format(acc?.deleted_users ?? 0)} удалено
                    </small>
                </Link>

                <div className={styles.metricCell}>
                    <div className={styles.kpiTop}>
                        <span>Очередь событий</span>
                        <Badge variant={failedOutbox > 0 ? 'danger' : 'success'}>
                            {failedOutbox > 0 ? `Сбои: ${number.format(failedOutbox)}` : 'Без задержек'}
                        </Badge>
                    </div>
                    <strong>{number.format(pendingOutbox)}</strong>
                    <small>
                        Ожидают отправки: авторизация {number.format(acc?.pending_outbox ?? 0)},
                        чаты {number.format(conv?.pending_outbox ?? 0)}
                    </small>
                </div>
            </div>

            <div className={styles.twoCol}>
                <section className={styles.card}>
                    <div className={styles.heroCardHead}>
                        <div className={styles.cardTitleRow}>
                            <Icon name="settings" size={18} color="currentColor" />
                            <h2>Состояние сервисов</h2>
                        </div>
                        <Badge
                            variant={data.services.every((s) => s.healthy) ? 'success' : 'warning'}
                            dot
                        >
                            {data.services.filter((s) => s.healthy).length} / {data.services.length}{' '}
                            активны
                        </Badge>
                    </div>
                    <ul className={styles.serviceList}>
                        {data.services.map((service) => (
                            <li key={service.name} className={styles.serviceRow}>
                                <div className={styles.serviceMeta}>
                                    <strong>{serviceLabels[service.name] ?? service.name}</strong>
                                    <span>{service.name}</span>
                                </div>
                                <Badge variant={service.healthy ? 'success' : 'danger'} dot>
                                    {service.healthy ? 'Работает' : 'Недоступен'}
                                </Badge>
                            </li>
                        ))}
                    </ul>
                </section>

                <section className={styles.card}>
                    <div className={styles.heroCardHead}>
                        <div className={styles.cardTitleRow}>
                            <Icon name="menu-lines" size={18} color="currentColor" />
                            <h2>Структура аккаунтов</h2>
                        </div>
                        <TextLink as={Link} to="/admin/users">
                            Все пользователи
                        </TextLink>
                    </div>
                    <div className={styles.breakdownList}>
                        {accountBreakdown.map((item) => {
                            const pct =
                                totalUsers > 0
                                    ? Math.min(100, Math.round((item.value / totalUsers) * 100))
                                    : 0
                            return (
                                <Link key={item.label} to={item.to} className={styles.breakdownItem}>
                                    <div className={styles.breakdownRowHead}>
                                        <span>{item.label}</span>
                                        <strong>
                                            {number.format(item.value)} <em>({pct}%)</em>
                                        </strong>
                                    </div>
                                    <div className={styles.progressTrack}>
                                        <span
                                            className={styles.progressFill}
                                            style={{
                                                width: `${item.value > 0 ? Math.max(3, pct) : 0}%`,
                                                background: item.color,
                                            }}
                                        />
                                    </div>
                                </Link>
                            )
                        })}
                    </div>
                </section>
            </div>
        </div>
    )
}
