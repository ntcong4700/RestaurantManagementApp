import { Link } from 'react-router'
import { dateTime, tableName } from '../format'
import { recentSessions } from '../recent'

export function History() {
  const sessions = recentSessions()
  return (
    <>
      <div className="page-head"><h1>Phiên đã đóng</h1></div>
      <p className="muted">Chỉ gồm các phiên được đóng trên thiết bị và trình duyệt này (tối đa 50). Mở phiên để xem hóa đơn hoặc hoàn tiền.</p>
      {sessions.length === 0 ? <p className="empty">Chưa đóng phiên nào trên thiết bị này.</p> : (
        <ul className="rows">
          {sessions.map((session) => (
            <li key={session.id}>
              <Link to={`/sessions/${session.id}`}><strong>{tableName(session.table)}</strong><span>{dateTime(session.closedAt)}</span></Link>
            </li>
          ))}
        </ul>
      )}
    </>
  )
}
