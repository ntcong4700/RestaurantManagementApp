# 09 — Thanh toán thủ công, split và idempotency

## Phạm vi

Root/staff đã đổi password tạm được ghi thanh toán cash/card theo số lượng nguyên
của từng line hoặc toàn bộ phần còn lại, và xem lịch sử payment của phiên.
Server tính integer EUR cents từ order snapshot; không nhận số tiền/giá từ client.

**Đây chỉ là ghi nhận thủ công**, không charge terminal, không xác minh tiền đã vào
tài khoản, không lưu dữ liệu thẻ. Refund root-only có ở [phần 10](10-refund-lifecycle.md).
Báo cáo có ở [phần 11](11-revenue-reports.md). Chưa có VAT/tip/discount hoặc
hóa đơn thuế; chưa khẳng định đáp ứng POS/thuế Đức. Không dùng MVP để vận hành thật.

## Cấu hình và migration

Export environment như README, chạy `make migrate-up`, `make migrate-status`, `make run`.
Binary yêu cầu versions `[1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14]`; không auto-migrate khi startup.
Migration 7 thêm `idempotency_keys`, index và deferred constraint chống committed
reservation thiếu receipt; không thay đổi payment/order/auth/menu/bàn hiện có.

`IDEMPOTENCY_RETENTION_HOURS`: số nguyên 24–8760, mặc định **168 giờ (7 ngày)**.
Giá trị sai làm server từ chối startup, thông báo không echo environment value.
Retention dùng clock PostgreSQL, không dùng timestamp client. Thay cấu hình chỉ
ảnh hưởng thao tác mới; replay không gia hạn bản ghi cũ.

**Down 7 xóa keys/receipt cache nhưng giữ ledger và order.** Mất khả năng deduplicate
request cũ sau rollback: backup/review và dừng retry clients trước mọi rollback.
Không tự rollback production. Không sửa migrations 1–6 đã phát hành.

## API

Prefix `/api/v1`; bearer token, guard trước key/body/ID/query validation, timeout 10 giây.
JSON tối đa 8 KiB, `Content-Type: application/json`, từ chối field lạ cả trong selection.
Mọi response có `X-Request-ID` và `Cache-Control: no-store`; không dùng cookies.
Routes: [`backend/internal/transport/http/payments.go`](../backend/internal/transport/http/payments.go).

### POST `/sessions/{id}/payments`

Header bắt buộc đúng một `Idempotency-Key`: 1–128 ký tự `[A-Za-z0-9._:-]`,
phân biệt hoa/thường. Một key mới cho mỗi thao tác mong muốn; giữ nguyên key khi retry.
Không nhận query parameters trên POST.

```json
{"method":"cash","items":[{"order_item_id":"<uuid>","quantity":1}]}
```

Hoặc:

```json
{"method":"card","pay_all":true}
```

Chỉ một mode. `pay_all:false`, null, items rỗng, cả hai mode, trùng item ID,
UUID sai, quantity không nguyên hoặc ngoài 1–1.000.000 bị `400`.
Selected mode tối đa **100 lines/request** và vẫn chịu giới hạn 8 KiB.
Pay-all chọn tối đa 1000 lines còn đơn vị chưa giải quyết trong phiên hiện tại.
Không chia lẻ một đơn vị. Một line có qty 3 có thể trả 1 rồi 2.

Phiên phải open, selections thuộc đúng phiên và không vượt remaining_qty.
Không trả phần đã hủy/đã trả. Menu đã đổi giá hoặc ngừng bán không ảnh hưởng snapshot.
Món giá 0 được allocation với amount 0; vẫn phải giải quyết quantity.
Phiên rỗng/đã settled/hủy hết không tạo payment rỗng (`409`).

Thành công `201`:

- `payment`: ID, session_id, collected_by, method, amount_cents, EUR, created_at.
- `payment.allocations`: ID, order_item_id, quantity, unit_price_cents, amount_cents,
  sort theo order_item_id.
- `remaining`: quantity, amount_cents, EUR, payment_status, can_close.

Actor lấy từ token; ID/thời gian do server cấp. Tổng, phép nhân và tổng cộng đều
kiểm tra int64 overflow, không float. Client JavaScript cần parser giữ chính xác int64.
Payment/allocations immutable, không có API sửa/xóa. `remaining` là snapshot tại
thao tác gốc; sau replay có thể khác tình trạng hiện tại. GET session để đọc live totals.

Sau partial payment vẫn được gọi thêm món. Payment không tự close; nhân viên gửi
`POST /sessions/{id}/close` với `{}` khi đủ điều kiện. Hủy không chiếm phần đã trả.
Root/staff có quyền payment giống nhau; chỉ root hủy/hoàn (phần 10).
Refund không giảm dining paid quantities hoặc rewrite payment receipt gốc.

### GET `/sessions/{id}/payments`

Root/staff đọc lịch sử cả phiên open/closed và collector đã disabled.
Query `limit` mặc định 20, 1–100; `offset` mặc định 0, 0–10.000.
Từ chối tham số lạ/trùng/rỗng. Trả `items`, `total`, `limit`, `offset`.
Items gồm payment + allocations, không có cached remaining snapshot.
Sort `created_at`, rồi payment ID; allocations sort order_item_id.
Trang rỗng vẫn có total và `items: []`.

Count/page/allocations được đọc dưới shared table/session locks, nhất quán trong
request; nhiều lần pagination không giữ snapshot dài hạn. Offset cap không phải
export đầy đủ ledger; báo cáo có ở phần 11, chưa có công cụ export.

### Ví dụ curl

```sh
# SESSION_ID, ORDER_ITEM_ID và ACCESS_TOKEN lấy từ các API trước đó.
# Tự tạo và lưu PAYMENT_KEY trước khi gửi; retry dùng lại đúng key/body.
curl -i -X POST "http://127.0.0.1:8080/api/v1/sessions/$SESSION_ID/payments" \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H "Idempotency-Key: $PAYMENT_KEY" \
  -H "Content-Type: application/json" \
  --data "{\"method\":\"cash\",\"items\":[{\"order_item_id\":\"$ORDER_ITEM_ID\",\"quantity\":1}]}"
```

## Idempotency và retry

Scope: **user ID + endpoint của session cụ thể + key**. Không scope theo access token:
login/refresh lại cùng user vẫn replay; user khác/session khác là thao tác khác.
Không chuyển request mơ hồ sang user khác để retry vì có thể ghi lần hai.

Payload canonical: method, mode, UUID lowercase và selections sort theo item ID.
Thứ tự items/JSON fields không ảnh hưởng; method/quantity/mode thay đổi thì khác payload.
Fingerprint SHA-256 chỉ dùng để so khớp request, không lưu body request thô/credentials.

- Cùng key + payload trước expiry → receipt/status **201** gốc, không thêm ledger/audit.
- Cùng key + payload khác trước expiry → `409`, code `idempotency_conflict`.
- Replay vẫn yêu cầu auth hiện tại và completed password change. Disabled/revoked
  user không được đọc cached receipt. Session closed không ngăn replay thành công cũ.
- Chỉ **success** được lưu; validation/conflict/lỗi nội bộ rollback reservation.
- Sau expiry, key có thể được tái sử dụng cho thao tác mới. Payment cũ vẫn giữ nguyên.
  Không tự retry key cũ quá cửa sổ retention, không tạo key mới khi chưa biết kết quả cũ.
- Timeout/đứt kết nối sau commit: retry đúng user/session/key/body trong retention.
  Server restart vẫn đọc cache DB. Request ID mỗi response là mới, không nằm trong cache.

Hiện lazy reuse theo expiry khi request tới; không có background purge/retention job.
Keys không được truy cập có thể lưu lâu hơn cấu hình. Không xóa payment theo expiry.
Payload/status/schema cache hiện chỉ phục vụ successful payment API version này;
thay response schema trong tương lai cần kế hoạch tương thích receipt đã lưu.

## Transactions và concurrency

Thứ tự lock: auth user → auth session → idempotency row → table → dining session
→ order items theo ID. Shared actor locks cho phép cùng user cạnh tranh thật.
Business locks dùng chung helpers `LockSession`/`LoadOrder` với add/cancel/close.
Sau chờ lock, quantities/allocations đọc lại bằng statement mới.

Reservation `INSERT ... ON CONFLICT DO NOTHING`, rồi đọc row `FOR UPDATE` ở
statement mới khi đã có key. Hai request cùng key chờ nhau; chỉ một ghi mới.
Payment + allocations + receipt/status/key + audit commit **cùng transaction**.
Không có pending payment bên ngoài transaction hoặc gọi terminal trong lock.
Hai key tranh đơn vị cuối: một `201`, một `409`; không âm remaining.
Close/cancel cùng lock order, không được bỏ qua payment đang ghi.

Audit: `payment.created`, entity payment ID, actor collector, metadata `{}`.
Replay không tạo audit mutation trùng. Audit/constraint/commit lỗi rollback toàn bộ.
Không log key, token/password, raw SQL, payload hoặc dữ liệu thẻ.
DB guards phần 08 vẫn bảo vệ totals/remaining/history; deferred key constraint
chặn committed reservation rỗng. Triggers không thay thế quyền DB/protocol của app.

## Kiểm thử và files

```sh
make fmt-check vet build
# Chỉ database test riêng:
TEST_DATABASE_URL='postgres://user:password@127.0.0.1:5432/restaurant_test?sslmode=disable' make test-integration
```

Tests gồm split/snapshot/pay-all, partial-payment add, free units, cancellation bounds,
history pagination, canonical retry/restart/closed-session replay, actor/endpoint scope,
expiry/minimum retention, auth trước validation, unknown nested fields, duplicate headers,
cross-session/missing/excess quantities, audit rollback và deferred commit failure.
Races: cùng key/cùng payload, cùng key/khác payload, khác key tranh đơn vị cuối,
payment/cancel, payment/close. Migration 6→7/down/up giữ ledger/order cũ.

Đã smoke-test local với binary thật và PostgreSQL test riêng: migration 7, bootstrap
root qua PTY kín, staff onboarding, split/snapshots/pay-all/history/close. Receipt gốc
được replay sau close và sau restart process. HTTP đồng thời cùng key trả cùng một
receipt; root/staff khác key tranh phần cuối nhận một `201`/một `409`. Token revoked
không replay được; khi đó refund API chưa mount. SIGTERM sạch, logs không chứa password,
token hoặc idempotency key. CI chạy Go tests; binary/PTY smoke là kiểm tra local bổ sung.

Files chính: `backend/internal/payments/{domain,application,adapters/postgres}/`,
`backend/internal/transport/http/payments*.go`, `backend/migrations/00007_payment_idempotency.sql`.
Refund có ở phần 10, báo cáo ở phần 11, kiểm thử/chuẩn bị release ở phần 12.
