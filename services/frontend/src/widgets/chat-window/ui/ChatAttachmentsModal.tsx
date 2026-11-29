import { useInfiniteQuery } from '@tanstack/react-query'
import { useState } from 'react'

import {
    fileExtension,
    formatFileSize,
    getConversationAttachments,
} from '@/entities/message'
import type { AttachmentKind, ConversationAttachment } from '@/entities/message'
import { formatDate } from '@/shared/lib'
import { Button, Icon, Loader, Modal, PhotoViewer, Segmented } from '@/shared/ui'
import type { SegmentedOption, ViewerPhoto } from '@/shared/ui'

import styles from './ChatAttachmentsModal.module.scss'
import { ProgressivePhoto } from './ProgressivePhoto'
import { VoiceAttachment } from './VoiceAttachment'

interface Props {
    conversationId: string
    open: boolean
    onClose: () => void
    // переход к сообщению с этим вложением в ленте чата
    onJump?: (messageId: string) => void
}

const TABS: SegmentedOption<AttachmentKind>[] = [
    { value: 'image', label: 'Фото' },
    { value: 'file', label: 'Файлы' },
    { value: 'voice', label: 'Голосовые' },
]

// окно «Вложения» чата: вкладки «Фото» (сетка + лайтбокс) и «Файлы» (список со скачиванием и переходом к сообщению)
export function ChatAttachmentsModal({ conversationId, open, onClose, onJump }: Props) {
    const [tab, setTab] = useState<AttachmentKind>('image')
    const [viewerPhotoId, setViewerPhotoId] = useState<string | null>(null)
    const [revealedSpoilers, setRevealedSpoilers] = useState<Set<string>>(() => new Set())

    const query = useInfiniteQuery({
        queryKey: ['conversation-attachments', conversationId, tab],
        queryFn: ({ pageParam }) =>
            getConversationAttachments(conversationId, {
                kind: tab,
                before: pageParam,
            }),
        initialPageParam: undefined as string | undefined,
        getNextPageParam: (page) => page.next_before ?? undefined,
        enabled: open,
        staleTime: 10_000,
    })

    const items: ConversationAttachment[] = query.data?.pages.flatMap((p) => p.items) ?? []
    const viewerPhotos: ViewerPhoto[] =
        tab === 'image'
            ? items.map((img) => ({
                  id: img.id,
                  src: img.thumb_url ?? img.url,
                  fullSrc: img.url,
                  downloadUrl: img.download_url,
                  fileName: img.file_name,
              }))
            : []

    function jumpTo(messageId: string) {
        onClose()
        onJump?.(messageId)
    }

    return (
        <>
            <Modal open={open} onClose={onClose} title="Вложения" aria-label="Вложения чата">
                <div className={styles.root}>
                    <Segmented
                        options={TABS}
                        value={tab}
                        onChange={(next) => {
                            setViewerPhotoId(null)
                            setTab(next)
                        }}
                        aria-label="Тип вложений"
                    />

                    <div className={styles.body}>
                        {query.isPending ? (
                            <div className={styles.state}>
                                <Loader />
                            </div>
                        ) : query.isError ? (
                            <div className={styles.state}>
                                <p className={styles.stateText}>Не удалось загрузить вложения</p>
                                <Button
                                    variant="secondary"
                                    className={styles.moreBtn}
                                    onClick={() => void query.refetch()}
                                >
                                    Повторить
                                </Button>
                            </div>
                        ) : items.length === 0 ? (
                            <div className={styles.state}>
                                <Icon
                                    name={tab === 'voice' ? 'mic' : 'files'}
                                    size={32}
                                    color="currentColor"
                                />
                                <p className={styles.stateText}>
                                    {tab === 'image'
                                        ? 'Фотографий пока нет'
                                        : tab === 'voice'
                                          ? 'Голосовых сообщений пока нет'
                                          : 'Файлов пока нет'}
                                </p>
                            </div>
                        ) : tab === 'voice' ? (
                            <div className={styles.fileList} aria-label="Голосовые сообщения чата">
                                {items.map((voice) => (
                                    <div key={voice.id} className={styles.fileRow}>
                                        <VoiceAttachment
                                            voice={voice}
                                            selecting={false}
                                            className={styles.voiceItem}
                                        />
                                        <div className={styles.fileActions}>
                                            {onJump && (
                                                <button
                                                    type="button"
                                                    className={styles.fileIconBtn}
                                                    title="Перейти к сообщению"
                                                    aria-label="Перейти к голосовому сообщению"
                                                    onClick={() => jumpTo(voice.message_id)}
                                                >
                                                    <Icon
                                                        name="message"
                                                        size={18}
                                                        color="currentColor"
                                                    />
                                                </button>
                                            )}
                                        </div>
                                    </div>
                                ))}
                            </div>
                        ) : tab === 'image' ? (
                            <div className={styles.photoGrid} aria-label="Фотографии чата">
                                {items.map((img) => {
                                    const isHiddenSpoiler =
                                        Boolean(img.is_spoiler) && !revealedSpoilers.has(img.id)
                                    return (
                                        <div key={img.id} className={styles.photoTile}>
                                            <button
                                                type="button"
                                                className={styles.photoBtn}
                                                aria-label={
                                                    isHiddenSpoiler
                                                        ? `Показать спойлер: ${img.file_name}`
                                                        : `Открыть фото: ${img.file_name}`
                                                }
                                                onClick={() => {
                                                    if (isHiddenSpoiler) {
                                                        setRevealedSpoilers((prev) => {
                                                            const next = new Set(prev)
                                                            next.add(img.id)
                                                            return next
                                                        })
                                                        return
                                                    }
                                                    setViewerPhotoId(img.id)
                                                }}
                                            >
                                                <ProgressivePhoto
                                                    src={img.thumb_url ?? img.url}
                                                    cacheKey={
                                                        img.thumb_url ? `${img.id}:thumb` : img.id
                                                    }
                                                    blurData={img.blur_data}
                                                    spoiler={isHiddenSpoiler}
                                                    alt={img.file_name}
                                                    fill
                                                />
                                            </button>
                                            {onJump && (
                                                <button
                                                    type="button"
                                                    className={styles.photoJump}
                                                    title="Перейти к сообщению"
                                                    aria-label={`Перейти к сообщению с ${img.file_name}`}
                                                    onClick={() => jumpTo(img.message_id)}
                                                >
                                                    <Icon
                                                        name="message"
                                                        size={14}
                                                        color="currentColor"
                                                    />
                                                </button>
                                            )}
                                        </div>
                                    )
                                })}
                            </div>
                        ) : (
                            <div className={styles.fileList} aria-label="Файлы чата">
                                {items.map((file) => (
                                    <div key={file.id} className={styles.fileRow}>
                                        <a
                                            href={file.download_url}
                                            download={file.file_name}
                                            className={styles.fileLink}
                                        >
                                            <span className={styles.fileBadge}>
                                                {fileExtension(file.file_name)}
                                            </span>
                                            <span className={styles.fileMeta}>
                                                <span className={styles.fileName}>
                                                    {file.file_name}
                                                </span>
                                                <span className={styles.fileInfo}>
                                                    {formatFileSize(file.size_bytes)} ·{' '}
                                                    {formatDate(file.created_at)}
                                                </span>
                                            </span>
                                        </a>
                                        <div className={styles.fileActions}>
                                            {onJump && (
                                                <button
                                                    type="button"
                                                    className={styles.fileIconBtn}
                                                    title="Перейти к сообщению"
                                                    aria-label={`Перейти к сообщению с ${file.file_name}`}
                                                    onClick={() => jumpTo(file.message_id)}
                                                >
                                                    <Icon
                                                        name="message"
                                                        size={18}
                                                        color="currentColor"
                                                    />
                                                </button>
                                            )}
                                            <a
                                                href={file.download_url}
                                                download={file.file_name}
                                                className={styles.fileIconBtn}
                                                title="Скачать"
                                                aria-label={`Скачать ${file.file_name}`}
                                            >
                                                <Icon
                                                    name="download"
                                                    size={18}
                                                    color="currentColor"
                                                />
                                            </a>
                                        </div>
                                    </div>
                                ))}
                            </div>
                        )}

                        {query.hasNextPage && (
                            <div className={styles.moreWrap}>
                                <Button
                                    variant="secondary"
                                    className={styles.moreBtn}
                                    disabled={query.isFetchingNextPage}
                                    onClick={() => void query.fetchNextPage()}
                                >
                                    {query.isFetchingNextPage ? 'Загружаем…' : 'Загрузить ещё'}
                                </Button>
                            </div>
                        )}
                    </div>
                </div>
            </Modal>

            {viewerPhotoId && viewerPhotos.length > 0 && (
                <PhotoViewer
                    photos={viewerPhotos}
                    initialId={viewerPhotoId}
                    order="album"
                    onClose={() => setViewerPhotoId(null)}
                />
            )}
        </>
    )
}
