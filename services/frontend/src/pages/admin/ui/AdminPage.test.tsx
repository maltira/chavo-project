import { fireEvent, screen, waitFor, within } from '@testing-library/react'

import { renderWithProviders } from '@/shared/lib/testing'

import { AdminPage } from './AdminPage'

afterEach(() => vi.unstubAllGlobals())

function mockAdminFetch(handler: (url: string, init?: RequestInit) => Response | Promise<Response>) {
    const fetchMock = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        const raw = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
        return Promise.resolve(handler(raw, init))
    })
    vi.stubGlobal('fetch', fetchMock)
    return fetchMock
}

it('explains missing permissions and links back to chats', async () => {
    vi.stubGlobal(
        'fetch',
        vi
            .fn()
            .mockResolvedValue(
                Response.json({ error: 'Требуется доступ администратора' }, { status: 403 }),
            ),
    )

    renderWithProviders(<AdminPage />, '/admin')

    expect(await screen.findByRole('heading', { name: 'Доступ ограничен' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Вернуться в чаты' })).toHaveAttribute('href', '/')
    expect(screen.queryByRole('button', { name: 'Повторить' })).not.toBeInTheDocument()
})

it('lets an administrator retry a failed access check', async () => {
    const fetchMock = vi
        .fn()
        .mockResolvedValueOnce(
            Response.json({ error: 'Сервис временно недоступен' }, { status: 503 }),
        )
        .mockResolvedValueOnce(
            Response.json({ error: 'Требуется доступ администратора' }, { status: 403 }),
        )
    vi.stubGlobal('fetch', fetchMock)

    renderWithProviders(<AdminPage />, '/admin')

    expect(
        await screen.findByRole('heading', { name: 'Админ-панель недоступна' }),
    ).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Повторить' }))
    expect(await screen.findByRole('heading', { name: 'Доступ ограничен' })).toBeInTheDocument()
    expect(fetchMock).toHaveBeenCalledTimes(2)
})

it('renders overview charts, service health, and switches period tabs', async () => {
    const fetchMock = mockAdminFetch((url) => {
        if (url.endsWith('/api/admin/me')) {
            return Response.json({ id: 'admin-1', role: 'superadmin' })
        }
        if (url.includes('/api/admin/overview')) {
            const is30 = url.includes('days=30')
            return Response.json({
                account_stats: {
                    total_users: 420,
                    verified_users: 380,
                    banned_users: 4,
                    deleted_users: 2,
                    totp_users: 120,
                    admin_users: 3,
                    new_users_24h: is30 ? 15 : 8,
                    new_users_7d: 34,
                    active_sessions: 210,
                    pending_outbox: 1,
                    failed_outbox: 0,
                    registrations_by_day: [
                        { date: '2026-11-28', count: 4 },
                        { date: '2026-11-29', count: 8 },
                    ],
                },
                conversation_stats: {
                    total_groups: 24,
                    public_groups: 10,
                    private_groups: 14,
                    total_directs: 150,
                    total_messages: 9800,
                    messages_24h: 310,
                    messages_7d: 1450,
                    pending_outbox: 0,
                    failed_outbox: 0,
                    messages_by_day: [
                        { date: '2026-11-28', count: 190 },
                        { date: '2026-11-29', count: 310 },
                    ],
                },
                online_users: 27,
                ws_connections: 31,
                services: [
                    { name: 'auth-service', healthy: true },
                    { name: 'postgres', healthy: true },
                ],
                checked_at: '2026-11-30T10:00:00Z',
            })
        }
        return Response.json({}, { status: 404 })
    })

    renderWithProviders(<AdminPage />, '/admin')

    expect(await screen.findByText('Регистрации пользователей')).toBeInTheDocument()
    expect(screen.getByText('Активность сообщений')).toBeInTheDocument()
    expect(screen.getByRole('img', { name: 'График регистраций по дням' })).toBeInTheDocument()
    expect(screen.getByText('Сервис авторизации')).toBeInTheDocument()
    expect(screen.getAllByText('Работает').length).toBeGreaterThanOrEqual(2)

    fireEvent.click(screen.getByRole('radio', { name: '30 дней' }))
    await waitFor(() => {
        expect(fetchMock.mock.calls.some(([u]) => String(u).includes('/overview?days=30'))).toBe(true)
    })
})

it('renders user card and submits ban and profile moderation with clear_avatar_shape', async () => {
    const userId = '11111111-1111-4111-8111-111111111111'
    const fetchMock = mockAdminFetch((url, init) => {
        if (url.endsWith('/api/admin/me')) {
            return Response.json({ id: 'admin-1', role: 'superadmin' })
        }
        if (url.endsWith(`/api/admin/users/${userId}`) && (!init?.method || init.method === 'GET')) {
            return Response.json({
                user: {
                    id: userId,
                    email: 'alice@example.com',
                    email_verified: true,
                    two_factor_method: 'totp',
                    role: 'user',
                    online: true,
                    profile: {
                        user_id: userId,
                        username: 'alice',
                        display_name: 'Алиса',
                        bio: 'Тестовое описание',
                        avatar_shape: { shape: 'circle', color: '#d97757' },
                        profile_cover: { color: '#3a9ad9', pattern: 'dots' },
                        status: {
                            icon: 'shine',
                            text: 'На связи',
                            background: '#222222',
                            foreground: '#ffffff',
                            expires_at: null,
                        },
                        last_seen_at: null,
                        online: true,
                        created_at: '2026-11-01T10:00:00Z',
                        updated_at: '2026-11-30T10:00:00Z',
                    },
                },
                sessions: [
                    {
                        id: 'sess-1',
                        device_name: 'Firefox on Linux',
                        ip_address: '10.0.0.5',
                        created_at: { seconds: 1795900000 },
                        expires_at: { seconds: 1796500000 },
                    },
                ],
            })
        }
        if (url.endsWith(`/api/admin/users/${userId}/ban`)) {
            return new Response(null, { status: 204 })
        }
        if (url.endsWith(`/api/admin/users/${userId}/moderate-profile`)) {
            return new Response(null, { status: 204 })
        }
        return Response.json({}, { status: 404 })
    })

    renderWithProviders(<AdminPage />, `/admin/users/${userId}`)

    expect(await screen.findByRole('heading', { name: 'Алиса' })).toBeInTheDocument()
    expect(screen.getByText('Firefox on Linux')).toBeInTheDocument()
    expect(screen.getByText('На связи')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Заблокировать' }))
    const dialog = await screen.findByRole('dialog', { name: 'Заблокировать пользователя' })
    fireEvent.click(within(dialog).getByRole('radio', { name: '24 часа' }))
    fireEvent.change(within(dialog).getByRole('textbox'), { target: { value: 'Спам в группах' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Заблокировать пользователя' }))

    await waitFor(() => {
        const banCall = fetchMock.mock.calls.find(([u]) => String(u).endsWith(`/users/${userId}/ban`))
        expect(banCall).toBeDefined()
        expect(JSON.parse(String(banCall?.[1]?.body))).toEqual({
            duration_seconds: 86400,
            reason: 'Спам в группах',
        })
    })

    fireEvent.click(screen.getByRole('button', { name: 'Модерировать профиль' }))
    const modDialog = await screen.findByRole('dialog', { name: 'Модерация профиля пользователя' })
    fireEvent.click(within(modDialog).getByRole('checkbox', { name: 'Сбросить фигуру аватара' }))
    fireEvent.change(within(modDialog).getByRole('textbox'), {
        target: { value: 'Недопустимая фигура' },
    })
    fireEvent.click(within(modDialog).getByRole('button', { name: 'Применить' }))

    await waitFor(() => {
        const modCall = fetchMock.mock.calls.find(([u]) =>
            String(u).endsWith(`/users/${userId}/moderate-profile`),
        )
        expect(modCall).toBeDefined()
        expect(JSON.parse(String(modCall?.[1]?.body))).toEqual({
            clear_avatar: false,
            clear_avatar_shape: true,
            clear_status: false,
            clear_cover: false,
            clear_bio: false,
            reason: 'Недопустимая фигура',
        })
    })
})

it('renders group details with admins and submits moderation with clear_avatar_shape', async () => {
    const groupId = '22222222-2222-4222-8222-222222222222'
    const adminId = '33333333-3333-4333-8333-333333333333'
    const fetchMock = mockAdminFetch((url, init) => {
        if (url.endsWith('/api/admin/me')) {
            return Response.json({ id: 'admin-1', role: 'admin' })
        }
        if (url.endsWith(`/api/admin/groups/${groupId}`) && (!init?.method || init.method === 'GET')) {
            return Response.json({
                conversation: {
                    id: groupId,
                    visibility: 'public',
                    name: 'Дизайн-клуб',
                    description: 'Обсуждение интерфейсов',
                    slug: 'design-club',
                    status: {
                        icon: 'shine',
                        text: 'Открыт набор',
                        background: '#222222',
                        foreground: '#faf9f5',
                        expires_at: { seconds: 1895900000 },
                    },
                },
                members_count: 42,
                admins_count: 1,
                messages_count: 1200,
                bans_count: 3,
                pending_join_requests: 5,
                admins: [
                    {
                        user_id: adminId,
                        username: 'lead',
                        display_name: 'Руководитель',
                        last_seen_at: null,
                        online: true,
                        created_at: '2026-11-01T10:00:00Z',
                        updated_at: '2026-11-01T10:00:00Z',
                    },
                ],
            })
        }
        if (url.endsWith(`/api/admin/groups/${groupId}/moderate`)) {
            return new Response(null, { status: 204 })
        }
        return Response.json({}, { status: 404 })
    })

    renderWithProviders(<AdminPage />, `/admin/groups/${groupId}`)

    expect(await screen.findByRole('heading', { name: 'Дизайн-клуб' })).toBeInTheDocument()
    expect(screen.getByText('Руководитель')).toBeInTheDocument()
    expect(screen.getByText('заявки: 5')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Модерировать группу' }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Сбросить фигуру аватара' }))
    fireEvent.change(within(dialog).getByRole('textbox'), {
        target: { value: 'Очистка оформления группы' },
    })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Применить' }))

    await waitFor(() => {
        const modCall = fetchMock.mock.calls.find(([u]) =>
            String(u).endsWith(`/groups/${groupId}/moderate`),
        )
        expect(modCall).toBeDefined()
        expect(JSON.parse(String(modCall?.[1]?.body))).toMatchObject({
            clear_avatar_shape: true,
            reason: 'Очистка оформления группы',
        })
    })
})

it('renders storage cleanup and audit filters cleanly', async () => {
    const fetchMock = mockAdminFetch((url) => {
        if (url.endsWith('/api/admin/me')) {
            return Response.json({ id: 'admin-1', role: 'superadmin' })
        }
        if (url.endsWith('/api/admin/storage')) {
            return Response.json({
                attachments: {
                    by_kind: [{ kind: 'photo', count: 5, total_bytes: 5242880 }],
                    total_count: 5,
                    total_bytes: 5242880,
                    orphan_count: 2,
                    orphan_bytes: 1048576,
                    group_avatars_count: 1,
                },
                avatars: { total_avatars: 10, users_with_avatar: 9 },
                avatar_objects: { count: 10, total_bytes: 2097152 },
            })
        }
        if (url.includes('/api/admin/storage/attachments')) {
            return Response.json({ items: [], total: 0 })
        }
        if (url.endsWith('/api/admin/storage/cleanup')) {
            return Response.json({ queued_count: 2, queued_bytes: 1048576 })
        }
        if (url.includes('/api/admin/audit')) {
            return Response.json({
                items: [
                    {
                        id: 'aud-1',
                        actor_id: 'admin-1',
                        actor_profile: {
                            user_id: 'admin-1',
                            username: 'rootadmin',
                            display_name: 'Главный админ',
                            last_seen_at: null,
                            online: true,
                            created_at: '2026-11-01T10:00:00Z',
                            updated_at: '2026-11-01T10:00:00Z',
                        },
                        action: 'user.ban',
                        target_type: 'user',
                        target_id: '11111111-1111-4111-8111-111111111111',
                        reason: 'Флуд',
                        details_json: '{"duration_seconds":86400}',
                        ip_address: '10.0.0.1',
                        created_at: { seconds: 1795970000 },
                    },
                ],
                total: 1,
            })
        }
        return Response.json({}, { status: 404 })
    })

    renderWithProviders(<AdminPage />, '/admin/storage')

    expect(await screen.findByText('Осиротевшие файлы (> 24 ч)')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Очистить осиротевшие' }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByRole('textbox'), { target: { value: 'Плановая уборка' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Запустить очистку' }))

    expect(
        await screen.findByText(/В очередь на удаление поставлено: 2/),
    ).toBeInTheDocument()
    const cleanupCall = fetchMock.mock.calls.find(([u]) =>
        String(u).endsWith('/admin/storage/cleanup'),
    )
    expect(JSON.parse(String(cleanupCall?.[1]?.body))).toEqual({ reason: 'Плановая уборка' })

    fireEvent.click(screen.getByRole('link', { name: 'Аудит' }))
    expect(await screen.findByText('Главный админ')).toBeInTheDocument()
    expect(screen.getByText('срок: 24 ч')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('radio', { name: 'Группы' }))
    await waitFor(() => {
        expect(fetchMock.mock.calls.some(([u]) => String(u).includes('target_type=group'))).toBe(
            true,
        )
    })
})
