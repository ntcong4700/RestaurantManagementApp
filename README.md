# Restaurant Management App

Backend Go và frontend React quản lý một nhà hàng, triển khai tuần tự theo
[`plan.md`](plan.md). MVP chưa tích hợp thanh toán thật hoặc chứng nhận tuân thủ
quy định POS/thuế tại Đức.

## Tiến độ

- [x] Runtime nền tảng: environment config, chi/net/http, pgx pool, JSON slog,
  request ID, health/readiness, graceful shutdown, Compose, test và CI.
- [x] SQL migrations: CLI Goose, schema users/auth sessions/audit, lock và rollback tests.
- [x] Bootstrap root qua CLI kín, Argon2id, transaction + audit và ports của use case.
- [x] Login/refresh/logout, identity, đổi password, token rotation/revocation, rate limit và audit.
- [x] Staff management root-only: create/list/status/reset, thu hồi phiên và audit.
- [x] Menu/danh mục, số món cố định, giá integer cents, search theo số/tên và phân quyền.
- [x] Bàn + mở phiên, availability suy ra, một phiên mở/bàn và metadata phiên.
- [x] Order, snapshot giá, hủy phần chưa trả và đóng phiên có điều kiện.
- [x] Payment/split thủ công, idempotency và locking.
- [x] Refund root-only theo allocation, idempotency và ledger bất biến.
- [x] Báo cáo dòng tiền root-only theo ngày/người thu, Europe/Berlin và DST.
- [x] E2E binary/container, non-root image, dev seed, encrypted backup/restore và chuẩn bị release.
- [x] Frontend React: bàn, gọi món, chia bill, hoàn tiền, quản trị và báo cáo; E2E trình duyệt.

**MVP đã triển khai đủ các phần trong plan; chưa duyệt/publish release hoặc deploy
production.** `main` vẫn chờ người dùng kiểm tra `dev`. Các giới hạn POS/thuế, vận hành
và checklist phê duyệt ở [phần 12](documentation/12-release-readiness.md).

**Hiện mở health, auth, staff, menu, bàn/phiên, order/close, payment/split, refund
và báo cáo root-only API.** Code Gin/GORM cũ trong `cmd/config`,
`internal/{controller,models,router,service}` được giữ để đối chiếu, nhưng
không được nối vào entrypoint mới vì chưa có phân quyền và chưa đáp ứng plan.
Không dùng `backend/docker-compose.yml` cũ cho runtime mới.
Server mới không tự tạo/sửa schema; chạy `make migrate-up` riêng trước khi dùng.

## Documentation theo từng phần

Xem [documentation/README.md](documentation/README.md):

1. [Foundation runtime](documentation/01-foundation-runtime.md).
2. [Database migrations](documentation/02-database-migrations.md).
3. [Root bootstrap](documentation/03-root-bootstrap.md).
4. [Auth sessions](documentation/04-auth-sessions.md).
5. [Staff management](documentation/05-staff-management.md).
6. [Menu management](documentation/06-menu-management.md).
7. [Dining tables/sessions](documentation/07-dining-tables-sessions.md).
8. [Order lifecycle](documentation/08-order-lifecycle.md).
9. [Payment/split](documentation/09-payment-split.md).
10. [Refund lifecycle](documentation/10-refund-lifecycle.md).
11. [Revenue reports](documentation/11-revenue-reports.md).
12. [Release readiness, E2E, image, backup/restore](documentation/12-release-readiness.md).
13. [Frontend React](documentation/13-frontend.md).
14. [Docker toàn bộ app](documentation/14-docker.md).
15. [Đưa lên server](documentation/15-production.md).
16. [Tự động deploy khi gắn tag](documentation/16-deploy.md).

Tài liệu mô tả phần đã chạy/test được và giới hạn hiện tại, không đánh dấu schema
là API đã hoàn thành.

## Yêu cầu

- Go **1.27.5** (pin trong `go.mod` và CI).
- Docker Engine + Compose v2 nếu chạy PostgreSQL local.
- PostgreSQL 17; production phải dùng secrets riêng và cấu hình TLS phù hợp.
- Node.js 22.12+ cho frontend.
- Python 3 cho binary E2E/dev seed; Docker, Bash/GNU tools và GnuPG cho image/restore drill.

## Chạy bằng Docker

Chỉ cần Docker Compose v2 và `make`:

```sh
cp backend/.env.example backend/.env
# Đổi mật khẩu ở POSTGRES_PASSWORD, DATABASE_URL và APP_DATABASE_URL cho khớp nhau.
make docker-up
make docker-root         # chỉ lần đầu: tạo tài khoản root "owner"
```

Mở http://localhost:3000. Chi tiết: [phần 14](documentation/14-docker.md). Đưa lên server có
HTTPS và backup: [phần 15](documentation/15-production.md).

## Chạy local

Từ root repo:

```sh
cp backend/.env.example backend/.env
# Sửa mật khẩu và DATABASE_URL trong backend/.env cho khớp nhau.
make db-up
set -a
. backend/.env
set +a
make migrate-up
make run
```

`.env` không được commit và server không tự đọc file này. Ví dụ chỉ dành cho
local; không dùng mật khẩu ví dụ hoặc `sslmode=disable` cho production.
Compose bind DB vào loopback và dùng named volume riêng, không dùng dữ liệu cũ.
Đổi POSTGRES_PASSWORD sau khi volume đã được tạo không tự đổi mật khẩu trong DB.

Chạy giao diện ở terminal thứ hai, rồi mở http://localhost:5173:

```sh
make frontend-install
make frontend-dev
```

Lần đầu cần tạo tài khoản root theo [phần 03](documentation/03-root-bootstrap.md).

```sh
curl -i http://127.0.0.1:8080/api/v1/health/live
curl -i http://127.0.0.1:8080/api/v1/health/ready
```

`live` trả `200` kể cả khi DB mất kết nối. `ready` kiểm tra DB và migration history
tối đa 2 giây, trả `200` hoặc `503` với lỗi chung, không lộ credentials. DB chưa
migrate, thiếu version hoặc schema tương lai đều chưa ready. Mọi response có `X-Request-ID` do
server tạo. `SIGINT`/`SIGTERM` chờ request đang chạy tối đa 10 giây rồi đóng pool.

### Cấu hình

| Environment | Mặc định | Ý nghĩa |
|---|---|---|
| `DATABASE_URL` | Bắt buộc | Chuỗi kết nối PostgreSQL/pgx, secret |
| `HTTP_ADDR` | `:8080` | Địa chỉ HTTP; local nên đặt `127.0.0.1:8080` |
| `LOG_LEVEL` | `INFO` | Mức slog, ví dụ DEBUG/INFO/WARN/ERROR |
| `TRUSTED_PROXIES` | Không có | CIDR của reverse proxy được phép gửi IP client; xem phần 04 |
| `TEST_DATABASE_URL` | Không có | Database test riêng để bật integration test |
| `IDEMPOTENCY_RETENTION_HOURS` | `168` | Cửa sổ retry payment/refund, 24–8760 giờ; expiry có thể cho phép thao tác mới |
| `ARGON2_MEMORY_KIB`, `ARGON2_ITERATIONS`, `ARGON2_PARALLELISM` | `65536`, `3`, `2` | Password adapter của admin CLI và server; xem phần 03/04 |

Pool tối đa 10 kết nối; connect timeout 2 giây. HTTP giới hạn body 1 MiB,
header 1 MiB, read header 5 giây, read 15 giây, write 30 giây, idle 60 giây.
Access log chỉ ghi method, route pattern, status, duration và request ID,
không ghi URL/query, authorization, body hoặc chuỗi kết nối.

## Kiểm thử

```sh
make fmt-check
make vet
make test
make test-race
make build
make test-scripts
```

Integration test chạy với PostgreSQL thật: migrations từ trống/nâng cấp/rollback,
concurrent migrators, schema constraints, CLI, readiness, auth/session lifecycle,
staff/RBAC, menu/search, bàn/mở phiên đồng thời, order snapshot, hủy/đóng, payment/split,
idempotency, refund root-only, rollback, races thanh toán/hoàn và report/DST/snapshot. Local không có
`TEST_DATABASE_URL` sẽ skip DB tests; CI
luôn cấp PostgreSQL service riêng và chạy test với race detector:

```sh
# Chỉ trỏ vào database test riêng, tuyệt đối không dùng production.
export TEST_DATABASE_URL='postgres://user:password@127.0.0.1:5432/restaurant_test?sslmode=disable'
make test-integration
```

Suite có real-binary E2E qua HTTP + private PTY và restart. Kiểm tra container và
encrypted restore chạy độc lập trên hai DB/container tạm, không dùng DB người dùng:

```sh
make image
make test-release
```

Runtime image chạy UID/GID 65532, static binaries và readiness probe, không chứa
shell/source/secrets. Compose app/migrate/admin, safe dev seed, encrypted backup,
empty-target restore, token revocation và release gates:
[documentation/12-release-readiness.md](documentation/12-release-readiness.md).

Endpoint khai báo bằng Go route (chi) trong `backend/internal/transport/http/`, prefix `/api/v1`:

| File | Endpoint |
|---|---|
| [`router.go`](backend/internal/transport/http/router.go) | `/health/live`, `/health/ready` |
| [`auth.go`](backend/internal/transport/http/auth.go) | `/auth/*` |
| [`staff.go`](backend/internal/transport/http/staff.go) | `/users` |
| [`menu.go`](backend/internal/transport/http/menu.go) | `/menu/categories`, `/menu/items`, `/menu/import` |
| [`dining.go`](backend/internal/transport/http/dining.go) | `/tables`, `/sessions`, món và đóng bàn |
| [`payments.go`](backend/internal/transport/http/payments.go) | Thanh toán và refund |
| [`reports.go`](backend/internal/transport/http/reports.go) | `/reports/revenue/daily` |

Request/response và ví dụ từng chức năng: [`documentation/`](documentation/README.md).
`make db-down` dừng PostgreSQL nhưng giữ named volume.

## Migrations

```sh
make migrate-status
make migrate-up
```

SQL trong `backend/migrations/` được embed vào binary `cmd/migrate`.
Không sửa migration đã apply; thêm version mới. Chưa tạo root mặc định.
Rollback có thể mất dữ liệu, cần backup và xác nhận riêng; xem
[tài liệu migrations](documentation/02-database-migrations.md).

## Tạo root đầu tiên

Sau khi export environment và chạy migrations, dùng terminal tương tác:

```sh
cd backend
go run ./cmd/admin bootstrap-root --username owner
```

Nhập password kín hai lần, không đưa password vào command hoặc file. Chạy lại
không ghi đè root đã có. Chi tiết cấu hình/test/giới hạn:
[documentation/03-root-bootstrap.md](documentation/03-root-bootstrap.md).
Sau bootstrap root login qua auth API và quản lý staff bằng các endpoint root-only.

## Auth API

`POST /api/v1/auth/login`, `POST /api/v1/auth/refresh`,
`GET /api/v1/auth/me`, `POST /api/v1/auth/logout`,
`POST /api/v1/auth/change-password`.

Access opaque token tối đa 15 phút; refresh/session hết hạn tuyệt đối sau 7 ngày.
Refresh thay cả pair, logout thu hồi phiên, đổi mật khẩu thu hồi mọi phiên user.
DB chỉ lưu token digests; server kiểm tra trạng thái DB mỗi request xác thực.
Auth JSON body tối đa 8 KiB và có rate limit IP/account.
Xem payload, hướng dẫn client, giới hạn và test ở
[documentation/04-auth-sessions.md](documentation/04-auth-sessions.md).

**Nâng cấp:** migration 3 thu hồi phiên từ schema cũ; người dùng phải login lại.
Chạy migrations riêng trước khi dùng binary mới, không tự rollback production.

## Quản lý staff

Root dùng `POST /api/v1/users`, `GET /api/v1/users`,
`PATCH /api/v1/users/{id}/status`, `POST /api/v1/users/{id}/reset-password`.
Không xóa account vật lý hoặc cho tạo thêm root qua API.
Staff mới/reset phải đổi mật khẩu; khóa/reset thu hồi phiên, mở lại không phục
hồi token cũ. Xem request, pagination, quyền, audit và test:
[documentation/05-staff-management.md](documentation/05-staff-management.md).

## Menu và danh mục

Root tạo/sửa/ngừng bán qua `POST/PATCH /api/v1/menu/categories[/{id}]` và
`POST/PATCH /api/v1/menu/items[/{id}]` (POST trên collection, PATCH trên ID).
Root/staff đã đổi password tạm dùng `GET /api/v1/menu/categories` và
`GET /api/v1/menu/items?number=12` hoặc `?q=pho`.

Số món ASCII 1–12 ký tự, uppercase, `01` khác `1`, không đổi/tái dùng kể cả
inactive. Giá integer EUR cents. Staff chỉ thấy món active thuộc category active;
view `active=false/all` chỉ root. Xem request, search/pagination và giới hạn:
[documentation/06-menu-management.md](documentation/06-menu-management.md).

**Nâng cấp:** chạy migration 4 trước binary mới. Version 4 không reset user hoặc
thu hồi phiên auth; rollback version 4 sẽ xóa menu/danh mục.

## Bàn và phiên phục vụ

Root dùng `POST /api/v1/tables`, `PATCH /api/v1/tables/{id}` để quản trị bàn.
Root/staff đã đổi password tạm dùng `GET /api/v1/tables`,
`POST /api/v1/tables/{id}/sessions` với body `{}`, và `GET /api/v1/sessions/{id}`.
Availability không nhập trực tiếp; DB bảo vệ tối đa một phiên mở/bàn.

Migration 5 thêm bàn/phiên; binary hiện tại yêu cầu migrations 1–12, không reset auth/menu.
Xem [documentation/07-dining-tables-sessions.md](documentation/07-dining-tables-sessions.md).

## Order và đóng phiên

Root/staff dùng `POST /api/v1/sessions/{id}/items` với
`{"menu_number":"12","quantity":2}` hoặc `{"menu_item_id":"<uuid>","quantity":2}`.
Server kiểm tra lại menu và snapshot số/tên/giá EUR cents; không nhận giá client.
`GET /api/v1/sessions/{id}` trả thêm `items`, `totals`, `can_close`.
Root hủy phần chưa trả qua `POST /api/v1/sessions/{id}/items/{itemId}/cancellations`
với `{"quantity":1,"reason":"Khách đổi món"}`.

Root/staff gửi `{}` tới `POST /api/v1/sessions/{id}/close` khi không còn đơn vị
chưa thanh toán/hủy, kể cả món giá 0. Không tự đóng; bàn được giải phóng sau commit.
Migration 6 thêm order/cancellation và ledger nền; payment API ở phần 09.
Không chèn payment bằng SQL trên DB vận hành. Down 6 xóa order/ledger, cần backup/review.
Chi tiết và giới hạn: [documentation/08-order-lifecycle.md](documentation/08-order-lifecycle.md).

## Payment/split thủ công

Root/staff ghi `POST /api/v1/sessions/{id}/payments`, bắt buộc `Idempotency-Key`.
Body `{"method":"cash","items":[{"order_item_id":"<uuid>","quantity":1}]}` hoặc
`{"method":"card","pay_all":true}`. Server tính cents từ snapshot; card không phải
charge terminal. GET cùng endpoint trả lịch sử phân trang. Không tự đóng phiên.

Retry dùng đúng user/session/key/body; cùng payload trả receipt `201` gốc, payload
khác trả `409`. Cửa sổ mặc định 7 ngày; sau expiry key có thể là thao tác mới.
Không đổi key/user khi chưa biết kết quả. Migration 7 thêm cache DB, không đổi ledger;
down 7 mất khả năng deduplication cũ. Hướng dẫn/curl và giới hạn:
[documentation/09-payment-split.md](documentation/09-payment-split.md).

## Hoàn tiền root-only

Root dùng `POST /api/v1/payments/{id}/refunds` với `Idempotency-Key` và body
`{"reason":"Khách trả món","items":[{"payment_allocation_id":"<uuid>","quantity":1}]}`,
hoặc `{"reason":"Hoàn phần còn lại","refund_all":true}`. GET cùng endpoint trả lịch sử
và capacity còn hoàn được, chỉ root. Server tính cents từ snapshot allocation gốc.

Hoàn chỉ ghi nhận thủ công, không chuyển tiền. Không reopen nợ món/phiên/bàn; có thể
hoàn sau close hoặc khi collector đã disabled. Payment/allocations cũ giữ nguyên.
Migration 8 giữ payment cache/ledger; down 8 xóa refund history/cache, cần backup/review.
Hướng dẫn và giới hạn: [documentation/10-refund-lifecycle.md](documentation/10-refund-lifecycle.md).

## Báo cáo root-only

Root dùng `GET /api/v1/reports/revenue/daily?from=2026-03-28&to=2026-03-30`.
Tối đa 31 ngày local inclusive theo `Europe/Berlin`; có pagination collector và
tổng toàn kỳ/từng ngày, kể cả staff disabled. Refund ghi vào ngày hoàn và collector
gốc, không phải root xử lý hoàn; net có thể âm. Đây là dòng tiền ghi nhận, không
phải doanh thu kế toán/không VAT. Mỗi successful view có audit.

Migration 9 chỉ thêm index, giữ nguyên ledger/cache; tạo index có thể chặn ghi,
cần review/maintenance khi deploy. Hợp đồng, DST và ví dụ curl:
[documentation/11-revenue-reports.md](documentation/11-revenue-reports.md).

## Quy trình Git

1. Tạo `feat/<chuc-nang>` hoặc `fix/<loi>` từ `dev`; mỗi chức năng một branch.
2. Viết test, implement, cập nhật README/`documentation/`, chạy các kiểm tra.
3. Commit và push feature branch, merge `--no-ff` vào `dev`, push `dev`.
4. Người dùng kiểm tra `dev`; chỉ merge `dev` vào `main` khi người dùng duyệt release.

Không push trực tiếp thay đổi tính năng lên `main`, không tự release.
