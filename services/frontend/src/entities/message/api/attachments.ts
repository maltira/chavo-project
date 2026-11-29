import { ApiError, getAccessToken, refreshAccessToken, request } from '@/shared/api'
import type { ErrorResponse } from '@/shared/api'

import type {
    AttachmentKind,
    ConversationAttachmentsPage,
    MessageAttachment,
} from '../model/types'

export const MAX_ATTACHMENTS_PER_MESSAGE = 10
export const MAX_IMAGE_BYTES = 10 * 1024 * 1024
export const MAX_FILE_BYTES = 25 * 1024 * 1024

const IMAGE_TYPES = new Set(['image/jpeg', 'image/png', 'image/gif', 'image/webp'])

// поддерживаемые типы изображений для показа в виде фото/альбома (SVG исключён из-за XSS)
export function isImageFile(file: File): boolean {
    return IMAGE_TYPES.has(file.type.toLowerCase())
}

export interface UploadAttachmentOptions {
    kind?: AttachmentKind
    durationMs?: number
    waveform?: number[]
    onProgress?: (percent: number) => void
    signal?: AbortSignal
}

function sendAttachmentXHR(
    form: FormData,
    token: string | null,
    onProgress?: (percent: number) => void,
    signal?: AbortSignal,
): Promise<{ status: number; responseText: string }> {
    return new Promise((resolve, reject) => {
        const xhr = new XMLHttpRequest()
        xhr.open('POST', '/api/media/attachments')
        if (token) {
            xhr.setRequestHeader('Authorization', `Bearer ${token}`)
        }

        const onAbort = () => xhr.abort()
        if (signal) {
            if (signal.aborted) {
                reject(new DOMException('Загрузка отменена', 'AbortError'))
                return
            }
            signal.addEventListener('abort', onAbort, { once: true })
        }

        const cleanup = () => {
            if (signal) {
                signal.removeEventListener('abort', onAbort)
            }
        }

        xhr.upload.onprogress = (event) => {
            if (event.lengthComputable && event.total > 0) {
                onProgress?.(Math.min(99, Math.round((event.loaded / event.total) * 100)))
            }
        }

        xhr.onload = () => {
            cleanup()
            resolve({ status: xhr.status, responseText: xhr.responseText })
        }

        xhr.onerror = () => {
            cleanup()
            reject(
                new ApiError(
                    0,
                    'Не удалось загрузить файл, проверьте соединение',
                    'NETWORK_ERROR',
                ),
            )
        }

        xhr.onabort = () => {
            cleanup()
            reject(new DOMException('Загрузка отменена', 'AbortError'))
        }

        xhr.send(form)
    })
}

function parseError(status: number, body: string): ApiError {
    let message = 'Не удалось загрузить файл'
    let reason: string | undefined
    try {
        const data = JSON.parse(body) as ErrorResponse
        if (data.error) {
            message = data.error
        }
        reason = data.reason
    } catch {
        // тело не JSON (например 413 от nginx)
        if (status === 413) {
            message = 'Файл слишком большой'
            reason = 'FILE_TOO_LARGE'
        }
    }
    return new ApiError(status, message, reason)
}

// загрузка фото или файла с прогрессом; при 401 один раз обновляет токен и повторяет запрос
export async function uploadAttachment(
    file: File,
    options: UploadAttachmentOptions = {},
): Promise<MessageAttachment> {
    const buildForm = () => {
        const form = new FormData()
        form.append('file', file)
        if (options.kind) {
            form.append('kind', options.kind)
        }
        if (options.durationMs !== undefined && Number.isFinite(options.durationMs)) {
            form.append('duration_ms', String(Math.max(0, Math.round(options.durationMs))))
        }
        if (options.waveform && options.waveform.length > 0) {
            form.append('waveform', JSON.stringify(options.waveform))
        }
        return form
    }

    let res = await sendAttachmentXHR(
        buildForm(),
        getAccessToken(),
        options.onProgress,
        options.signal,
    )

    if (res.status === 401) {
        const refreshed = await refreshAccessToken()
        if (refreshed.status === 'ok') {
            res = await sendAttachmentXHR(
                buildForm(),
                refreshed.token,
                options.onProgress,
                options.signal,
            )
        }
    }

    if (res.status < 200 || res.status >= 300) {
        throw parseError(res.status, res.responseText)
    }

    options.onProgress?.(100)
    return JSON.parse(res.responseText) as MessageAttachment
}

// удаление ещё не отправленного вложения (когда пользователь нажал × до отправки сообщения)
export function deletePendingAttachment(id: string): Promise<void> {
    return request<void>(`/media/attachments/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

export const CONVERSATION_ATTACHMENTS_PAGE = 40

// список вложений чата (новые сверху) с фильтром по типу и keyset-пагинацией
export function getConversationAttachments(
    conversationId: string,
    options: { kind?: AttachmentKind; before?: string; limit?: number } = {},
): Promise<ConversationAttachmentsPage> {
    const params = new URLSearchParams({
        limit: String(options.limit ?? CONVERSATION_ATTACHMENTS_PAGE),
    })
    if (options.kind) {
        params.set('kind', options.kind)
    }
    if (options.before) {
        params.set('before', options.before)
    }
    return request<ConversationAttachmentsPage>(
        `/conversations/${encodeURIComponent(conversationId)}/attachments?${params}`,
    )
}
