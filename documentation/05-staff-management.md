# 05 — Quản lý staff và phân quyền root-only

## Phạm vi đã hoàn thành

Root tạo/danh sách staff, vô hiệu hóa/mở lại staff và reset mật khẩu tạm.
Staff không được quản lý tài khoản. Root không được dùng các endpoint này để
tự khóa/reset chính mình hoặc tạo thêm root.

Không xóa tài khoản vật lý, không tái sử dụng username đã khóa, không xóa lịch
sử session/audit. Root và staff đều tiếp tục dùng auth API ở
[phần 04](04-auth-sessions.md).

Staff không cần migration riêng: dùng các bảng của schema versions `[1, 2, 3]`.
Binary hiện tại có thêm migrations 4–5 cho menu/dining ở phần 06/07. Không sửa migration cũ
hoặc tự reset database khi khởi động.

## Cách chạy

Export environment, chạy `make migrate-up`, bootstrap root nếu chưa có rồi
`make run` như README. Root login qua `/api/v1/auth/login` và dùng access token
trong `Authorization: Bearer <access-token>`.

Chỉ gửi password/token thật qua HTTPS. Các JSON dưới đây mô tả cấu trúc,
**không phải credential mặc định**, không sao chép password thật vào shell
history, log, ticket hoặc chat.

## API root-only

Prefix `/api/v1`. Routes và request/response:
[`backend/internal/transport/http/staff.go`](../backend/internal/transport/http/staff.go).

| Method | Endpoint | Kết quả thành công |
|---|---|---|
| POST | `/users` | `201`, staff mới active và bắt buộc đổi password |
| GET | `/users?limit=20&offset=0&status=active` | `200`, danh sách staff phân trang |
| PATCH | `/users/{id}/status` | `200`, trạng thái staff hiện tại |
| POST | `/users/{id}/reset-password` | `204`, body rỗng |

JSON body tối đa 8 KiB, yêu cầu `Content-Type: application/json`, từ chối
unknown fields. Mọi response có `X-Request-ID` và `Cache-Control: no-store`.
Không có endpoint public register hoặc `DELETE /users/{id}`.

### Tạo staff

```json
{"username":"<staff-username>","password":"<temporary-password>"}
```

Server luôn đặt `role=staff`, `status=active`, `must_change_password=true`.
Không chấp nhận field `role`, ID hay trạng thái do client gửi khi tạo.
Username 3–64 ký tự ASCII theo quy tắc phần 03; unique không phân biệt hoa/thường,
kể cả trùng root hoặc staff đã khóa. Password tạm 12–128 UTF-8 bytes, hash bằng
Argon2id trước khi vào repository.

Root chọn và chuyển password tạm cho staff qua kênh riêng an toàn; API không
trả lại password, hash hoặc token của staff.

### Danh sách

Chỉ trả `role=staff`, bao gồm cả tài khoản disabled nếu không lọc status.
Không đưa root vào danh sách này.

- `limit`: mặc định 20, chấp nhận 1–100.
- `offset`: mặc định 0, chấp nhận 0–10.000.
- `status`: bỏ qua để lấy cả hai; nếu có chỉ `active` hoặc `disabled`.
- Từ chối tham số lạ, tham số trùng, giá trị rỗng/sai.
- Sắp xếp tăng dần theo `created_at`, sau đó `id`; không phụ thuộc thứ tự insert
  ngẫu nhiên khi timestamp trùng.
- Response: `items`, `total`, `limit`, `offset`; trang rỗng có `items: []`.

Mỗi staff response có `id`, `username`, `role`, `status`,
`must_change_password`, `created_at`, `disabled_at` (nullable). Không có
`password_hash`, access token, refresh token hay thông tin credential khác.
Offset pagination không phải snapshot giữa nhiều request khi dữ liệu thay đổi.

### Khóa/mở lại

```json
{"status":"disabled"}
```

Hoặc `{"status":"active"}`. Chỉ target staff hợp lệ; không thay role/username.

Disable ghi `disabled_at` và thu hồi **mọi** phiên chưa revoked của staff trong
cùng transaction. Login/access/refresh cũ bị từ chối ngay request tiếp theo.
Enable clear `disabled_at` nhưng **không** bỏ revoked hoặc phục hồi token cũ;
staff phải login lại. Lịch sử user/session/audit vẫn giữ nguyên.

Gửi lại cùng trạng thái là no-op: giữ nguyên timestamp và không thêm audit
status trùng. Không dùng API quản lý staff để disable root, kể cả UUID viết hoa.

### Reset password

```json
{"password":"<new-temporary-password>"}
```

Root đặt password tạm mới, server hash, đặt `must_change_password=true` và thu
hồi mọi phiên của staff, ghi audit cùng transaction. Reset staff disabled không
tự enable tài khoản; sau khi enable phải dùng password vừa reset.
Không cần password cũ của staff. Không có reset root qua endpoint này; root tự
đổi mật khẩu bằng `/auth/change-password` với password hiện tại.

Staff login bằng password tạm sẽ thấy flag bắt buộc đổi. Các auth endpoints
`/auth/me`, `/auth/refresh`, `/auth/logout`, `/auth/change-password` vẫn dùng được
để hoàn thành luồng. Đổi password thành công clear flag và thu hồi toàn bộ phiên,
sau đó login lại. Đổi password không biến staff thành root.

## Quyền và lỗi

- `401`: không có access hợp lệ, token hết hạn/đã rotate/thu hồi hoặc account
  không active.
- `403 forbidden`: staff gọi quản trị, hoặc root nhắm target root/chính mình.
- `403 password_change_required`: root còn flag bắt buộc đổi password.
- `400`: root gửi input/UUID/pagination/password sai.
- `404`: root nhắm staff không tồn tại.
- `409`: username đã được dùng, không phân biệt hoa/thường.
- `413`/`415`: body quá lớn/media type sai; `429`: throttle/work slots đầy.
- `500`: lỗi nội bộ được che chi tiết.

Guard root chạy **trước** body/ID/query validation, nên staff không dùng sự khác
nhau `400`/`404`/`409` để dò user. Mỗi use case cũng tự authorize cho caller không
qua HTTP. Store kiểm tra lại quyền/phiên trong transaction, không chỉ tin identity
đã đọc trước đó hoặc dữ liệu actor do caller gán.

Menu ở phần 06 đã dùng policy `Identity.RequireBusinessAccess` và PostgreSQL
guard chung trong `platform/postgres/actor.go`; staff policy/lock vẫn giữ nguyên.
Authorization cho các module sau sẽ được thực hiện ở use case tương ứng, gồm role và `must_change_password`, không chỉ kiểm tra
flag ở client hoặc dựa vào quyền của endpoint `/users`.

## Transactions, concurrency và audit

Thứ tự lock: **root user → root session → target staff → target sessions**.
Auth mutation của staff khóa staff user/session và không đòi lock root; auth
mutation của root khóa root user/session. Các thao tác quản trị được serialize
qua root row; phù hợp MVP một root, không phải thiết kế multi-admin throughput cao.

Store kiểm tra root active, role root, flag đổi password và access digest/session
còn hợp lệ sau khi lock. Root logout/rotation hoặc đổi quyền không cho phép actor
cũ bỏ qua kiểm tra. Không nhận actor từ JSON.

Audit actions:

- `users.staff_created`
- `users.staff_disabled`
- `users.staff_enabled`
- `users.staff_password_reset`

Audit actor là root, entity là staff, metadata `{}` không chứa password.
Audit insert thất bại thì user mutation và session revocation đều rollback.
Danh sách staff không ghi audit read riêng; access log vẫn có route/request ID.

Refresh chạy đồng thời disable/reset được serialize qua target user lock:
nếu refresh thắng trước, pair mới cũng bị revoke bởi mutation sau; nếu mutation
thắng trước, refresh bị từ chối. Enable không hồi sinh pair đã bị revoke.
Tạo username trùng đồng thời chỉ một lần thành công, lần kia `409`.

## Giới hạn tài nguyên

Create/reset cùng dùng password-work slots với login/change-password:
**tối đa 2 password operations HTTP đồng thời trong process**. Main wiring dùng
cùng `SecurityLimits` cho `WithAuth` và `WithStaff`; không tạo hai limiter độc lập.

Create/reset còn chia budget:

- 30 requests / 15 phút theo direct peer IP.
- 20 requests / 15 phút theo access-token digest.

Vượt giới hạn trả `429` và `Retry-After`. Dùng chung bounded map 10.000 buckets
với auth; in-memory, reset khi restart, không distributed, không tin forwarded
headers. Status/list không tiêu thụ password budget. Tất cả staff requests có
context deadline 10 giây; Argon2 không thể ngắt giữa chừng, xem phần 04.

## File chính và kiểm thử

| Đường dẫn | Trách nhiệm |
|---|---|
| `backend/internal/users/domain/staff.go` | Staff/filter/page/actor và domain errors |
| `backend/internal/users/application/staff.go` | Root authorization và staff use cases |
| `backend/internal/users/adapters/postgres/staff_store.go` | Lock, revalidation, SQL, revocation và audit |
| `backend/internal/transport/http/staff.go` | Routes, DTO, pagination và error mapping |
| `backend/internal/transport/http/auth.go` | Shared security limits |
| `backend/cmd/server/main.go` | Wiring auth + staff với cùng limits |

```sh
make fmt-check vet build
make test-race
# Chỉ với TEST_DATABASE_URL trỏ tới database test riêng:
make test-integration
```

Unit/API/PostgreSQL test gồm: phân quyền trước validation/hash; tạo staff bắt
buộc đổi password; không cho client chọn root role; self/root protection;
username unique kể cả disabled; pagination/filter ổn định và không lộ credential;
disable/enable không phục hồi token; reset staff disabled; revoke session; actor
cũ/giả không vượt store guard; rollback khi audit lỗi; cạnh tranh username và
refresh với disable/reset; shared password-work limit và che lỗi/log.

Đã smoke-test local với binary thật và PostgreSQL test riêng: bootstrap qua PTY,
root/staff login, create/list, staff bị `403`, đổi password tạm, disable/enable,
reset và token cũ không hồi sinh. Shutdown SIGTERM sạch và log không chứa
password/token test. CI chạy Go tests; binary/PTY smoke là kiểm tra local bổ sung.

## Giới hạn và phần tiếp theo

Chưa có UI onboarding/secure password delivery, MFA, reset root khi quên password,
audit viewer/retention hoặc deploy POS.
Không tự tạo staff thật trong database của người dùng; test chỉ dùng DB/schema
test riêng. Menu/danh mục có ở phần 06, bàn/mở phiên ở phần 07, order/close ở phần 08;
payment/split ở phần 09, refund ở phần 10, report ở phần 11; mỗi phần branch riêng.
