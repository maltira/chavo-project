import { useState } from 'react'

import {
    isMuted,
    useConversation,
    useGroupAvatar,
    useGroupAvatarPhotos,
    useGroupMembers,
} from '@/entities/conversation'
import { MuteModal, useChatSettings } from '@/features/chat-actions'
import { ChatLink, inviteCodeOf, ResetChatLinkButton } from '@/features/group/invite-link'
import { AddMembersPicker } from '@/features/group/members'
import { GroupSettingsForm } from '@/features/group/settings'
import { AvatarShapeEditor } from '@/features/set-avatar-shape'
import { StatusButton, StatusEditor } from '@/features/set-status'
import { chatLinkUrl } from '@/shared/config'
import { formatDate } from '@/shared/lib'
import type { InfoItem } from '@/shared/ui'
import {
    Button,
    Icon,
    InfoList,
    Loader,
    Modal,
    PhotoViewer,
    ProfileCover,
    Status,
} from '@/shared/ui'

import { GroupHead, statusProps } from './GroupHead'
import styles from './GroupInfo.module.scss'
import { MembersScreen } from './MembersScreen'

type Screen = 'info' | 'settings' | 'status' | 'shape' | 'members' | 'add'

const TITLES: Partial<Record<Screen, string>> = {
    status: 'Статус группы',
    shape: 'Оформление',
    members: 'Участники',
    add: 'Добавить участников',
}

// «назад» ведёт на уровень выше
const PARENT: Record<Exclude<Screen, 'info'>, Screen> = {
    settings: 'info',
    status: 'settings',
    shape: 'settings',
    members: 'info',
    add: 'members',
}

interface Props {
    id: string
    open: boolean
    onClose: () => void
}

// своя группа: сведения, настройки (админ), статус группы, участники и их добавление - экраны одного окна
export function ChatInfo({ id, open, onClose }: Props) {
    const chat = useConversation(id)
    const chatSettings = useChatSettings(id)
    const [screen, setScreen] = useState<Screen>('info')
    const [mutePicker, setMutePicker] = useState(false)
    const data = chat.data
    const isAdmin = data?.my_role === 'admin'
    const muted = data ? isMuted(data) : false
    // кто уже в группе - для выбора новых участников
    const members = useGroupMembers(id, screen === 'add')
    // фото группы на весь экран с историей аватарок; менять её может админ
    const [viewing, setViewing] = useState(false)
    const photo = useGroupAvatar(id)
    const photos = useGroupAvatarPhotos(id, viewing)

    // все фото удалены - просмотру показывать нечего, и при новой аватарке он сам не откроется
    if (viewing && data && !data.avatar_url) {
        setViewing(false)
    }

    if (!data) {
        return (
            <Modal open={open} onClose={onClose} aria-label="Группа">
                <div className={styles.loading}>
                    {chat.isError ? <p className={styles.muted}>Чат недоступен</p> : <Loader />}
                </div>
            </Modal>
        )
    }

    const name = data.name ?? 'Группа'
    // key={screen} у окна: каждый экран - новое окно со своей анимацией появления, как в настройках
    const back =
        screen === 'info' ? null : (
            <button
                type="button"
                className={styles.back}
                aria-label="Назад"
                onClick={() => setScreen(PARENT[screen])}
            >
                <Icon name="arrow-left" size={24} color="inherit" />
            </button>
        )

    if (screen === 'settings' && isAdmin) {
        return (
            <Modal
                key={screen}
                open={open}
                onClose={onClose}
                aria-label={`Настройки группы: ${name}`}
                headerStart={
                    <span className={styles.headerStart}>
                        {back}
                        <StatusButton
                            target={{ kind: 'group', id }}
                            onEdit={() => setScreen('status')}
                        />
                    </span>
                }
            >
                <GroupSettingsForm
                    chat={data}
                    onPickShape={() => setScreen('shape')}
                    onSaved={() => setScreen('info')}
                    onDeleted={onClose}
                />
            </Modal>
        )
    }

    if (screen === 'status' && isAdmin) {
        return (
            <Modal
                key={screen}
                open={open}
                onClose={onClose}
                title={TITLES.status}
                headerStart={back}
            >
                <StatusEditor target={{ kind: 'group', id }} onDone={() => setScreen('settings')} />
            </Modal>
        )
    }

    if (screen === 'shape' && isAdmin) {
        return (
            <Modal
                key={screen}
                open={open}
                onClose={onClose}
                title={TITLES.shape}
                headerStart={back}
            >
                <AvatarShapeEditor
                    target={{ kind: 'group', id }}
                    onDone={() => setScreen('settings')}
                />
            </Modal>
        )
    }

    if (screen === 'members') {
        return (
            <Modal
                key={screen}
                open={open}
                onClose={onClose}
                title={TITLES.members}
                headerStart={back}
                className={styles.tall}
            >
                <MembersScreen chat={data} onAdd={() => setScreen('add')} />
            </Modal>
        )
    }

    if (screen === 'add' && isAdmin) {
        return (
            <Modal
                key={screen}
                open={open}
                onClose={onClose}
                title={TITLES.add}
                headerStart={back}
                className={styles.tall}
            >
                <AddMembersPicker
                    groupId={id}
                    memberIds={(members.data ?? []).map((m) => m.user_id)}
                    onDone={() => setScreen('members')}
                />
            </Modal>
        )
    }

    const info: InfoItem[] = [
        { icon: 'shape-plus', label: 'Чат создан', value: formatDate(data.created_at) },
    ]
    if (data.description) {
        info.push({ icon: 'shape-message', label: 'Описание', value: data.description })
    }
    // ссылка открытой группы видна всем, закрытой - только админам
    const inviteCode = inviteCodeOf(data)
    if (inviteCode) {
        info.push({
            icon: 'link',
            label: 'Ссылка на чат',
            value: <ChatLink chat={data} />,
            copyValue: chatLinkUrl(inviteCode),
            action: <ResetChatLinkButton chat={data} />,
        })
    }

    return (
        <Modal
            key={screen}
            open={open}
            onClose={onClose}
            aria-label={`Группа: ${name}`}
            cover={
                data.profile_cover ? (
                    <ProfileCover
                        color={data.profile_cover.color}
                        pattern={data.profile_cover.pattern}
                    />
                ) : undefined
            }
            headerStart={data.status && <Status {...statusProps(data.status)} animate />}
        >
            <GroupHead
                name={name}
                avatarUrl={data.avatar_url}
                shape={data.avatar_shape}
                membersCount={data.members_count}
                onOpenPhoto={() => setViewing(true)}
            />
            {viewing && data.avatar_url && (
                <PhotoViewer
                    // пока история грузится, показывается текущее фото
                    photos={
                        photos.data?.length
                            ? photos.data.map((p) => ({ id: p.id, src: p.avatar_url }))
                            : [{ id: 'current', src: data.avatar_url }]
                    }
                    title={name}
                    onClose={() => setViewing(false)}
                    onSelect={isAdmin ? (p) => photo.select.mutate(p.id) : undefined}
                    onDelete={
                        isAdmin
                            ? (p) =>
                                  p.id === 'current'
                                      ? photo.remove.mutate()
                                      : photo.removePhoto.mutate(p.id)
                            : undefined
                    }
                    busy={photo.pending}
                />
            )}
            <div className={styles.content}>
                <div className={styles.actions}>
                    {isAdmin && (
                        <Button
                            variant="secondary"
                            icon="settings"
                            aria-label="Настройки группы"
                            onClick={() => setScreen('settings')}
                        />
                    )}
                    <Button
                        variant="secondary"
                        icon="users"
                        aria-label="Участники"
                        title="Участники"
                        onClick={() => setScreen('members')}
                    />
                    <Button
                        variant="secondary"
                        icon={muted ? 'notif' : 'notif-off'}
                        aria-label={muted ? 'Включить звук' : 'Без звука'}
                        title={muted ? 'Включить звук' : 'Без звука'}
                        disabled={chatSettings.isPending}
                        onClick={() =>
                            muted ? chatSettings.mutate({ kind: 'unmute' }) : setMutePicker(true)
                        }
                    />
                </div>
                <InfoList items={info} />
            </div>

            {mutePicker && (
                <MuteModal
                    open
                    onClose={() => setMutePicker(false)}
                    pending={chatSettings.isPending}
                    onPick={(duration) =>
                        chatSettings.mutate(
                            { kind: 'mute', duration },
                            { onSuccess: () => setMutePicker(false) },
                        )
                    }
                />
            )}
        </Modal>
    )
}
