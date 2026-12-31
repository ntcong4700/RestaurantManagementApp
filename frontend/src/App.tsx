import { useState } from 'react'
import { Link, NavLink, Navigate, Outlet, Route, Routes } from 'react-router'
import { logout } from './api'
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
  const links: [string, string][] = [['/', 'Bàn'], ['/history', 'Phiên đã đóng']]
  if (user.role === 'root') {
    links.push(['/admin/menu', 'Thực đơn'], ['/admin/tables', 'Quản lý bàn'], ['/admin/staff', 'Nhân viên'], ['/admin/reports', 'Doanh thu'])
  }
  return (
    <>
      <header className="topbar">
        <Link to="/" className="brand">Nhà hàng</Link>
        <nav aria-label="Chính">
          {links.map(([to, label]) => <NavLink key={to} to={to} end={to === '/'}>{label}</NavLink>)}
        </nav>
        <div className="account">
          <Link to="/password" title="Đổi mật khẩu">{user.username}</Link>
          <Button
            tone="quiet"
            busy={leaving}
            onClick={() => {
              setLeaving(true)
              // The local session is cleared even if the server is unreachable.
              void logout().catch(() => {})
            }}
          >
            Đăng xuất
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
