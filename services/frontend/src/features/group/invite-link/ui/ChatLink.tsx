import { useState } from 'react'

import type { ConversationSummary } from '@/entities/conversation'
import { chatLinkText } from '@/shared/config'
import { ConfirmModal, Icon } from '@/shared/ui'

import { copyChatLink, inviteCodeOf, useRegenerateInvite } from '../model/useInviteLink'
import styles from './ChatLink.module.scss'

interface Props {
    chat: ConversationSummary
}

// значение строки «Ссылка на чат»: по нажатию копируется
export function ChatLink({ chat }: Props) {
    const code = inviteCodeOf(chat)

    if (!code) {
        return null
    }

    return (
        <span className={styles.root}>
            <button
                type="button"
                className={styles.link}
                aria-label="Скопировать ссылку на чат"
                title="Скопировать"
                onClick={() => void copyChatLink(code)}
            >
                {chatLinkText(code)}
            </button>
        </span>
    )
}

// кнопка сброса инвайт-ссылки закрытой группы (только для админа), ставится в слот action строки InfoList
export function ResetChatLinkButton({ chat }: Props) {
    const code = inviteCodeOf(chat)
    const regenerate = useRegenerateInvite(chat.id)
    const [confirm, setConfirm] = useState(false)
    const canReset = Boolean(code) && chat.visibility === 'private' && chat.my_role === 'admin'

    if (!canReset) {
        return null
    }

    return (
        <>
            <button
                type="button"
                className={styles.reset}
                aria-label="Сбросить ссылку"
                title="Сбросить ссылку"
                disabled={regenerate.isPending}
                onClick={() => setConfirm(true)}
            >
                <Icon name="reload" size={18} color="currentColor" />
            </button>

            <ConfirmModal
                open={confirm}
                onClose={() => setConfirm(false)}
                onConfirm={() => {
                    setConfirm(false)
                    regenerate.mutate()
                }}
                confirmLabel="Сбросить"
                danger
                pending={regenerate.isPending}
            >
                Прежняя ссылка перестанет работать, новая появится здесь же
            </ConfirmModal>
        </>
    )
}
