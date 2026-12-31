import { useEffect, useRef, useState } from 'react'
import { Link, NavLink, Navigate, Outlet, Route, Routes, useLocation } from 'react-router'
import { logout } from './api'
import { Bowl } from './Bowl'
import { Icon, type IconName } from './Icon'
import { ChangePassword, Login } from './pages/Account'
import { History } from './pages/History'
import { MenuAdmin } from './pages/MenuAdmin'
import { Reports } from './pages/Reports'
import { SessionPage } from './pages/Session'
import { StaffPage } from './pages/Staff'
import { Tables } from './pages/Tables'
import { TablesAdmin } from './pages/TablesAdmin'
import { Button } from './ui'
import { useUser } from './user'

function Layout() {
  const user = useUser()!
  const [leaving, setLeaving] = useState(false)
  const { pathname } = useLocation()
  const menu = useRef<HTMLElement>(null)
  // On a narrow desktop window the links scroll sideways: keep the current one in sight.
  useEffect(() => {
    const show = () => {
      const active = menu.current?.querySelector<HTMLElement>('.active')
      if (active) menu.current!.scrollLeft = active.offsetLeft - (menu.current!.clientWidth - active.offsetWidth) / 2
    }
    show()
    window.addEventListener('resize', show)
    return () => window.removeEventListener('resize', show)
  }, [pathname])
  // Path, name, and the one word that fits under an icon in the phone's tab bar.
  const links: [string, string, string, IconName][] = [['/', 'Tables', 'Tables', 'tables'], ['/history', 'Closed bills', 'Bills', 'bills']]
  if (user.role === 'root') {
    links.push(
      ['/admin/menu', 'Menu', 'Menu', 'menu'], ['/admin/tables', 'Manage tables', 'Manage', 'manage'],
      ['/admin/staff', 'Staff', 'Staff', 'staff'], ['/admin/reports', 'Revenue', 'Revenue', 'revenue'],
    )
  }
  return (
    <>
      <header className="topbar">
        <Link to="/" className="brand"><Bowl />Restaurant</Link>
        <nav aria-label="Main" ref={menu}>
          {links.map(([to, label, short, icon]) => (
            <NavLink key={to} to={to} end={to === '/'} aria-label={label}>
              <Icon name={icon} /><span className="full">{label}</span><span className="short">{short}</span>
            </NavLink>
          ))}
        </nav>
        <div className="account">
          <Link to="/password" title="Change password">{user.username}</Link>
          <Button
            tone="quiet"
            busy={leaving}
            onClick={() => {
              setLeaving(true)
              // The local session is cleared even if the server is unreachable.
              void logout().catch(() => {})
            }}
          >
            Sign out
          </Button>
        </div>
      </header>
      <main className="page"><Outlet /></main>
    </>
  )
}

export function App() {
  const user = useUser()
  if (!user) return <Login />
  if (user.must_change_password) return <ChangePassword forced />
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route index element={<Tables />} />
        <Route path="sessions/:id" element={<SessionPage />} />
        <Route path="history" element={<History />} />
        <Route path="password" element={<ChangePassword />} />
        {user.role === 'root' && (
          <Route path="admin">
            <Route path="menu" element={<MenuAdmin />} />
            <Route path="tables" element={<TablesAdmin />} />
            <Route path="staff" element={<StaffPage />} />
            <Route path="reports" element={<Reports />} />
          </Route>
        )}
        <Route path="*" element={<Navigate to="/" replace />} />
      </Route>
    </Routes>
  )
}
