import { useQuery } from '@tanstack/react-query'
import { Link, useSearchParams } from 'react-router'

import type { Profile } from '@/entities/user'
import { Avatar, Button, Loader, Segmented, Tag, TextLink } from '@/shared/ui'
import type { SegmentedOption } from '@/shared/ui'

import {
    AdminSearchForm,
    Badge,
    CopyIdButton,
    Pager,
    errorText,
    formatBytes,
    get,
    number,
    pageSize,
    shortId,
    timeLabel,
    useSearchDraft,
} from './common'
import type { BadgeVariant, Page, Timestamp } from './common'
import styles from './AdminPage.module.scss'

type Entry = {
    id: string
    actor_id: string
    actor_profile?: Profile
    action: string
    target_type: string
    target_id: string
    reason?: string
    details_json?: string
    ip_address?: string
    created_at?: Timestamp
}

const targetTypeOptions: SegmentedOption<string>[] = [
    { value: '', label: 'Все' },
    { value: 'user', label: 'Пользователи' },
    { value: 'group', label: 'Группы' },
    { value: 'attachment', label: 'Вложения' },
    { value: 'storage', label: 'Хранилище' },
]

const actionMeta: Record<string, { label: string; variant: BadgeVariant }> = {
    'user.ban': { label: 'Блокировка', variant: 'danger' },
    'user.unban': { label: 'Разблокировка', variant: 'success' },
    'user.sessions_revoke': { label: 'Отзыв сессий', variant: 'warning' },
    'user.totp_reset': { label: 'Сброс TOTP', variant: 'warning' },
    'user.role_change': { label: 'Смена роли', variant: 'accent' },
    'user.profile_moderated': { label: 'Модерация профиля', variant: 'warning' },
    'user.profile_moderation_requested': { label: 'Запрос модерации профиля', variant: 'neutral' },
    'group.moderated': { label: 'Модерация группы', variant: 'warning' },
    'group.moderation_requested': { label: 'Запрос модерации группы', variant: 'neutral' },
    'group.deleted': { label: 'Удаление группы', variant: 'danger' },
    'group.delete_requested': { label: 'Запрос удаления группы', variant: 'neutral' },
    'storage.cleanup_queued': { label: 'Очистка хранилища', variant: 'accent' },
    'storage.cleanup_requested': { label: 'Запрос очистки хранилища', variant: 'neutral' },
    'storage.attachment_deleted': { label: 'Удаление вложения', variant: 'danger' },
    'storage.attachment_delete_requested': { label: 'Запрос удаления вложения', variant: 'neutral' },
}

const selectableActions = [
    ['', 'Все действия'],
    ['user.ban', 'Блокировка пользователя'],
    ['user.unban', 'Разблокировка пользователя'],
    ['user.sessions_revoke', 'Отзыв сессий'],
    ['user.totp_reset', 'Сброс TOTP'],
    ['user.role_change', 'Смена роли'],
    ['user.profile_moderated', 'Модерация профиля'],
    ['group.moderated', 'Модерация группы'],
    ['group.deleted', 'Удаление группы'],
    ['storage.cleanup_queued', 'Очистка хранилища'],
    ['storage.attachment_deleted', 'Удаление вложения'],
] as const

function formatDetailChips(raw?: string): string[] {
    if (!raw) return []
    try {
        const parsed = JSON.parse(raw) as Record<string, unknown>
        if (!parsed || typeof parsed !== 'object') return [raw]
        const chips: string[] = []
        for (const [k, v] of Object.entries(parsed)) {
            if (v === null || v === undefined || v === false || v === '') continue
            if (k === 'duration_seconds' && typeof v === 'number') {
                chips.push(v === 0 ? 'срок: навсегда' : `срок: ${Math.round(v / 3600)} ч`)
            } else if (k === 'queued_bytes' && typeof v === 'number') {
                chips.push(`объём: ${formatBytes(v)}`)
            } else if (k === 'queued_count' && typeof v === 'number') {
                chips.push(`файлов: ${number.format(v)}`)
            } else if (k === 'new_role' || k === 'role') {
                chips.push(`роль: ${String(v)}`)
            } else if (k === 'previous_role') {
                chips.push(`была: ${String(v)}`)
            } else if (k === 'revoked_count' && typeof v === 'number') {
                chips.push(`сессий: ${number.format(v)}`)
            } else if (v === true) {
                chips.push(k.replace(/^clear_/, 'очистка: '))
            } else {
                chips.push(`${k}: ${String(v)}`)
            }
        }
        return chips
    } catch {
        return [raw]
    }
}

export function AuditPage() {
    const [params, setParams] = useSearchParams()
    const urlQuery = params.get('q') ?? ''
    const targetType = params.get('target_type') ?? ''
    const action = params.get('action') ?? ''
    const actorId = params.get('actor_id') ?? ''
    const offset = Math.max(0, Number(params.get('offset') ?? 0) || 0)
    const [draft, setDraft] = useSearchDraft(urlQuery)

    const query = new URLSearchParams({
        q: urlQuery,
        target_type: targetType,
        action,
        actor_id: actorId,
        limit: String(pageSize),
        offset: String(offset),
    })

    const { data, isPending, isError, error } = useQuery({
        queryKey: ['admin', 'audit', urlQuery, targetType, action, actorId, offset],
        queryFn: () => get<Page<Entry>>(`/audit?${query}`),
    })

    const updateParams = (patch: Record<string, string | null>) => {
        const next = new URLSearchParams(params)
        for (const [key, value] of Object.entries(patch)) {
            if (!value || value === '0') next.delete(key)
            else next.set(key, value)
        }
        setParams(next)
    }

    const hasFilters = Boolean(urlQuery || targetType || action || actorId)

    return (
        <div className={styles.stack}>
            <div className={styles.toolbar}>
                <AdminSearchForm
                    value={draft}
                    placeholder="Поиск по причине, UUID объекта или действию"
                    ariaLabel="Поиск в журнале аудита"
                    onChange={setDraft}
                    onSubmit={() => updateParams({ q: draft.trim() || null, offset: null })}
                    onClear={() => {
                        setDraft('')
                        updateParams({ q: null, offset: null })
                    }}
                />

                <div className={styles.filterGroup}>
                    <select
                        className={styles.selectControl}
                        aria-label="Фильтр по действию"
                        value={action}
                        onChange={(e) => updateParams({ action: e.target.value || null, offset: null })}
                    >
                        {selectableActions.map(([value, label]) => (
                            <option key={value || 'all'} value={value}>
                                {label}
                            </option>
                        ))}
                    </select>
                    {hasFilters && (
                        <Button
                            variant="secondary"
                            className={styles.compactBtn}
                            onClick={() => {
                                setDraft('')
                                setParams(new URLSearchParams())
                            }}
                        >
                            Сбросить фильтры
                        </Button>
                    )}
                </div>
            </div>

            <Segmented
                options={targetTypeOptions}
                value={targetType}
                onChange={(next) => updateParams({ target_type: next || null, offset: null })}
                aria-label="Объект аудита"
                className={styles.segmented}
            />

            {isPending ? (
                <Loader />
            ) : isError ? (
                <p className={styles.error}>{errorText(error)}</p>
            ) : (
                <div className={styles.tableCard}>
                    <div className={styles.tableWrap}>
                        <table className={styles.table}>
                            <thead>
                                <tr>
                                    <th>Время</th>
                                    <th>Администратор</th>
                                    <th>Действие</th>
                                    <th>Объект</th>
                                    <th>Причина и детали</th>
                                    <th>IP</th>
                                </tr>
                            </thead>
                            <tbody>
                                {data.items.map((entry) => {
                                    const meta = actionMeta[entry.action]
                                    const detailChips = formatDetailChips(entry.details_json)
                                    const actorName =
                                        entry.actor_profile?.display_name ||
                                        entry.actor_profile?.username ||
                                        (entry.actor_id ? shortId(entry.actor_id) : 'Система')

                                    return (
                                        <tr key={entry.id}>
                                            <td>
                                                <span className={styles.mutedText}>
                                                    {timeLabel(entry.created_at)}
                                                </span>
                                            </td>
                                            <td>
                                                {entry.actor_id ? (
                                                    <Link
                                                        to={`/admin/users/${entry.actor_id}`}
                                                        className={styles.entityCell}
                                                    >
                                                        <Avatar
                                                            size={28}
                                                            src={entry.actor_profile?.avatar_url}
                                                            alt={actorName}
                                                        />
                                                        <div className={styles.entityText}>
                                                            <strong>{actorName}</strong>
                                                            <small>
                                                                {entry.actor_profile?.username
                                                                    ? `@${entry.actor_profile.username}`
                                                                    : shortId(entry.actor_id)}
                                                            </small>
                                                        </div>
                                                    </Link>
                                                ) : (
                                                    <span className={styles.mutedText}>Система</span>
                                                )}
                                            </td>
                                            <td>
                                                <Badge variant={meta?.variant ?? 'neutral'}>
                                                    {meta?.label ?? entry.action}
                                                </Badge>
                                            </td>
                                            <td>
                                                <div className={styles.cellStack}>
                                                    {entry.target_type === 'user' ? (
                                                        <TextLink
                                                            as={Link}
                                                            to={`/admin/users/${entry.target_id}`}
                                                        >
                                                            Пользователь {shortId(entry.target_id)}
                                                        </TextLink>
                                                    ) : entry.target_type === 'group' ? (
                                                        <TextLink
                                                            as={Link}
                                                            to={`/admin/groups/${entry.target_id}`}
                                                        >
                                                            Группа {shortId(entry.target_id)}
                                                        </TextLink>
                                                    ) : (
                                                        <span>
                                                            {entry.target_type}:{' '}
                                                            {shortId(entry.target_id)}
                                                        </span>
                                                    )}
                                                    <CopyIdButton id={entry.target_id} />
                                                </div>
                                            </td>
                                            <td>
                                                <div className={styles.auditDetails}>
                                                    {entry.reason && <p>{entry.reason}</p>}
                                                    {detailChips.length > 0 && (
                                                        <div className={styles.chipRow}>
                                                            {detailChips.map((chip) => (
                                                                <Tag key={chip} variant="muted">
                                                                    {chip}
                                                                </Tag>
                                                            ))}
                                                        </div>
                                                    )}
                                                </div>
                                            </td>
                                            <td>
                                                <span className={styles.monoText}>
                                                    {entry.ip_address || '—'}
                                                </span>
                                            </td>
                                        </tr>
                                    )
                                })}
                                {!data.items.length && (
                                    <tr>
                                        <td colSpan={6} className={styles.emptyCell}>
                                            Записи аудита по выбранным фильтрам не найдены
                                        </td>
                                    </tr>
                                )}
                            </tbody>
                        </table>
                    </div>
                    <Pager
                        offset={offset}
                        total={data.total}
                        change={(next) => updateParams({ offset: String(next) })}
                    />
                </div>
            )}
        </div>
    )
}
