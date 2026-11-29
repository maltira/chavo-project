import { useMutation, useQueryClient } from '@tanstack/react-query'

import {
    addMessage,
    hasUnloadedNewerMessages,
    messagesKey,
    removeMessage,
    replaceMessage,
    sendMessage,
} from '@/entities/message'
import type { Message, MessageAttachment, SendMessageInput } from '@/entities/message'
import { errorMessage } from '@/shared/api'
import { notify } from '@/shared/lib'

let tempCounter = 0

export interface SendMessageVariables extends SendMessageInput {
    // предварительно загруженные вложения для мгновенного оптимистичного отображения
    optimisticAttachments?: MessageAttachment[]
}

// отправка с оптимистичной вставкой: сообщение видно сразу, при ошибке исчезает;
// первое сообщение новому собеседнику вставлять некуда - чата ещё нет, его вернёт сервер
export function useSendMessage(myId: string | undefined, onSent?: (message: Message) => void) {
    const queryClient = useQueryClient()

    return useMutation({
        mutationFn: (variables: SendMessageVariables) => {
            const payload: SendMessageInput = {
                ...(variables.conversation_id ? { conversation_id: variables.conversation_id } : {}),
                ...(variables.recipient_id ? { recipient_id: variables.recipient_id } : {}),
                content: variables.content,
                reply_to_message_id: variables.reply_to_message_id,
                ...(variables.entities ? { entities: variables.entities } : {}),
                ...(variables.is_silent ? { is_silent: variables.is_silent } : {}),
                ...(variables.disable_link_preview
                    ? { disable_link_preview: variables.disable_link_preview }
                    : {}),
                ...(variables.attachment_ids ? { attachment_ids: variables.attachment_ids } : {}),
                ...(variables.spoiler_attachment_ids && variables.spoiler_attachment_ids.length > 0
                    ? { spoiler_attachment_ids: variables.spoiler_attachment_ids }
                    : {}),
            }
            return sendMessage(payload)
        },
        onMutate: (input) => {
            if (!input.conversation_id) {
                return { tempId: null, resetTail: false }
            }
            if (hasUnloadedNewerMessages(queryClient, input.conversation_id)) {
                return { tempId: null, resetTail: true }
            }
            const temp: Message = {
                id: `temp-${++tempCounter}`,
                conversation_id: input.conversation_id,
                sender_id: myId ?? '',
                content: input.content,
                entities: input.entities ?? [],
                is_silent: input.is_silent ?? false,
                reactions: [],
                attachments: input.optimisticAttachments,
                reply_to_message_id: input.reply_to_message_id ?? null,
                is_edited: false,
                is_deleted: false,
                created_at: new Date().toISOString(),
                updated_at: null,
                pending: true,
            }
            addMessage(queryClient, temp)
            return { tempId: temp.id, resetTail: false }
        },
        onSuccess: (message, input, context) => {
            if (context.tempId) {
                replaceMessage(queryClient, context.tempId, message)
            } else if (context.resetTail && input.conversation_id) {
                void queryClient.invalidateQueries({
                    queryKey: messagesKey(input.conversation_id),
                })
            }
            onSent?.(message)
        },
        onError: (error, input, context) => {
            if (context?.tempId && input.conversation_id) {
                removeMessage(queryClient, input.conversation_id, context.tempId)
            }
            notify({
                icon: 'warn',
                title: 'Сообщение не отправлено',
                description: errorMessage(error),
            })
        },
    })
}
