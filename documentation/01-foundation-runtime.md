# 01 — Foundation runtime

## Phạm vi đã hoàn thành

Khởi tạo entrypoint backend mới theo `net/http` + chi, PostgreSQL/pgx, environment
config, JSON structured logging, request ID, health endpoints và graceful shutdown.
Có Docker Compose cho DB local, Makefile, OpenAPI và GitHub Actions.

Chưa có frontend; auth, staff và menu API đã bổ sung ở
[phần 04](04-auth-sessions.md), [phần 05](05-staff-management.md) và
[phần 06](06-menu-management.md). Code Gin/GORM cũ được giữ nguyên
để đối chiếu, không nối vào server mới. Việc chuyển dữ liệu từ schema cũ chưa
được hỗ trợ; dùng database mới cho luồng mới.

Bàn/mở phiên và metadata đã có ở [phần 07](07-dining-tables-sessions.md);
order, đóng phiên và số tiền còn lại đã có ở [phần 08](08-order-lifecycle.md).
Payment/split và idempotency có ở [phần 09](09-payment-split.md).
Refund root-only có ở [phần 10](10-refund-lifecycle.md).
Báo cáo root-only có ở [phần 11](11-revenue-reports.md).

## File chính

| Đường dẫn | Trách nhiệm |
|---|---|
| `backend/cmd/server/main.go` | Wiring config, DB pool, router và signal handling |
| `backend/cmd/admin/main.go` | Bootstrap root qua terminal; xem phần 03 |
| `backend/internal/platform/config/` | Đọc và validate environment |
| `backend/internal/platform/postgres/` | Connection pool và schema readiness |
| `backend/internal/platform/httpserver/` | HTTP timeout và shutdown |
| `backend/internal/transport/http/` | Router, middleware và JSON response |
| `backend/api/openapi.yaml` | Hợp đồng health, auth, staff, menu và dining endpoints |
| `compose.yaml` | PostgreSQL 17 local, loopback port và named volume |
| `.github/workflows/backend.yml` | Build, vet, format, race/integration tests |

## Cấu hình

Go `1.27.5` được pin trong `go.mod` và CI.

| Environment | Mặc định | Ý nghĩa |
|---|---|---|
| `DATABASE_URL` | Bắt buộc | Chuỗi kết nối PostgreSQL/pgx; secret |
| `HTTP_ADDR` | `:8080` | Host:port; local nên đặt `127.0.0.1:8080` |
| `LOG_LEVEL` | `INFO` | Mức slog, ví dụ DEBUG/INFO/WARN/ERROR |
| `TEST_DATABASE_URL` | Không có | Database riêng cho integration tests |
| `ARGON2_MEMORY_KIB`, `ARGON2_ITERATIONS`, `ARGON2_PARALLELISM` | `65536`, `3`, `2` | Password adapter trong admin CLI và server |

Server chỉ đọc biến đã export, không tự đọc `.env`. Xem hướng dẫn chạy ở
[README](../README.md). Production cần TLS/reverse proxy, secrets riêng và
database role ít quyền; ví dụ `sslmode=disable` chỉ dành cho local.

Pool tối đa 10 kết nối, connect timeout 2 giây, connection lifetime 1 giờ,
idle lifetime 5 phút. HTTP giới hạn body 1 MiB, header 1 MiB; timeout đọc header
5 giây, đọc request 15 giây, ghi response 30 giây, idle 60 giây.

## Health API

| Endpoint | Hành vi |
|---|---|
| `GET /api/v1/health/live` | `200 {"status":"ok"}` khi HTTP process còn chạy; không gọi DB |
| `GET /api/v1/health/ready` | `200` khi DB truy vấn được và migration history đúng với binary; ngược lại `503` |

Readiness có deadline 2 giây. **Thay đổi ở phần 02:** không còn chỉ ping DB;
database mới chưa chạy migration sẽ trả `503`. Probe không tạo bảng hoặc tự
apply migration. Lịch sử thiếu version hoặc có version mới hơn binary cũng
trả `503`; phải phối hợp phiên bản binary/schema khi deploy hoặc rollback.

Mỗi response có `X-Request-ID` UUID do server tạo; không tin ID client gửi.
Lỗi JSON gồm `error.code`, `error.message`, `request_id`. Không trả lỗi DB gốc,
stack trace hoặc panic value. Endpoint không tồn tại trả `404`; sai method
trả `405`. Chi tiết schema nằm trong OpenAPI.

Access log chỉ ghi method, route pattern, status, duration và request ID.
Không ghi query string, authorization, body hoặc chuỗi kết nối.

## Shutdown

`SIGINT`/`SIGTERM` dừng nhận kết nối mới, chờ request đang chạy tối đa 10 giây
rồi mới đóng pool. Nếu hết thời gian, HTTP connections bị đóng cưỡng bức và
process báo lỗi chung.

## Kiểm thử

```sh
make fmt-check vet build
make test
make test-race
# Chỉ dùng DB test riêng:
export TEST_DATABASE_URL='postgres://user:password@127.0.0.1:5432/restaurant_test?sslmode=disable'
make test-integration
```

Test gồm validate config, che secrets trong log/lỗi, request ID, health/error
responses, timeout settings và drain request khi shutdown. PostgreSQL test
kiểm tra schema chưa migrate, migrate đủ, rollback, version thiếu/tương lai,
và pool bị đóng. CI cấp PostgreSQL 17 riêng; local không có
`TEST_DATABASE_URL` sẽ skip integration tests.

## Giới hạn

- Auth/staff/menu/dining/order/close/payment/refund/report đã có ở phần 04–11.
- Container/E2E/restore có ở phần 12; chưa deploy hoặc chứng minh tuân thủ POS/thuế Đức.
- Health endpoints public không thay thế giám sát, backup/restore và phân quyền DB.
