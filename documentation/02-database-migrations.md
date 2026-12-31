# 02 — Database migrations

## Phạm vi đã hoàn thành

Migration runner bằng Goose `v3.30.2`, PostgreSQL qua pgx `v5.12.0` và CLI
`cmd/migrate`. SQL được embed vào binary, không tải script hoặc package ở runtime.
Không thay thế hay tự migrate schema Gin/GORM cũ; áp dụng trên database mới.

Hai migration đầu tiên:

1. `backend/migrations/00001_users.sql`: tài khoản và ràng buộc root/staff.
2. `backend/migrations/00002_auth_sessions_audit.sql`: phiên đăng nhập và audit.

Migration `00003_access_tokens.sql` ở [phần 04](04-auth-sessions.md) bổ sung
access digest/expiry và thu hồi phiên cũ khi nâng cấp. Auth API đã được triển khai
trong phần đó; API quản lý staff dùng schema này ở [phần 05](05-staff-management.md).
Migration `00004_menu.sql` ở [phần 06](06-menu-management.md) thêm danh mục/món,
constraints và triggers giữ số/lịch sử; không thay đổi hoặc thu hồi phiên auth.
Migration `00005_dining.sql` ở [phần 07](07-dining-tables-sessions.md) thêm bàn/
phiên, bảo vệ một phiên mở/bàn và lịch sử; không đổi auth/menu.
Migration `00006_orders.sql` ở [phần 08](08-order-lifecycle.md) thêm order/cancellation,
ledger nền và close invariants; giữ dữ liệu cũ.
Migration `00007_payment_idempotency.sql` ở [phần 09](09-payment-split.md) thêm
idempotency cache, giữ ledger/order/auth hiện có; payment API triển khai ở phần đó.
Migration `00008_refunds.sql` ở [phần 10](10-refund-lifecycle.md) thêm refund ledger
và mở rộng cache, giữ payment receipt/ledger hiện có; down 8 xóa refund history/cache.
Migration `00009_report_indexes.sql` ở [phần 11](11-revenue-reports.md) chỉ thêm
index phục vụ report; up/down không sửa financial rows hoặc cache.
Migration `00010_menu_sizes_order.sql` ở [phần 06](06-menu-management.md) thêm thứ tự danh mục
và size món; giữ menu/order hiện có. Down 10 xóa size và thứ tự, bill cũ vẫn giữ nguyên.
Migration `00011_menu_item_delete.sql` thêm xóa mềm món và cho dùng lại số món đã xóa. Down 11
đưa món đã xóa về "ngừng bán", và dừng lại nếu số của món đó đã được dùng cho món khác.
Migration `00012_menu_category_delete.sql` thêm xóa mềm danh mục. Down 12 đưa danh mục đã xóa về
"không dùng".
Migration `00013_order_item_note.sql` thêm ghi chú của khách cho từng dòng gọi món. Down 13 xóa mọi ghi chú.
Migration `00014_session_move.sql` cho phép phiên đang mở đổi sang bàn khác; không đổi dữ liệu.
Không seed user, password mặc định hoặc root. Bootstrap root qua CLI kín được
triển khai ở [phần 03](03-root-bootstrap.md); schema trước bootstrap có thể có **0 root**, nhưng không thể có
hơn **1 root hoạt động**.

## Cách chạy

Từ root repo, sau khi export `DATABASE_URL` như hướng dẫn README:

```sh
make migrate-status
make migrate-up
make migrate-status
make run
```

Hoặc từ `backend/`:

```sh
go run ./cmd/migrate up
go run ./cmd/migrate status
```

`up` apply các version còn thiếu theo thứ tự. Chạy lại là no-op.
`status` trả JSON danh sách `version`, `name`, `state` (`pending`/`applied`).
Goose có thể khởi tạo bảng metadata `goose_db_version` khi chạy status trên DB
trống; đây không phải lệnh dành cho read-only DB role.

CLI đọc **chỉ `DATABASE_URL`**, không cần `HTTP_ADDR` hay `LOG_LEVEL`, không
tự đọc `.env`. Toàn bộ lệnh có timeout 2 phút và dừng khi nhận signal.
Lỗi trả exit code khác 0, không in raw DSN/SQL/database error chứa dữ liệu nhạy cảm.
Khi lỗi cần kiểm tra connectivity, quyền DB và SQL đã review; không bật log
secret để chẩn đoán.

## Transactions và concurrency

- Mỗi file SQL và metadata version được commit trong cùng một transaction.
- File đang chạy lỗi sẽ rollback toàn bộ file đó; các version trước đã commit
  vẫn giữ nguyên. Không coi cả chuỗi nhiều file là một transaction duy nhất.
- PostgreSQL session advisory lock ngăn hai migrator chạy schema changes đồng
  thời. Lock chờ tối đa khoảng 30 giây; CLI vẫn có deadline tổng 2 phút.
- Không đi qua transaction-pooling proxy khi chạy migration: session lock cần
  PostgreSQL connection trực tiếp hoặc session pooling.
- Không dùng Go global migration registry; không cho tự chạy version out-of-order.
- Goose quản lý version nhưng không kiểm tra checksum SQL đã apply. **Không sửa
  file đã apply**; bổ sung version mới để thay đổi schema.

## Ràng buộc dữ liệu

### `users`

- UUID do application cung cấp, không cần extension UUID hoặc superuser.
- Username 3–64 ký tự ASCII: chữ/số đầu tiên, sau đó chữ/số/`_`/`.`/`-`.
  Unique không phân biệt hoa/thường; không tái sử dụng username của staff đã khóa.
- `role`: `root` hoặc `staff`; `status`: `active` hoặc `disabled`.
- Root không thể chuyển sang disabled; unique partial index giới hạn một root
  active. Ngăn tự xóa root và duy trì đúng một root sau bootstrap vẫn phải được
  kiểm soát ở application.
- Password hash không rỗng; schema không thay thế kiểm tra định dạng Argon2id.
- Staff mặc định phải đổi mật khẩu. Trạng thái disabled phải có timestamp hợp lệ;
  active phải có `disabled_at = NULL`.

### `auth_sessions`

- Foreign key `user_id` dùng `RESTRICT`, không cascade xóa lịch sử.
- Chỉ lưu refresh-token hash dạng 32 bytes duy nhất; không lưu token thô.
- `expires_at > created_at`; `revoked_at` không trước `created_at`.
- Có index theo user và expiry. Rotation, thu hồi và xác thực token chưa implement.

### `audit_logs`

- UUID, actor FK `RESTRICT`, action, entity type/ID, timestamp và metadata JSON object.
- Index hỗ trợ lọc actor/thời gian/entity.
- Không tự ghi mọi thay đổi bằng trigger. Application phải ghi audit cùng
  transaction với use case quan trọng ở phần tiếp theo.
- Không ghi password/token/secret trong metadata. Schema không tự phát hiện hoặc
  ngăn dữ liệu nhạy cảm; production role cần được hạn chế quyền sửa/xóa audit.

## Readiness và deploy

Server HTTP **không chạy migrations**. Probe chỉ đọc migration history và yêu cầu
đủ đúng các version binary mong đợi; database trống, rollback thiếu version hoặc
schema tương lai đều trả `503`. Không chỉ so sánh `max(version_id)`.

Khi thêm file mới, cập nhật `migrations.Versions()`; test đối chiếu danh sách này
với SQL embedded. Cách này không xác nhận mọi object chưa bị DBA sửa bằng tay.

Trước deploy: backup và thử restore theo quy trình vận hành, review SQL/lock,
chạy migration bằng role có DDL, kiểm tra status rồi chạy binary tương ứng.
Chưa có pipeline deploy tự động hoặc tính tương thích rolling upgrade nhiều
phiên bản; không chạy trên database bán hàng thật khi chưa có kế hoạch riêng.

## Rollback — có thể mất dữ liệu

**Không tự chạy trên production.** Down của phần này drop bảng và dữ liệu trong
bảng. Mỗi lệnh rollback đúng **một** version mới nhất.

```sh
# Chỉ sau khi đã review tác động và backup:
make migrate-down ALLOW_DESTRUCTIVE=1
```

Tương đương `go run ./cmd/migrate down --allow-destructive` trong `backend/`.
Không có cờ xác nhận thì command bị từ chối **trước khi kết nối DB**.
Nếu DB có FK từ các migration tương lai, down sai thứ tự sẽ bị PostgreSQL chặn;
không thêm `CASCADE` để vượt qua ràng buộc.

## Kiểm thử đã bổ sung

Chạy PostgreSQL 17 thật với `TEST_DATABASE_URL` và `make test-integration`:

- Apply từ DB/schema trống; apply lại không tạo version trùng.
- Upgrade từ version 1 có dữ liệu staff lên version 2, bảo toàn dữ liệu.
- Down từng version và up lại từ đầu.
- File migration lỗi rollback cả DDL và metadata của file đó.
- Hai migrator độc lập chạy cùng lúc thành công nhờ advisory lock.
- Unique root/username/hash; check role, status, timestamps và metadata.
- FK ngăn xóa user đã có session/audit.
- CLI parsing, xác nhận down và JSON status.
- Readiness trước/sau migrate, sau down, schema thiếu/tương lai và mất pool.

Mỗi integration test tự tạo schema ngẫu nhiên trong **database test riêng**,
set `search_path` và chỉ dọn schema của chính nó. Không drop/reset database.
Local thiếu `TEST_DATABASE_URL` sẽ skip DB tests; CI luôn cấp biến này.

## Phần tiếp theo

Bootstrap root và password adapter Argon2id đã được bổ sung ở
[phần 03](03-root-bootstrap.md), token lifecycle ở [phần 04](04-auth-sessions.md).
Staff management và root-only RBAC đã có ở [phần 05](05-staff-management.md).
Menu/danh mục đã có ở phần 06, bàn/mở phiên ở phần 07, order/close ở phần 08;
payment/split ở phần 09, refund ở phần 10, report ở phần 11.
Module/ports được tạo theo use case thật, không
tạo thư mục rỗng hoặc interface không có người sử dụng.
