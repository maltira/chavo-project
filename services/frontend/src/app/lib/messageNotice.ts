import type { QueryClient } from '@tanstack/react-query'

import { conversationKey, findInLists, getConversation, isMuted } from '@/entities/conversation'
import { attachmentPreviewText } from '@/entities/message'
import type { MessageAttachment } from '@/entities/message'
import { getUser, userKey } from '@/entities/user'
import type { Profile } from '@/entities/user'
import type { ServerEvent } from '@/shared/api'
import { chatPath } from '@/shared/config'
import {
    maskSpoilers,
    notify,
    playNotificationSound,
    showDesktopNotification,
} from '@/shared/lib'
import type { MessageEntity } from '@/shared/lib'

interface CreatedData {
    conversation_id?: string
    sender_id?: string
    content?: string | null
    entities?: MessageEntity[]
    attachments?: MessageAttachment[]
    kind?: string
    is_silent?: boolean
}

// чат из кеша (списки или карточка), иначе с сервера
export async function findChat(queryClient: QueryClient, id: string) {
    return (
        findInLists(queryClient, id) ??
        queryClient.fetchQuery({
            queryKey: conversationKey(id),
            queryFn: () => getConversation(id),
        })
    )
}

export function findUser(queryClient: QueryClient, id: string) {
    return queryClient.fetchQuery<Profile>({
        queryKey: userKey(id),
        queryFn: () => getUser(id),
        // свежий профиль уже есть в кеше - запроса не будет
        staleTime: 5 * 60_000,
    })
}

// уведомление о новом сообщении: заголовок - собеседник или группа, текст - сообщение;
// не показываем свои сообщения и сообщения чата, который сейчас открыт и виден
export async function notifyNewMessage(
    event: ServerEvent,
    queryClient: QueryClient,
    myId: string | undefined,
    // что делает клик по уведомлению
    open?: { chat: (chatId: string) => void },
) {
    if (event.type !== 'message.created') {
        return
    }
    const data = (event.data ?? {}) as CreatedData
    const { conversation_id: chatId, sender_id: senderId } = data
    // о вступлениях/выходах и тихих сообщениях не уведомляем
    if (!chatId || !senderId || senderId === myId || data.kind === 'system' || data.is_silent) {
        return
    }
    const watching =
        document.visibilityState === 'visible' && window.location.pathname === chatPath(chatId)
    if (watching) {
        return
    }

    try {
        const [chat, sender] = await Promise.all([
            findChat(queryClient, chatId),
            findUser(queryClient, senderId),
        ])
        // чат без звука - без всплывашки, непрочитанные всё равно считаются
        if (isMuted(chat)) {
            return
        }
        const isGroup = chat.conversation_type === 'group'
        const rawText = maskSpoilers(data.content ?? '', data.entities).trim()
        const text = rawText || attachmentPreviewText(data.attachments)
        const title = isGroup ? (chat.name ?? 'Группа') : sender.display_name
        // в группе видно, кто написал
        const description = isGroup ? `${sender.display_name}: ${text}` : text
        const onClick = open ? () => open.chat(chatId) : undefined
        notify({
            // новое сообщение того же чата заменяет прежнее уведомление, а не копит их
            id: `message-${chatId}`,
            icon: 'shape-message',
            title,
            description,
            onClick,
        })
        playNotificationSound()
        // если вкладка свёрнута или неактивна - показываем системное уведомление браузера
        if (document.visibilityState !== 'visible') {
            showDesktopNotification({
                title,
                body: description,
                tag: `message-${chatId}`,
                onClick,
            })
        }
    } catch {
        // не узнали имя (сеть, нет доступа) - без уведомления, сообщение всё равно в списке чатов
    }
}
