export type User = { id: string; username: string; role: 'root' | 'staff'; must_change_password: boolean }
export type Grant = {
  access_token: string
  refresh_token: string
  access_expires_at: string
  refresh_expires_at: string
  user: User
}
export type Page<T> = { items: T[]; total: number; limit: number; offset: number }

export type Table = {
  id: string
  number: string
  active: boolean
  status: 'available' | 'occupied'
  current_session_id: string | null
}
export type Category = { id: string; name: string; active: boolean; position: number }
export type Size = { name: string; price_cents: number }
export type MenuItem = {
  id: string
  menu_number: string
  name: string
  price_cents: number // the lowest one when there are sizes
  sizes: Size[]
  active: boolean
  category: Category
}
export type OrderItem = {
  id: string
  menu_number_snapshot: string
  name_snapshot: string
  note: string
  unit_price_cents: number
  ordered_qty: number
  cancelled_qty: number
  paid_qty: number
  remaining_qty: number
  remaining_cents: number
  created_at: string
}
export type Session = {
  id: string
  table: Table
  status: 'open' | 'closed'
  opened_by: string
  opened_at: string
  closed_at: string | null
  can_close: boolean
  items: OrderItem[]
  totals: {
    ordered_cents: number
    cancelled_cents: number
    paid_cents: number
    remaining_cents: number
    remaining_qty: number
    payment_status: 'unpaid' | 'partially_paid' | 'paid'
  }
}
export type Payment = {
  id: string
  collected_by: string
  method: 'cash' | 'card'
  amount_cents: number
  created_at: string
  allocations: { id: string; order_item_id: string; quantity: number; amount_cents: number }[]
}
export type Refund = {
  id: string
  reason: string
  amount_cents: number
  created_at: string
  allocations: { id: string; order_item_id: string; quantity: number }[]
}
export type RefundPage = Page<Refund> & {
  refundable: {
    quantity: number
    amount_cents: number
    allocations: {
      payment_allocation_id: string
      order_item_id: string
      unit_price_cents: number
      remaining_qty: number
    }[]
  }
}
export type Staff = {
  id: string
  username: string
  status: 'active' | 'disabled'
  must_change_password: boolean
  created_at: string
}
export type Totals = {
  gross_collected_cents: number
  refunds_cents: number
  net_collected_cents: number
  payment_count: number
  refund_count: number
}
export type Day = { date: string; totals: Totals }
export type Collector = { id: string; username: string; status: string; days: Day[]; totals: Totals }
export type Report = Page<Collector> & { from: string; to: string; timezone: string; days: Day[]; totals: Totals }
