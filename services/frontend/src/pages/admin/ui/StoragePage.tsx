import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useSearchParams } from 'react-router'

import { request } from '@/shared/api'
import { notify } from '@/shared/lib'
import {
    Button,
    Checkbox,
    Field,
    Icon,
    Loader,
    Modal,
    Segmented,
    TextLink,
    Textarea,
} from '@/shared/ui'
import type { SegmentedOption } from '@/shared/ui'

import { DestructiveAction } from './ModerationForms'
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
import type { Page, Timestamp } from './common'
import styles from './AdminPage.module.scss'

type Summary = {
    attachments?: {
        by_kind?: { kind: string; count?: number; total_bytes?: number }[]
        total_count?: number
        total_bytes?: number
        orphan_count?: number
        orphan_bytes?: number
        group_avatars_count?: number
    }
    avatars?: { total_avatars?: number; users_with_avatar?: number }
    avatar_objects?: { count?: number; total_bytes?: number }
}

type Item = {
    attachment: {
        id: string
        kind: string
        file_name: string
        mime_type: string
        size_bytes: number
    }
    message_id?: string
    conversation_id?: string
    uploader_id: string
    created_at?: Timestamp
}

const kindOptions: SegmentedOption<string>[] = [
    { value: '', label: 'Все' },
    { value: 'photo', label: 'Фото' },
    { value: 'file', label: 'Файлы' },
    { value: 'voice', label: 'Голосовые' },
    { value: 'video_note', label: 'Видеокружки' },
]

const kindMeta: Record<string, { label: string; icon: string; color: string }> = {
    photo: { label: 'Фото', icon: 'emoji', color: 'var(--color-accent)' },
    file: { label: 'Файл', icon: 'files', color: 'var(--color-online)' },
    voice: { label: 'Голосовое', icon: 'mic', color: '#6ec492' },
    video_note: { label: 'Кружок', icon: 'video-circle', color: '#d4a656' },
}

export function StoragePage() {
    const queryClient = useQueryClient()
    const [params, setParams] = useSearchParams()
    const urlQuery = params.get('q') ?? ''
    const kind = params.get('kind') ?? ''
    const orphans = params.get('orphans') === 'true'
    const offset = Math.max(0, Number(params.get('offset') ?? 0) || 0)

    const [draft, setDraft] = useSearchDraft(urlQuery)
    const [cleanupOpen, setCleanupOpen] = useState(false)
    const [cleanupReason, setCleanupReason] = useState('')
    const [cleanupError, setCleanupError] = useState('')
    const [cleanupResult, setCleanupResult] = useState('')

    const summary = useQuery({
        queryKey: ['admin', 'storage'],
        queryFn: () => get<Summary>('/storage'),
    })

    const query = new URLSearchParams({
        q: urlQuery,
        kind,
        orphans: String(orphans),
        limit: String(pageSize),
        offset: String(offset),
    })

    const list = useQuery({
        queryKey: ['admin', 'storage', 'attachments', urlQuery, kind, orphans, offset],
        queryFn: () => get<Page<Item>>(`/storage/attachments?${query}`),
    })

    const cleanup = useMutation({
        mutationFn: () =>
            request<{ queued_count?: number; queued_bytes?: number }>('/admin/storage/cleanup', {
                method: 'POST',
                body: { reason: cleanupReason },
            }),
        onSuccess: (res) => {
            const count = res.queued_count ?? 0
            const bytes = formatBytes(res.queued_bytes)
            const msg = `В очередь на удаление поставлено: ${number.format(count)} (${bytes})`
            setCleanupResult(msg)
            setCleanupReason('')
            setCleanupError('')
            setCleanupOpen(false)
            notify({ id: 'admin-cleanup', icon: 'check', title: msg })
            void queryClient.invalidateQueries({ queryKey: ['admin', 'storage'] })
            void queryClient.invalidateQueries({ queryKey: ['admin', 'audit'] })
        },
        onError: (err) => setCleanupError(errorText(err)),
    })

    const updateParams = (patch: Record<string, string | null>) => {
        const next = new URLSearchParams(params)
        for (const [key, value] of Object.entries(patch)) {
            if (!value || value === 'false' || value === '0') next.delete(key)
            else next.set(key, value)
        }
        setParams(next)
    }

    const totalBytes = summary.data?.attachments?.total_bytes ?? 0
    const byKind = summary.data?.attachments?.by_kind ?? []
    const orphanCount = summary.data?.attachments?.orphan_count ?? 0

    return (
        <div className={styles.stack}>
            {summary.data && (
                <div className={styles.storageTopGrid}>
                    <section className={styles.card}>
                        <div className={styles.heroCardHead}>
                            <div className={styles.cardTitleRow}>
                                <Icon name="files" size={18} color="currentColor" />
                                <h3>Объём вложений</h3>
                            </div>
                            <Badge variant="neutral">
                                {number.format(summary.data.attachments?.total_count ?? 0)} шт.
                            </Badge>
                        </div>
                        <strong className={styles.heroMetricValue}>{formatBytes(totalBytes)}</strong>
                        {totalBytes > 0 && (
                            <div className={styles.segmentTrack} aria-label="Распределение по типам">
                                {byKind.map((bucket) => {
                                    const size = bucket.total_bytes ?? 0
                                    if (!size) return null
                                    const meta = kindMeta[bucket.kind]
                                    return (
                                        <span
                                            key={bucket.kind}
                                            style={{
                                                width: `${Math.max(4, (size / totalBytes) * 100)}%`,
                                                background: meta?.color ?? 'var(--color-accent)',
                                            }}
                                            title={`${meta?.label ?? bucket.kind}: ${formatBytes(size)}`}
                                        />
                                    )
                                })}
                            </div>
                        )}
                        <div className={styles.legendWrap}>
                            {byKind.map((bucket) => {
                                const meta = kindMeta[bucket.kind]
                                return (
                                    <span key={bucket.kind} className={styles.legendItem}>
                                        <i
                                            style={{
                                                background: meta?.color ?? 'var(--color-accent)',
                                            }}
                                        />
                                        {meta?.label ?? bucket.kind}:{' '}
                                        <strong>{number.format(bucket.count ?? 0)}</strong> (
                                        {formatBytes(bucket.total_bytes)})
                                    </span>
                                )
                            })}
                        </div>
                    </section>

                    <section className={styles.card}>
                        <div className={styles.heroCardHead}>
                            <div className={styles.cardTitleRow}>
                                <Icon name="warn" size={18} color="currentColor" />
                                <h3>Осиротевшие файлы (&gt; 24 ч)</h3>
                            </div>
                            <Badge variant={orphanCount > 0 ? 'warning' : 'success'}>
                                {orphanCount > 0 ? 'Требует внимания' : 'Чисто'}
                            </Badge>
                        </div>
                        <strong className={styles.heroMetricValue}>
                            {number.format(orphanCount)}
                        </strong>
                        <p className={styles.heroMetricSub}>
                            {formatBytes(summary.data.attachments?.orphan_bytes)} не привязано к сообщениям
                        </p>
                        <div className={styles.cardFooterAction}>
                            <Button
                                variant="secondary"
                                icon="trash"
                                onClick={() => setCleanupOpen(true)}
                            >
                                Очистить осиротевшие
                            </Button>
                        </div>
                        {cleanupResult && <p className={styles.successBanner}>{cleanupResult}</p>}
                    </section>

                    <section className={styles.card}>
                        <div className={styles.heroCardHead}>
                            <div className={styles.cardTitleRow}>
                                <Icon name="users" size={18} color="currentColor" />
                                <h3>Аватары в БД и MinIO</h3>
                            </div>
                        </div>
                        <strong className={styles.heroMetricValue}>
                            {formatBytes(summary.data.avatar_objects?.total_bytes)}
                        </strong>
                        <p className={styles.heroMetricSub}>
                            Объектов в S3: {number.format(summary.data.avatar_objects?.count ?? 0)},
                            записей в БД: {number.format(summary.data.avatars?.total_avatars ?? 0)}
                        </p>
                        <div className={styles.avatarMetaRow}>
                            <span>
                                У пользователей:{' '}
                                <strong>{number.format(summary.data.avatars?.users_with_avatar ?? 0)}</strong>
                            </span>
                            <span>
                                У групп:{' '}
                                <strong>
                                    {number.format(summary.data.attachments?.group_avatars_count ?? 0)}
                                </strong>
                            </span>
                        </div>
                    </section>
                </div>
            )}

            <Modal
                open={cleanupOpen}
                onClose={() => {
                    if (!cleanup.isPending) {
                        setCleanupError('')
                        setCleanupOpen(false)
                    }
                }}
                title="Очистка неиспользуемых файлов"
                titleAlign="start"
                width={460}
            >
                <form
                    className={styles.modalForm}
                    onSubmit={(e) => {
                        e.preventDefault()
                        setCleanupError('')
                        cleanup.mutate()
                    }}
                >
                    <p className={styles.modalLead}>
                        Вложения без сообщения старше 24 часов и неиспользуемые аватары будут
                        поставлены в фоновую очередь удаления из MinIO.
                    </p>
                    <Field
                        label="Причина (обязательно для журнала аудита)"
                        error={cleanupError || undefined}
                    >
                        {(field) => (
                            <Textarea
                                {...field}
                                required
                                rows={3}
                                value={cleanupReason}
                                onChange={(e) => setCleanupReason(e.target.value)}
                                placeholder="Например: плановая очистка неиспользуемых медиафайлов"
                            />
                        )}
                    </Field>
                    <div className={styles.modalActions}>
                        <Button
                            variant="secondary"
                            onClick={() => setCleanupOpen(false)}
                            disabled={cleanup.isPending}
                        >
                            Отмена
                        </Button>
                        <Button
                            type="submit"
                            variant="danger"
                            disabled={cleanup.isPending || !cleanupReason.trim()}
                        >
                            {cleanup.isPending ? 'Запускаем…' : 'Запустить очистку'}
                        </Button>
                    </div>
                </form>
            </Modal>

            <div className={styles.toolbar}>
                <AdminSearchForm
                    value={draft}
                    placeholder="Поиск по точному UUID вложения"
                    ariaLabel="Поиск вложений"
                    onChange={setDraft}
                    onSubmit={() => updateParams({ q: draft.trim() || null, offset: null })}
                    onClear={() => {
                        setDraft('')
                        updateParams({ q: null, offset: null })
                    }}
                />

                <Checkbox
                    checked={orphans}
                    onChange={(e) =>
                        updateParams({ orphans: e.target.checked ? 'true' : null, offset: null })
                    }
                >
                    Только без сообщения
                </Checkbox>
            </div>

            <Segmented
                options={kindOptions}
                value={kind}
                onChange={(next) => updateParams({ kind: next || null, offset: null })}
                aria-label="Тип вложений"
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
                                    <th>Файл и тип</th>
                                    <th>Размер</th>
                                    <th>Загрузил / Контекст</th>
                                    <th>Создано</th>
                                    <th aria-label="Действия" />
                                </tr>
                            </thead>
                            <tbody>
                                {list.data.items.map((item) => {
                                    const meta = kindMeta[item.attachment.kind]
                                    return (
                                        <tr key={item.attachment.id}>
                                            <td>
                                                <div className={styles.entityCell}>
                                                    <span className={styles.fileKindTile}>
                                                        <Icon
                                                            name={meta?.icon ?? 'files'}
                                                            size={18}
                                                            color={meta?.color ?? 'var(--color-text)'}
                                                        />
                                                    </span>
                                                    <div className={styles.entityText}>
                                                        <strong>
                                                            {item.attachment.file_name ||
                                                                shortId(item.attachment.id)}
                                                        </strong>
                                                        <small>
                                                            <span>
                                                                {meta?.label ?? item.attachment.kind},{' '}
                                                                {item.attachment.mime_type}
                                                            </span>
                                                            <CopyIdButton id={item.attachment.id} />
                                                        </small>
                                                    </div>
                                                </div>
                                            </td>
                                            <td>
                                                <strong>
                                                    {formatBytes(item.attachment.size_bytes)}
                                                </strong>
                                            </td>
                                            <td>
                                                <div className={styles.cellStack}>
                                                    <TextLink
                                                        as={Link}
                                                        to={`/admin/users/${item.uploader_id}`}
                                                    >
                                                        Пользователь {shortId(item.uploader_id)}
                                                    </TextLink>
                                                    <small>
                                                        {item.conversation_id ? (
                                                            <>
                                                                Чат:{' '}
                                                                <CopyIdButton
                                                                    id={item.conversation_id}
                                                                />
                                                            </>
                                                        ) : (
                                                            <Badge variant="warning">
                                                                Без сообщения
                                                            </Badge>
                                                        )}
                                                    </small>
                                                </div>
                                            </td>
                                            <td>
                                                <span className={styles.mutedText}>
                                                    {timeLabel(item.created_at)}
                                                </span>
                                            </td>
                                            <td className={styles.alignRight}>
                                                <DestructiveAction
                                                    title="Удалить вложение"
                                                    triggerLabel="Удалить"
                                                    description={`Файл «${item.attachment.file_name || shortId(item.attachment.id)}» (${formatBytes(item.attachment.size_bytes)}) будет удалён из базы и хранилища MinIO.`}
                                                    path={`/admin/storage/attachments/${item.attachment.id}`}
                                                    method="DELETE"
                                                    variant="danger"
                                                    icon="trash"
                                                    successTitle="Вложение удалено"
                                                    invalidate={['admin', 'storage']}
                                                />
                                            </td>
                                        </tr>
                                    )
                                })}
                                {!list.data.items.length && (
                                    <tr>
                                        <td colSpan={5} className={styles.emptyCell}>
                                            Вложения по выбранным фильтрам не найдены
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
