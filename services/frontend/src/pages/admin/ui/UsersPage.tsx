import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, useSearchParams } from 'react-router'

import type { Profile } from '@/entities/user'
import { UserAvatar } from '@/entities/user'
import { formatLastSeen, plural } from '@/shared/lib'
import { Icon, InfoList, Loader, ProfileCover, Segmented, Status, TextLink } from '@/shared/ui'
import type { InfoItem, SegmentedOption } from '@/shared/ui'

import { DestructiveAction, ModerationForm } from './ModerationForms'
import {
    AdminSearchForm,
    Badge,
    CopyIdButton,
    Pager,
    errorText,
    get,
    number,
    pageSize,
    roleLabel,
    timeLabel,
    useSearchDraft,
} from './common'
import type { Page, Role, Timestamp } from './common'
import styles from './AdminPage.module.scss'

type Account = {
    id: string
    email: string
    email_verified: boolean
    two_factor_method: string
    role: Role
    is_banned?: boolean
    banned_at?: Timestamp
    banned_until?: Timestamp
    ban_reason?: string
    banned_by?: string
    created_at?: Timestamp
    updated_at?: Timestamp
    deleted_at?: Timestamp
    active_sessions?: number
    online: boolean
    profile?: Profile
}

type Session = {
    id: string
    device_name?: string
    user_agent?: string
    ip_address?: string
    created_at?: Timestamp
    expires_at?: Timestamp
}

const filterOptions: SegmentedOption<string>[] = [
    { value: 'all', label: 'Все' },
    { value: 'active', label: 'Активные' },
    { value: 'online', label: 'Онлайн' },
    { value: 'banned', label: 'Забаненные' },
    { value: 'deleted', label: 'Удалённые' },
    { value: 'totp', label: 'TOTP' },
    { value: 'email', label: 'Email 2FA' },
    { value: 'admins', label: 'Админы' },
]

const banDurationOptions: SegmentedOption<string>[] = [
    { value: '0', label: 'Навсегда' },
    { value: '3600', label: '1 час' },
    { value: '86400', label: '24 часа' },
    { value: '604800', label: '7 дней' },
    { value: '2592000', label: '30 дней' },
]

function twoFactorLabel(method?: string) {
    if (method === 'totp') return 'TOTP-приложение'
    if (method === 'email') return 'Коды на email'
    return 'Отключена'
}

export function UsersPage() {
    const [params, setParams] = useSearchParams()
    const urlQuery = params.get('q') ?? ''
    const filter = params.get('filter') ?? 'all'
    const offset = Math.max(0, Number(params.get('offset') ?? 0) || 0)

    const [draft, setDraft] = useSearchDraft(urlQuery)

    const query = new URLSearchParams({
        q: urlQuery,
        filter,
        limit: String(pageSize),
        offset: String(offset),
    })
    const { data, isPending, isError, error } = useQuery({
        queryKey: ['admin', 'users', urlQuery, filter, offset],
        queryFn: () => get<Page<Account>>(`/users?${query}`),
    })

    const updateParams = (patch: Record<string, string | null>) => {
        const next = new URLSearchParams(params)
        for (const [key, value] of Object.entries(patch)) {
            if (!value || value === 'all' || value === '0') next.delete(key)
            else next.set(key, value)
        }
        setParams(next)
    }

    return (
        <div className={styles.stack}>
            <div className={styles.toolbar}>
                <AdminSearchForm
                    value={draft}
                    placeholder="Поиск по email, username, имени или UUID"
                    ariaLabel="Поиск пользователей"
                    onChange={setDraft}
                    onSubmit={() => updateParams({ q: draft.trim() || null, offset: null })}
                    onClear={() => {
                        setDraft('')
                        updateParams({ q: null, offset: null })
                    }}
                />

                {data && (
                    <span className={styles.subtleMeta}>
                        Всего найдено: <strong>{number.format(data.total)}</strong>
                    </span>
                )}
            </div>

            <Segmented
                options={filterOptions}
                value={filter}
                onChange={(next) => updateParams({ filter: next, offset: null })}
                aria-label="Фильтр пользователей"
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
                                    <th>Пользователь</th>
                                    <th>Email</th>
                                    <th>Роль</th>
                                    <th>Защита / Сессии</th>
                                    <th>Статус</th>
                                    <th>Регистрация</th>
                                </tr>
                            </thead>
                            <tbody>
                                {data.items.map((u) => {
                                    const name =
                                        u.profile?.display_name ||
                                        u.profile?.username ||
                                        u.email
                                    return (
                                        <tr key={u.id}>
                                            <td>
                                                <Link to={`/admin/users/${u.id}`} className={styles.entityCell}>
                                                    <UserAvatar
                                                        size={36}
                                                        src={u.profile?.avatar_url}
                                                        shape={u.profile?.avatar_shape}
                                                        online={u.online}
                                                    />
                                                    <div className={styles.entityText}>
                                                        <strong>{name}</strong>
                                                        <small>
                                                            {u.profile?.username
                                                                ? `@${u.profile.username}`
                                                                : 'Профиль не создан'}
                                                        </small>
                                                    </div>
                                                </Link>
                                            </td>
                                            <td>
                                                <div className={styles.cellStack}>
                                                    <span className={styles.monoText}>{u.email}</span>
                                                    <small>
                                                        {u.email_verified ? (
                                                            <span className={styles.verifiedTag}>
                                                                Почта подтверждена
                                                            </span>
                                                        ) : (
                                                            'Почта не подтверждена'
                                                        )}
                                                    </small>
                                                </div>
                                            </td>
                                            <td>
                                                <Badge
                                                    variant={
                                                        u.role === 'superadmin'
                                                            ? 'accent'
                                                            : u.role === 'admin'
                                                              ? 'online'
                                                              : 'neutral'
                                                    }
                                                >
                                                    {roleLabel(u.role)}
                                                </Badge>
                                            </td>
                                            <td>
                                                <div className={styles.cellStack}>
                                                    <span>{twoFactorLabel(u.two_factor_method)}</span>
                                                    <small>
                                                        {number.format(u.active_sessions ?? 0)}{' '}
                                                        {plural(u.active_sessions ?? 0, [
                                                            'сессия',
                                                            'сессии',
                                                            'сессий',
                                                        ])}
                                                    </small>
                                                </div>
                                            </td>
                                            <td>
                                                {u.deleted_at ? (
                                                    <Badge variant="neutral">Удалён</Badge>
                                                ) : u.is_banned ? (
                                                    <Badge variant="danger" dot>
                                                        Забанен
                                                    </Badge>
                                                ) : u.online ? (
                                                    <Badge variant="online" dot>
                                                        В сети
                                                    </Badge>
                                                ) : (
                                                    <Badge variant="success">Активен</Badge>
                                                )}
                                            </td>
                                            <td>
                                                <span className={styles.mutedText}>
                                                    {timeLabel(u.created_at)}
                                                </span>
                                            </td>
                                        </tr>
                                    )
                                })}
                                {!data.items.length && (
                                    <tr>
                                        <td colSpan={6} className={styles.emptyCell}>
                                            Пользователи по выбранным условиям не найдены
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

export function UserPage({ id, actor }: { id: string; actor: { id: string; role: Role } }) {
    const [banDuration, setBanDuration] = useState(0)
    const { data, isPending, isError, error } = useQuery({
        queryKey: ['admin', 'user', id],
        queryFn: () => get<{ user: Account; sessions: Session[] }>(`/users/${id}`),
    })

    if (isPending) return <Loader />
    if (isError) return <p className={styles.error}>{errorText(error)}</p>

    const { user, sessions } = data
    const profile = user.profile
    const displayName = profile?.display_name || profile?.username || user.email
    const invalidate = ['admin', 'user', id] as const
    const isSelf = actor.id === user.id
    const canActOnUser = !isSelf && (actor.role === 'superadmin' || user.role === 'user')

    const infoItems: InfoItem[] = [
        {
            icon: 'user',
            label: 'Идентификатор (UUID)',
            value: user.id,
        },
        {
            icon: 'at',
            label: 'Электронная почта',
            value: (
                <span>
                    {user.email}{' '}
                    <small className={styles.mutedInline}>
                        ({user.email_verified ? 'подтверждена' : 'не подтверждена'})
                    </small>
                </span>
            ),
            copyValue: user.email,
        },
        {
            icon: 'lock',
            label: 'Двухфакторная защита',
            value: twoFactorLabel(user.two_factor_method),
        },
        {
            icon: 'session',
            label: 'Последняя активность',
            value: user.online
                ? 'В сети сейчас'
                : profile?.last_seen_at
                  ? formatLastSeen(profile.last_seen_at)
                  : 'Неизвестно',
        },
        {
            icon: 'settings',
            label: 'Регистрация и обновление',
            value: `Создан ${timeLabel(user.created_at)}, обновлён ${timeLabel(user.updated_at)}`,
        },
    ]

    return (
        <div className={styles.stack}>
            <div className={styles.subNav}>
                <TextLink as={Link} to="/admin/users" className={styles.backLink}>
                    <Icon name="arrow-left" size={16} color="currentColor" />
                    Все пользователи
                </TextLink>
                <div className={styles.subNavActions}>
                    <CopyIdButton id={user.id} full />
                    <TextLink as={Link} to={`/admin/audit?q=${user.id}`}>
                        История аудита
                    </TextLink>
                </div>
            </div>

            <section className={styles.entityHero}>
                {profile?.profile_cover?.color && (
                    <ProfileCover
                        color={profile.profile_cover.color}
                        pattern={profile.profile_cover.pattern}
                        animate
                    />
                )}
                <div className={styles.entityHeroInner}>
                    <div className={styles.entityHeroAvatar}>
                        <UserAvatar
                            src={profile?.avatar_url}
                            shape={profile?.avatar_shape}
                            animateShape
                            size={84}
                            online={user.online}
                        />
                    </div>
                    <div className={styles.entityHeroContent}>
                        <div className={styles.entityHeroTitleRow}>
                            <h2>{displayName}</h2>
                            <Badge
                                variant={
                                    user.role === 'superadmin'
                                        ? 'accent'
                                        : user.role === 'admin'
                                          ? 'online'
                                          : 'neutral'
                                }
                            >
                                {roleLabel(user.role)}
                            </Badge>
                            {user.deleted_at ? (
                                <Badge variant="neutral">Удалён {timeLabel(user.deleted_at)}</Badge>
                            ) : user.is_banned ? (
                                <Badge variant="danger" dot>
                                    Заблокирован
                                </Badge>
                            ) : user.online ? (
                                <Badge variant="online" dot>
                                    В сети
                                </Badge>
                            ) : (
                                <Badge variant="success">Активен</Badge>
                            )}
                        </div>
                        <p className={styles.entitySubline}>
                            {profile?.username ? `@${profile.username}` : 'Username не задан'},{' '}
                            {user.email}
                        </p>
                        {profile?.status && (
                            <div className={styles.heroStatus}>
                                <Status
                                    icon={profile.status.icon}
                                    text={profile.status.text}
                                    background={profile.status.background}
                                    foreground={profile.status.foreground}
                                    expiresAt={profile.status.expires_at}
                                    animate
                                />
                            </div>
                        )}
                        {profile?.bio && <p className={styles.heroBio}>{profile.bio}</p>}
                    </div>
                </div>
            </section>

            {user.is_banned && (
                <div className={styles.alertBanner} role="alert">
                    <Icon name="block" size={20} color="currentColor" />
                    <div>
                        <strong>Аккаунт заблокирован</strong>
                        <p>
                            Причина: {user.ban_reason || 'не указана'}. Срок:{' '}
                            {user.banned_until?.seconds
                                ? `до ${timeLabel(user.banned_until)}`
                                : 'бессрочно'}
                            {user.banned_at?.seconds ? ` (выдана ${timeLabel(user.banned_at)})` : ''}.
                        </p>
                    </div>
                </div>
            )}

            <div className={styles.detailGrid}>
                <div className={styles.stack}>
                    <section className={styles.card}>
                        <div className={styles.heroCardHead}>
                            <div className={styles.cardTitleRow}>
                                <Icon name="users" size={18} color="currentColor" />
                                <h3>Сведения об аккаунте</h3>
                            </div>
                        </div>
                        <InfoList items={infoItems} />
                    </section>

                    <section className={styles.card}>
                        <div className={styles.heroCardHead}>
                            <div className={styles.cardTitleRow}>
                                <Icon name="session" size={18} color="currentColor" />
                                <h3>Активные сессии</h3>
                            </div>
                            <Badge variant={sessions.length ? 'online' : 'neutral'}>
                                {number.format(sessions.length)}
                            </Badge>
                        </div>
                        {sessions.length ? (
                            <ul className={styles.sessionList}>
                                {sessions.map((session) => (
                                    <li key={session.id} className={styles.sessionRow}>
                                        <div className={styles.sessionInfo}>
                                            <strong>
                                                {session.device_name ||
                                                    session.user_agent ||
                                                    'Неизвестное устройство'}
                                            </strong>
                                            <small>
                                                IP {session.ip_address || 'неизвестен'}, вход{' '}
                                                {timeLabel(session.created_at)}
                                            </small>
                                        </div>
                                        <span className={styles.mutedText}>
                                            до {timeLabel(session.expires_at)}
                                        </span>
                                    </li>
                                ))}
                            </ul>
                        ) : (
                            <p className={styles.emptyBlock}>Нет активных сессий</p>
                        )}
                    </section>
                </div>

                <aside className={styles.stack}>
                    <section className={styles.card}>
                        <div className={styles.heroCardHead}>
                            <div className={styles.cardTitleRow}>
                                <Icon name="protect" size={18} color="currentColor" />
                                <h3>Управление и модерация</h3>
                            </div>
                        </div>
                        <p className={styles.cardHint}>
                            {canActOnUser
                                ? 'Каждое действие фиксируется в журнале аудита и требует указания причины.'
                                : isSelf
                                  ? 'Действия модерации и смена роли для собственной учётной записи недоступны.'
                                  : 'Для модерации администратора требуются права суперадминистратора.'}
                        </p>
                        {canActOnUser && (
                            <div className={styles.actionStack}>
                                {user.is_banned ? (
                                    <DestructiveAction
                                        title="Разблокировать пользователя"
                                        triggerLabel="Снять блокировку"
                                        confirmLabel="Разблокировать"
                                        description="Пользователь снова сможет входить в аккаунт и пользоваться чатами."
                                        path={`/admin/users/${user.id}/unban`}
                                        variant="primary"
                                        icon="check"
                                        successTitle="Блокировка снята"
                                        invalidate={invalidate}
                                    />
                                ) : (
                                    <DestructiveAction
                                        title="Заблокировать пользователя"
                                        triggerLabel="Заблокировать"
                                        description="Все активные сессии и WebSocket-подключения пользователя будут немедленно завершены."
                                        path={`/admin/users/${user.id}/ban`}
                                        variant="danger"
                                        icon="block"
                                        successTitle="Пользователь заблокирован"
                                        body={{ duration_seconds: banDuration }}
                                        invalidate={invalidate}
                                        extra={
                                            <div className={styles.modalSubfield}>
                                                <span>Длительность блокировки</span>
                                                <Segmented
                                                    options={banDurationOptions}
                                                    value={String(banDuration)}
                                                    onChange={(val) => setBanDuration(Number(val))}
                                                    aria-label="Длительность блокировки"
                                                    className={styles.segmentedWrap}
                                                />
                                            </div>
                                        }
                                    />
                                )}

                                <ModerationForm
                                    title="Модерация профиля пользователя"
                                    buttonLabel="Модерировать профиль"
                                    description="Выберите элементы профиля, которые нужно принудительно очистить и удалить из хранилища."
                                    path={`/admin/users/${user.id}/moderate-profile`}
                                    invalidate={invalidate}
                                    fields={[
                                        ['clear_avatar', 'Удалить аватар'],
                                        ['clear_avatar_shape', 'Сбросить фигуру аватара'],
                                        ['clear_status', 'Удалить статус'],
                                        ['clear_cover', 'Сбросить обложку профиля'],
                                        ['clear_bio', 'Очистить описание «О себе»'],
                                    ]}
                                />

                                {sessions.length > 0 && (
                                    <DestructiveAction
                                        title="Отозвать все сессии"
                                        triggerLabel="Завершить все сессии"
                                        description="Пользователь будет разлогинен на всех устройствах и закрыты текущие WebSocket-соединения."
                                        path={`/admin/users/${user.id}/revoke-sessions`}
                                        variant="secondary"
                                        icon="exit"
                                        successTitle="Все сессии отозваны"
                                        invalidate={invalidate}
                                    />
                                )}

                                {user.two_factor_method === 'totp' && (
                                    <DestructiveAction
                                        title="Сбросить TOTP-защиту"
                                        triggerLabel="Сбросить 2FA TOTP"
                                        description="Применимо при обращении в поддержку из-за утери аутентификатора. Резервные коды также будут очищены."
                                        path={`/admin/users/${user.id}/reset-totp`}
                                        variant="secondary"
                                        icon="lock"
                                        successTitle="TOTP сброшен"
                                        invalidate={invalidate}
                                    />
                                )}

                                {actor.role === 'superadmin' && user.role !== 'superadmin' && (
                                    <DestructiveAction
                                        title={
                                            user.role === 'admin'
                                                ? 'Снять права администратора'
                                                : 'Назначить администратором'
                                        }
                                        triggerLabel={
                                            user.role === 'admin'
                                                ? 'Понизить до user'
                                                : 'Выдать роль admin'
                                        }
                                        description="Доступно только суперадмину. Изменяет права доступа к административной панели."
                                        path={`/admin/users/${user.id}/role`}
                                        variant="secondary"
                                        icon="protect"
                                        successTitle="Роль обновлена"
                                        body={{ role: user.role === 'admin' ? 'user' : 'admin' }}
                                        invalidate={invalidate}
                                    />
                                )}
                            </div>
                        )}
                    </section>
                </aside>
            </div>
        </div>
    )
}
