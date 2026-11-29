import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router'

import type { ConversationSummary } from '@/entities/conversation'
import { useGroupCard } from '@/entities/conversation'
import { useProfileCard } from '@/entities/user'

import { ChatActionsMenu } from './ChatActionsMenu'

const direct = {
    id: 'd1',
    conversation_type: 'direct',
    peer_id: 'peer',
    my_role: 'member',
    unread_count: 2,
    last_message: { id: 'm9' },
} as ConversationSummary

const group = {
    id: 'g1',
    conversation_type: 'group',
    name: 'Команда',
    peer_id: null,
    my_role: 'member',
    unread_count: 0,
    last_message: null,
} as ConversationSummary

const fetchMock = vi.fn()

function renderMenu(chat: ConversationSummary, showMute?: boolean) {
    render(
        <QueryClientProvider client={new QueryClient()}>
            <MemoryRouter>
                <ChatActionsMenu
                    chat={chat}
                    position={{ x: 0, y: 0 }}
                    onClose={vi.fn()}
                    showMute={showMute}
                />
            </MemoryRouter>
        </QueryClientProvider>,
    )
}

describe('ChatActionsMenu', () => {
    beforeEach(() => {
        fetchMock.mockReset()
        fetchMock.mockResolvedValue(new Response('{"message":"ok"}'))
        vi.stubGlobal('fetch', fetchMock)
        useProfileCard.setState({ userId: null })
        useGroupCard.setState({ target: null })
    })
    afterEach(() => {
        vi.unstubAllGlobals()
    })

    it('a direct chat has read and mute in list menu, but no info or leave; header menu hides mute', () => {
        renderMenu(direct)
        expect(screen.queryByRole('menuitem', { name: 'Покинуть чат' })).toBeNull()
        expect(screen.queryByRole('menuitem', { name: 'Сведения о чате' })).toBeNull()
        expect(screen.getByRole('menuitem', { name: 'Без звука' })).toBeInTheDocument()

        fireEvent.click(screen.getByRole('menuitem', { name: 'Прочитать чат' }))
        expect(fetchMock).toHaveBeenCalledWith(
            '/api/conversations/d1/read',
            expect.objectContaining({ body: '{"message_id":"m9"}' }),
        )
    })

    it('hides mute item when showMute is false', () => {
        renderMenu(direct, false)
        expect(screen.queryByRole('menuitem', { name: 'Без звука' })).toBeNull()
    })

    it('a member leaves the group after confirmation', async () => {
        renderMenu(group)
        expect(screen.queryByRole('menuitem', { name: 'Прочитать чат' })).toBeNull()
        fireEvent.click(screen.getByRole('menuitem', { name: 'Покинуть чат' }))
        const confirm = screen.getByRole('dialog', { name: 'Вы уверены?' })
        fireEvent.click(within(confirm).getByRole('button', { name: 'Покинуть' }))
        await vi.waitFor(() =>
            expect(fetchMock).toHaveBeenCalledWith(
                '/api/conversations/g1',
                expect.objectContaining({ method: 'DELETE' }),
            ),
        )
    })

    it('an admin deletes the group, info opens the group card', () => {
        renderMenu({ ...group, my_role: 'admin' })
        expect(screen.getByRole('menuitem', { name: 'Удалить чат' })).toBeInTheDocument()
        fireEvent.click(screen.getByRole('menuitem', { name: 'Сведения о чате' }))
        expect(useGroupCard.getState().target).toEqual({ kind: 'chat', id: 'g1' })
    })

    it('pins, archives and unmutes a group chat', async () => {
        renderMenu({
            ...group,
            muted_until: '9999-12-31T00:00:00Z',
            pinned_at: null,
            archived_at: null,
        })
        fireEvent.click(screen.getByRole('menuitem', { name: 'Закрепить чат' }))
        fireEvent.click(screen.getByRole('menuitem', { name: 'В архив' }))
        fireEvent.click(screen.getByRole('menuitem', { name: 'Включить звук' }))
        await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(3))
        const calls = fetchMock.mock.calls.map(([url, init]) => `${init.method} ${url}`)
        expect(calls).toEqual([
            'POST /api/conversations/g1/pin',
            'POST /api/conversations/g1/archive',
            'DELETE /api/conversations/g1/mute',
        ])
    })

    it('mutes a group chat for the picked duration', async () => {
        fetchMock.mockImplementation((url: string) =>
            Promise.resolve(
                new Response(
                    url === '/api/customization'
                        ? '{"status":{"icons":[],"durations":[]},"avatar_shapes":[],"mute_durations":["1h","8h","2d","forever"]}'
                        : '{"conversation_id":"g1","muted_until":"2026-01-01T08:00:00Z","archived_at":null,"pinned_at":null}',
                ),
            ),
        )
        renderMenu({ ...group, muted_until: null })
        fireEvent.click(screen.getByRole('menuitem', { name: 'Без звука' }))
        const dialog = screen.getByRole('dialog', { name: 'Без звука' })
        fireEvent.click(await within(dialog).findByRole('button', { name: 'На 8 часов' }))
        await vi.waitFor(() =>
            expect(fetchMock).toHaveBeenCalledWith(
                '/api/conversations/g1/mute',
                expect.objectContaining({ method: 'POST', body: '{"duration":"8h"}' }),
            ),
        )
        await vi.waitFor(() =>
            expect(screen.queryByRole('dialog', { name: 'Без звука' })).toBeNull(),
        )
    })

    it.each([
        ['Только у меня', '/api/conversations/d1'],
        ['У меня и у собеседника', '/api/conversations/d1?scope=all'],
    ])('deletes a direct chat: %s', async (button, url) => {
        renderMenu(direct)
        fireEvent.click(screen.getByRole('menuitem', { name: 'Удалить чат' }))
        const dialog = screen.getByRole('dialog', { name: 'Удалить чат?' })
        fireEvent.click(within(dialog).getByRole('button', { name: button }))
        await vi.waitFor(() =>
            expect(fetchMock).toHaveBeenCalledWith(
                url,
                expect.objectContaining({ method: 'DELETE' }),
            ),
        )
    })

    it('«Избранное» has no info and is deleted whole after confirmation', async () => {
        renderMenu({ ...direct, peer_id: null, is_saved: true })
        expect(screen.queryByRole('menuitem', { name: 'Сведения о чате' })).toBeNull()
        fireEvent.click(screen.getByRole('menuitem', { name: 'Удалить чат' }))
        const confirm = screen.getByRole('dialog', { name: 'Вы уверены?' })
        expect(
            within(confirm).getByText('Все сообщения в «Избранном» будут удалены'),
        ).toBeInTheDocument()
        fireEvent.click(within(confirm).getByRole('button', { name: 'Удалить' }))
        await vi.waitFor(() =>
            expect(fetchMock).toHaveBeenCalledWith(
                '/api/conversations/d1?scope=all',
                expect.objectContaining({ method: 'DELETE' }),
            ),
        )
    })

    it('clears chat history after confirmation', async () => {
        renderMenu(direct)
        fireEvent.click(screen.getByRole('menuitem', { name: 'Очистить историю' }))
        const dialog = screen.getByRole('dialog', { name: 'Очистить историю?' })
        fireEvent.click(within(dialog).getByRole('button', { name: 'Очистить' }))
        await vi.waitFor(() =>
            expect(fetchMock).toHaveBeenCalledWith(
                '/api/conversations/d1/clear',
                expect.objectContaining({ method: 'POST' }),
            ),
        )
    })
})
