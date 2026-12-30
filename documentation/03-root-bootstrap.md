# 03 — Bootstrap root an toàn

## Phạm vi đã hoàn thành

CLI `cmd/admin` tạo root đầu tiên bằng username và mật khẩu nhập kín hai lần
trên terminal. Mật khẩu được hash bằng Argon2id trước khi đi qua repository.
User và audit event được commit trong cùng transaction.

Không có tài khoản/password mặc định. Không có API đăng ký công khai hoặc API
tạo root. Login/refresh/logout đã được bổ sung ở [phần 04](04-auth-sessions.md);
staff management root-only đã có ở [phần 05](05-staff-management.md), menu ở
[phần 06](06-menu-management.md). RBAC các module tiếp theo sẽ được triển khai
theo use case.

## Cách chạy

Từ root repo, cấu hình `.env`, export các biến và chạy migrations như README.
Sau đó trong terminal tương tác:

```sh
cd backend
go run ./cmd/admin bootstrap-root --username owner
```

CLI yêu cầu password và confirmation, không hiển thị ký tự đã nhập.
Password không được truyền qua argument, environment, file hoặc pipe stdin.
Không chạy lệnh qua môi trường CI không có terminal; chạy trực tiếp trên
terminal quản trị đã được kiểm soát. Không gửi password trong chat, ticket
hoặc shell history.

Database phải kết nối được và migration history đúng với binary. Nếu chưa
migrate, command dừng trước khi hỏi password. CLI có deadline tổng 2 phút,
bao gồm thời gian nhập password. Kết quả thành công là JSON chỉ gồm `id`,
`username`, `role`; không có password/hash.

Sau khi root tồn tại, chạy lại luôn bị từ chối, không sửa credential hoặc tạo
audit bootstrap lần hai. Command này không phải công cụ reset password. Nếu
client mất kết nối sau commit mà chưa nhận JSON, chạy lại sẽ báo root đã tồn tại;
cần kiểm tra trạng thái thay vì xóa user hoặc cố bootstrap lại.

## Chính sách credential

- Username 3–64 ký tự ASCII, chữ/số đầu tiên, sau đó chữ/số/`_`/`.`/`-`.
- Username unique không phân biệt hoa/thường, khớp constraint schema.
- Password 12–128 **bytes UTF-8**, không phải số ký tự; không trim hay tự cắt.
  Nên dùng password dài, duy nhất do password manager tạo.
- Confirmation phải khớp. Khi thoát use case CLI cố gắng clear các byte buffer
  password/confirmation; đây là best-effort, không bảo đảm xóa mọi bản sao
  trong runtime/terminal.

Root được tạo với `role=root`, `status=active`, `must_change_password=false`
vì chính người quản trị đã chọn mật khẩu. Không tự tạo staff.

## Argon2id

Adapter dùng implementation `golang.org/x/crypto/argon2`, không tự thiết kế
thuật toán. Mỗi hash có salt ngẫu nhiên 16 bytes từ `crypto/rand`, derived key
32 bytes và PHC string chứa version/parameters/salt/hash.

| Environment | Mặc định | Khoảng chấp nhận |
|---|---|---|
| `ARGON2_MEMORY_KIB` | `65536` (64 MiB) | `19456`–`262144` |
| `ARGON2_ITERATIONS` | `3` | `2`–`10` |
| `ARGON2_PARALLELISM` | `2` | `1`–`8` |

Tham số sai bị từ chối, không echo environment value trong lỗi. Các giới hạn
này là guardrail cấu hình, không thay thế benchmark trên máy deploy. Concurrency
và rate limit cho login sẽ được thiết kế khi triển khai auth HTTP; hiện CLI
không mở endpoint hash password.

## Kiến trúc và transaction

| Đường dẫn | Trách nhiệm |
|---|---|
| `backend/internal/users/domain/credentials.go` | Validation credential và domain errors |
| `backend/internal/users/application/bootstrap_root.go` | Use case; ports `RootStore`, `PasswordHasher` |
| `backend/internal/users/adapters/postgres/root_store.go` | Transaction, existence check, insert user/audit |
| `backend/internal/auth/adapters/password/argon2id.go` | Password hash adapter |
| `backend/cmd/admin/main.go` | Terminal I/O, config và dependency wiring |

Domain/application không import HTTP, SQL, pgx, chi hoặc terminal package.
Repository chỉ nhận encoded password hash, không nhận password thô.

PostgreSQL transaction advisory lock serialize các lần bootstrap, sau đó kiểm
tra root tồn tại, insert root và `root.bootstrap` audit. Unique partial index
vẫn là bảo vệ cuối cùng. Audit actor/entity chính là root mới và metadata `{}`,
không chứa credential. Audit thất bại thì user cũng rollback.

Username đã thuộc staff không bị nâng quyền/ghi đè. Hai lần bootstrap đồng thời
chỉ có một lần thành công; lần kia nhận lỗi root đã tồn tại.

## Kiểm thử

```sh
make fmt-check vet build
make test-race
# Với TEST_DATABASE_URL trỏ vào database test riêng:
make test-integration
```

Đã có test:

- Boundary username/password, validation trước hash/persist và context cancellation.
- Password hashing dùng Argon2id đúng parameters, salt khác nhau và PHC encoding.
- Guardrail cấu hình Argon2id và che environment value trong lỗi.
- CLI từ chối password argument, confirmation không khớp, clear password buffers.
- CLI không hỏi password nếu schema chưa sẵn sàng.
- PostgreSQL lưu root active + hash, audit cùng transaction.
- Bootstrap lại không thay password; username staff không bị ghi đè.
- Hai bootstrap đồng thời chỉ tạo một root.
- Audit insert lỗi thì không để lại root chưa audit.

Đã smoke-test binary CLI thật qua PTY local: hoàn thành hai prompt, password
không bị echo, tạo root thành công và chỉ in JSON identity. Đây là kiểm tra
local bổ sung; CI hiện chạy unit/integration tests, không chạy PTY smoke.

Integration test dùng schema riêng và password test cố định, không tạo root trong
database local/production của người dùng.

## Giới hạn và bước tiếp theo

Login, password verification, access/refresh token, logout và rate limit đã có
ở phần 04. Reset staff password do root và quản lý staff đã có ở phần 05;
không có reset root qua API quản lý staff.
Không mở lại các API Gin/GORM cũ.
Việc tạo root không đồng nghĩa hệ thống đã dùng để bán hàng hoặc release được.
