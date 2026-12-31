# 04 — Auth và vòng đời phiên đăng nhập

## Phạm vi đã hoàn thành

Login bằng username/password, access/refresh tokens, refresh rotation, logout,
kiểm tra identity hiện tại và đổi mật khẩu. Kiểm tra trạng thái user/phiên ở DB
mỗi lần xác thực, audit cùng transaction với thay đổi và giới hạn request auth.

Không có đăng ký công khai hoặc API tạo root. Dùng CLI của
[phần 03](03-root-bootstrap.md) để bootstrap root. API quản lý staff root-only
đã có ở [phần 05](05-staff-management.md); RBAC các module nhà hàng và báo cáo
đã triển khai theo use case ở phần 06–11.

## Chạy và nâng cấp

1. Export environment như README và cấu hình Argon2id như phần 03.
2. Chạy `make migrate-up` rồi `make migrate-status`.
3. Bootstrap root nếu DB chưa có root.
4. Chạy `make run`. Chỉ dùng HTTP trên loopback để test local; production phải HTTPS.

Migration mới `00003_access_tokens.sql` thêm digest/expiry cho access token.
Các phiên từ schema trước version 3 bị thu hồi khi nâng cấp và phải login lại.
Rollback version 3 không tự khôi phục những phiên đó. Không sửa hai migration
đã apply trước đây. Phần auth dùng schema đến version 3; binary hiện tại còn
yêu cầu versions 4–14 cho menu, dining, order, payment, refund và report, xem phần 06–11.

Không cần JWT signing secret: đây là **opaque token**, không phải JWT.
Không đưa password/token thật vào URL, shell history, tài liệu, log hoặc ticket.

## API

Prefix `/api/v1`. Routes và request/response:
[`backend/internal/transport/http/auth.go`](../backend/internal/transport/http/auth.go).

| Method | Endpoint | Xác thực | Kết quả thành công |
|---|---|---|---|
| POST | `/auth/login` | Username + password trong JSON | `200`, token pair và identity |
| POST | `/auth/refresh` | Refresh token trong JSON | `200`, pair mới |
| GET | `/auth/me` | Access bearer token | `200`, identity hiện tại |
| POST | `/auth/logout` | Access bearer token | `204`, thu hồi phiên hiện tại |
| POST | `/auth/change-password` | Access bearer + current/new password trong JSON | `204`, đổi mật khẩu và thu hồi mọi phiên user |

JSON body endpoints yêu cầu `Content-Type: application/json`, tối đa **8 KiB**.
Từ chối unknown fields, nhiều JSON values hoặc JSON sai kiểu/cú pháp.
Body thiếu các field bắt buộc trả `400`. Không nhận role/quyền từ client.

Ví dụ payload **chỉ mô tả cấu trúc, không phải credential mặc định**:

```json
{"username":"<username>","password":"<password>"}
```

```json
{"refresh_token":"<refresh-token>"}
```

```json
{"current_password":"<current-password>","new_password":"<different-new-password>"}
```

Login/refresh response có `access_token`, `refresh_token`, `token_type=Bearer`,
`access_expires_at`, `refresh_expires_at`, và `user` gồm `id`, `username`, `role`,
`must_change_password`. `/auth/me` chỉ trả `user` identity, không trả token/hash.
Header xác thực: `Authorization: Bearer <access-token>`.

Mọi API response có request ID do server tạo và `Cache-Control: no-store`.
Lỗi `401` có `WWW-Authenticate: Bearer`. Password sai, username không có,
account disabled, token hết hạn/thu hồi/đã rotate đều trả lỗi chung
`Invalid credentials or session`; không lộ chi tiết DB hoặc password hash.
Lỗi hạ tầng chưa phân loại trả `500` chung, không giả làm login thành công.

## Token policy

- Mỗi access và refresh token có 32 bytes ngẫu nhiên từ `crypto/rand`, encode
  base64url và prefix phân biệt loại. Refresh token không dùng thay bearer access.
- DB chỉ nhận SHA-256 digest 32 bytes, không nhận token thô.
- Access token hết hạn sau tối đa **15 phút**.
- Refresh/session hết hạn tuyệt đối **7 ngày từ login**, không gia hạn khi rotate.
- Mỗi refresh thành công thay **cả hai** digest; pair cũ mất hiệu lực ngay.
- Access expiry mới bị giới hạn bởi refresh expiry nếu còn dưới 15 phút.
- Timestamps UTC được chuẩn hóa về microsecond, khớp độ chính xác PostgreSQL.
- Restart server không mất phiên vì digest/expiry nằm trong PostgreSQL.

Refresh token dùng đúng một lần. Hai request cùng token chỉ một request thành
công; request còn lại `401`. **Không có grace window, retry idempotency hoặc
replay-triggered family revocation**: token cũ bị từ chối, không tự revoke pair
mới của request thắng. Client phải serialize refresh và thay pair nguyên tử.
Nếu response refresh bị mất sau commit, client có thể phải login lại.

Logout yêu cầu access còn hiệu lực, thu hồi cả access và refresh của phiên đó,
không thu hồi các phiên khác. Logout lặp lại trả `401`. Nếu access đã hết hạn,
client có thể refresh rồi logout; token tự hết hạn theo policy.

## Đổi mật khẩu và trạng thái tài khoản

Đổi mật khẩu yêu cầu access hợp lệ và password hiện tại đúng. Password mới phải
khác và dài 12–128 UTF-8 bytes, không trim/cắt. Thành công:

1. Lưu Argon2id hash mới.
2. Clear `must_change_password`.
3. Thu hồi **mọi** phiên của user, kể cả phiên thực hiện request.
4. Ghi audit trong cùng transaction; client phải login lại.

Identity luôn phản ánh trạng thái hiện tại từ DB. Account disabled bị từ chối ở
login, refresh và access ngay request tiếp theo. API staff ở phần 05 thu hồi
mọi phiên khi disable/reset và không phục hồi token cũ khi mở lại tài khoản.
Không thao tác DB thủ công thay cho API nghiệp vụ.

User có `must_change_password=true` vẫn dùng được các auth endpoints để đổi
mật khẩu/logout. Staff management, menu và dining đã kiểm tra role/flag ở HTTP, use case
và store; các module tiếp theo cũng phải kiểm tra flag tại authorization/use case.

## Rate limit và giới hạn tài nguyên

Fixed windows, tính cả request thành công:

| Luồng | Giới hạn |
|---|---|
| Login theo peer IP | 30 requests / 15 phút |
| Login theo username ASCII đã lower + peer IP | 5 requests / 15 phút |
| Login theo username, chung cho mọi IP | 50 requests / 15 phút |
| Refresh theo peer IP | 60 requests / phút |
| Change-password theo peer IP | 10 requests / 15 phút |
| Change-password theo access-token digest | 5 requests / 15 phút |
| Password work đồng thời | Tối đa 2 login/change-password/create-staff/reset-staff trong process, dùng shared limits |

Vượt giới hạn trả `429` và `Retry-After`. JSON sai vẫn tiêu thụ IP budget.
Mặc định không tin `X-Forwarded-For`/`Forwarded`; chỉ lấy IP từ TCP peer. Khi chạy sau
reverse proxy, đặt `TRUSTED_PROXIES` là các dải CIDR của proxy (từ /8 trở xuống). Server
đọc `X-Forwarded-For` từ phải sang trái và lấy địa chỉ đầu tiên không phải proxy, nên
client không giả được IP. Proxy ngoài cùng phải ghi đè header do client gửi.

Limiter giữ tối đa 10.000 buckets, xóa bucket hết hạn khi có traffic, không tạo
background goroutine. Key account/token trong limiter được digest, không log.
Đây là giới hạn **in-memory của một process**, reset khi restart, không phải
distributed limiter. Khi đầy bucket hoặc password-work slots, từ chối thay vì
cho phép work không giới hạn.

Hash verification dùng Argon2id chuẩn, so sánh derived key bằng constant-time
comparison. Parser PHC giới hạn version, parameter ranges, salt và key length
trước khi chạy. User không tồn tại/disabled dùng dummy hash để không bỏ qua
password work; không khẳng định mọi đường xử lý có latency giống hệt nhau.

Auth request có context deadline 10 giây. Argon2 call không thể bị ngắt giữa
chừng bằng context; CPU/memory vẫn được bound bằng parameters và work slots.
Go JSON decoder giữ string password trong memory; clear byte buffers là
best-effort, không hứa xóa mọi bản sao.

## Kiến trúc và tính nguyên tử

| Đường dẫn | Trách nhiệm |
|---|---|
| `backend/internal/auth/domain/session.go` | Identity, credentials, grant, digest-only secrets và domain errors |
| `backend/internal/auth/application/service.go` | Use cases và ports store/password/token/clock |
| `backend/internal/auth/adapters/password/` | Argon2id hash + bounded verification |
| `backend/internal/auth/adapters/token/` | Opaque token generation/digest |
| `backend/internal/auth/adapters/postgres/` | Session transactions, status revalidation và audit |
| `backend/internal/transport/http/auth.go` | DTO, headers, error mapping, throttle và routes |

Session mutation khóa **user trước, session sau** và kiểm tra lại credential/
token sau khi khóa. Login không tin password verification cũ nếu password đã
bị đổi trước khi tạo phiên. Refresh không tin lookup trước lock. Đổi password
khóa user, xác nhận hash và thu hồi các session trong transaction đó.

Audit actions: `auth.login`, `auth.refresh`, `auth.logout`,
`auth.password_changed`. Metadata `{}` không chứa credential. Audit thất bại
thì mutation rollback. Không lưu audit riêng cho login sai hoặc mọi `/me`;
access logs cũng không chứa request body/header/query hay raw DB errors.

## Kiểm thử

```sh
make fmt-check vet build
make test-race
# Chỉ với TEST_DATABASE_URL trỏ tới database test riêng:
make test-integration
```

Test gồm dummy verification, token type/digest/randomness, PHC bounds, JSON/body/
media-type errors, rate limits, bounded capacity/password work, che secrets;
PostgreSQL thật kiểm tra login/me/rotation/replay/logout, expiry chính xác,
absolute refresh expiry, hai refresh đồng thời, disabled user, đổi password/
thu hồi nhiều phiên, password revalidation sau race và rollback khi audit lỗi.
Migration test kiểm tra nâng cấp session cũ bị revoke và rollback không hồi sinh.

Đã smoke-test local với các binary thật: migrate, bootstrap root qua PTY kín,
health, login/me, refresh, đổi password, logout và shutdown bằng SIGTERM. Log
process không chứa password hoặc token của test. CI chạy Go unit/integration
tests; smoke binary/PTY là kiểm tra local bổ sung.

## Giới hạn và phần tiếp theo

Staff create/list/status/reset và root-only RBAC đã có ở phần 05. Chưa có retention/
cleanup phiên/audit, MFA, client UI hoặc TLS termination. Menu đã có ở phần 06;
bàn/mở phiên đã có ở phần 07, order/close ở phần 08, payment/split ở phần 09;
refund ở phần 10, report ở phần 11.
Không coi phần auth này là chứng nhận production security hoặc release toàn MVP.
