import type { MessageAttachment } from '../model/types'

// читаемый размер файла: 512 Б, 14.2 КБ, 3.8 МБ
export function formatFileSize(bytes: number): string {
    if (!Number.isFinite(bytes) || bytes < 0) {
        return '0 Б'
    }
    if (bytes < 1024) {
        return `${Math.round(bytes)} Б`
    }
    const kb = bytes / 1024
    if (kb < 1024) {
        return `${kb < 10 ? kb.toFixed(1) : Math.round(kb)} КБ`
    }
    const mb = kb / 1024
    return `${mb < 10 ? mb.toFixed(1) : Math.round(mb)} МБ`
}

// короткое расширение для бейджа на карточке файла
export function fileExtension(fileName: string): string {
    const dot = fileName.lastIndexOf('.')
    if (dot <= 0 || dot === fileName.length - 1) {
        return 'FILE'
    }
    const ext = fileName
        .slice(dot + 1)
        .replace(/[^a-zA-Z0-9]/g, '')
        .toUpperCase()
    if (!ext) {
        return 'FILE'
    }
    return ext.slice(0, 4)
}

// форматирование длительности записи в мм:сс (например 0:07, 1:23)
export function formatDuration(ms: number | undefined | null): string {
    if (!ms || !Number.isFinite(ms) || ms < 0) {
        return '0:00'
    }
    const totalSec = Math.max(0, Math.round(ms / 1000))
    const mins = Math.floor(totalSec / 60)
    const secs = totalSec % 60
    return `${mins}:${secs.toString().padStart(2, '0')}`
}

// проверка, является ли вложение обычным видеофайлом (кружки рендерятся отдельным круглым плеером)
export function isVideoAttachment(att: Pick<MessageAttachment, 'kind' | 'mime_type'>): boolean {
    return att.kind === 'file' && att.mime_type.toLowerCase().startsWith('video/')
}

export function isVideoFile(file: File): boolean {
    return file.type.toLowerCase().startsWith('video/')
}

// короткое текстовое описание вложений для превью в списке чатов, цитатах, закрепах и уведомлениях
export function attachmentPreviewText(attachments?: MessageAttachment[] | null): string {
    if (!attachments || attachments.length === 0) {
        return ''
    }
    if (attachments.length === 1) {
        const only = attachments[0]!
        if (only.kind === 'voice') {
            return 'Голосовое сообщение'
        }
        if (only.kind === 'video_note') {
            return 'Видеосообщение'
        }
    }
    const images = attachments.filter((a) => a.kind === 'image')
    const videos = attachments.filter((a) => isVideoAttachment(a))
    const voices = attachments.filter((a) => a.kind === 'voice')
    const videoNotes = attachments.filter((a) => a.kind === 'video_note')
    const files = attachments.filter(
        (a) =>
            a.kind !== 'image' &&
            a.kind !== 'voice' &&
            a.kind !== 'video_note' &&
            !isVideoAttachment(a),
    )

    if (files.length === 0 && videos.length === 0 && voices.length === 0 && videoNotes.length === 0) {
        return images.length === 1 ? 'Фото' : `Альбом (${images.length} фото)`
    }
    if (images.length === 0 && files.length === 0 && voices.length === 0 && videoNotes.length === 0) {
        return videos.length === 1 ? 'Видео' : `Видео (${videos.length})`
    }
    if (images.length === 0 && videos.length === 0 && voices.length === 0 && videoNotes.length === 0) {
        return files.length === 1 ? files[0]!.file_name || 'Файл' : `Файлы (${files.length})`
    }
    return `Вложения (${attachments.length})`
}
