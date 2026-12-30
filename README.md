# Restaurant Management App

Backend quản lý một nhà hàng, triển khai tuần tự theo [`plan.md`](plan.md).
Chưa có frontend. MVP chưa tích hợp thanh toán thật hoặc chứng nhận tuân thủ
quy định POS/thuế tại Đức.

## Tiến độ

- [x] Runtime nền tảng: environment config, chi/net/http, pgx pool, JSON slog,
  request ID, health/readiness, graceful shutdown, Compose, test và CI.
- [ ] SQL migrations và khung module/ports theo từng use case.
- [ ] Auth + staff, bootstrap root, RBAC và audit.
- [ ] Menu + bàn + mở phiên.
- [ ] Order, snapshot giá, hủy và đóng phiên.
- [ ] Payment/split, idempotency và locking.
- [ ] Refund và báo cáo theo Europe/Berlin.
- [ ] E2E, image, backup/restore và chuẩn bị release.

**Chỉ hai endpoint health được mở.** Code Gin/GORM cũ trong `cmd/config`,
`internal/{controller,models,router,service}` được giữ để đối chiếu, nhưng
không được nối vào entrypoint mới vì chưa có xác thực và chưa đáp ứng plan.
Không dùng `backend/docker-compose.yml` cũ cho runtime mới.
Server mới không tự tạo/sửa schema; chưa triển khai migration.

## Yêu cầu

- Go **1.27.5** (pin trong `go.mod` và CI).
- Docker Engine + Compose v2 nếu chạy PostgreSQL local.
- PostgreSQL 17; production phải dùng secrets riêng và cấu hình TLS phù hợp.

## Chạy local

Từ root repo:

```sh
cp backend/.env.example backend/.env
# Sửa mật khẩu và DATABASE_URL trong backend/.env cho khớp nhau.
make db-up
set -a
. backend/.env
set +a
make run
```

`.env` không được commit và server không tự đọc file này. Ví dụ chỉ dành cho
local; không dùng mật khẩu ví dụ hoặc `sslmode=disable` cho production.
Compose bind DB vào loopback và dùng named volume riêng, không dùng dữ liệu cũ.
Đổi POSTGRES_PASSWORD sau khi volume đã được tạo không tự đổi mật khẩu trong DB.

```sh
curl -i http://127.0.0.1:8080/api/v1/health/live
curl -i http://127.0.0.1:8080/api/v1/health/ready
```

`live` trả `200` kể cả khi DB mất kết nối. `ready` ping DB tối đa 2 giây,
trả `200` hoặc `503` với lỗi chung, không lộ credentials. Hiện readiness chỉ
kiểm tra kết nối, chưa kiểm tra schema. Mọi response có `X-Request-ID` do
server tạo. `SIGINT`/`SIGTERM` chờ request đang chạy tối đa 10 giây rồi đóng pool.

### Cấu hình

| Environment | Mặc định | Ý nghĩa |
|---|---|---|
| `DATABASE_URL` | Bắt buộc | Chuỗi kết nối PostgreSQL/pgx, secret |
| `HTTP_ADDR` | `:8080` | Địa chỉ HTTP; local nên đặt `127.0.0.1:8080` |
| `LOG_LEVEL` | `INFO` | Mức slog, ví dụ DEBUG/INFO/WARN/ERROR |
| `TEST_DATABASE_URL` | Không có | Database test riêng để bật integration test |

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
```

Integration test chạy với PostgreSQL thật, kiểm tra readiness khi kết nối tốt
và khi pool đã đóng. Local không có `TEST_DATABASE_URL` sẽ skip test này; CI
luôn cấp PostgreSQL service riêng và chạy test với race detector:

```sh
# Chỉ trỏ vào database test riêng, tuyệt đối không dùng production.
export TEST_DATABASE_URL='postgres://user:password@127.0.0.1:5432/restaurant_test?sslmode=disable'
make test-integration
```

API hiện tại: [`backend/api/openapi.yaml`](backend/api/openapi.yaml).
Các API nghiệp vụ sẽ được bổ sung hợp đồng trước khi implement từng chức năng.
`make db-down` dừng PostgreSQL nhưng giữ named volume.

## Quy trình Git

1. Tạo `feat/<chuc-nang>` hoặc `fix/<loi>` từ `dev`; mỗi chức năng một branch.
2. Viết test, implement, cập nhật OpenAPI/README, chạy các kiểm tra.
3. Commit và push feature branch, merge `--no-ff` vào `dev`, push `dev`.
4. Người dùng kiểm tra `dev`; chỉ merge `dev` vào `main` khi người dùng duyệt release.

Không push trực tiếp thay đổi tính năng lên `main`, không tự release.
