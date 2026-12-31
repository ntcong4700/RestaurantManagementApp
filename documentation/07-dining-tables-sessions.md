# 07 — Bàn và mở phiên phục vụ

## Phạm vi đã hoàn thành

Root tạo/sửa/vô hiệu hóa bàn. Root/staff đã đổi password tạm được xem danh sách
bàn, mở phiên phục vụ và xem metadata phiên. Availability của bàn suy ra từ
phiên đang mở; mỗi bàn có tối đa một phiên mở, được DB bảo vệ.

Order, số tiền còn lại và đóng phiên có điều kiện đã bổ sung ở
[phần 08](08-order-lifecycle.md); payment/split ở [phần 09](09-payment-split.md).
Không dùng bản hiện tại để vận hành bán hàng thật.

## Chạy và nâng cấp

Export environment như README, chạy `make migrate-up`, kiểm tra status rồi
`make run`. Binary hiện tại yêu cầu schema versions `[1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14]`.

Migration `00005_dining.sql` thêm `restaurant_tables`, `dining_sessions`, indexes
và triggers giữ invariant/lịch sử. Không reset user, revoke auth sessions hoặc
thay đổi menu hiện có. Không tự seed bàn/phiên.

**Down version 5 xóa toàn bộ bàn và phiên phục vụ.** Chỉ sau khi review tác động
và backup; không tự rollback production. Migrations không chạy trong HTTP startup.

## API

Prefix `/api/v1`; bearer access token bắt buộc. Routes:
[`backend/internal/transport/http/dining.go`](../backend/internal/transport/http/dining.go).

| Method | Endpoint | Quyền | Thành công |
|---|---|---|---|
| POST | `/tables` | root | `201`, bàn mới active/available |
| PATCH | `/tables/{id}` | root | `200`, bàn hiện tại |
| GET | `/tables` | root/staff | `200`, page kèm availability |
| POST | `/tables/{id}/sessions` | root/staff | `201`, phiên mới |
| POST | `/sessions/{id}/move` | root/staff | `200`, phiên ở bàn mới |
| GET | `/sessions/{id}` | root/staff | `200`, metadata + order/totals (phần 08) |

Mọi dining use case yêu cầu hoàn thành forced password change. Body JSON tối
đa 8 KiB, `Content-Type: application/json`, từ chối field lạ/null sai kiểu.
Response có `X-Request-ID` và `Cache-Control: no-store`; deadline request 10 giây.

### Tạo/sửa bàn

```json
{"number":"Bàn 01"}
```

Server cấp UUID, active=true và created_at. `number` là tên/số bàn: 1–64 Unicode
code points sau trim khoảng trắng ngoài, không có control characters bên trong.
Giữ cách viết hoa/thường; unique theo PostgreSQL `lower(number)`, bao gồm cả bàn
inactive. Không bỏ dấu/NFC. `01` khác `1`; sort theo chuỗi chứ không theo số tự nhiên.

PATCH cho phép `number`, `active`, cần ít nhất một field; `false` có nghĩa thật,
`null` bị từ chối. Không nhận `status`, session ID, created_at hoặc ID từ client.
Bàn occupied không thể đổi tên/số hoặc active flag; patch không thay đổi giá trị
là no-op `200`, không ghi audit trùng.

Không có API DELETE. ID/created_at của bàn immutable ở DB; trigger chặn DELETE
thường, kể cả bàn chưa có lịch sử. Bàn inactive vẫn giữ label unique.
Khác số món, label bàn **được đổi khi available**; đổi label giải phóng label cũ
nhưng lịch sử vẫn tham chiếu ID bàn ổn định.

### Danh sách và availability

Query:

- `active`: mặc định `true`; `false`/`all` là view quản trị chỉ root.
- `status`: tùy chọn `available` hoặc `occupied`.
- `limit`: mặc định 20, 1–100.
- `offset`: mặc định 0, 0–10.000.
- Từ chối tham số lạ/trùng/rỗng hoặc giá trị sai.

Page có `items`, `total`, `limit`, `offset`, sort theo lower(number) C collation
và ID. Count/page dùng một SQL statement/snapshot; trang rỗng vẫn có tổng đúng
và `items: []`, không null. Nhiều request pagination không có snapshot dài hạn.

Table object có `id`, `number`, `active`, `status`, `current_session_id`,
`created_at`. `status` không lưu/nhập riêng:

- Có phiên `status=open` → `occupied` và current_session_id là UUID phiên đó.
- Không có → `available`, current_session_id=null.
- `available` chỉ nghĩa không có phiên mở, **không** có nghĩa được phép dùng nếu
  active=false. Chỉ mở phiên trên bàn active/available.

### Mở phiên

Gửi JSON object rỗng:

```json
{}
```

Body bắt buộc; không nhận `table_id`, `opened_by`, status hoặc timestamp trong
body. Actor lấy từ access token đã xác thực; ID, status=open và opened_at do
server tạo, timestamp UTC microseconds. closed_at ban đầu null.

Hai request đồng thời tranh một bàn chỉ có một `201`, request còn lại `409`.
Áp dụng cả khi cùng staff, khác staff hoặc root/staff. Partial unique index là
bảo vệ cuối cùng, không dựa riêng vào UI hoặc mutex theo user.

Open không có idempotency key/grace retry. Timeout sau commit có thể để lại
phiên đã mở dù client chưa nhận response. Khi phiên đó còn open, retry trả `409`; đọc `/tables` lấy
current_session_id rồi `GET /sessions/{id}`, không tạo/xóa dữ liệu để “thử lại”.

### Chuyển bàn

`POST /sessions/{id}/move` với `{"table_id":"<uuid bàn mới>"}`. Phiên giữ nguyên UUID, món, ghi chú,
payment và giờ mở; bàn cũ available ngay. `409` nếu phiên đã đóng, vừa được người khác chuyển, hoặc
bàn mới inactive/đang có khách (không gộp hai bill). Khóa hai bàn theo thứ tự ID rồi mới khóa phiên,
nên hai lần chuyển ngược chiều không deadlock. Audit: `dining.session_moved`.
Mất kết nối giữa chừng thì đọc lại phiên để biết đang ở bàn nào.

### Metadata và lịch sử phiên

Response gồm `id`, `table` (table object), `status`, `opened_by`, `opened_at`,
`closed_at`. Phần 08 bổ sung `items`, `totals`, `can_close`. Đây là **dining
session**, không phải phiên auth. Không có token, password hay receipt trong payload.

Root/staff có quyền đọc metadata phiên theo UUID, kể cả phiên lịch sử đã closed
hoặc bàn hiện inactive. `table` phản ánh label/occupancy hiện tại, **không phải
snapshot lịch sử**: phiên cũ có thể closed trong khi bàn đã có phiên mới với
current_session_id khác. opened_by là ID user ổn định, không xóa khi staff bị khóa.

Logout, password reset hoặc khóa tài khoản **không đóng dining session**; nhân
viên khác/root tiếp tục phục vụ. Phiên cũ không reopen được.
Sau close hợp lệ (phần 08), phiên mới sẽ có UUID mới; closed session
không thể bị reopen/retime hoặc đổi table/opener ở DB.

## Transactions, concurrency và bảo vệ DB

Thứ tự lock cho phần này: auth user → auth session → table → dining session.
Actor được kiểm tra lại trong transaction bằng guard chung; auth locks dùng
shared cho list/open/get, exclusive cho root table administration. Shared actor
locks cho phép hai request cùng user thực sự cạnh tranh ở table row.

Open khóa table `FOR UPDATE`, sau đó đọc occupancy bằng **statement mới** rồi
kiểm tra active và insert session. Không dùng join đã được evaluate trước khi
chờ lock, vì có thể bỏ lỡ opening vừa commit. Edit cũng khóa table trước khi
đọc lại occupancy. Cạnh tranh disable/open chỉ một thao tác thành công.

Database có:

- Unique lower(number) cho label bàn ở mọi trạng thái.
- Partial unique `(table_id) WHERE status='open'`.
- FK RESTRICT table/opener để không cascade xóa lịch sử.
- Check trạng thái và closed_at: open phải null; closed không trước opened_at.
- Insert trigger khóa parent table và từ chối inactive table.
- Trigger chặn sửa bàn occupied, đổi identity/opener của phiên, đổi bàn của phiên closed hoặc sang bàn inactive, reopen/
  retime phiên closed, và DELETE thường trên bàn/phiên.

Trigger không thay thế quyền DB và không ngăn DBA có DDL/superuser bypass.
Migration 6 bổ sung invariant số lượng cho close cùng ledger nền (phần 08).
Không đóng phiên bằng SQL trên database vận hành để bỏ qua API/audit.

Audit cùng transaction:
`dining.table_created`, `dining.table_updated`, `dining.session_opened`.
Actor ID là user thực hiện, metadata `{}` không chứa credentials. Audit lỗi
rollback cả session/table mutation; bàn không bị giữ occupied bởi phiên lỗi.

## Lỗi

`400` cho UUID/body/label/filter sai; `401` khi access hết hiệu lực/account bị
khóa; `403` cho staff quản trị, inactive admin views hoặc forced password change;
`404` khi table/dining session không tồn tại; `409` khi label trùng, bàn inactive/
occupied hoặc edit bàn occupied. `413`/`415` cho body/media type; lỗi nội bộ trả
`500` chung, không lộ raw SQL/credentials.

Guard chạy trước body/ID/filter validation; các use case cũng tự authorize.
Không có endpoint public hoặc API sửa status trực tiếp để làm bàn available.

## File chính và kiểm thử

| Đường dẫn | Trách nhiệm |
|---|---|
| `backend/internal/dining/domain/` | Table/session read models, label/patch/filter invariants |
| `backend/internal/dining/application/` | Use cases và auth/token/store/clock ports |
| `backend/internal/dining/adapters/postgres/` | Parent locks, occupancy, metadata, transaction/audit |
| `backend/internal/transport/http/dining.go` | Routes, DTO, query/body/error mapping |
| `backend/internal/transport/http/json_fields.go` | Optional JSON field parser dùng chung với menu |
| `backend/migrations/00005_dining.sql` | Schema, uniqueness, FK và triggers |

```sh
make fmt-check vet build
make test-race
# Chỉ khi TEST_DATABASE_URL trỏ tới database test riêng:
make test-integration
```

Tests gồm label Unicode/uniqueness, inactive/admin views, derived availability,
empty totals/pagination, quyền/forced-password/revoked actors, strict JSON và
server-owned opener, hai open đồng thời cùng/khác user, open/disable race,
rollback audit, raw DB constraints và closed history/new session identity.
Migration test xác nhận version 5 up/down giữ nguyên auth/menu.

Một số tests dùng SQL **chỉ trong schema test riêng** để tạo trạng thái closed
và kiểm tra history/constraints; đó không phải API close hay quy trình vận hành.

Đã smoke-test local với các binary thật và PostgreSQL test riêng: migration 5,
bootstrap root qua PTY kín, auth/staff regression, dining RBAC, mở đồng thời
nhận một `201`/một `409`, derived occupancy, metadata, inactive/occupied guards
và logout không đóng dining session. SIGTERM sạch, log không chứa password/token.
CI chạy Go tests; binary/PTY smoke là kiểm tra local bổ sung.

## Phần tiếp theo

Order/close ở phần 08, payment/split ở phần 09, refund ở phần 10, report ở phần 11.
Chưa có frontend hoặc bản release dùng để bán hàng.
