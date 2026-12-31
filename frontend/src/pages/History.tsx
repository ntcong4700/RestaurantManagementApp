import { Link } from 'react-router'
import { dateTime, tableName } from '../format'
import { recentSessions } from '../recent'

export function History() {
  const sessions = recentSessions()
  return (
    <>
      <div className="page-head"><h1>Closed bills</h1></div>
      <p className="muted">Only bills closed in this browser on this device (up to 50). Open one to view it or make a refund.</p>
      {sessions.length === 0 ? <p className="empty">No bills have been closed on this device yet.</p> : (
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
