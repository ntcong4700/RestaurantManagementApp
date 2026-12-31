# 08 — Order, snapshot và đóng phiên

## Phạm vi

Root/staff đã hoàn thành đổi password tạm được thêm món và đọc order/tổng còn lại.
Chỉ root hủy phần chưa thanh toán, có lý do và actor. Root/staff đóng phiên
explicit khi không còn đơn vị chưa giải quyết; không tự đóng sau hủy/thanh toán.

Payment/split và idempotency đã có ở [phần 09](09-payment-split.md).
Refund đã có ở [phần 10](10-refund-lifecycle.md), báo cáo ở
[phần 11](11-revenue-reports.md). Migration 6 tạo
ledger nền `payments`/`payment_allocations` để tính paid quantities và kiểm thử
invariant trên dữ liệu thật; tạo schema không có nghĩa tính năng thanh toán đã xong.
Không chèn payment hoặc đóng phiên qua SQL trên DB vận hành. Chưa dùng để bán hàng.

## Chạy và nâng cấp

Theo README: export environment, `make migrate-up`, `make migrate-status`, `make run`.
Binary yêu cầu versions `[1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14]`; không auto-migrate khi startup.
Migration `00006_orders.sql` giữ nguyên users/auth/menu/bàn/phiên cũ.
Phiên cũ chưa có món đọc thành `items: []`, totals 0, `payment_status: unpaid`.

**Down 6 xóa toàn bộ order/cancellation/payment/allocation và guards của phần này.**
Không rollback production khi chưa review/backup; không dùng binary mới với schema 5.

## API

Prefix `/api/v1`, bearer access token, JSON tối đa 8 KiB. Guard chạy trước validation;
field lạ, null sai kiểu hoặc JSON không nguyên vẹn bị từ chối. Response có request ID
và `Cache-Control: no-store`. Routes:
[`backend/internal/transport/http/dining.go`](../backend/internal/transport/http/dining.go).

| Method | Endpoint | Quyền | Thành công |
|---|---|---|---|
| POST | `/sessions/{id}/items` | root/staff | `201`, line snapshot |
| POST | `/sessions/{id}/items/{itemId}/cancellations` | root | `201`, cancellation + updated item |
| POST | `/sessions/{id}/close` | root/staff | `200`, closed session detail |
| GET | `/sessions/{id}` | root/staff | `200`, metadata + items/totals/can_close |

### Thêm món

```json
{"menu_number":"a01","quantity":3}
```

Hoặc `{"menu_item_id":"<uuid>","quantity":3}`, không gửi cả hai. Menu number được
uppercase; `01` vẫn khác `1`. Quantity nguyên 1–1.000.000. Không nhận tên/giá/currency
hoặc actor/timestamp từ client. Server đọc và khóa menu item + category, kiểm tra active
lại ngay trong transaction; kết quả search cũ không đủ quyền đặt món inactive.

Món có size bắt buộc gửi thêm `"size":"Klein"` (đúng tên size); món không có size thì không
được gửi. Sai, thiếu hoặc size vừa bị bỏ: `409`. Snapshot ghi tên `Bún bò Huế (Klein)` và giá
của size đó, trigger DB kiểm tra lại cả hai.

Có thể gửi thêm `"note":"không hành"`: yêu cầu của khách cho dòng đó, tối đa 200 ký tự, một dòng
chữ. Để trống là không có. Đã gửi thì không sửa được; ghi sai thì hủy dòng và gọi lại.

Mỗi lần gọi tạo line UUID riêng, không gộp/sửa line cũ. Snapshot gồm menu number, name,
unit_price_cents, EUR; sửa menu sau đó không thay đổi order. Tối đa 1000 lines/phiên,
kể cả lines đã hủy. Thứ tự đọc `created_at`, rồi ID; không có pagination order.

Chỉ thêm khi phiên open và chưa paid hết. Sau thanh toán một phần vẫn thêm được;
khi có paid units và remaining_qty=0 thì từ chối. Phiên rỗng/all-cancelled chưa có
paid units vẫn có thể thêm. Closed session không reopen hoặc nhận order mới.

### Số lượng và tiền

Mỗi line: `ordered_qty`, `cancelled_qty`, `paid_qty` (sum allocations),
`remaining_qty = ordered - cancelled - paid`, cùng `ordered_cents`, `remaining_cents`.
Order totals còn có cancelled/paid cents, tổng quantities và currency EUR.
Tiền dùng int64 cents, không float; kiểm tra overflow cả phép nhân và tổng trước ghi.
JSON int64 có thể vượt độ chính xác của JavaScript Number; client cần parser phù hợp.

`payment_status`:

- Không có paid units: `unpaid`, kể cả rỗng hoặc hủy hết.
- Có paid units, còn remaining units: `partially_paid`.
- Có paid units, hết remaining units: `paid`.

Món giá 0 vẫn phải được allocation/hủy theo quantity. `remaining_cents=0` không đủ
để cho phép close. `can_close` chỉ true khi open và remaining_qty=0.
GET trả snapshot nhất quán trong transaction có shared parent/session locks.
Nested `table` vẫn phản ánh label/occupancy hiện tại, không phải snapshot lịch sử.

### Hủy và đóng phiên

```json
{"quantity":1,"reason":"Khách đổi món"}
```

Reason trim, 1–500 Unicode code points, không control characters bên trong.
Hủy không vượt remaining_qty và không thay đổi paid allocations; không tạo payment
âm hoặc refund. Cancellation event immutable, giữ actor/reason/thời điểm; counter và
event phải khớp lúc commit. Không xóa/sửa snapshots/ordered quantity đã ghi.

Close gửi `{}`; phiên rỗng hoặc hủy hết được đóng. Có món chưa trả/hủy thì `409`,
kể cả món giá 0. Close lặp lại trả `409`; không có grace/idempotent success.
closed_at do server cấp, không trước opened_at. Bàn available sau commit và phiên mới
có UUID khác; lịch sử cũ giữ nguyên. Logout/reset/khóa staff không đóng dining session.

Add/cancel/open chưa có idempotency. Timeout sau commit có thể đã ghi thành công:
đọc lại phiên trước khi quyết định retry, không tự động retry mutations vì có thể lặp món/hủy.
Đọc lại không phải bảo đảm deduplication nếu nhiều người đang cùng thao tác.

## Transaction và DB

Thứ tự: auth user → auth session → table → dining session → order items theo ID
→ menu item → category (nếu thêm). Order mutations giữ table/session `FOR UPDATE`,
đọc detail dùng `FOR SHARE`. Sau khi chờ lock, quantities/allocations được đọc bằng
statement mới. Payment writer phần 09 dùng cùng thứ tự, không commit payment
và allocations thành các transaction độc lập.

Ledger hiện chỉ có successful manual records, không có trạng thái pending hay job ngoài
transaction. Lock serialization ngăn close trong khi settlement transaction đang ghi;
API payment/idempotency đã bổ sung ở phần 09.

DB bảo vệ snapshots/identity/history, qty bounds, EUR, multiplication bounds, active
menu khi insert, closed-session writes, allocation price/session/remaining limits và
unsettled close. Deferred constraints kiểm tra payment header = tổng allocations có
ít nhất một entry (kể cả giá 0), cancellation counter = tổng events. FK RESTRICT,
payment/allocation/cancellation history không UPDATE/DELETE. App kiểm tra tổng tiền
phiên overflow và quyền actor; triggers không thay thế transaction protocol, quyền DB
hoặc chống DBA có DDL/superuser. Không hỗ trợ writer SQL tùy ý bỏ qua API.

Audit cùng transaction:
`dining.order_item_added`, `dining.order_item_cancelled`, `dining.session_closed`.
Audit lỗi rollback cả mutation/counter/event. Reason lưu trong cancellation, audit
metadata `{}`; không log request body, password/token hoặc raw database errors.

## Lỗi và kiểm thử

`400`: ID/body/quantity/reason sai hoặc overflow. `401`: token/account hết hiệu lực.
`403`: staff hủy hoặc forced password change. `404`: session/menu/item không tồn tại
hoặc item thuộc phiên khác. `409`: closed/fully-paid, inactive menu/category,
vượt remaining, 1000-line cap, close còn units. `413`/`415`: body/media type.
`500`: lỗi nội bộ chung.

```sh
make fmt-check vet build
# Chỉ database test riêng:
TEST_DATABASE_URL='postgres://user:password@127.0.0.1:5432/restaurant_test?sslmode=disable' make test-integration
```

Tests gồm snapshot sau đổi menu, lookup số/ID, strict input/RBAC, revalidation inactive,
integer overflow, paid/cancelled/remaining quantities, free/all-cancelled close,
partial-payment add và fully-paid rejection, cross-session cancellation, audit rollback,
cancel/cancel, cancel/settlement và close/add races, raw DB constraints, 1000-line cap,
migration 5→6/down/up giữ dữ liệu cũ.
Settlement SQL chỉ dùng fixture trong schema PostgreSQL test cách ly; không phải payment API.

Đã smoke-test local với binary thật và PostgreSQL test riêng: migration 6, bootstrap
root qua PTY kín, staff onboarding, lookup số/ID, snapshot sau sửa menu, totals,
cancel RBAC/limits, close/reopen, inactive rejection và xác nhận khi đó chưa mount payment API.
SIGTERM sạch; logs không chứa password/token. CI chạy Go tests; binary/PTY smoke là
kiểm tra local bổ sung.

Files: `backend/internal/dining/{domain,application,adapters/postgres}/order*.go`,
`backend/internal/transport/http/orders*.go`, `backend/migrations/00006_orders.sql`.
Payment/split có ở phần 09, refund ở phần 10, báo cáo ở phần 11.
