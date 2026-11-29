import { fireEvent, screen } from '@testing-library/react'

import type { Message, MessageAttachment } from '@/entities/message'
import { renderWithProviders } from '@/shared/lib/testing'

import { MessageBubble } from './MessageBubble'

const img = (id: string, name = `${id}.jpg`): MessageAttachment => ({
    id,
    kind: 'image',
    file_name: name,
    mime_type: 'image/jpeg',
    size_bytes: 120_000,
    width: 1200,
    height: 800,
    url: `/api/media/attachments/${id}`,
    thumb_url: `/api/media/attachments/${id}?variant=thumb`,
    download_url: `/api/media/attachments/${id}?download=1`,
})

const doc = (id: string, name: string, size = 1536): MessageAttachment => ({
    id,
    kind: 'file',
    file_name: name,
    mime_type: 'application/pdf',
    size_bytes: size,
    url: `/api/media/attachments/${id}`,
    download_url: `/api/media/attachments/${id}?download=1`,
})

const baseMessage = (overrides: Partial<Message> = {}): Message => ({
    id: 'm1',
    conversation_id: 'c1',
    sender_id: 'u1',
    content: '',
    reply_to_message_id: null,
    is_edited: false,
    is_deleted: false,
    created_at: '2026-10-14T10:00:00Z',
    updated_at: null,
    ...overrides,
})

function renderBubble(message: Message) {
    return renderWithProviders(
        <MessageBubble
            message={message}
            mine
            read={false}
            receipts
            showAuthor={false}
            avatar="none"
            continued={false}
            tail
            replyTo={null}
            canEdit
            canDelete
            pinned={false}
            highlighted={false}
            appear={false}
            onReply={vi.fn()}
            onEdit={vi.fn()}
            onDelete={vi.fn()}
            onPin={vi.fn()}
            onForward={vi.fn()}
            onJump={vi.fn()}
            selecting={false}
            selected={false}
            onToggleSelect={vi.fn()}
        />,
    )
}

describe('MessageBubble attachments', () => {
    it('renders a single photo and opens the lightbox on click', () => {
        renderBubble(baseMessage({ attachments: [img('a1', 'sunset.jpg')] }))

        const openBtn = screen.getByRole('button', { name: 'Открыть фото: sunset.jpg' })
        expect(openBtn).toBeInTheDocument()

        fireEvent.click(openBtn)
        expect(screen.getByRole('dialog', { name: 'Фото' })).toBeInTheDocument()
        expect(document.querySelector('[role="dialog"] img')).toHaveAttribute(
            'src',
            '/api/media/attachments/a1',
        )
    })

    it('renders an album mosaic and opens lightbox at the clicked photo', () => {
        renderBubble(
            baseMessage({
                content: 'С поездки',
                attachments: [img('p1', '1.jpg'), img('p2', '2.jpg'), img('p3', '3.jpg')],
            }),
        )

        expect(screen.getByText('С поездки')).toBeInTheDocument()
        const secondBtn = screen.getByRole('button', { name: 'Открыть фото 2 из 3: 2.jpg' })
        fireEvent.click(secondBtn)

        expect(screen.getByText('2 из 3')).toBeInTheDocument()
        expect(document.querySelector('[role="dialog"] img')).toHaveAttribute(
            'src',
            '/api/media/attachments/p2',
        )
    })

    it('renders file attachment cards with extension badge, size and download link', () => {
        renderBubble(baseMessage({ attachments: [doc('f1', 'contract.pdf', 3 * 1024 * 1024)] }))

        const link = screen.getByRole('link', { name: /contract\.pdf/i })
        expect(link).toHaveAttribute('href', '/api/media/attachments/f1?download=1')
        expect(link).toHaveAttribute('download', 'contract.pdf')
        expect(screen.getByText('PDF')).toBeInTheDocument()
        expect(screen.getByText('3.0 МБ')).toBeInTheDocument()
    })

    it('hides spoiler photo until first click, then opens lightbox on second click', () => {
        renderBubble(
            baseMessage({
                attachments: [{ ...img('sp1', 'secret.jpg'), is_spoiler: true }],
            }),
        )

        const spoilerBtn = screen.getByRole('button', { name: 'Показать спойлер: secret.jpg' })
        fireEvent.click(spoilerBtn)

        expect(screen.queryByRole('dialog', { name: 'Фото' })).toBeNull()
        const openBtn = screen.getByRole('button', { name: 'Открыть фото: secret.jpg' })
        fireEvent.click(openBtn)
        expect(screen.getByRole('dialog', { name: 'Фото' })).toBeInTheDocument()
    })

    it('renders voice attachment with waveform, duration and 1x/1.5x/2x speed toggle', () => {
        const voice: MessageAttachment = {
            id: 'voice-1',
            kind: 'voice',
            file_name: 'voice.webm',
            mime_type: 'audio/webm',
            size_bytes: 12_000,
            duration_ms: 15_000,
            waveform: [10, 40, 80, 60, 20],
            url: '/api/media/attachments/voice-1',
            download_url: '/api/media/attachments/voice-1?download=1',
        }
        renderBubble(baseMessage({ attachments: [voice] }))

        expect(screen.getByText('0:15')).toBeInTheDocument()
        expect(
            screen.getByRole('slider', { name: 'Перемотка голосового сообщения' }),
        ).toBeInTheDocument()

        const speedBtn = screen.getByRole('button', { name: 'Скорость воспроизведения 1x' })
        fireEvent.click(speedBtn)
        expect(screen.getByRole('button', { name: 'Скорость воспроизведения 1.5x' })).toBeInTheDocument()
        fireEvent.click(screen.getByRole('button', { name: 'Скорость воспроизведения 1.5x' }))
        expect(screen.getByRole('button', { name: 'Скорость воспроизведения 2x' })).toBeInTheDocument()
        fireEvent.click(screen.getByRole('button', { name: 'Скорость воспроизведения 2x' }))
        expect(screen.getByRole('button', { name: 'Скорость воспроизведения 1x' })).toBeInTheDocument()
    })

    it('renders circular video note with play control and duration', () => {
        const note: MessageAttachment = {
            id: 'vn-1',
            kind: 'video_note',
            file_name: 'video_note.webm',
            mime_type: 'video/webm',
            size_bytes: 140_000,
            duration_ms: 9_000,
            url: '/api/media/attachments/vn-1',
            download_url: '/api/media/attachments/vn-1?download=1',
        }
        renderBubble(baseMessage({ attachments: [note] }))

        expect(screen.getByText('0:09')).toBeInTheDocument()
        expect(
            screen.getByRole('button', { name: 'Воспроизвести видеосообщение' }),
        ).toBeInTheDocument()
    })
})
