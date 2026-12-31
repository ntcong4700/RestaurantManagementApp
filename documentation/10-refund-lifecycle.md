# 10 — Hoàn tiền root-only và ledger bất biến

## Phạm vi

Root ghi hoàn một phần/toàn phần theo **payment allocation** và quantity nguyên,
có lý do, actor và idempotency. Root đọc lịch sử cùng số lượng/tiền còn có thể hoàn.
Staff bị từ chối cả ghi, đọc và replay refund, kể cả biết UUID/key.

**Hoàn tiền chỉ là ghi nhận thủ công**, không chuyển tiền, không gọi terminal, không
xác minh khách đã nhận tiền. Không lưu số thẻ. Báo cáo có ở [phần 11](11-revenue-reports.md).
Chưa có VAT/tip/discount,
hóa đơn thuế hoặc xác nhận đáp ứng POS/thuế Đức; không dùng MVP để vận hành thật.

Hoàn tiền **không mở lại nợ món, không reopen/đóng phiên và không giải phóng bàn**.
Món đã trả rồi hoàn vẫn được coi đã giải quyết cho mục đích close. Nếu bán lại, cần
order mới theo workflow phù hợp, không sửa payment/allocations/order cũ.

## Chạy và nâng cấp

Theo README: export environment, `make migrate-up`, `make migrate-status`, `make run`.
Binary yêu cầu versions `[1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14]`; không auto-migrate khi startup.
Migration `00008_refunds.sql` thêm refunds/allocations, guards và mở rộng cache
idempotency để tham chiếu đúng một payment hoặc refund. Giữ nguyên auth/menu/bàn,
order, payment, allocations và payment receipt cache đã có.

Refund dùng cùng `IDEMPOTENCY_RETENTION_HOURS` như payment: số nguyên 24–8760,
mặc định 168 giờ. Dùng clock PostgreSQL cho expiry; replay không gia hạn.

**Down 8 xóa toàn bộ refund/allocations/refund cache**, giữ ledger/payment cache
cũ và khôi phục schema cache version 7. Đây là mất lịch sử tài chính và deduplication
refund, không phải thao tác vận hành an toàn. Cần backup/review và dừng retry clients;
không tự rollback production. Migrations 1–7 không bị sửa.

## API

Prefix `/api/v1`; bearer token, root đã đổi password tạm. Guard chạy trước mọi
ID/key/body/query validation; application và SQL adapter cũng kiểm tra quyền.
Timeout 10 giây, JSON tối đa 8 KiB, `Content-Type: application/json`.
Response có `X-Request-ID` và `Cache-Control: no-store`.
Routes: [`backend/internal/transport/http/payments.go`](../backend/internal/transport/http/payments.go).

### POST `/payments/{id}/refunds`

Bắt buộc đúng một header `Idempotency-Key`, 1–128 ký tự `[A-Za-z0-9._:-]`,
phân biệt hoa/thường. Không nhận query parameters.

```json
{
  "reason":"Khách trả lại món",
  "items":[{"payment_allocation_id":"<uuid>","quantity":1}]
}
```

Hoặc hoàn toàn bộ **phần chưa hoàn** của payment:

```json
{"reason":"Hoàn phần còn lại","refund_all":true}
```

Chỉ một mode. `refund_all:false`, null, items rỗng, cả hai mode, trùng allocation,
UUID sai, field lạ (kể cả nested), quantity không nguyên hoặc ngoài 1–1.000.000 bị `400`.
Selected mode tối đa 100 allocations/request, vẫn chịu giới hạn 8 KiB.
Refund-all có thể chọn tối đa 1000 allocations của payment.

Reason trim, 1–500 Unicode code points, không control characters bên trong;
không normalize NFC/bỏ dấu. Server không nhận amount, unit price, currency,
collector, processor hoặc timestamp từ client.

Allocation phải thuộc đúng payment; ID line order không thay cho payment allocation ID.
Hoàn không vượt `paid allocation quantity - tổng quantity đã hoàn`. Amount tính
từ đơn giá snapshot của payment allocation, không phải giá menu hiện tại. Tiền int64
EUR cents, có kiểm tra overflow, không float; client JavaScript cần giữ chính xác int64.
Món giá 0 vẫn hoàn theo đơn vị, amount có thể 0; payment hết refundable units trả `409`.

Thành công `201`:

- `refund`: ID, payment_id, session_id, **collected_by gốc**, processed_by=root,
  reason, amount_cents, EUR, created_at do server cấp.
- `refund.allocations`: ID, payment_allocation_id, order_item_id, quantity,
  unit_price_cents, amount_cents; sort theo payment_allocation_id.
- `refundable`: tổng quantity/amount còn hoàn được và capacity từng allocation.
  Đây là snapshot sau thao tác gốc; replay không tính lại.

Cho phép hoàn khi phiên còn open hoặc đã closed, bàn đã có phiên mới/inactive,
hoặc collector gốc đã disabled. Refund không thay `paid_qty`, dining payment_status,
remaining debt hoặc current_session_id. Payment vẫn là gross collection bất biến,
không bị giảm amount hoặc xóa sau refund. Chưa có endpoint sửa/xóa refund.

### GET `/payments/{id}/refunds`

**Chỉ root**, kể cả payment của chính staff đang đăng nhập.
Query `limit` mặc định 20, 1–100; `offset` mặc định 0, 0–10.000.
Từ chối tham số lạ/trùng/rỗng. Trả `items`, `total`, `limit`, `offset`, `refundable`.
Refunds sort `created_at`, rồi ID; allocations/capacity sort payment_allocation_id.
Trang rỗng vẫn có `items: []`, total và current capacity.

`refundable.allocations` gồm paid_qty, refunded_qty, remaining_qty và remaining_cents
cho từng original allocation. Remaining ở đây là **refund capacity**, không phải
công nợ dining. GET là trạng thái hiện tại; cached POST receipt có thể cũ.
Count/page/capacity nhất quán trong request dưới shared table/session/payment locks;
nhiều request pagination không có snapshot dài hạn. Offset cap không phải ledger export.

### Ví dụ curl

```sh
# PAYMENT_ID / PAYMENT_ALLOCATION_ID lấy từ payment API.
# Lưu REFUND_KEY trước khi gửi; retry cùng key, cùng root và cùng body.
curl -i -X POST "http://127.0.0.1:8080/api/v1/payments/$PAYMENT_ID/refunds" \
  -H "Authorization: Bearer $ROOT_ACCESS_TOKEN" \
  -H "Idempotency-Key: $REFUND_KEY" \
  -H "Content-Type: application/json" \
  --data "{\"reason\":\"Khách trả lại món\",\"items\":[{\"payment_allocation_id\":\"$PAYMENT_ALLOCATION_ID\",\"quantity\":1}]}"
```

## Idempotency, concurrency và bảo vệ dữ liệu

Scope: user ID + endpoint refund của payment cụ thể + key; khác endpoint với payment
nên cùng root/key không ghi đè payment receipt. Payload canonical gồm trimmed reason,
mode, UUID lowercase và selections sort; đổi lý do/số lượng/mode là khác payload.
Cùng key/cùng payload trước expiry trả `201` gốc; khác valid payload trả `409`,
code `idempotency_conflict`. Không thêm ledger/audit khi replay.

Replay vẫn kiểm tra quyền root hiện tại; token revoked hoặc forced password change
không được đọc cache. Restart process không làm mất receipt. Chỉ success được cache;
validation/conflict/audit/commit lỗi rollback reservation. Request ID mỗi response là mới.
Sau expiry key có thể đại diện thao tác mới: không tái sử dụng key cũ hoặc đổi key
khi chưa biết kết quả. Timeout sau commit cần retry đúng root/payment/key/body trong
retention. Không có background purge; cache có thể tồn tại lâu hơn cửa sổ cấu hình.

Thứ tự lock: auth user → auth session → idempotency row → table → dining session
→ order items theo ID → payment → payment allocations theo ID. Shared actor locks
cho phép hai request cùng root cạnh tranh thật. Parent/session protocol dùng chung
với add/pay/cancel/close; sau chờ lock, refund sums đọc lại bằng statement mới.
Refund, allocations, cached receipt/status/key và `refund.created` audit commit
trong **một transaction**; không có terminal/pending operation ngoài transaction.

DB bảo vệ FK RESTRICT, quantity/price/currency bounds, allocation đúng payment,
sum refunded units không vượt paid units, header amount khớp tổng allocation có ít
nhất một entry lúc commit, và không UPDATE/DELETE refund history. Cache committed
phải có đúng một resource payment/refund và receipt. Triggers không thay thế quyền
DB/protocol app hoặc chống DBA DDL bypass. Không thao tác refund bằng SQL trên DB vận hành.

Reason lưu ở refund record/cache, audit metadata `{}`; không log key, body/reason,
password/token hoặc raw SQL. Collector gốc và refund processor giữ riêng để báo cáo
sau này có thể phân bổ refund theo collector gốc tại ngày hoàn, không phải ngày thu.

## Lỗi, tests và phần tiếp theo

`400`: body/ID/key/reason/quantity sai. `401`: token/account hết hiệu lực.
`403`: staff hoặc forced password change. `404`: payment/allocation không tồn tại
hoặc allocation thuộc payment khác. `409`: vượt capacity/hết units hoặc key conflict.
`413`/`415`: body/media type; `500`: lỗi nội bộ chung, không lộ chi tiết DB.

```sh
make fmt-check vet build
# Chỉ database test riêng:
TEST_DATABASE_URL='postgres://user:password@127.0.0.1:5432/restaurant_test?sslmode=disable' make test-integration
```

Tests gồm root-only ở HTTP/application/adapter; strict inputs; partial/full/free
refund; original-price snapshot; collector disabled; pagination/capacity; canonical
retry/restart/expiry; không reopen debt/bàn; receipt payment gốc giữ nguyên;
audit rollback/deferred commit failure; DB history/totals/over-refund constraints.
Races: cùng key/cùng payload, cùng key/khác reason, khác key tranh refund cuối,
refund/pay, refund/cancel, refund/close. Migration 7→8/down/up giữ payment ledger/cache.

Đã smoke-test local với binary thật và PostgreSQL test riêng: migration 8, bootstrap
root qua PTY kín, staff onboarding/RBAC, partial/full refund dùng snapshot cũ,
collector disabled, không reopen debt/bàn và không ảnh hưởng phiên mới của bàn.
History/capacity đúng; receipt gốc replay sau restart. HTTP đồng thời cùng key trả
cùng receipt, khác key tranh refund cuối nhận một `201`/một `409`. Root logout
không replay được. SIGTERM sạch, logs không chứa password/token/key/reason.
CI chạy Go tests; binary/PTY smoke là kiểm tra local bổ sung.

Files: `backend/internal/payments/{domain,application,adapters/postgres}/refund*.go`,
`backend/internal/transport/http/refunds*.go`, `backend/migrations/00008_refunds.sql`.
Báo cáo root-only Europe/Berlin/DST/gross/refunds/net đã có ở phần 11.
E2E/image/backup/restore có ở phần 12; release chờ user duyệt.
