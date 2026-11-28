import { fireEvent, screen, within } from '@testing-library/react'

import { renderWithProviders } from '@/shared/lib/testing'

import { ChatAttachmentsModal } from './ChatAttachmentsModal'

const fetchMock = vi.fn()

describe('ChatAttachmentsModal', () => {
    beforeEach(() => {
        fetchMock.mockReset()
        vi.stubGlobal('fetch', fetchMock)
    })

    afterEach(() => {
        vi.unstubAllGlobals()
    })

    it('shows photos grid, opens PhotoViewer and switches to files tab with jump action', async () => {
        fetchMock.mockImplementation((url: string) => {
            if (url.includes('kind=image')) {
                return Promise.resolve(
                    new Response(
                        JSON.stringify({
                            items: [
                                {
                                    id: 'att-img-1',
                                    kind: 'image',
                                    file_name: 'pic.jpg',
                                    mime_type: 'image/jpeg',
                                    size_bytes: 50_000,
                                    width: 800,
                                    height: 600,
                                    url: '/api/media/attachments/att-img-1',
                                    thumb_url: '/api/media/attachments/att-img-1?variant=thumb',
                                    download_url: '/api/media/attachments/att-img-1?download=1',
                                    message_id: 'm10',
                                    sender_id: 'u1',
                                    created_at: '2026-11-29T01:00:00Z',
                                },
                            ],
                            next_before: null,
                        }),
                    ),
                )
            }
            return Promise.resolve(
                new Response(
                    JSON.stringify({
                        items: [
                            {
                                id: 'att-file-1',
                                kind: 'file',
                                file_name: 'report.pdf',
                                mime_type: 'application/pdf',
                                size_bytes: 2048,
                                url: '/api/media/attachments/att-file-1',
                                download_url: '/api/media/attachments/att-file-1?download=1',
                                message_id: 'm20',
                                sender_id: 'u1',
                                created_at: '2026-11-29T01:05:00Z',
                            },
                        ],
                        next_before: null,
                    }),
                ),
            )
        })

        const onClose = vi.fn()
        const onJump = vi.fn()
        renderWithProviders(
            <ChatAttachmentsModal conversationId="c1" open onClose={onClose} onJump={onJump} />,
        )

        const photoBtn = await screen.findByRole('button', { name: 'Открыть фото: pic.jpg' })
        fireEvent.click(photoBtn)
        const viewer = await screen.findByRole('dialog', { name: 'Фото' })
        expect(viewer).toBeInTheDocument()
        fireEvent.click(within(viewer).getByRole('button', { name: 'Закрыть' }))

        fireEvent.click(screen.getByRole('radio', { name: 'Файлы' }))
        expect(await screen.findByText('report.pdf')).toBeInTheDocument()

        fireEvent.click(screen.getByRole('button', { name: 'Перейти к сообщению с report.pdf' }))
        expect(onClose).toHaveBeenCalledTimes(1)
        expect(onJump).toHaveBeenCalledWith('m20')
    })
})
