import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate, useSearchParams } from 'react-router'

import type { Profile } from '@/entities/user'
import { UserAvatar } from '@/entities/user'
import { Avatar, Icon, InfoList, Loader, ProfileCover, Segmented, Status, TextLink } from '@/shared/ui'
import type { InfoItem, SegmentedOption } from '@/shared/ui'

import { DestructiveAction, ModerationForm } from './ModerationForms'
import {
    AdminSearchForm,
    Badge,
    CopyIdButton,
    Pager,
    errorText,
    get,
    isoFromTimestamp,
    number,
    pageSize,
    shortId,
    timeLabel,
    useSearchDraft,
} from './common'
import type { Page, Timestamp } from './common'
import styles from './AdminPage.module.scss'

type Group = {
    conversation: {
        id: string
        conversation_type?: string
        visibility: string
        name?: string
        description?: string
        avatar_url?: string
        slug?: string
        status?: {
            icon: string
            text: string
            background: string
            foreground: string
            expires_at?: Timestamp | string | null
        } | null
        avatar_shape?: { shape: string; color: string } | null
        profile_cover?: { color: string; pattern: string } | null
        last_message_at?: Timestamp
        created_at?: Timestamp
    }
    members_count?: number
    messages_count?: number
    admins_count?: number
    bans_count?: number
    pending_join_requests?: number
    admins?: Profile[]
}

const visibilityOptions: SegmentedOption<string>[] = [
    { value: 'all', label: 'Все' },
    { value: 'public', label: 'Открытые' },
    { value: 'private', label: 'Закрытые' },
]

export function GroupsPage({ id }: { id?: string }) {
    const navigate = useNavigate()
    const [params, setParams] = useSearchParams()
    const urlQuery = params.get('q') ?? ''
    const visibility = params.get('visibility') ?? 'all'
    const offset = Math.max(0, Number(params.get('offset') ?? 0) || 0)
    const [draft, setDraft] = useSearchDraft(urlQuery)

    const query = new URLSearchParams({
        q: urlQuery,
        visibility,
        limit: String(pageSize),
        offset: String(offset),
    })

    const list = useQuery({
        queryKey: ['admin', 'groups', urlQuery, visibility, offset],
        queryFn: () => get<Page<Group>>(`/groups?${query}`),
        enabled: !id,
    })

    const details = useQuery({
        queryKey: ['admin', 'group', id],
        queryFn: () => get<Group>(`/groups/${id}`),
        enabled: Boolean(id),
    })

    if (id) {
        if (details.isPending) return <Loader />
        if (details.isError) return <p className={styles.error}>{errorText(details.error)}</p>

        const {
            conversation,
            members_count = 0,
            messages_count = 0,
            admins_count = 0,
            bans_count = 0,
            pending_join_requests = 0,
            admins = [],
        } = details.data

        const groupTitle = conversation.name || `Группа ${shortId(conversation.id)}`
        const isPublic = conversation.visibility === 'public'
        const statusExpires = isoFromTimestamp(conversation.status?.expires_at)

        const infoItems: InfoItem[] = [
            {
                icon: 'users',
                label: 'Идентификатор (UUID)',
                value: conversation.id,
            },
            {
                icon: isPublic ? 'link' : 'lock',
                label: 'Доступ и ссылка',
                value: isPublic
                    ? conversation.slug
                        ? `/chat/${conversation.slug}`
                        : 'Открытая группа'
                    : 'Закрытая группа (по приглашению)',
                copyValue: conversation.slug ? `/chat/${conversation.slug}` : conversation.id,
            },
            {
                icon: 'settings',
                label: 'Дата создания',
                value: timeLabel(conversation.created_at),
            },
            {
                icon: 'message',
                label: 'Последнее сообщение',
                value: timeLabel(conversation.last_message_at),
            },
        ]

        return (
            <div className={styles.stack}>
                <div className={styles.subNav}>
                    <TextLink as={Link} to="/admin/groups" className={styles.backLink}>
                        <Icon name="arrow-left" size={16} color="currentColor" />
                        Все группы
                    </TextLink>
                    <div className={styles.subNavActions}>
                        <CopyIdButton id={conversation.id} full />
                        <TextLink as={Link} to={`/admin/audit?q=${conversation.id}`}>
                            История аудита
                        </TextLink>
                    </div>
                </div>

                <section className={styles.entityHero}>
                    {conversation.profile_cover?.color && (
                        <ProfileCover
                            color={conversation.profile_cover.color}
                            pattern={conversation.profile_cover.pattern}
                            animate
                        />
                    )}
                    <div className={styles.entityHeroInner}>
                        <div className={styles.entityHeroAvatar}>
                            <UserAvatar
                                src={conversation.avatar_url}
                                shape={conversation.avatar_shape}
                                animateShape
                                size={84}
                            />
                        </div>
                        <div className={styles.entityHeroContent}>
                            <div className={styles.entityHeroTitleRow}>
                                <h2>{groupTitle}</h2>
                                <Badge variant={isPublic ? 'online' : 'neutral'}>
                                    {isPublic ? 'Открытая' : 'Закрытая'}
                                </Badge>
                            </div>
                            <p className={styles.entitySubline}>
                                {conversation.slug ? `/chat/${conversation.slug}` : 'Закрытая ссылка'}
                            </p>
                            {conversation.status && (
                                <div className={styles.heroStatus}>
                                    <Status
                                        icon={conversation.status.icon}
                                        text={conversation.status.text}
                                        background={conversation.status.background}
                                        foreground={conversation.status.foreground}
                                        expiresAt={statusExpires}
                                        animate
                                    />
                                </div>
                            )}
                            {conversation.description && (
                                <p className={styles.heroBio}>{conversation.description}</p>
                            )}
                        </div>
                    </div>
                </section>

                <div className={styles.metricStrip}>
                    <div className={styles.metricCell}>
                        <div className={styles.kpiTop}>
                            <span>Участников</span>
                            <Icon name="users" size={18} color="currentColor" />
                        </div>
                        <strong>{number.format(members_count)}</strong>
                        <small>в составе группы</small>
                    </div>
                    <div className={styles.metricCell}>
                        <div className={styles.kpiTop}>
                            <span>Админов</span>
                            <Icon name="protect" size={18} color="currentColor" />
                        </div>
                        <strong>{number.format(admins_count)}</strong>
                        <small>с правами управления</small>
                    </div>
                    <div className={styles.metricCell}>
                        <div className={styles.kpiTop}>
                            <span>Сообщений</span>
                            <Icon name="message" size={18} color="currentColor" />
                        </div>
                        <strong>{number.format(messages_count)}</strong>
                        <small>всего в истории</small>
                    </div>
                    <div className={styles.metricCell}>
                        <div className={styles.kpiTop}>
                            <span>Ограничения в группе</span>
                            <Badge variant={bans_count > 0 || pending_join_requests > 0 ? 'warning' : 'neutral'}>
                                заявки: {number.format(pending_join_requests)}
                            </Badge>
                        </div>
                        <strong>{number.format(bans_count)}</strong>
                        <small>блокировок участников</small>
                    </div>
                </div>

                <div className={styles.detailGrid}>
                    <div className={styles.stack}>
                        <section className={styles.card}>
                            <div className={styles.heroCardHead}>
                                <div className={styles.cardTitleRow}>
                                    <Icon name="message" size={18} color="currentColor" />
                                    <h3>Параметры группы</h3>
                                </div>
                            </div>
                            <InfoList items={infoItems} />
                        </section>

                        <section className={styles.card}>
                            <div className={styles.heroCardHead}>
                                <div className={styles.cardTitleRow}>
                                    <Icon name="protect" size={18} color="currentColor" />
                                    <h3>Администраторы группы</h3>
                                </div>
                                <Badge variant="neutral">{number.format(admins.length)}</Badge>
                            </div>
                            {admins.length ? (
                                <ul className={styles.sessionList}>
                                    {admins.map((admin) => (
                                        <li key={admin.user_id} className={styles.sessionRow}>
                                            <Link
                                                to={`/admin/users/${admin.user_id}`}
                                                className={styles.entityCell}
                                            >
                                                <Avatar
                                                    size={32}
                                                    src={admin.avatar_url}
                                                    alt={admin.display_name || admin.username}
                                                />
                                                <div className={styles.entityText}>
                                                    <strong>{admin.display_name || admin.username}</strong>
                                                    <small>@{admin.username}</small>
                                                </div>
                                            </Link>
                                            <CopyIdButton id={admin.user_id} />
                                        </li>
                                    ))}
                                </ul>
                            ) : (
                                <p className={styles.emptyBlock}>Список администраторов недоступен</p>
                            )}
                        </section>
                    </div>

                    <aside className={styles.stack}>
                        <section className={styles.card}>
                            <div className={styles.heroCardHead}>
                                <div className={styles.cardTitleRow}>
                                    <Icon name="protect" size={18} color="currentColor" />
                                    <h3>Действия модератора</h3>
                                </div>
                            </div>
                            <p className={styles.cardHint}>
                                Можно выборочно очистить оформление, перевести группу в закрытую или полностью удалить чат.
                            </p>
                            <div className={styles.actionStack}>
                                <ModerationForm
                                    title="Модерация группы"
                                    buttonLabel="Модерировать группу"
                                    description="Выбранные поля будут немедленно очищены, а файлы аватара поставлены на удаление."
                                    path={`/admin/groups/${conversation.id}/moderate`}
                                    invalidate={['admin', 'group', conversation.id]}
                                    fields={[
                                        ['clear_avatar', 'Удалить аватар группы'],
                                        ['clear_avatar_shape', 'Сбросить фигуру аватара'],
                                        ['clear_status', 'Удалить статус группы'],
                                        ['clear_cover', 'Сбросить обложку'],
                                        ['clear_description', 'Очистить описание'],
                                        ['make_private', 'Сделать группу закрытой'],
                                        ['reset_invite', 'Сбросить пригласительную ссылку'],
                                    ]}
                                />

                                <DestructiveAction
                                    title="Удалить группу"
                                    triggerLabel="Удалить группу навсегда"
                                    confirmLabel="Удалить группу"
                                    description="Группа и вся история её переписки будут удалены без возможности восстановления."
                                    path={`/admin/groups/${conversation.id}`}
                                    method="DELETE"
                                    variant="danger"
                                    icon="trash"
                                    successTitle="Группа удалена"
                                    invalidate={['admin', 'groups']}
                                    onDone={() => navigate('/admin/groups')}
                                />
                            </div>
                        </section>
                    </aside>
                </div>
            </div>
        )
    }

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
                    placeholder="Поиск по названию или slug"
                    ariaLabel="Поиск групп"
                    onChange={setDraft}
                    onSubmit={() => updateParams({ q: draft.trim() || null, offset: null })}
                    onClear={() => {
                        setDraft('')
                        updateParams({ q: null, offset: null })
                    }}
                />

                {list.data && (
                    <span className={styles.subtleMeta}>
                        Всего групп: <strong>{number.format(list.data.total)}</strong>
                    </span>
                )}
            </div>

            <Segmented
                options={visibilityOptions}
                value={visibility}
                onChange={(next) => updateParams({ visibility: next, offset: null })}
                aria-label="Фильтр по видимости"
                className={styles.segmented}
            />

            {list.isPending ? (
                <Loader />
            ) : list.isError ? (
                <p className={styles.error}>{errorText(list.error)}</p>
            ) : (
                <div className={styles.tableCard}>
                    <div className={styles.tableWrap}>
                        <table className={styles.table}>
                            <thead>
                                <tr>
                                    <th>Группа</th>
                                    <th>Видимость</th>
                                    <th>Участники</th>
                                    <th>Сообщений</th>
                                    <th>Активность</th>
                                </tr>
                            </thead>
                            <tbody>
                                {list.data.items.map((g) => {
                                    const conv = g.conversation
                                    const name = conv.name || `Группа ${shortId(conv.id)}`
                                    const isPublic = conv.visibility === 'public'
                                    return (
                                        <tr key={conv.id}>
                                            <td>
                                                <Link
                                                    to={`/admin/groups/${conv.id}`}
                                                    className={styles.entityCell}
                                                >
                                                    <Avatar size={36} src={conv.avatar_url} alt={name} />
                                                    <div className={styles.entityText}>
                                                        <strong>{name}</strong>
                                                        <small>
                                                            {conv.slug
                                                                ? `/chat/${conv.slug}`
                                                                : shortId(conv.id)}
                                                        </small>
                                                    </div>
                                                </Link>
                                            </td>
                                            <td>
                                                <Badge variant={isPublic ? 'online' : 'neutral'}>
                                                    {isPublic ? 'Открытая' : 'Закрытая'}
                                                </Badge>
                                            </td>
                                            <td>
                                                <div className={styles.cellStack}>
                                                    <strong>{number.format(g.members_count ?? 0)}</strong>
                                                    <small>
                                                        админов: {number.format(g.admins_count ?? 0)}
                                                        {(g.bans_count ?? 0) > 0
                                                            ? `, банов: ${number.format(g.bans_count ?? 0)}`
                                                            : ''}
                                                    </small>
                                                </div>
                                            </td>
                                            <td>{number.format(g.messages_count ?? 0)}</td>
                                            <td>
                                                <span className={styles.mutedText}>
                                                    {timeLabel(conv.last_message_at)}
                                                </span>
                                            </td>
                                        </tr>
                                    )
                                })}
                                {!list.data.items.length && (
                                    <tr>
                                        <td colSpan={5} className={styles.emptyCell}>
                                            Группы по выбранным условиям не найдены
                                        </td>
                                    </tr>
                                )}
                            </tbody>
                        </table>
                    </div>
                    <Pager
                        offset={offset}
                        total={list.data.total}
                        change={(next) => updateParams({ offset: String(next) })}
                    />
                </div>
            )}
        </div>
    )
}
