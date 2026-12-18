import { useState, type ReactNode } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'

import { request } from '@/shared/api'
import { notify } from '@/shared/lib'
import { Button, Checkbox, Field, Modal, Textarea } from '@/shared/ui'

import { errorText } from './common'
import styles from './AdminPage.module.scss'

export type ModerationField =
    | 'clear_avatar'
    | 'clear_avatar_shape'
    | 'clear_status'
    | 'clear_cover'
    | 'clear_bio'
    | 'clear_description'
    | 'make_private'
    | 'reset_invite'

export function ModerationForm({
    title,
    description,
    buttonLabel = 'Модерация оформления',
    path,
    fields,
    invalidate,
}: {
    title: string
    description?: string
    buttonLabel?: string
    path: string
    fields: Array<[ModerationField, string]>
    invalidate: readonly string[]
}) {
    const queryClient = useQueryClient()
    const [open, setOpen] = useState(false)
    const [checked, setChecked] = useState<Partial<Record<ModerationField, boolean>>>({})
    const [reason, setReason] = useState('')
    const [error, setError] = useState('')

    const mutation = useMutation({
        mutationFn: () => {
            const payload = Object.fromEntries(
                fields.map(([key]) => [key, Boolean(checked[key])]),
            )
            return request<void>(path, {
                method: 'POST',
                body: { ...payload, reason },
            })
        },
        onSuccess: () => {
            setChecked({})
            setReason('')
            setError('')
            setOpen(false)
            notify({ id: 'admin-moderated', icon: 'check', title: 'Изменения применены' })
            void queryClient.invalidateQueries({ queryKey: [...invalidate] })
            void queryClient.invalidateQueries({ queryKey: ['admin', 'audit'] })
        },
        onError: (err) => setError(errorText(err)),
    })

    const hasSelection = fields.some(([key]) => Boolean(checked[key]))

    const closeModal = () => {
        if (mutation.isPending) return
        setError('')
        setOpen(false)
    }

    return (
        <>
            <Button variant="secondary" icon="edit" onClick={() => setOpen(true)}>
                {buttonLabel}
            </Button>
            <Modal open={open} onClose={closeModal} title={title} titleAlign="start" width={480}>
                <form
                    className={styles.modalForm}
                    onSubmit={(e) => {
                        e.preventDefault()
                        setError('')
                        mutation.mutate()
                    }}
                >
                    {description && <p className={styles.modalLead}>{description}</p>}
                    <div className={styles.checkList}>
                        {fields.map(([key, label]) => (
                            <Checkbox
                                key={key}
                                checked={Boolean(checked[key])}
                                onChange={(e) =>
                                    setChecked((prev) => ({ ...prev, [key]: e.target.checked }))
                                }
                            >
                                {label}
                            </Checkbox>
                        ))}
                    </div>
                    <Field
                        label="Причина (обязательно для журнала аудита)"
                        error={error || undefined}
                    >
                        {(field) => (
                            <Textarea
                                {...field}
                                required
                                rows={3}
                                value={reason}
                                onChange={(e) => setReason(e.target.value)}
                                placeholder="Например: нарушение правил оформления профиля"
                            />
                        )}
                    </Field>
                    <div className={styles.modalActions}>
                        <Button variant="secondary" onClick={closeModal} disabled={mutation.isPending}>
                            Отмена
                        </Button>
                        <Button
                            type="submit"
                            variant="danger"
                            disabled={mutation.isPending || !hasSelection || !reason.trim()}
                        >
                            {mutation.isPending ? 'Применяем…' : 'Применить'}
                        </Button>
                    </div>
                </form>
            </Modal>
        </>
    )
}

export function DestructiveAction({
    title,
    triggerLabel,
    confirmLabel,
    description,
    path,
    method = 'POST',
    variant = 'danger',
    icon,
    successTitle = 'Действие выполнено',
    reasonPlaceholder = 'Укажите причину для журнала аудита',
    body,
    extra,
    invalidate,
    onDone,
}: {
    title: string
    triggerLabel?: string
    confirmLabel?: string
    description?: string
    path: string
    method?: 'POST' | 'DELETE'
    variant?: 'primary' | 'secondary' | 'danger'
    icon?: string
    successTitle?: string
    reasonPlaceholder?: string
    body?: Record<string, unknown>
    extra?: ReactNode
    invalidate: readonly string[]
    onDone?: () => void
}) {
    const queryClient = useQueryClient()
    const [open, setOpen] = useState(false)
    const [reason, setReason] = useState('')
    const [error, setError] = useState('')

    const mutation = useMutation({
        mutationFn: () =>
            request<void>(path, {
                method,
                body: { ...body, reason },
            }),
        onSuccess: () => {
            setReason('')
            setError('')
            setOpen(false)
            notify({ id: 'admin-action', icon: 'check', title: successTitle })
            void queryClient.invalidateQueries({ queryKey: [...invalidate] })
            void queryClient.invalidateQueries({ queryKey: ['admin', 'audit'] })
            onDone?.()
        },
        onError: (err) => setError(errorText(err)),
    })

    const closeModal = () => {
        if (mutation.isPending) return
        setError('')
        setOpen(false)
    }

    return (
        <>
            <Button variant={variant} icon={icon} onClick={() => setOpen(true)}>
                {triggerLabel ?? title}
            </Button>
            <Modal open={open} onClose={closeModal} title={title} titleAlign="start" width={460}>
                <form
                    className={styles.modalForm}
                    onSubmit={(e) => {
                        e.preventDefault()
                        setError('')
                        mutation.mutate()
                    }}
                >
                    {description && <p className={styles.modalLead}>{description}</p>}
                    {extra}
                    <Field
                        label="Причина (обязательно для журнала аудита)"
                        error={error || undefined}
                    >
                        {(field) => (
                            <Textarea
                                {...field}
                                required
                                rows={3}
                                value={reason}
                                onChange={(e) => setReason(e.target.value)}
                                placeholder={reasonPlaceholder}
                            />
                        )}
                    </Field>
                    <div className={styles.modalActions}>
                        <Button variant="secondary" onClick={closeModal} disabled={mutation.isPending}>
                            Отмена
                        </Button>
                        <Button
                            type="submit"
                            variant={variant === 'primary' ? 'primary' : 'danger'}
                            disabled={mutation.isPending || !reason.trim()}
                        >
                            {mutation.isPending ? 'Выполняем…' : (confirmLabel ?? title)}
                        </Button>
                    </div>
                </form>
            </Modal>
        </>
    )
}
