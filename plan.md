# Plan: Restaurant Management Backend

## 1. Mục tiêu và phạm vi

Xây dựng REST API bằng Go cho **một nhà hàng**, theo kiến trúc **modular monolith + Hexagonal Architecture**, phục vụ nhân viên quản lý bàn, order và thanh toán. Root quản lý tài khoản và xem Umsatz theo nhân viên. Chưa triển khai frontend, hệ thống bếp, đặt bàn online, quản lý kho hay tích hợp máy thanh toán thật trong MVP.

### Các câu hỏi cần chốt trước khi vận hành thực tế

1. Một món có cần chia tiền theo tỷ lệ hoặc số lượng giữa nhiều khách không, hay chỉ cần chọn từng phần món để thanh toán?
2. Umsatz tính theo người **nhận thanh toán** hay người nhận order; hoàn tiền ghi vào nhân viên xử lý hoàn hay nhân viên thu ban đầu?
3. Ngày kinh doanh chốt lúc 00:00 hay vào giờ khác, ví dụ 04:00 hôm sau? Báo cáo dùng múi giờ nào?
4. Nhân viên có được hủy món đã gọi, hoàn tiền, đổi bàn và xem tổng tiền của bàn không? Ai có quyền duyệt?
5. Có cần hóa đơn thuế, nhiều mức VAT, tiền tip, giảm giá và tích hợp máy thẻ theo quy định nơi kinh doanh không?

**Giả định MVP:** Chia theo số lượng nguyên của từng dòng món, không chia lẻ giá của một đơn vị; doanh thu gắn người thực hiện thanh toán; hoàn tiền được trừ khỏi người thu ban đầu theo ngày hoàn tiền; ngày kinh doanh 00:00–24:00 theo `Europe/Berlin`; root và staff đều thao tác bàn/order/thanh toán, chỉ root xem báo cáo; hủy và hoàn tiền chỉ root; một loại tiền EUR; không hỗ trợ tip, giảm giá, VAT chi tiết hay máy thẻ thật. Đây là giả định sản phẩm cần xác nhận, không khẳng định đáp ứng yêu cầu pháp lý/kế toán.

## 2. Chức năng và quy tắc nghiệp vụ

### 2.1 Tài khoản và xác thực

- Hai vai trò `root`, `staff`. Hệ thống có **đúng một root hoạt động**, được bootstrap an toàn khi cài đặt; không có API đăng ký công khai hoặc tạo thêm root.
- Root tạo, xem danh sách, vô hiệu hóa và mở lại staff. Yêu cầu “xóa tài khoản” thực hiện bằng **vô hiệu hóa**, giữ nguyên lịch sử thu ngân và audit. Tài khoản vô hiệu hóa không đăng nhập được; token hiện tại bị từ chối ngay ở request tiếp theo thông qua kiểm tra trạng thái/phiên.
- Root không được xóa/vô hiệu hóa chính mình. Đổi mật khẩu yêu cầu xác thực phù hợp; reset mật khẩu nhân viên do root thực hiện, bắt buộc đổi mật khẩu ở lần đăng nhập tiếp theo.
- Đăng nhập bằng username + password; mật khẩu hash bằng Argon2id với tham số cấu hình. Không log password, token hoặc secret. Giới hạn đăng nhập theo IP/tài khoản và phản hồi lỗi chung.
- Dùng access token ngắn hạn và refresh token được lưu dạng hash, có rotation, thu hồi và hết hạn. Đăng xuất thu hồi phiên. Root ban đầu tạo qua lệnh CLI chạy một lần, nhận mật khẩu qua input kín; không dùng tài khoản mặc định.

### 2.2 Bàn, menu và order

- Root tạo/sửa/vô hiệu hóa bàn, tạo/sửa/vô hiệu hóa danh mục và món. Staff và root xem menu, danh sách bàn và thao tác order.
- Mỗi món có **số thứ tự trên menu** (`menu_number`) do root nhập khi tạo. MVP dùng chuỗi 1–12 ký tự chữ/số ASCII, không phân biệt chữ hoa/thường, chuẩn hóa chữ hoa; cho phép số 0 ở đầu (`01` khác `1`). Không tự cấp lại số cho món khác, kể cả khi món cũ ngừng bán. Số món không thể đổi sau khi tạo trong MVP; nếu cần đổi, root ngừng bán món cũ và tạo món mới. Tên món không cần duy nhất.
- Staff/root tìm món khi order bằng số chính xác hoặc tên chứa từ khóa, không phân biệt hoa/thường; MVP không cam kết tìm bỏ dấu. Search chỉ trả món đang hoạt động, có tên, số, giá, tiền tệ, danh mục và ID; xếp khớp số chính xác trước, sau đó theo số menu và ID; phân trang, giới hạn query. Chỉ root có thể lọc xem món ngừng bán trong quản trị menu. Không cho đặt món ngừng bán, kể cả nếu client giữ kết quả tìm kiếm cũ.
- Thêm món vào phiên bằng `menu_number` hoặc `menu_item_id`, kèm `quantity` nguyên dương; chỉ chấp nhận đúng một trong hai định danh. Server tìm và kiểm tra trạng thái món tại thời điểm ghi order, snapshot số món, tên và giá; không tin tên/giá client gửi. Không tìm thấy số hoặc ID trả `404`, món ngừng bán trả `409`, dữ liệu sai trả `400`.
- Bàn có tên/số duy nhất, trạng thái suy ra `available` hoặc `occupied` dựa trên phiên phục vụ đang mở. Mỗi bàn tối đa một phiên mở; một phiên thuộc một bàn. Không xóa bàn có lịch sử.
- Mở phiên phục vụ, thêm món với số lượng nguyên dương, xem chi tiết và số tiền còn lại. Có thể thêm món khi phiên còn mở và chưa thanh toán hết. Snapshot tên món, đơn giá và tiền tệ tại thời điểm thêm; sửa menu không thay đổi order cũ.
- MVP cho phép gộp nhiều lần gọi vào một order của phiên. Sau khi thanh toán một phần, được thêm món mới; dòng đã thanh toán không được chỉnh hoặc xóa. Hủy phần chưa thanh toán chỉ root, lưu lý do và người thao tác.
- Đóng phiên chỉ khi toàn bộ món hợp lệ đã được thanh toán hoặc hủy, và không còn thao tác thanh toán đang xử lý. Nếu món bị hủy toàn bộ có thể đóng mà không cần thanh toán. Sau khi đóng bàn trở lại `available`. Không tự đóng sau thanh toán để nhân viên xác nhận.

### 2.3 Thanh toán và split

- Staff/root tạo thanh toán bằng cách chọn các cặp `order_item_id`, `quantity` hoặc chọn toàn bộ số lượng còn lại. Một món có số lượng 3 có thể thanh toán 1 rồi 2; một đơn vị món không chia nhỏ giữa khách trong MVP.
- `cash`/`card` là phương thức ghi nhận thủ công; card không chứng minh đã thanh toán qua terminal. Không lưu số thẻ. Số tiền do server tính từ snapshot giá, không tin số tiền client gửi.
- Mỗi payment ghi người thu (`collected_by`), thời điểm server, phương thức, tổng, các allocation chi tiết. Trạng thái đơn `unpaid`, `partially_paid`, `paid` suy ra từ tổng số lượng còn phải thanh toán, có xét hủy; không dùng float cho tiền: lưu integer cents (`BIGINT`). Không cho thanh toán vượt phần còn lại, số lượng <= 0, món hủy, hoặc món thuộc phiên khác.
- Mỗi request thanh toán bắt buộc `Idempotency-Key` theo tài khoản và endpoint. Cùng key + payload giống nhau trả lại kết quả ban đầu, kể cả sau timeout; cùng key + payload khác trả `409`. Lưu key, hash payload, response/status và payment cùng transaction; giữ key tối thiểu 24 giờ, thời gian lưu cấu hình được.
- Đồng thời: trong một transaction khóa phiên và các order item theo thứ tự ID ổn định, kiểm tra lại số lượng còn lại, tạo payment + allocations rồi commit. Hai request cùng mua phần cuối: chỉ một thành công, request còn lại `409`; không để âm số lượng. Thiết kế lock và các thao tác hủy/đóng dùng cùng thứ tự để tránh deadlock.
- Payment đã thành công không được xóa/sửa. Root có thể hoàn một phần/toàn phần theo allocation, tối đa số lượng/tiền chưa hoàn; có lý do, thời điểm và người thực hiện. MVP hoàn tiền là ghi nhận thủ công, không tự chuyển tiền. **Hoàn không tự mở lại nợ món hay mở lại bàn**; cần gọi món lại nếu bán lại. Nếu hoàn trước khi đóng, món đã hoàn vẫn được coi là đã giải quyết cho mục đích đóng bàn. Thao tác hoàn cũng cần idempotency và khóa transaction. Hủy món chưa thanh toán không tạo doanh thu âm.

### 2.4 Báo cáo Umsatz chỉ dành cho root

- Định nghĩa rõ **gross collected** = tổng payment thành công trong kỳ; **refunds** = tổng refund thành công trong kỳ; **net collected** = gross − refunds. Đây là dòng tiền ghi nhận, không đồng nghĩa doanh thu thuần kế toán hoặc doanh thu không VAT.
- Gom theo nhân viên thu ban đầu và ngày kinh doanh của từng sự kiện: payment vào ngày thu, refund vào ngày hoàn và phân bổ về nhân viên thu của payment gốc. Vì thế net của nhân viên một ngày có thể âm; nhân viên đã vô hiệu hóa vẫn hiện trong báo cáo.
- Filter `from`, `to` inclusive theo ngày địa phương; quy đổi khoảng `[đầu from, đầu ngày sau to)` sang UTC, xử lý DST bằng timezone database. Lưu timestamp UTC. Không dùng ngày UTC trực tiếp để nhóm. Trả timezone, khoảng ngày, tiền tệ, tổng theo từng ngày/nhân viên và tổng kỳ; phân trang hoặc giới hạn khoảng ngày.
- Staff bị `403` với mọi endpoint báo cáo, kể cả truy cập ID trực tiếp. Audit ai xem báo cáo, ai tạo/vô hiệu hóa tài khoản, hủy món, hoàn tiền; không ghi dữ liệu nhạy cảm vào log.

## 3. Stack đề xuất

- Go: phiên bản stable đang được hỗ trợ tại thời điểm bắt đầu; pin phiên bản trong `go.mod` và CI.
- HTTP: `net/http` + router `chi`; JSON REST API; OpenAPI 3 làm hợp đồng.
- Database: PostgreSQL; `pgx`, SQL migrations (ví dụ `goose`); transaction và ràng buộc DB cho nghiệp vụ quan trọng.
- Config qua environment; logging có cấu trúc (`log/slog`); graceful shutdown, request ID, health/readiness endpoints.
- Test: `testing`, `httptest`, PostgreSQL riêng chạy Docker/Testcontainers hoặc service container CI. Unit test dùng fake repository; integration/API test chạy migration và PostgreSQL thật.
- Local: Docker Compose cho PostgreSQL; backend chạy local hoặc container. Makefile chỉ bọc các lệnh build/test/migrate.

## 4. Hexagonal Architecture trong monolith

```text
HTTP client
    ↓
Inbound adapter: HTTP handlers / middleware / DTO
    ↓
Inbound ports: use-case interfaces
    ↓
Application: use cases, transaction boundary
    ↓
Domain: entities, value objects, invariants, domain errors
    ↑
Outbound ports: repository / clock / password / token / unit of work
    ↑
Outbound adapters: PostgreSQL / clock / hashing / token
```

- Domain không import HTTP, SQL hoặc framework. Handler validate cấu trúc request, gọi use case và map lỗi sang HTTP. Use case điều phối quyền nghiệp vụ và transaction. Repository interface đặt ở phía application/domain theo nơi sử dụng; adapter Postgres implement.
- Một process, một database; module tách theo domain nhưng gọi trực tiếp trong cùng process. Không message broker hay microservice trong MVP. Giao dịch liên quan order và payment dùng cùng unit of work; không tách thành giao dịch độc lập.
- Dependency hướng vào trong. Không để domain entity phụ thuộc DTO/API. Không tạo interface cho mọi thứ nếu chỉ làm code rối.

### Cấu trúc thư mục gợi ý

```text
cmd/server/main.go
cmd/admin/main.go                 # bootstrap root
internal/
  platform/                       # config, db, logging, clock
  auth/{domain,application,adapters}
  users/{domain,application,adapters}
  menu/{domain,application,adapters}
  dining/{domain,application,adapters} # tables, sessions, orders
  payments/{domain,application,adapters}
  reports/{application,adapters}
  audit/{application,adapters}
  transport/http/                 # router, middleware, error mapping
migrations/
api/openapi.yaml
tests/api/
compose.yaml
Makefile
README.md
```

Trong `adapters` chia `http`, `postgres` khi cần; wiring dependency tại `cmd/server`. Đây là cấu trúc định hướng, điều chỉnh theo code thực tế.

## 5. Mô hình dữ liệu đề xuất

| Bảng | Các trường chính và ràng buộc |
|---|---|
| `users` | id UUID, username unique, password_hash, role, status, must_change_password, created_at, disabled_at; partial unique index đảm bảo tối đa 1 root hoạt động |
| `auth_sessions` | id, user_id, refresh_token_hash unique, expires_at, revoked_at, created_at |
| `restaurant_tables` | id, number unique, active, created_at |
| `menu_categories` | id, name, active |
| `menu_items` | id, category_id, menu_number chuẩn hóa unique toàn bảng kể cả món ngừng bán, name, price_cents >= 0, currency, active |
| `dining_sessions` | id, table_id, status, opened_by, opened_at, closed_at; partial unique index một phiên mở/bàn |
| `order_items` | id, session_id, menu_item_id, menu_number_snapshot, name_snapshot, unit_price_cents, currency, ordered_qty > 0, cancelled_qty >= 0, created_at; ràng buộc cancelled_qty <= ordered_qty |
| `payments` | id, session_id, collected_by, method, amount_cents, currency, created_at |
| `payment_allocations` | payment_id, order_item_id, quantity > 0, unit_price_cents, amount_cents; unique(payment_id, order_item_id) |
| `refunds` | id, payment_id, processed_by, reason, amount_cents, created_at |
| `refund_allocations` | refund_id, payment_allocation_id, quantity > 0, amount_cents |
| `idempotency_keys` | actor_id, endpoint, key, request_hash, response_status, response_body, created_at, expires_at; unique(actor_id, endpoint, key) |
| `audit_logs` | id, actor_id, action, entity_type/id, timestamp, metadata an toàn |

Foreign key mặc định `RESTRICT` với dữ liệu tài chính; không cascade xóa lịch sử. Số lượng đã thanh toán/hoàn tính từ allocations; dùng transaction lock để đảm bảo tổng không vượt giới hạn vì `CHECK` đơn bảng không bảo vệ được tổng nhiều hàng. Có index theo `created_at`, `collected_by`, `session_id` và khóa ngoại theo query. Lưu audit cùng transaction với thay đổi nghiệp vụ quan trọng.

## 6. API sơ bộ

Prefix `/api/v1`; bearer access token trừ login/refresh/health. ID là UUID. Tất cả endpoint kiểm tra quyền ở server.

| Method | Endpoint | Quyền | Mục đích |
|---|---|---|---|
| POST | `/auth/login`, `/auth/refresh`, `/auth/logout` | public/public/authenticated | Quản lý phiên |
| POST | `/auth/change-password` | authenticated | Đổi mật khẩu |
| GET, POST | `/users` | root | Danh sách/tạo staff |
| PATCH | `/users/{id}/status` | root | Vô hiệu hóa/kích hoạt staff |
| POST | `/users/{id}/reset-password` | root | Reset mật khẩu staff |
| GET | `/tables`, `/menu/items`, `/menu/categories` | staff, root | Danh sách bàn/menu; `/menu/items?q=12` tìm số hoặc tên, `/menu/items?number=12` tìm chính xác số; `q` và `number` không dùng cùng lúc |
| POST, PATCH | `/tables`, `/tables/{id}`, `/menu/items`, `/menu/items/{id}`, `/menu/categories`, `/menu/categories/{id}` | root | Quản trị bàn/menu |
| POST | `/tables/{id}/sessions` | staff, root | Mở phiên |
| GET | `/sessions/{id}` | staff, root | Xem order, số còn lại và payment |
| POST | `/sessions/{id}/items` | staff, root | Thêm món theo `menu_number` hoặc `menu_item_id` và `quantity` |
| POST | `/sessions/{id}/items/{itemId}/cancellations` | root | Hủy phần chưa thanh toán |
| POST | `/sessions/{id}/payments` | staff, root | Thanh toán toàn bộ/một phần; yêu cầu idempotency key |
| POST | `/payments/{id}/refunds` | root | Ghi nhận hoàn tiền; yêu cầu idempotency key |
| POST | `/sessions/{id}/close` | staff, root | Đóng phiên khi đủ điều kiện |
| GET | `/reports/revenue/daily?from=YYYY-MM-DD&to=YYYY-MM-DD` | root | Báo cáo theo ngày và nhân viên |
| GET | `/health/live`, `/health/ready` | public hoặc nội bộ | Liveness/readiness; không lộ chi tiết nhạy cảm |

Danh sách cần phân trang/filter và thứ tự ổn định. `400` request sai, `401` chưa xác thực/token không hợp lệ, `403` không đủ quyền, `404` không tồn tại, `409` xung đột trạng thái/idempotency, `429` vượt giới hạn, `500` lỗi nội bộ. Trả mã lỗi ổn định và `request_id`; không trả stack trace. Tạo resource trả `201`, các endpoint khác dùng status nhất quán theo OpenAPI.

Ví dụ tìm và đặt món số 12:

```http
GET /api/v1/menu/items?number=12
POST /api/v1/sessions/{id}/items
Content-Type: application/json

{"menu_number":"12","quantity":2}
```

Search theo tên dùng `GET /api/v1/menu/items?q=pho`; response bao gồm danh sách kết quả kèm số món và giá. Request thêm món cũng có thể dùng `{"menu_item_id":"<uuid>","quantity":2}` thay cho `menu_number`.

Ví dụ split, request `POST /api/v1/sessions/{id}/payments`, header `Idempotency-Key: <unique-key>`:

```json
{"method":"cash","items":[{"order_item_id":"<uuid>","quantity":1},{"order_item_id":"<uuid>","quantity":2}]}
```

Server trả payment ID, allocations, tổng cents, người thu và số còn lại. Nếu `items` rỗng thì từ chối; thanh toán toàn bộ gửi chế độ riêng `{"method":"card","pay_all":true}`; không cho vừa có `pay_all` vừa có `items`. Mô tả đầy đủ request/response, authentication và lỗi trong OpenAPI trước khi implement.

## 7. Các giai đoạn triển khai

1. **Foundation:** khởi tạo module Go, config, logging, PostgreSQL, migrations, Compose, CI và health; tạo khung module/ports, OpenAPI và README.
2. **Auth + staff:** bootstrap root, login/refresh/logout, quản lý staff, phân quyền, vô hiệu hóa phiên, audit; test các đường từ chối quyền.
3. **Menu + bàn:** CRUD phù hợp, số món duy nhất, tìm theo số/tên, không xóa lịch sử, mở phiên; test ràng buộc một phiên mở mỗi bàn.
4. **Order:** thêm món, snapshot giá, tính tiền còn lại, hủy phần chưa trả và đóng phiên; test trạng thái và số lượng.
5. **Payment:** split theo quantity, idempotency, transaction/locking, thanh toán đồng thời; test PostgreSQL thật và rollback.
6. **Refund + report:** hoàn tiền, lưu audit, báo cáo theo ngày/múi giờ/người thu; test hoàn ngày khác và DST.
7. **Hoàn thiện:** test API end-to-end, race detector, kiểm tra migration mới/cũ, seed dữ liệu dev, ví dụ curl, cập nhật OpenAPI, build image và hướng dẫn backup/restore.

Mỗi giai đoạn hoàn thành khi code chạy được, migration áp dụng thành công, tài liệu API cập nhật và các test liên quan pass. Không giả định đã tích hợp phương thức thanh toán thật.

## 8. Chiến lược test

- **Unit:** domain tính tổng cents, snapshot, giới hạn hủy/thanh toán/hoàn, transitions, báo cáo ngày; application kiểm tra quyền và orchestration với fake ports.
- **API integration:** chạy HTTP handler thật với PostgreSQL test riêng, migration thật; mỗi test có dữ liệu cách ly, không phụ thuộc thứ tự. Mock clock, không mock DB ở các test transaction.
- **Auth/RBAC:** login đúng/sai, mật khẩu reset, token hết hạn/thu hồi, staff bị khóa, staff gọi API root -> `403`, root tự vô hiệu hóa bị từ chối, không lộ secret.
- **Nghiệp vụ:** bàn trùng/2 phiên cùng bàn; menu đổi giá sau order; order qty 3 thanh toán 1 rồi 2; trả vượt, qty âm/0, món sai phiên; thêm món sau split; hủy món đã trả; đóng khi còn nợ; thanh toán hết rồi đóng.
- **Tìm và đặt món:** tạo số trùng kể cả món ngừng bán bị từ chối; `01` khác `1`, chuẩn hóa hoa/thường; tìm số chính xác và tên một phần, không có kết quả, phân trang ổn định; staff không tìm được món ngừng bán; thêm theo số hoặc ID, thiếu/có cả hai định danh, số sai, món ngừng bán sau lúc tìm; đổi tên/giá sau order không đổi snapshot.
- **Tiền và đồng thời:** số tiền integer chính xác; 2 request đồng thời tranh phần cuối chỉ một thành công; cùng key lặp lại tạo đúng một payment; cùng key payload khác `409`; rollback khi lỗi sau insert; refund quá mức bị từ chối; refund đồng thời không vượt payment.
- **Báo cáo:** nhiều staff, ngày khác nhau, staff đã vô hiệu hóa, refund ngày sau, net âm, giao thời điểm 00:00 và DST Europe/Berlin; staff không thể xem báo cáo.
- **Vận hành:** migration từ DB trống và nâng cấp, restart vẫn bảo toàn dữ liệu; readiness khi DB mất kết nối; chạy `go test ./...`, `go test -race ./...`, integration/API tests với DB thực trong CI. Không đặt chỉ tiêu coverage ảo thay cho kiểm thử các invariant.

## 9. An toàn và vận hành

- Chạy sau HTTPS reverse proxy; chỉ tin forwarded headers từ proxy được cấu hình. Secrets qua môi trường/secret manager, không commit `.env`; DB dùng tài khoản ít quyền, backup mã hóa và thử restore định kỳ.
- Có timeout, giới hạn kích thước body, input validation, truy vấn parameterized, rate limit đăng nhập, graceful shutdown, log request có correlation ID. Kiểm tra dependency và cập nhật bản vá định kỳ.
- Bảo vệ migration và backup trước deploy; log/audit có retention phù hợp và không chứa credentials. Không log thông tin thẻ hoặc dữ liệu cá nhân không cần thiết.
- Trước khi dùng để bán hàng ở Đức, xác minh riêng với kế toán/chuyên gia về nghĩa vụ hóa đơn, thuế và hệ thống POS/TSE áp dụng. MVP này chưa được thiết kế để khẳng định tuân thủ các yêu cầu đó.

## 10. Definition of Done

- Root duy nhất bootstrap an toàn, tạo/vô hiệu hóa staff; quyền được kiểm tra trên toàn bộ API.
- Quản lý bàn, menu, phiên và order; tìm món theo số/tên, thêm món bằng số hoặc ID; split theo số lượng; ghi nhận thanh toán/hoàn minh bạch, không thanh toán hoặc hoàn vượt khi gọi đồng thời.
- Báo cáo root-only theo ngày/người thu, quy tắc timezone và refund rõ ràng, truy vết được lịch sử kể cả khi nhân viên nghỉ.
- OpenAPI, README (setup, migrations, test, cấu hình, ví dụ request, giới hạn MVP), CI và các test unit/API/integration đạt; phục hồi backup được kiểm thử trước vận hành thật.
