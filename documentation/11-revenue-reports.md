# 11 — Báo cáo dòng tiền theo ngày/người thu

## Phạm vi và ý nghĩa

Root xem gross collected, refunds và net collected theo **ngày địa phương và người
thu gốc**, cùng tổng kỳ. Có phân trang collector, giữ nhân viên đã disabled và root
nếu có thu tiền. Staff không được xem, kể cả biết ID nhân viên hoặc query hợp lệ.

Đây là **dòng tiền ghi nhận thủ công**, không chứng minh tiền thật đã vào/ra tài khoản,
không phải doanh thu kế toán thuần hoặc doanh thu không VAT. Chưa có VAT/tip/discount,
hóa đơn thuế, export ledger hoặc xác nhận đáp ứng POS/thuế Đức. Chưa dùng MVP để vận hành thật.

- `gross_collected_cents`: tổng payment headers trong kỳ, không trừ refund.
- `refunds_cents`: tổng refund headers trong kỳ.
- `net_collected_cents = gross - refunds`, **có thể âm**.
- `payment_count`, `refund_count`: số sự kiện, không phải số allocations/đơn vị món.

Payment tính vào ngày thu. Refund tính vào **ngày hoàn**, phân bổ về
`payments.collected_by` gốc, không phải root `refunds.processed_by`.
Payment ngoài kỳ vẫn có thể tạo refund thuộc kỳ. Hủy món chưa trả không phải refund
và không tạo doanh thu âm. Payment/refund giá 0 vẫn là sự kiện và vẫn hiện collector.
Không nhân header amount theo số allocation; không dùng order date hoặc session close date.

## Chạy và migration

Theo README: export environment, `make migrate-up`, `make migrate-status`, `make run`.
Binary yêu cầu versions `[1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14]`; không auto-migrate lúc startup.
Migration `00009_report_indexes.sql` thêm index payment `(created_at,collected_by)`
include amount. Refund time-range index đã có ở version 8.

Up/down 9 chỉ thay index, giữ auth/menu/order/payment/refund/cache/audit. Tạo index
trong migration transaction thông thường, **không concurrent/online**: có thể chặn
ghi khi dữ liệu lớn. Review/backup và bố trí maintenance window trước deploy thật.
Không tự rollback production. Schema exact-version readiness vẫn áp dụng.

Timezone cố định `Europe/Berlin`, không có query/env để đổi ngày kinh doanh.
Go dùng IANA timezone data và embed `time/tzdata` làm fallback cho image tối giản.
Không cần timezone mặc định của process/DB là Berlin.

## API

`GET /api/v1/reports/revenue/daily?from=2026-03-28&to=2026-03-30`

Bearer token của root đã hoàn thành đổi password tạm. Guard chạy trước query/date
validation; application và SQL adapter cũng enforce root. Timeout 10 giây.
Response có `X-Request-ID`, `Cache-Control: no-store`; không dùng idempotency/cache.
Route: [`backend/internal/transport/http/reports.go`](../backend/internal/transport/http/reports.go).

| Query | Quy tắc |
|---|---|
| `from` | Bắt buộc, đúng `YYYY-MM-DD`, năm 1900–9998 |
| `to` | Bắt buộc, inclusive, cùng giới hạn năm; không trước from |
| `limit` | Mặc định 20, 1–100 collectors |
| `offset` | Mặc định 0, 0–10.000 |

Tối đa **31 ngày lịch địa phương** inclusive. Từ chối giá trị rỗng, tham số lạ/trùng,
ngày không tồn tại, datetime thay cho date hoặc query sai encoding.
Không có collector-ID filter/endpoint riêng hoặc báo cáo public.

### Response

Top-level:

- `from`, `to`, `timezone: Europe/Berlin`, `currency: EUR`.
- `start_at`: UTC inclusive của đầu ngày from.
- `end_at`: UTC exclusive của đầu ngày **sau** to.
- `days`: tổng toàn nhà hàng cho mọi ngày trong kỳ, kể cả ngày không có sự kiện.
- `items`: page collectors; mỗi item có `id`, username/status hiện tại, `days` và `totals` kỳ.
- `total`: toàn bộ collectors có sự kiện trong kỳ, không chỉ trang hiện tại.
- `limit`, `offset`, `totals`: tổng toàn kỳ, không thay đổi ý nghĩa theo pagination.

Mọi totals object có gross/refunds/net cents và payment/refund count. `days` sort ngày
tăng dần, zero-fill toàn bộ ngày; collectors sort lower(username) với C collation rồi ID.
Collector không có sự kiện bị bỏ qua; staff đã disabled vẫn hiện.
Username/status phản ánh snapshot hiện tại khi query, không phải lịch sử tên/status.
Trang rỗng vẫn có `items: []`, total, days và totals đúng.
Tối đa 100 × 31 collector/day rows mỗi response, ngoài 31 global day rows.

Tiền/counters dùng signed int64, không float; JSON client JavaScript cần parser giữ
chính xác số lớn. SQL dùng NUMERIC khi sum, adapter kiểm tra int64 ở cả daily và period
totals. Nếu vượt giới hạn trả **`422`, `report_overflow`**, không wrap/truncate hoặc
trả một phần. Thu hẹp kỳ báo cáo; hệ thống chưa có định dạng aggregate arbitrary precision.

```sh
curl -i \
  'http://127.0.0.1:8080/api/v1/reports/revenue/daily?from=2026-03-28&to=2026-03-30&limit=20&offset=0' \
  -H "Authorization: Bearer $ROOT_ACCESS_TOKEN"
```

## Ngày kinh doanh và DST

Ngày là `[00:00 local, 00:00 local ngày sau)`, không phải 24 giờ cố định.
Go tạo từng boundary bằng calendar `AddDate`, chuyển UTC, rồi truyền nguyên bộ day
windows vào SQL. SQL dùng chính windows này cho cả lọc và gom nhóm, không tính lại
với tzdb riêng của PostgreSQL hoặc `created_at::date` theo timezone session DB.

Ví dụ 2026:

| Ngày Berlin | Start UTC inclusive | End UTC exclusive | Độ dài |
|---|---|---|---|
| 2026-03-29 | 2026-03-28 23:00Z | 2026-03-29 22:00Z | 23 giờ |
| 2026-10-25 | 2026-10-24 22:00Z | 2026-10-25 23:00Z | 25 giờ |

Hai lần 02:30 trong ngày thu đổi giờ mùa thu đều tính đúng theo timestamp UTC.
Sự kiện đúng start thuộc kỳ; đúng end không thuộc kỳ. Nâng timezone data có thể
thay cách diễn giải lịch sử/tương lai theo IANA; không khẳng định luật DST tương lai bất biến.

## Snapshot, quyền và audit

Một SQL statement cung cấp event headers, daily/global totals, collector membership,
count và page dưới **cùng một snapshot**. Refund chỉ join về payment PK để lấy collector;
không join allocations để sum tiền. Không khóa ledger/business rows để đóng băng bán hàng.
Các commits sau snapshot không nằm trong response này; nhiều request/page không chia sẻ
snapshot dài hạn và có thể quan sát dữ liệu mới. Report không phải bản chốt sổ bất biến.

Trong transaction, auth user → auth session được shared-lock và kiểm tra lại quyền
root/token/password state. Report query không thay đổi financial rows.
Sau khi tính thành công, ghi audit **`report.revenue_daily_viewed`**, entity_type report,
entity_id null, cùng transaction rồi mới trả `200`.
Metadata chỉ có from/to/timezone/limit/offset; không chứa amounts, username hoặc credentials.
Mỗi page/refresh thành công đều tạo audit, kể cả report rỗng.
Audit/commit lỗi trả `500`, không trả financial payload. Invalid/forbidden/overflow request
không tạo successful-view audit. Audit chứng minh server đã tạo response, không chứng minh
người dùng đã nhận/đọc response sau lỗi mạng.

Không log bearer token, raw query/body, report amounts hoặc raw SQL. Actor bị logout/reset/
thu hồi access không đọc report bằng token cũ. Staff nhận `403` trước validation.

## Kiểm thử và files

`400` cho date/range/pagination sai; `401` token hết hiệu lực; `403` staff hoặc forced
password change; `422` overflow; `500` lỗi nội bộ/audit/commit chung.

```sh
make fmt-check vet build
# Chỉ database test riêng:
TEST_DATABASE_URL='postgres://user:password@127.0.0.1:5432/restaurant_test?sslmode=disable' make test-integration
```

Tests gồm root-only ở HTTP/application/adapter; date/window bounds; midnight inclusive/
exclusive; 23/25-hour DST và repeated hour; DB session timezone khác Berlin; nhiều collector,
root, collector disabled; refund ngày khác và payment ngoài kỳ; zero-price events, zero days,
unpaid cancellation không tạo refunds; header có nhiều allocations không bị nhân tổng;
page/empty page giữ global totals; int64 boundary/overflow; audit rollback/deferred commit
failure không lộ payload; report nhất quán khi ledger commits đồng thời.
Migration 8→9/down/up giữ payment/refund ledger và receipt cache.
Historical timestamps chỉ seed qua INSERT trong schema test cách ly, không UPDATE ledger bất biến.

Đã smoke-test local với binary thật và PostgreSQL test riêng: migration 9, bootstrap
root qua PTY kín, staff onboarding, split/payment/refund/report workflow. Root thấy đúng
gross/refunds/net của collector disabled; staff và revoked root bị từ chối, invalid query
bị `400`. Empty page giữ global totals, boundary DST 23/25 giờ đúng; restart giữ ledger/
report totals. SIGTERM sạch, logs không chứa password/token/refund reason/report payload.
CI chạy Go tests; binary/PTY smoke là kiểm tra local bổ sung.

Files: `backend/internal/reports/{domain,application,adapters/postgres}/`,
`backend/internal/transport/http/reports*.go`, `backend/migrations/00009_report_indexes.sql`.
E2E/image/backup/restore có ở [phần 12](12-release-readiness.md); release chờ user duyệt,
không tự merge `main`.
