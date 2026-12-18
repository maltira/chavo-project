import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, NavLink, Navigate, useLocation } from 'react-router'

import { useTheme } from '@/features/toggle-theme'
import { ApiError } from '@/shared/api'
import { Button, Icon, Loader, Logo, Switch } from '@/shared/ui'

import { AuditPage } from './AuditPage'
import { GroupsPage } from './GroupsPage'
import { OverviewPage } from './OverviewPage'
import { StoragePage } from './StoragePage'
import { UserPage, UsersPage } from './UsersPage'
import { get, roleLabel } from './common'
import type { Role } from './common'
import styles from './AdminPage.module.scss'

type NavItem = {
    path: string
    title: string
    icon: string
    group: 'Управление' | 'Система'
}

const pages: NavItem[] = [
    { path: '/admin', title: 'Обзор', icon: 'menu-lines', group: 'Управление' },
    { path: '/admin/users', title: 'Пользователи', icon: 'users', group: 'Управление' },
    { path: '/admin/groups', title: 'Группы', icon: 'message', group: 'Управление' },
    { path: '/admin/storage', title: 'Хранилище', icon: 'files', group: 'Система' },
    { path: '/admin/audit', title: 'Аудит', icon: 'protect', group: 'Система' },
]

const navGroups: Array<'Управление' | 'Система'> = ['Управление', 'Система']

export function AdminPage() {
    const { pathname } = useLocation()
    const queryClient = useQueryClient()
    const { theme, toggle } = useTheme()

    const me = useQuery({
        queryKey: ['admin', 'me'],
        queryFn: () => get<{ id: string; role: Role }>('/me'),
        retry: false,
    })

    const user = /^\/admin\/users\/([0-9a-f-]{36})\/?$/i.exec(pathname)
    const group = /^\/admin\/groups\/([0-9a-f-]{36})\/?$/i.exec(pathname)
    const section = group
        ? pages[2]
        : user
          ? pages[1]
          : pages.find((page) => page.path === pathname.replace(/\/$/, ''))

    if (me.isPending)
        return (
            <div className={styles.center}>
                <Loader />
            </div>
        )

    if (me.isError) {
        const forbidden = me.error instanceof ApiError && me.error.status === 403

        return (
            <div className={styles.accessPage}>
                <header className={styles.accessHeader}>
                    <Logo width={78} role="img" aria-label="Chavo" />
                    <span>Админ-панель</span>
                </header>
                <main className={styles.accessMain} aria-labelledby="admin-access-title">
                    <div className={styles.accessCard}>
                        <div className={styles.accessIcon}>
                            <Icon name={forbidden ? 'lock' : 'warn'} size={24} color="inherit" />
                        </div>
                        <h1 id="admin-access-title">
                            {forbidden ? 'Доступ ограничен' : 'Админ-панель недоступна'}
                        </h1>
                        <p>
                            {forbidden
                                ? 'Для доступа к админ-панели нужна роль администратора.'
                                : 'Не удалось проверить доступ. Попробуйте ещё раз.'}
                        </p>
                        <div className={styles.accessActions}>
                            <Link to="/" className={styles.accessBack}>
                                <Icon name="arrow-left" size={18} color="inherit" />
                                Вернуться в чаты
                            </Link>
                            {!forbidden && (
                                <Button
                                    className={styles.accessRetry}
                                    variant="secondary"
                                    disabled={me.isFetching}
                                    onClick={() => void me.refetch()}
                                >
                                    {me.isFetching ? 'Проверяем…' : 'Повторить'}
                                </Button>
                            )}
                        </div>
                    </div>
                </main>
            </div>
        )
    }

    if (!section) return <Navigate to="/admin" replace />

    const pageTitle = user ? 'Пользователь' : group ? 'Группа' : section.title

    return (
        <div className={styles.shell}>
            <aside className={styles.sidebar}>
                <Link to="/admin" className={styles.workspaceHead}>
                    <div className={styles.workspaceTitle}>
                        <Logo width={74} role="img" aria-label="Chavo" />
                        <small>{roleLabel(me.data.role)}</small>
                    </div>
                </Link>

                <nav className={styles.nav} aria-label="Администрирование">
                    {navGroups.map((groupName) => (
                        <div key={groupName} className={styles.navSection}>
                            <span className={styles.navSectionLabel}>{groupName}</span>
                            {pages
                                .filter((p) => p.group === groupName)
                                .map((page) => (
                                    <NavLink
                                        key={page.path}
                                        to={page.path}
                                        end={page.path === '/admin'}
                                        className={({ isActive }) =>
                                            isActive ||
                                            (user && page.path === '/admin/users') ||
                                            (group && page.path === '/admin/groups')
                                                ? styles.navItemActive
                                                : styles.navItem
                                        }
                                    >
                                        <Icon name={page.icon} size={18} color="currentColor" />
                                        <span>{page.title}</span>
                                    </NavLink>
                                ))}
                        </div>
                    ))}
                </nav>

                <div className={styles.sidebarFooter}>
                    <div className={styles.themeRow}>
                        <span className={styles.themeLabel}>
                            <Icon
                                name={theme === 'dark' ? 'theme-dark' : 'theme-light'}
                                size={16}
                                color="currentColor"
                            />
                            {theme === 'dark' ? 'Тёмная тема' : 'Светлая тема'}
                        </span>
                        <Switch
                            checked={theme === 'dark'}
                            onChange={toggle}
                            aria-label="Переключить тему"
                        />
                    </div>
                    <Link className={styles.back} to="/">
                        <Icon name="arrow-left" size={16} color="inherit" />
                        <span>Вернуться в чаты</span>
                    </Link>
                </div>
            </aside>

            <main className={styles.main}>
                <div className={styles.mainInner}>
                    <header className={styles.pageHeader}>
                        <h1>{pageTitle}</h1>
                        <Button
                            variant="secondary"
                            icon="reload"
                            className={styles.compactBtn}
                            onClick={() => void queryClient.invalidateQueries({ queryKey: ['admin'] })}
                        >
                            Обновить
                        </Button>
                    </header>

                    {user?.[1] ? (
                        <UserPage id={user[1]} actor={me.data} key={user[1]} />
                    ) : section.path === '/admin/users' ? (
                        <UsersPage />
                    ) : section.path === '/admin/groups' ? (
                        <GroupsPage id={group?.[1]} />
                    ) : section.path === '/admin/storage' ? (
                        <StoragePage />
                    ) : section.path === '/admin/audit' ? (
                        <AuditPage />
                    ) : (
                        <OverviewPage />
                    )}
                </div>
            </main>
        </div>
    )
}
