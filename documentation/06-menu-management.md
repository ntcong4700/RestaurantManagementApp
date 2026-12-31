# 06 — Danh mục, menu và tìm món

## Phạm vi đã hoàn thành

Root tạo/sửa/ngừng bán danh mục và món; root/staff đã đổi password tạm được xem
menu đang bán. Tìm theo số chính xác hoặc tên chứa chuỗi, có phân trang và thứ tự
ổn định. Giá dùng integer EUR cents, không dùng float.

Bàn/mở phiên đã có ở [phần 07](07-dining-tables-sessions.md);
order/snapshot/close ở [phần 08](08-order-lifecycle.md).
Search không phải cam kết món còn bán
khi client gọi order sau đó; use case order kiểm tra lại trong transaction.

## Chạy và nâng cấp

Export environment như README, chạy `make migrate-up`, kiểm tra
`make migrate-status` rồi `make run`. Phần menu dùng schema đến version 4;
binary hiện tại còn yêu cầu versions 5–14: dining/order/payment/refund/report ở phần 07–11, size và thứ tự menu ở version 10, xóa món/danh mục ở version 11–12, ghi chú món ở version 13, chuyển bàn ở version 14.

Migration `00004_menu.sql` tạo `menu_categories`, `menu_items`, các constraints,
indexes và triggers giữ số món/lịch sử. Không sửa migration cũ, không seed menu
mặc định, không thay đổi tài khoản hoặc thu hồi phiên auth khi apply version 4.
**Down version 4 xóa toàn bộ menu/danh mục**; không tự rollback production.

## API

Prefix `/api/v1`; bearer access token bắt buộc. Routes:
[`backend/internal/transport/http/menu.go`](../backend/internal/transport/http/menu.go).

| Method | Endpoint | Quyền | Thành công |
|---|---|---|---|
| GET | `/menu/categories` | root/staff đã đổi password tạm | `200`, category page |
| POST | `/menu/categories` | root | `201`, category |
| PATCH | `/menu/categories/{id}` | root | `200`, category |
| DELETE | `/menu/categories/{id}?items=N` | root | `204`, không có body |
| GET | `/menu/items` | root/staff đã đổi password tạm | `200`, item page |
| POST | `/menu/items` | root | `201`, item |
| PATCH | `/menu/items/{id}` | root | `200`, item |
| DELETE | `/menu/items/{id}` | root | `204`, không có body |
| POST | `/menu/import` | root | `200`, số món mới/đổi/giữ nguyên |

JSON body tối đa 8 KiB (import: 1 MiB), `Content-Type: application/json`, từ chối field lạ và
nhiều JSON values. PATCH cần ít nhất một field; `null` không có nghĩa “giữ nguyên”
hay “xóa field”, mà bị từ chối. `false` và `0` được giữ đúng ý nghĩa.

Category create:

```json
{"name":"Soups"}
```

Item create:

```json
{"menu_number":"ab01","name":"Phở bò","category_id":"<uuid>","price_cents":1250}
```

Server tạo UUID, đặt active=true và currency=EUR. Không gửi currency, ID hoặc
active khi create. Danh mục đích phải tồn tại và đang active.

PATCH category cho phép `name`, `active`, `position`. PATCH item cho phép `name`,
`price_cents`, `sizes`, `category_id`, `active`; không cho đổi `menu_number` hoặc currency.
Không có API GET một item theo ID.

Response category có `id`, `name`, `active`, `position`, `created_at`. Item có `id`,
`menu_number`, `name`, `price_cents`, `sizes`, `currency`, `active`, `category` (object
category đầy đủ) và `created_at`. Không lộ actor/session/password/token.

## Size có giá riêng

Một món giữ một số, có 0–10 size. Khi tạo, gửi **hoặc** `price_cents` **hoặc** `sizes`:

```json
{"menu_number":"15","name":"Bún bò Huế","category_id":"<uuid>",
 "sizes":[{"name":"Klein","price_cents":950},{"name":"Groß","price_cents":1250}]}
```

Tên size 1–30 ký tự, không trùng trong một món (không phân biệt hoa/thường). Món có size thì
`price_cents` trong response là giá thấp nhất. PATCH `sizes` thay toàn bộ danh sách; `[]` bỏ
hết size. Không đổi được `price_cents` khi món còn size. Gọi món có size: xem phần 08.

## Thứ tự danh mục

`position` bắt đầu từ 1. Danh mục mới nằm cuối. PATCH `{"position":1}` chuyển danh mục lên đầu,
các danh mục khác tự dịch và đánh số lại. Migration 10 xếp danh mục có sẵn theo tên:
Vorspeisen, Hauptspeisen, Nachtisch (và tên tiếng Anh tương ứng), rồi các danh mục còn lại.

## Import JSON

Trang Menu → **Import JSON**: chọn file hoặc dán nội dung, xem trước, rồi bấm Import. Giá trong
file là euro (`12.5`, `12.50` hoặc `"12,50"`):

```json
{"categories":[
  {"name":"Vorspeisen","items":[{"number":"1","name":"Frühlingsrollen","price":5.50}]},
  {"name":"Hauptspeisen","items":[{"number":"15","name":"Bún bò Huế",
    "sizes":[{"name":"Klein","price":9.50},{"name":"Groß","price":12.50}]}]}
]}
```

- Danh mục khớp theo tên (không phân biệt hoa/thường); chưa có thì tạo ở cuối theo thứ tự file.
- Món khớp theo số: chưa có thì thêm, có rồi thì cập nhật tên, giá, size, danh mục. Món đang
  ngừng bán vẫn ngừng bán. Món không có trong file giữ nguyên.
- Tất cả trong một transaction: một dòng sai thì không có gì được ghi. Tối đa 1000 món/lần.
- Giao diện đổi euro sang cents rồi gọi `POST /menu/import`; API nhận `menu_number`,
  `price_cents` và `sizes` như khi tạo món. `409` nếu danh mục đang ngừng dùng.

## Quy tắc số món, tên và tiền

- Số món 1–12 ký tự chữ/số **ASCII**, normalize uppercase, không trim số.
  `ab01` thành `AB01`; `01` khác `1`; không chấp nhận dấu cách, dấu gạch hoặc số Unicode.
- Unique trên mọi món chưa xóa, kể cả món inactive. Xóa món thì số dùng lại được.
- Số không thể đổi qua API; trigger DB cũng chặn UPDATE đổi số.
- Trigger chặn DELETE thường trên item/category để dùng deactivate thay vì
  xóa lịch sử. Không khẳng định DBA có DDL/superuser không thể vượt cơ chế này.
- Tên Unicode 1–120 ký tự sau trim khoảng trắng ngoài; không chứa control
  characters bên trong. Tên món/danh mục **không cần unique**.
- Giá `BIGINT`, từ 0 đến `9223372036854775807` cents; JSON số nguyên, không nhận
  chuỗi số, số thập phân, số âm hoặc overflow. Currency do server chọn `EUR`.
- Client phải parse int64 không mất chính xác; JSON/JavaScript float thông thường
  có thể mất chính xác trên `2^53`. Chưa có phép nhân/cộng tiền order ở phần này;
  phần order/payment phải kiểm tra overflow trước khi tính.

## Xóa món và danh mục

Trang Menu → **Edit** → **Delete…**, chỉ root. Đây là xóa mềm (`deleted_at`): món biến mất khỏi
mọi danh sách, không gọi, sửa hay khôi phục được, xóa lần nữa trả `404`. Dòng dữ liệu vẫn còn vì bill
cũ tham chiếu tới nó; tên và giá trên bill, doanh thu không đổi. Audit: `menu.item_deleted`.
Chỉ hết món tạm thời thì nên tắt “On sale”.

Xóa danh mục (cùng cách) xóa luôn các món bên trong, kể cả món ngừng bán. `items` là số món
người dùng đã thấy và xác nhận; khác thực tế thì trả `409` và không xóa gì. Danh mục rỗng không
cần gửi `items`. Audit: `menu.category_deleted` và `menu.item_deleted` cho từng món.

## Ngừng bán danh mục/món

Mặc định search chỉ trả **item active thuộc category active**. Disable category
ẩn các item con khỏi search đang bán nhưng không sửa giá/số hoặc active flag
của item. Enable category làm các item vẫn active hiện lại; item đã inactive
vẫn inactive. Đây là quy tắc MVP được áp dụng trong phần này.

Root vẫn xem mọi item/category qua `active=all`. `active=false` lọc theo cờ
inactive của chính resource; item active trong category inactive chỉ hiện ở
`active=all`, không bị tự đổi thành item inactive.

Enable item hoặc chuyển item active sang category khác yêu cầu category đích
active. Item inactive có thể chuyển sang category inactive để quản trị. Root
vẫn sửa tên/giá item đang ẩn; metadata edit không tự enable item/category.

PATCH không làm thay đổi giá trị nào là no-op, không thêm audit trùng. Gửi
`active=true` để enable item vẫn phải qua kiểm tra category, dù flag cũ là true.

## Search và pagination

```text
GET /api/v1/menu/items?number=ab01
GET /api/v1/menu/items?q=ph%E1%BB%9F&limit=20&offset=0
GET /api/v1/menu/items?category_id=<uuid>
GET /api/v1/menu/items?active=all
```

- `q` và `number` không dùng cùng lúc, kể cả một giá trị rỗng.
- `number`: exact match sau normalize uppercase, giữ số 0 ở đầu.
- `q`: trim ngoài, 1–100 ký tự; so sánh số món chính xác **hoặc** tên chứa nguyên
  chuỗi, không phân biệt hoa/thường theo PostgreSQL UTF-8 locale.
- Không bỏ dấu/chuẩn hóa Unicode; `pho` không mặc định match `Phở`.
- `%`, `_`, dấu nháy và backslash trong query là ký tự literal, không có wildcard
  SQL hay cú pháp tìm kiếm đặc biệt. Query luôn parameterized.
- Thứ tự: số món khớp q chính xác trước, rồi danh mục theo `position`, rồi số món theo thứ
  tự tự nhiên: `2`, `10`, `15`, `15A`, sau đó số bắt đầu bằng chữ: `D2`, `D10`.
- `category_id` tùy chọn. UUID hợp lệ nhưng không tồn tại trả page rỗng, không 404.
- `limit`: mặc định 20, 1–100. `offset`: mặc định 0, 0–10.000.
- `active`: mặc định `true`; `false`/`all` là view quản trị **chỉ root**.
- Từ chối tham số lạ, trùng, rỗng, UUID/số sai hoặc q quá dài.

Category list hỗ trợ `limit`, `offset`, `active`, sort theo `position`, name
và ID; không nhận q/number/category_id.

Page có `items`, `total`, `limit`, `offset`. Không có kết quả thì `items: []`,
không phải null. Count và page dùng cùng một SQL statement/snapshot, kể cả
offset vượt số kết quả. Nhiều request pagination không có snapshot dài hạn
khi root đang thay đổi menu.

Search substring hiện dùng `strpos(lower(...))`, không có trigram/full-text
extension hoặc cam kết hiệu năng cho catalog rất lớn.

## Quyền, transactions và audit

`401` khi access không hợp lệ hoặc account bị khóa. `403` khi staff ghi menu/
xem inactive, hoặc root/staff còn flag bắt buộc đổi password. Root guard ghi
chạy trước body/ID validation. Các use case tự authorize và store kiểm tra lại
actor/session trong transaction, không tin client hoặc identity đã cache.

Policy dùng chung `Identity.RequireBusinessAccess`; digest-only `Actor` ở
`auth/domain`. PostgreSQL guard chung tại
`backend/internal/platform/postgres/actor.go` khóa user trước session. Staff
management vẫn dùng exclusive locks như trước; menu reads dùng shared locks,
menu writes dùng exclusive root locks. Mọi mutation menu được serialize qua
root row của MVP một root; chưa có optimistic revision/If-Match.

`400` cho input sai; `404` khi target item/category không tồn tại; `409` khi số
đã reserved hoặc category không cho tạo/enable/move item active. `413`/`415`
cho body/media type; lỗi nội bộ trả `500` chung, không lộ raw SQL/credentials.
Menu request có context deadline 10 giây; response không cache và có request ID.

Audit trong cùng transaction với mutation:
`menu.category_created`, `menu.category_updated`, `menu.item_created`,
`menu.item_updated`. Actor là root, metadata `{}`. Audit lỗi rollback toàn bộ
mutation. Không ghi audit riêng cho search; access log không ghi query/body.

## File chính và kiểm thử

| Đường dẫn | Trách nhiệm |
|---|---|
| `backend/internal/menu/domain/` | Entities, number/name/filter/patch invariants |
| `backend/internal/menu/application/` | Use cases và ports auth/token/store/clock |
| `backend/internal/menu/adapters/postgres/` | SQL, paging/search, transaction và audit |
| `backend/internal/transport/http/menu.go` | Routes, DTO, query và null/type validation |
| `backend/migrations/00004_menu.sql` | Schema/index/immutable/history triggers |

```sh
make fmt-check vet build
make test-race
# Chỉ khi TEST_DATABASE_URL trỏ tới database test riêng:
make test-integration
```

Test gồm normalization/boundaries, role/forced-password guards, integer cents
(kể cả MaxInt64), reserved numbers, leading zeroes, duplicate names, search
priority/Unicode/literal wildcard, pagination/empty totals, category visibility/
move, null/unknown/immutable fields, DB triggers, stale/revoked actors, rollback
audit và hai create/patch đồng thời. Auth/staff/migration tests trước đó cũng
chạy lại sau khi dùng chung guard.

Đã smoke-test local với binary thật và PostgreSQL test riêng: migration 4,
bootstrap root qua PTY kín, auth/staff regression, menu RBAC, tìm Unicode,
giá cents chính xác, deactivate/enable category/item và không tái dùng số món.
SIGTERM sạch, log không chứa password/token test. CI chạy Go tests; binary/PTY
smoke là kiểm tra local bổ sung.

## Giới hạn và phần tiếp theo

Order/snapshot giá, kiểm tra active khi ghi order và close đã có ở phần 08.
Payment/split có ở phần 09, refund ở phần 10, report ở phần 11. Chưa có frontend hoặc release POS.
Không mở lại API Gin/GORM legacy.
