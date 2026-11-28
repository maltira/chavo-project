import { useCallback, useEffect, useMemo, useRef, useState } from 'react'

import {
    deletePendingAttachment,
    formatFileSize,
    isImageFile,
    isVideoFile,
    MAX_ATTACHMENTS_PER_MESSAGE,
    MAX_FILE_BYTES,
    MAX_IMAGE_BYTES,
    uploadAttachment,
} from '@/entities/message'
import type { AttachmentKind, MessageAttachment } from '@/entities/message'
import { ApiError, errorMessage } from '@/shared/api'
import { notify } from '@/shared/lib'

export interface StagedAttachment {
    localId: string
    file: File
    // исходный файл до обрезки/поворота, чтобы повторное редактирование могло сбросить правки
    originalFile: File
    kind: AttachmentKind
    previewUrl?: string
    isSpoiler: boolean
    status: 'uploading' | 'ready' | 'error'
    progress: number
    attachment?: MessageAttachment
    error?: string
}

let seq = 0

function safeCreateObjectURL(file: File): string | undefined {
    if (typeof URL === 'undefined' || typeof URL.createObjectURL !== 'function') {
        return undefined
    }
    try {
        return URL.createObjectURL(file)
    } catch {
        return undefined
    }
}

function safeRevokeObjectURL(url: string | undefined, delayMs = 0) {
    if (!url || typeof URL === 'undefined' || typeof URL.revokeObjectURL !== 'function') {
        return
    }
    if (delayMs > 0) {
        window.setTimeout(() => URL.revokeObjectURL(url), delayMs)
        return
    }
    URL.revokeObjectURL(url)
}

function isPermanentUploadError(err: unknown): boolean {
    if (!(err instanceof ApiError)) {
        return false
    }
    return err.status === 400 || err.status === 413 || err.status === 415 || err.status === 422
}

// очередь вложений в поле ввода: клиентская проверка лимитов, загрузка с прогрессом,
// повтор при временной ошибке и очистка неиспользованных вложений при удалении или размонтировании
export function useAttachmentQueue() {
    const [items, setItems] = useState<StagedAttachment[]>([])
    const itemsRef = useRef<StagedAttachment[]>([])
    const controllersRef = useRef(new Map<string, AbortController>())

    useEffect(() => {
        itemsRef.current = items
    }, [items])

    const updateItems = useCallback((updater: (prev: StagedAttachment[]) => StagedAttachment[]) => {
        setItems((prev) => {
            const next = updater(prev)
            itemsRef.current = next
            return next
        })
    }, [])

    const startUpload = useCallback(
        (localId: string, file: File, kind: AttachmentKind) => {
            const controller = new AbortController()
            controllersRef.current.set(localId, controller)

            void uploadAttachment(file, {
                kind,
                signal: controller.signal,
                onProgress: (progress) => {
                    updateItems((prev) =>
                        prev.map((item) =>
                            item.localId === localId && item.status === 'uploading'
                                ? { ...item, progress }
                                : item,
                        ),
                    )
                },
            })
                .then((attachment) => {
                    controllersRef.current.delete(localId)
                    updateItems((prev) =>
                        prev.map((item) =>
                            item.localId === localId
                                ? {
                                      ...item,
                                      status: 'ready',
                                      progress: 100,
                                      attachment,
                                      error: undefined,
                                  }
                                : item,
                        ),
                    )
                })
                .catch((err: unknown) => {
                    controllersRef.current.delete(localId)
                    if (err instanceof DOMException && err.name === 'AbortError') {
                        return
                    }
                    const message = errorMessage(err, {
                        FILE_TOO_LARGE: 'Файл превышает допустимый размер',
                        TOO_LARGE: 'Файл превышает допустимый размер',
                        ATTACHMENT_FORBIDDEN: 'Этот тип файла нельзя отправлять в целях безопасности',
                        ATTACHMENT_INVALID: 'Не удалось обработать файл',
                        UNSUPPORTED_FILE_TYPE: 'Этот тип файла нельзя отправлять в целях безопасности',
                        INVALID_IMAGE: 'Не удалось прочитать изображение',
                    })
                    // ошибки валидации (запрещённый тип, размер, битое фото) не имеет смысла повторять:
                    // сразу убираем чип, чтобы не блокировал отправку, и показываем понятное уведомление
                    if (isPermanentUploadError(err)) {
                        const failed = itemsRef.current.find((i) => i.localId === localId)
                        safeRevokeObjectURL(failed?.previewUrl)
                        updateItems((prev) => prev.filter((item) => item.localId !== localId))
                        notify({
                            icon: 'warn',
                            title: `Не удалось прикрепить «${file.name}»`,
                            description: message,
                        })
                        return
                    }
                    updateItems((prev) =>
                        prev.map((item) =>
                            item.localId === localId
                                ? { ...item, status: 'error', error: message }
                                : item,
                        ),
                    )
                })
        },
        [updateItems],
    )

    const addFiles = useCallback(
        (rawFiles: FileList | File[]) => {
            const incoming = Array.from(rawFiles)
            if (incoming.length === 0) {
                return
            }

            const remaining = MAX_ATTACHMENTS_PER_MESSAGE - itemsRef.current.length
            if (remaining <= 0) {
                notify({
                    id: 'attach-limit',
                    icon: 'warn',
                    title: `Можно прикрепить не больше ${MAX_ATTACHMENTS_PER_MESSAGE} файлов`,
                })
                return
            }

            const accepted = incoming.slice(0, remaining)
            if (incoming.length > remaining) {
                notify({
                    id: 'attach-limit',
                    icon: 'warn',
                    title: `Можно прикрепить не больше ${MAX_ATTACHMENTS_PER_MESSAGE} файлов`,
                    description: `Добавлено ${accepted.length} из ${incoming.length}`,
                })
            }

            const toAdd: StagedAttachment[] = []
            for (const file of accepted) {
                if (file.size === 0) {
                    notify({
                        icon: 'warn',
                        title: `Файл «${file.name}» пустой`,
                    })
                    continue
                }
                const kind: AttachmentKind = isImageFile(file) ? 'image' : 'file'
                const maxBytes = kind === 'image' ? MAX_IMAGE_BYTES : MAX_FILE_BYTES
                if (file.size > maxBytes) {
                    notify({
                        icon: 'warn',
                        title: `Файл «${file.name}» слишком большой`,
                        description: `Максимум для ${kind === 'image' ? 'фото' : 'файла'} - ${formatFileSize(maxBytes)}`,
                    })
                    continue
                }
                const localId = `att-${++seq}`
                toAdd.push({
                    localId,
                    file,
                    originalFile: file,
                    kind,
                    previewUrl: kind === 'image' ? safeCreateObjectURL(file) : undefined,
                    isSpoiler: false,
                    status: 'uploading',
                    progress: 0,
                })
            }

            if (toAdd.length === 0) {
                return
            }

            updateItems((prev) => [...prev, ...toAdd])
            for (const item of toAdd) {
                startUpload(item.localId, item.file, item.kind)
            }
        },
        [startUpload, updateItems],
    )

    const remove = useCallback(
        (localId: string) => {
            const controller = controllersRef.current.get(localId)
            if (controller) {
                controller.abort()
                controllersRef.current.delete(localId)
            }
            const target = itemsRef.current.find((i) => i.localId === localId)
            if (target) {
                // откладываем освобождение blob URL, чтобы миниатюра не мигнула во время сворачивания панели
                safeRevokeObjectURL(target.previewUrl, 350)
                if (target.attachment) {
                    void deletePendingAttachment(target.attachment.id).catch(() => {})
                }
            }
            updateItems((prev) => prev.filter((item) => item.localId !== localId))
        },
        [updateItems],
    )

    const retry = useCallback(
        (localId: string) => {
            const target = itemsRef.current.find((i) => i.localId === localId)
            if (!target || target.status !== 'error') {
                return
            }
            updateItems((prev) =>
                prev.map((item) =>
                    item.localId === localId
                        ? { ...item, status: 'uploading', progress: 0, error: undefined }
                        : item,
                ),
            )
            startUpload(target.localId, target.file, target.kind)
        },
        [startUpload, updateItems],
    )

    const toggleSpoiler = useCallback(
        (localId: string, nextValue?: boolean) => {
            updateItems((prev) =>
                prev.map((item) =>
                    item.localId === localId && (item.kind === 'image' || isVideoFile(item.file))
                        ? { ...item, isSpoiler: nextValue ?? !item.isSpoiler }
                        : item,
                ),
            )
        },
        [updateItems],
    )

    // заменяет файл изображения после обрезки/поворота и перезагружает его на сервер
    const replaceImageFile = useCallback(
        (localId: string, nextFile: File, isSpoiler?: boolean) => {
            const target = itemsRef.current.find((i) => i.localId === localId)
            if (!target || target.kind !== 'image') {
                return
            }
            const controller = controllersRef.current.get(localId)
            if (controller) {
                controller.abort()
                controllersRef.current.delete(localId)
            }
            safeRevokeObjectURL(target.previewUrl)
            if (target.attachment) {
                void deletePendingAttachment(target.attachment.id).catch(() => {})
            }
            const nextPreview = safeCreateObjectURL(nextFile)
            updateItems((prev) =>
                prev.map((item) =>
                    item.localId === localId
                        ? {
                              ...item,
                              file: nextFile,
                              previewUrl: nextPreview,
                              isSpoiler: isSpoiler ?? item.isSpoiler,
                              status: 'uploading',
                              progress: 0,
                              attachment: undefined,
                              error: undefined,
                          }
                        : item,
                ),
            )
            startUpload(localId, nextFile, 'image')
        },
        [startUpload, updateItems],
    )

    // забирает готовые вложения при отправке сообщения (без удаления на сервере)
    const consume = useCallback((): {
        attachments: MessageAttachment[]
        spoilerIds: string[]
    } => {
        const ready: MessageAttachment[] = []
        const spoilerIds: string[] = []
        for (const item of itemsRef.current) {
            // откладываем освобождение blob URL на время анимации закрытия ленты вложений
            safeRevokeObjectURL(item.previewUrl, 350)
            if (item.attachment) {
                const att: MessageAttachment = item.isSpoiler
                    ? { ...item.attachment, is_spoiler: true }
                    : item.attachment
                ready.push(att)
                if (item.isSpoiler) {
                    spoilerIds.push(att.id)
                }
            }
        }
        itemsRef.current = []
        setItems([])
        return { attachments: ready, spoilerIds }
    }, [])

    // при уходе из чата или размонтировании отменяем активные загрузки и чистим неиспользованные файлы
    useEffect(
        () => () => {
            for (const controller of controllersRef.current.values()) {
                controller.abort()
            }
            controllersRef.current.clear()
            for (const item of itemsRef.current) {
                safeRevokeObjectURL(item.previewUrl)
                if (item.attachment) {
                    void deletePendingAttachment(item.attachment.id).catch(() => {})
                }
            }
        },
        [],
    )

    const readyAttachments = useMemo(
        () =>
            items
                .filter((i) => i.status === 'ready' && i.attachment)
                .map((i) => i.attachment!),
        [items],
    )

    const hasUploading = items.some((i) => i.status === 'uploading')
    const hasError = items.some((i) => i.status === 'error')
    const canAddMore = items.length < MAX_ATTACHMENTS_PER_MESSAGE

    return {
        items,
        readyAttachments,
        hasUploading,
        hasError,
        canAddMore,
        addFiles,
        remove,
        retry,
        toggleSpoiler,
        replaceImageFile,
        consume,
    }
}
