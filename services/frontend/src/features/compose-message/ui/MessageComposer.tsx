import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { ChangeEvent, KeyboardEvent, ReactNode } from 'react'

import { searchMembers, sendTyping, TYPING_SEND_INTERVAL_MS } from '@/entities/conversation'
import {
    attachmentPreviewText,
    fileExtension,
    formatFileSize,
    getDraft,
    getLinkPreview,
    isVideoFile,
    MAX_MESSAGE_LENGTH,
    uploadAttachment,
    useDrafts,
} from '@/entities/message'
import type { Message } from '@/entities/message'
import { useFavoriteEmojis, UserAvatar } from '@/entities/user'
import type { Profile } from '@/entities/user'
import { errorMessage } from '@/shared/api'
import {
    cn,
    extractFirstUrl,
    notify,
    sameValue,
    trimValue,
    useDebouncedValue,
    useDismiss,
} from '@/shared/lib'
import type { RichValue } from '@/shared/lib'
import { EmojiPicker, Icon, IconButton, PhotoViewer, RichEditor } from '@/shared/ui'
import type { RichEditorHandle, ViewerPhoto } from '@/shared/ui'

import { useAttachmentQueue } from '../model/useAttachmentQueue'
import { useEditMessage } from '../model/useEditMessage'
import { useMediaRecorder } from '../model/useMediaRecorder'
import type { RecordedMedia } from '../model/useMediaRecorder'
import { useSendMessage } from '../model/useSendMessage'
import styles from './MessageComposer.module.scss'
import { PhotoEditorModal } from './PhotoEditorModal'
import { VideoNoteRecorder } from './VideoNoteRecorder'
import { VoiceRecorderBar } from './VoiceRecorderBar'

export interface ReplyTarget {
    id: string
    author: string
    text: string
}

export interface DroppedFilesBatch {
    id: number
    files: File[]
}

interface Props {
    // куда писать: существующий чат или человек, с которым чата ещё нет
    conversationId?: string
    recipientId?: string
    myId: string | undefined
    // в группах работает автодополнение упоминаний по @
    isGroup?: boolean
    // сервер принял сообщение (для нового чата - в нём уже есть conversation_id)
    onSent?: (message: Message) => void
    replyTo?: ReplyTarget | null
    // редактируемое сообщение; при смене родитель пересоздаёт компонент через key
    editing?: Message | null
    // файлы, перетащенные в окно чата (drag-and-drop)
    droppedFiles?: DroppedFilesBatch | null
    onCancel: () => void
}

const EMPTY: RichValue = { text: '', entities: [] }
const SEND_LONG_PRESS_MS = 450
const TRAY_CLOSE_MS = 250
const MENTION_TRIGGER_RE = /(?:^|[\s([{"'«])@([a-zA-Z0-9_а-яА-ЯёЁ.-]{0,32})$/
const MAX_MENTION_SUGGESTIONS = 6

interface ComposerTrayProps<T> {
    value: T | null
    render: (value: T) => ReactNode
}

// плавное выкатывание плашки над полем ввода без резких скачков списка сообщений
function ComposerTray<T>({ value, render }: ComposerTrayProps<T>) {
    const open = value !== null
    // удерживаем последнее содержимое на время сворачивания, чтобы высота сжималась плавно
    const [retained, setRetained] = useState<T | null>(value)
    if (value !== null && value !== retained) {
        setRetained(value)
    }

    useEffect(() => {
        if (open || retained === null) {
            return
        }
        const timer = window.setTimeout(() => {
            setRetained(null)
        }, TRAY_CLOSE_MS)
        return () => window.clearTimeout(timer)
    }, [open, retained])

    const displayed = value ?? retained

    return (
        <div
            className={styles.tray}
            data-open={open ? 'true' : 'false'}
            aria-hidden={!open || undefined}
            onTransitionEnd={(event) => {
                if (
                    !open &&
                    event.target === event.currentTarget &&
                    event.propertyName === 'grid-template-rows'
                ) {
                    setRetained(null)
                }
            }}
        >
            <div className={styles.trayClip}>
                <div className={styles.traySlide}>
                    {displayed !== null ? render(displayed) : null}
                </div>
            </div>
        </div>
    )
}

interface MentionQuery {
    start: number
    end: number
    query: string
}

function detectMention(text: string, caret: number | null): MentionQuery | null {
    if (caret === null || caret <= 0) {
        return null
    }
    const before = text.slice(0, caret)
    const match = MENTION_TRIGGER_RE.exec(before)
    if (!match) {
        return null
    }
    const query = match[1] ?? ''
    const start = caret - query.length - 1
    return { start, end: caret, query }
}

// текст и форматирование сообщения, которое правят
function valueOf(message: Message | null | undefined): RichValue {
    return { text: message?.content ?? '', entities: message?.entities ?? [] }
}

// сохранённый черновик чата
function draftValue(chatKey: string | undefined): RichValue {
    const draft = getDraft(chatKey)
    return draft ? { text: draft.text, entities: draft.entities } : EMPTY
}

// поле ввода сообщения: отправка, ответ, редактирование, расширенное форматирование, упоминания @ в группах
// и превью ссылок перед отправкой
export function MessageComposer({
    conversationId,
    recipientId,
    myId,
    isGroup = false,
    onSent,
    replyTo,
    editing,
    droppedFiles,
    onCancel,
}: Props) {
    const draftKey = conversationId ?? (recipientId ? `new:${recipientId}` : undefined)
    const setDraft = useDrafts((state) => state.setDraft)
    const clearDraft = useDrafts((state) => state.clearDraft)
    const [initial] = useState<RichValue>(() =>
        editing ? valueOf(editing) : draftValue(draftKey),
    )
    const [value, setValue] = useState<RichValue>(initial)
    const valueRef = useRef(value)
    const editorRef = useRef<RichEditorHandle>(null)
    const fileInputRef = useRef<HTMLInputElement>(null)
    const send = useSendMessage(myId, onSent)
    const attachments = useAttachmentQueue()
    const [previewPhotoId, setPreviewPhotoId] = useState<string | null>(null)
    const [editingPhotoId, setEditingPhotoId] = useState<string | null>(null)

    const handleRecordedMedia = useCallback(
        async (recorded: RecordedMedia) => {
            try {
                const uploaded = await uploadAttachment(recorded.file, {
                    kind: recorded.kind,
                    durationMs: recorded.durationMs,
                    waveform: recorded.waveform,
                })
                send.mutate({
                    ...(conversationId
                        ? { conversation_id: conversationId }
                        : { recipient_id: recipientId }),
                    content: '',
                    attachment_ids: [uploaded.id],
                    optimisticAttachments: [uploaded],
                    reply_to_message_id: replyTo?.id ?? null,
                })
                if (replyTo) {
                    onCancel()
                }
            } catch (err) {
                notify({
                    id: 'record-upload-error',
                    icon: 'warn',
                    title: errorMessage(err, {
                        TOO_LARGE: 'Запись слишком большая',
                        ATTACHMENT_TYPE_FORBIDDEN: 'Формат записи не поддерживается сервером',
                    }),
                })
            }
        },
        [conversationId, recipientId, replyTo, onCancel, send],
    )
    const recorder = useMediaRecorder(handleRecordedMedia)

    // Esc отменяет активную запись голосового или видеокружка
    useEffect(() => {
        if (recorder.mode === 'idle') {
            return
        }
        const onKeyDown = (event: globalThis.KeyboardEvent) => {
            if (event.key === 'Escape') {
                event.preventDefault()
                recorder.cancel()
            }
        }
        window.addEventListener('keydown', onKeyDown)
        return () => window.removeEventListener('keydown', onKeyDown)
    }, [recorder])

    // файлы, перетащенные в окно чата, попадают в ту же очередь загрузки
    const lastDropIdRef = useRef<number | null>(null)
    useEffect(() => {
        if (!editing && droppedFiles && droppedFiles.id !== lastDropIdRef.current) {
            lastDropIdRef.current = droppedFiles.id
            attachments.addFiles(droppedFiles.files)
        }
    }, [droppedFiles, editing, attachments])

    // панель эмодзи: кнопка и панель - одна область, клик вне неё и Esc закрывают панель
    const [emojiOpen, setEmojiOpen] = useState(false)
    const emojiRef = useRef<HTMLDivElement>(null)
    const closeEmoji = useCallback(() => setEmojiOpen(false), [setEmojiOpen])
    useDismiss(emojiOpen, emojiRef, closeEmoji)
    const favorites = useFavoriteEmojis(emojiOpen)

    // меню «Отправить без звука» по правому клику или долгому нажатию на кнопку отправки
    const [silentMenuOpen, setSilentMenuOpen] = useState(false)
    const sendWrapRef = useRef<HTMLDivElement>(null)
    const closeSilentMenu = useCallback(() => setSilentMenuOpen(false), [setSilentMenuOpen])
    useDismiss(silentMenuOpen, sendWrapRef, closeSilentMenu)
    const sendPressTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
    const suppressClickRef = useRef(false)
    const lastTypingRef = useRef(0)

    // автодополнение упоминаний по @ в группах: серверный поиск по всему составу (до 5000 участников)
    const [mention, setMention] = useState<(MentionQuery & { index: number }) | null>(null)
    const debouncedMentionQuery = useDebouncedValue(mention ? mention.query.trim() : null, 120)
    const mentionQuery = useQuery({
        queryKey: ['member-search', conversationId, debouncedMentionQuery],
        queryFn: () =>
            searchMembers(conversationId!, debouncedMentionQuery!, MAX_MENTION_SUGGESTIONS, true),
        enabled: isGroup && !!conversationId && !!mention && debouncedMentionQuery !== null,
        staleTime: 30_000,
        placeholderData: keepPreviousData,
    })
    const mentionSuggestions = useMemo<Profile[]>(
        () =>
            mention
                ? (mentionQuery.data ?? []).filter((p) => !p.is_deleted && p.user_id !== myId)
                : [],
        [mention, mentionQuery.data, myId],
    )

    // живое превью первой ссылки в сообщении с возможностью скрыть его перед отправкой
    const activeUrl = useMemo(() => extractFirstUrl(value), [value])
    const debouncedUrl = useDebouncedValue(activeUrl, 350)
    const [dismissedUrl, setDismissedUrl] = useState<string | null>(() =>
        editing && !editing.link_preview ? extractFirstUrl(valueOf(editing)) : null,
    )
    const previewDisabled = !!activeUrl && dismissedUrl === activeUrl
    const previewQuery = useQuery({
        queryKey: ['link-preview', debouncedUrl],
        queryFn: () => getLinkPreview(debouncedUrl!),
        enabled: !!debouncedUrl && dismissedUrl !== debouncedUrl,
        staleTime: 10 * 60_000,
        retry: false,
    })
    const existingPreview =
        editing?.link_preview && editing.link_preview.url === activeUrl
            ? editing.link_preview
            : null
    const preview =
        !previewDisabled && debouncedUrl === activeUrl
            ? (previewQuery.data ?? existingPreview)
            : null

    function clearSendLongPress() {
        if (sendPressTimerRef.current !== null) {
            clearTimeout(sendPressTimerRef.current)
            sendPressTimerRef.current = null
        }
    }

    useEffect(() => clearSendLongPress, [])

    // при изменении ответа синхронизируем черновик (после первого рендера, чтобы не писать пустой)
    const replyMountedRef = useRef(false)
    useEffect(() => {
        if (!replyMountedRef.current) {
            replyMountedRef.current = true
            return
        }
        if (!editing && draftKey) {
            setDraft(draftKey, {
                text: valueRef.current.text,
                entities: valueRef.current.entities,
                replyTo: replyTo ?? null,
            })
        }
    }, [replyTo, editing, draftKey, setDraft])

    function handleChange(next: RichValue) {
        valueRef.current = next
        setValue(next)
        if (!editing && draftKey) {
            setDraft(draftKey, {
                text: next.text,
                entities: next.entities,
                replyTo: replyTo ?? null,
            })
        }
        if (!editing && conversationId && next.text.trim().length > 0) {
            const now = Date.now()
            if (now - lastTypingRef.current >= TYPING_SEND_INTERVAL_MS) {
                lastTypingRef.current = now
                sendTyping(conversationId)
            }
        }
    }

    const handleCaretChange = useCallback(
        (val: RichValue, caret: number | null) => {
            if (!isGroup) {
                return
            }
            const next = detectMention(val.text, caret)
            setMention((prev) => {
                if (!next) {
                    return prev ? null : prev
                }
                if (
                    prev &&
                    prev.start === next.start &&
                    prev.end === next.end &&
                    prev.query === next.query
                ) {
                    return prev
                }
                return { ...next, index: 0 }
            })
        },
        [isGroup, setMention],
    )

    function pickMention(profile: Profile) {
        if (!mention) {
            return
        }
        const label = `@${profile.username || profile.display_name}`
        editorRef.current?.insertMention(mention.start, mention.end, label, profile.user_id)
        setMention(null)
    }

    function handleSpecialKeyDown(event: KeyboardEvent<HTMLDivElement>): boolean {
        if (!mention || mentionSuggestions.length === 0) {
            return false
        }
        if (event.key === 'ArrowDown') {
            event.preventDefault()
            setMention((prev) =>
                prev ? { ...prev, index: (prev.index + 1) % mentionSuggestions.length } : prev,
            )
            return true
        }
        if (event.key === 'ArrowUp') {
            event.preventDefault()
            setMention((prev) =>
                prev
                    ? {
                          ...prev,
                          index:
                              (prev.index - 1 + mentionSuggestions.length) %
                              mentionSuggestions.length,
                      }
                    : prev,
            )
            return true
        }
        if (event.key === 'Enter' || event.key === 'Tab') {
            event.preventDefault()
            const chosen = mentionSuggestions[mention.index % mentionSuggestions.length]
            if (chosen) {
                pickMention(chosen)
            }
            return true
        }
        if (event.key === 'Escape') {
            event.preventDefault()
            setMention(null)
            return true
        }
        return false
    }

    // при открытии чата фокуса нет - пользователь сам нажмёт на поле;
    // при редактировании - фокус и курсор в конце текста
    const editingId = editing?.id
    useEffect(() => {
        if (editingId) {
            editorRef.current?.focus()
            const edited = valueOf(editing)
            editorRef.current?.setValue(edited)
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps -- содержимое берётся при смене сообщения
    }, [editingId])

    // выбрали сообщение для ответа - курсор сразу в поле, можно печатать
    const replyId = replyTo?.id
    useEffect(() => {
        if (replyId) {
            editorRef.current?.focus()
        }
    }, [replyId])
    const edit = useEditMessage()

    const trimmed = trimValue(value)
    const editingHasAttachments = (editing?.attachments?.length ?? 0) > 0
    const previewChanged =
        !!editing && Boolean(editing.link_preview) === previewDisabled && !!activeUrl
    const hasReadyAttachments = attachments.readyAttachments.length > 0
    const canSubmit = editing
        ? (trimmed.text.length > 0 || editingHasAttachments) &&
          (!sameValue(trimmed, trimValue(valueOf(editing))) || previewChanged)
        : !attachments.hasUploading &&
          !attachments.hasError &&
          (trimmed.text.length > 0 || hasReadyAttachments)

    function handleFileInputChange(event: ChangeEvent<HTMLInputElement>) {
        if (event.target.files && event.target.files.length > 0) {
            attachments.addFiles(event.target.files)
        }
        // сбрасываем значение, чтобы можно было повторно выбрать тот же файл
        event.target.value = ''
    }

    function submit(silent = false) {
        if (!canSubmit) {
            return
        }
        setSilentMenuOpen(false)
        setMention(null)
        if (editing) {
            edit.mutate({
                id: editing.id,
                content: trimmed.text,
                entities: trimmed.entities,
                ...(previewDisabled ? { disable_link_preview: true } : {}),
            })
            onCancel()
            return
        }
        lastTypingRef.current = 0
        setPreviewPhotoId(null)
        setEditingPhotoId(null)
        const { attachments: sentAttachments, spoilerIds } = attachments.consume()
        send.mutate({
            ...(conversationId
                ? { conversation_id: conversationId }
                : { recipient_id: recipientId }),
            content: trimmed.text,
            ...(trimmed.entities.length > 0 ? { entities: trimmed.entities } : {}),
            ...(silent ? { is_silent: true } : {}),
            ...(previewDisabled ? { disable_link_preview: true } : {}),
            ...(sentAttachments.length > 0
                ? {
                      attachment_ids: sentAttachments.map((a) => a.id),
                      ...(spoilerIds.length > 0 ? { spoiler_attachment_ids: spoilerIds } : {}),
                      optimisticAttachments: sentAttachments,
                  }
                : {}),
            reply_to_message_id: replyTo?.id ?? null,
        })
        // поле и черновик очищаются, форматирование сбрасывается
        if (draftKey) {
            clearDraft(draftKey)
        }
        setDismissedUrl(null)
        valueRef.current = EMPTY
        editorRef.current?.setValue(EMPTY)
        onCancel()
    }

    // эмодзи встаёт в позицию курсора (или заменяет выделенное). После выбора с клавиатуры фокус остаётся
    // в панели, чтобы можно было выбрать следующий; после выбора мышью - в поле, чтобы печатать дальше
    function insertEmoji(emoji: string, options?: { keyboard: boolean }) {
        const active = document.activeElement as HTMLElement | null
        editorRef.current?.insertText(emoji)
        if (options?.keyboard) {
            active?.focus()
        }
    }

    const stagedViewerPhotos: ViewerPhoto[] = attachments.items
        .filter((i) => i.kind === 'image' && (i.previewUrl || i.attachment?.url))
        .map((i) => ({
            id: i.localId,
            src: i.previewUrl ?? i.attachment!.thumb_url ?? i.attachment!.url,
            fullSrc: i.attachment?.url ?? i.previewUrl,
            downloadUrl: i.attachment?.download_url ?? i.previewUrl,
            fileName: i.file.name,
        }))

    const replyAuthorName = replyTo?.author ?? null
    const replyText = replyTo?.text ?? null
    const context = useMemo(
        () =>
            editing
                ? {
                      isEditing: true,
                      title: 'Редактирование',
                      text: editing.content?.trim() || attachmentPreviewText(editing.attachments),
                  }
                : replyAuthorName !== null && replyText !== null
                  ? { isEditing: false, title: `${replyAuthorName}:`, text: replyText }
                  : null,
        [editing, replyAuthorName, replyText],
    )
    const visibleAttachments =
        !editing && attachments.items.length > 0 ? attachments.items : null

    return (
        <div className={styles.root}>
            {mention && mentionSuggestions.length > 0 && (
                <div
                    role="listbox"
                    aria-label="Упомянуть участника"
                    className={styles.mentions}
                    onMouseDown={(event) => event.preventDefault()}
                >
                    {mentionSuggestions.map((profile, idx) => {
                        const selected = idx === mention.index % mentionSuggestions.length
                        return (
                            <button
                                key={profile.user_id}
                                type="button"
                                role="option"
                                aria-selected={selected}
                                className={cn(
                                    styles.mentionItem,
                                    selected && styles.mentionItemActive,
                                )}
                                onClick={() => pickMention(profile)}
                            >
                                <UserAvatar
                                    src={profile.avatar_url}
                                    shape={profile.avatar_shape}
                                    size={28}
                                />
                                <span className={styles.mentionName}>{profile.display_name}</span>
                                {profile.username && (
                                    <span className={styles.mentionUsername}>
                                        @{profile.username}
                                    </span>
                                )}
                            </button>
                        )
                    })}
                </div>
            )}

            {preview && (
                <div className={styles.linkPreview} aria-label="Превью ссылки">
                    <span className={styles.linkPreviewBar} aria-hidden="true" />
                    <div className={styles.linkPreviewTexts}>
                        {preview.site_name && (
                            <span className={styles.linkPreviewSite}>{preview.site_name}</span>
                        )}
                        <span className={styles.linkPreviewTitle}>
                            {preview.title ?? preview.url}
                        </span>
                        {preview.description && (
                            <span className={styles.linkPreviewDesc}>{preview.description}</span>
                        )}
                    </div>
                    {preview.image_url && (
                        <img
                            src={preview.image_url}
                            alt=""
                            className={styles.linkPreviewThumb}
                            loading="lazy"
                        />
                    )}
                    <button
                        type="button"
                        className={styles.contextClose}
                        aria-label="Скрыть превью ссылки"
                        onClick={() => setDismissedUrl(activeUrl)}
                    >
                        <Icon name="close" size={18} color="inherit" />
                    </button>
                </div>
            )}

            <ComposerTray
                value={context}
                render={(ctx) => (
                    <div className={styles.context}>
                        {ctx.isEditing && (
                            <Icon name="edit" size={18} color="var(--color-accent)" />
                        )}
                        <span className={styles.contextTitle}>{ctx.title}</span>
                        <span className={styles.contextText}>{ctx.text}</span>
                        <button
                            type="button"
                            className={styles.contextClose}
                            aria-label={
                                ctx.isEditing ? 'Отменить редактирование' : 'Отменить ответ'
                            }
                            onClick={onCancel}
                        >
                            <Icon name="close" size={18} color="inherit" />
                        </button>
                    </div>
                )}
            />

            <ComposerTray
                value={visibleAttachments}
                render={(items) => (
                    <div className={styles.attachments} aria-label="Прикреплённые файлы">
                        {items.map((item) =>
                        item.kind === 'image' ? (
                            <div
                                key={item.localId}
                                className={cn(
                                    styles.attachPhoto,
                                    item.status === 'error' && styles.attachError,
                                )}
                                title={item.status === 'error' ? item.error : undefined}
                            >
                                <button
                                    type="button"
                                    className={styles.attachPhotoTrigger}
                                    title={
                                        item.status === 'error'
                                            ? (item.error ?? 'Повторить загрузку')
                                            : item.file.name
                                    }
                                    aria-label={
                                        item.status === 'error'
                                            ? `Повторить загрузку ${item.file.name}`
                                            : `Просмотреть ${item.file.name}`
                                    }
                                    onClick={() => {
                                        if (item.status === 'error') {
                                            attachments.retry(item.localId)
                                        } else if (item.previewUrl || item.attachment?.url) {
                                            setPreviewPhotoId(item.localId)
                                        }
                                    }}
                                >
                                    <span className={styles.attachPhotoThumb}>
                                        {item.previewUrl ? (
                                            <img
                                                src={item.previewUrl}
                                                alt={item.file.name}
                                                className={cn(
                                                    styles.attachPhotoImg,
                                                    item.isSpoiler && styles.attachPhotoImgSpoiler,
                                                )}
                                            />
                                        ) : (
                                            <span className={styles.attachPhotoFallback}>IMG</span>
                                        )}
                                        {item.isSpoiler && item.status !== 'uploading' && (
                                            <span
                                                className={styles.attachSpoilerBadge}
                                                aria-hidden="true"
                                            >
                                                <Icon name="eye-closed" size={16} color="#fff" />
                                            </span>
                                        )}
                                        {item.status === 'uploading' && (
                                            <span
                                                className={styles.attachOverlay}
                                                aria-label={`Загрузка ${item.progress}%`}
                                            >
                                                {item.progress}%
                                            </span>
                                        )}
                                    </span>
                                    <span className={styles.attachPhotoMeta}>
                                        <span className={styles.attachPhotoName}>
                                            {item.file.name}
                                        </span>
                                        {item.status === 'error' && (
                                            <span className={styles.attachErrorText}>
                                                Не загружен
                                            </span>
                                        )}
                                    </span>
                                </button>
                                <button
                                    type="button"
                                    className={cn(
                                        styles.attachActionBtn,
                                        item.isSpoiler && styles.attachActionActive,
                                    )}
                                    title={
                                        item.isSpoiler
                                            ? 'Убрать спойлер'
                                            : 'Скрыть под спойлером'
                                    }
                                    aria-label={
                                        item.isSpoiler
                                            ? `Убрать спойлер с ${item.file.name}`
                                            : `Скрыть под спойлером ${item.file.name}`
                                    }
                                    aria-pressed={item.isSpoiler}
                                    onClick={() => attachments.toggleSpoiler(item.localId)}
                                >
                                    <Icon
                                        name={item.isSpoiler ? 'eye-closed' : 'eye-open'}
                                        size={16}
                                        color="currentColor"
                                    />
                                </button>
                                <button
                                    type="button"
                                    className={styles.attachActionBtn}
                                    title="Редактировать фото"
                                    aria-label={`Редактировать ${item.file.name}`}
                                    onClick={() => setEditingPhotoId(item.localId)}
                                >
                                    <Icon name="edit" size={15} color="currentColor" />
                                </button>
                                {item.status === 'error' && (
                                    <button
                                        type="button"
                                        className={styles.attachRetryBtn}
                                        title="Повторить загрузку"
                                        aria-label={`Повторить загрузку ${item.file.name}`}
                                        onClick={() => attachments.retry(item.localId)}
                                    >
                                        <Icon name="reload" size={16} color="currentColor" />
                                    </button>
                                )}
                                <button
                                    type="button"
                                    className={styles.attachActionBtn}
                                    aria-label={`Убрать ${item.file.name}`}
                                    onClick={() => attachments.remove(item.localId)}
                                >
                                    <Icon name="close" size={16} color="currentColor" />
                                </button>
                            </div>
                        ) : (
                            <div
                                key={item.localId}
                                className={cn(
                                    styles.attachFile,
                                    item.status === 'error' && styles.attachError,
                                )}
                                title={item.status === 'error' ? item.error : undefined}
                            >
                                <span className={styles.attachFileBadge}>
                                    {fileExtension(item.file.name)}
                                </span>
                                <div className={styles.attachFileMeta}>
                                    <span className={styles.attachFileName}>{item.file.name}</span>
                                    <span
                                        className={cn(
                                            styles.attachFileInfo,
                                            item.status === 'error' && styles.attachErrorText,
                                        )}
                                    >
                                        {item.status === 'uploading'
                                            ? `Загрузка ${item.progress}%`
                                            : item.status === 'error'
                                              ? 'Не загружен'
                                              : item.isSpoiler
                                                ? `${formatFileSize(item.file.size)} · Спойлер`
                                                : formatFileSize(item.file.size)}
                                    </span>
                                </div>
                                {isVideoFile(item.file) && (
                                    <button
                                        type="button"
                                        className={cn(
                                            styles.attachActionBtn,
                                            item.isSpoiler && styles.attachActionActive,
                                        )}
                                        title={
                                            item.isSpoiler
                                                ? 'Убрать спойлер'
                                                : 'Скрыть под спойлером'
                                        }
                                        aria-label={
                                            item.isSpoiler
                                                ? `Убрать спойлер с ${item.file.name}`
                                                : `Скрыть под спойлером ${item.file.name}`
                                        }
                                        aria-pressed={item.isSpoiler}
                                        onClick={() => attachments.toggleSpoiler(item.localId)}
                                    >
                                        <Icon
                                            name={item.isSpoiler ? 'eye-closed' : 'eye-open'}
                                            size={16}
                                            color="currentColor"
                                        />
                                    </button>
                                )}
                                {item.status === 'error' && (
                                    <button
                                        type="button"
                                        className={styles.attachRetryBtn}
                                        title="Повторить загрузку"
                                        aria-label={`Повторить загрузку ${item.file.name}`}
                                        onClick={() => attachments.retry(item.localId)}
                                    >
                                        <Icon name="reload" size={16} color="currentColor" />
                                    </button>
                                )}
                                <button
                                    type="button"
                                    className={styles.attachActionBtn}
                                    aria-label={`Убрать ${item.file.name}`}
                                    onClick={() => attachments.remove(item.localId)}
                                >
                                    <Icon name="close" size={16} color="currentColor" />
                                </button>
                                </div>
                            ),
                        )}
                    </div>
                )}
            />

            {recorder.mode === 'video_note' && (
                <VideoNoteRecorder
                    previewStream={recorder.previewStream}
                    elapsedMs={recorder.elapsedMs}
                    paused={recorder.paused}
                    sending={recorder.sending}
                    onTogglePause={recorder.togglePause}
                    onCancel={recorder.cancel}
                    onSend={recorder.stopAndSend}
                />
            )}

            {recorder.mode === 'voice' ? (
                <VoiceRecorderBar
                    elapsedMs={recorder.elapsedMs}
                    paused={recorder.paused}
                    liveLevels={recorder.liveLevels}
                    sending={recorder.sending}
                    onTogglePause={recorder.togglePause}
                    onCancel={recorder.cancel}
                    onSend={recorder.stopAndSend}
                />
            ) : (
                <div className={styles.row}>
                    {!editing && (
                        <>
                            <input
                                ref={fileInputRef}
                                type="file"
                                multiple
                                className={styles.hiddenInput}
                                aria-label="Выбрать файлы"
                                onChange={handleFileInputChange}
                            />
                            <IconButton
                                icon="files"
                                aria-label="Прикрепить файл"
                                className={styles.attachBtn}
                                disabled={!attachments.canAddMore || recorder.mode !== 'idle'}
                                onClick={() => fileInputRef.current?.click()}
                            />
                        </>
                    )}
                    <RichEditor
                        ref={editorRef}
                        className={styles.field}
                        initial={initial}
                        placeholder={
                            !editing && attachments.items.length > 0
                                ? 'Добавить подпись'
                                : 'Введите сообщение'
                        }
                        aria-label="Сообщение"
                        maxLength={MAX_MESSAGE_LENGTH}
                        onChange={handleChange}
                        onCaretChange={handleCaretChange}
                        onSpecialKeyDown={handleSpecialKeyDown}
                        onPasteFiles={!editing ? attachments.addFiles : undefined}
                        onSubmit={submit}
                        onEscape={() => {
                            if (mention) {
                                setMention(null)
                                return
                            }
                            if (editing || replyTo) {
                                onCancel()
                            }
                        }}
                    />
                    {/* Esc закрывает панель и возвращает фокус в поле */}
                    <div
                        ref={emojiRef}
                        className={styles.emoji}
                        onKeyDown={(event) => {
                            if (event.key === 'Escape' && emojiOpen) {
                                event.stopPropagation()
                                editorRef.current?.focus()
                            }
                        }}
                    >
                        {emojiOpen && (
                            <div className={styles.emojiPanel}>
                                <EmojiPicker
                                    onPick={insertEmoji}
                                    favorites={favorites.list}
                                    onToggleFavorite={favorites.toggle}
                                />
                            </div>
                        )}
                        <IconButton
                            icon="emoji"
                            aria-label="Эмодзи"
                            aria-haspopup="dialog"
                            aria-expanded={emojiOpen}
                            isActive={emojiOpen}
                            onClick={() => setEmojiOpen((open) => !open)}
                        />
                    </div>
                    {!editing && (
                        <>
                            <IconButton
                                icon="mic"
                                aria-label="Записать голосовое"
                                title="Записать голосовое"
                                className={styles.attachBtn}
                                disabled={recorder.mode !== 'idle' || recorder.sending}
                                onClick={() => void recorder.startVoice()}
                            />
                            <IconButton
                                icon="video-circle"
                                aria-label="Записать видеокружок"
                                title="Записать видеокружок"
                                className={styles.attachBtn}
                                disabled={recorder.mode !== 'idle' || recorder.sending}
                                onClick={() => void recorder.startVideoNote()}
                            />
                        </>
                    )}
                    <div ref={sendWrapRef} className={styles.sendWrap}>
                        {silentMenuOpen && !editing && canSubmit && (
                            <div
                                role="menu"
                                aria-label="Способ отправки"
                                className={styles.silentMenu}
                            >
                                <button
                                    type="button"
                                    role="menuitem"
                                    className={styles.silentItem}
                                    onClick={() => submit(true)}
                                >
                                    <Icon name="notif-off" size={16} color="currentColor" />
                                    <span>Отправить без звука</span>
                                </button>
                            </div>
                        )}
                        <IconButton
                            icon={editing ? 'check' : 'send'}
                            aria-label={editing ? 'Сохранить' : 'Отправить'}
                            className={styles.send}
                            disabled={!canSubmit || recorder.mode !== 'idle'}
                            onClick={() => {
                                if (suppressClickRef.current) {
                                    suppressClickRef.current = false
                                    return
                                }
                                submit(false)
                            }}
                            onContextMenu={(event) => {
                                if (editing || !canSubmit) {
                                    return
                                }
                                event.preventDefault()
                                setSilentMenuOpen((open) => !open)
                            }}
                            onPointerDown={(event) => {
                                if (editing || !canSubmit || event.pointerType !== 'touch') {
                                    return
                                }
                                clearSendLongPress()
                                sendPressTimerRef.current = setTimeout(() => {
                                    sendPressTimerRef.current = null
                                    suppressClickRef.current = true
                                    setSilentMenuOpen(true)
                                }, SEND_LONG_PRESS_MS)
                            }}
                            onPointerUp={clearSendLongPress}
                            onPointerCancel={clearSendLongPress}
                        />
                    </div>
                </div>
            )}
            {previewPhotoId && stagedViewerPhotos.length > 0 && (
                <PhotoViewer
                    photos={stagedViewerPhotos}
                    initialId={previewPhotoId}
                    order="album"
                    onClose={() => setPreviewPhotoId(null)}
                />
            )}
            {(() => {
                const editingItem = editingPhotoId
                    ? attachments.items.find(
                          (i) => i.localId === editingPhotoId && i.kind === 'image',
                      )
                    : null
                return (
                    <PhotoEditorModal
                        file={editingItem?.originalFile ?? null}
                        initialSpoiler={editingItem?.isSpoiler ?? false}
                        onClose={() => setEditingPhotoId(null)}
                        onSave={({ file, isSpoiler }) => {
                            if (!editingItem) {
                                return
                            }
                            if (file) {
                                attachments.replaceImageFile(editingItem.localId, file, isSpoiler)
                            } else {
                                attachments.toggleSpoiler(editingItem.localId, isSpoiler)
                            }
                        }}
                    />
                )
            })()}
        </div>
    )
}
