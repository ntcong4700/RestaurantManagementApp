# Documentation

Tài liệu theo từng phần đã triển khai thành công. Đây là trạng thái code hiện
tại, không phải danh sách tính năng dự kiến trong [`plan.md`](../plan.md).

| Phần | Tài liệu | Trạng thái |
|---|---|---|
| 01 — Foundation runtime | [01-foundation-runtime.md](01-foundation-runtime.md) | Đã triển khai |
| 02 — Database migrations | [02-database-migrations.md](02-database-migrations.md) | Đã triển khai |
| 03 — Root bootstrap | [03-root-bootstrap.md](03-root-bootstrap.md) | Đã triển khai |
| 04 — Auth sessions | [04-auth-sessions.md](04-auth-sessions.md) | Đã triển khai |
| 05 — Staff management | [05-staff-management.md](05-staff-management.md) | Đã triển khai |
| 06 — Menu management | [06-menu-management.md](06-menu-management.md) | Đã triển khai |
| 07 — Dining tables/sessions | [07-dining-tables-sessions.md](07-dining-tables-sessions.md) | Đã triển khai |
| 08 — Order lifecycle | [08-order-lifecycle.md](08-order-lifecycle.md) | Đã triển khai |
| 09 — Payment/split | [09-payment-split.md](09-payment-split.md) | Đã triển khai |
| 10 — Refund lifecycle | [10-refund-lifecycle.md](10-refund-lifecycle.md) | Đã triển khai |
| 11 — Revenue reports | [11-revenue-reports.md](11-revenue-reports.md) | Đã triển khai |
| 12 — Release readiness/E2E/image/restore | [12-release-readiness.md](12-release-readiness.md) | Đã kiểm thử; chờ duyệt release |
| 13 — Frontend React | [13-frontend.md](13-frontend.md) | Đã triển khai |
| 14 — Docker toàn bộ app | [14-docker.md](14-docker.md) | Đã triển khai |
| 15 — Đưa lên server | [15-production.md](15-production.md) | Đã kiểm thử local/CI; chưa chạy trên server thật |
| 16 — Tự động deploy | [16-deploy.md](16-deploy.md) | Đã diễn tập local/CI; chờ secrets và server |

Mỗi chức năng mới dùng branch riêng từ `dev`, có test và tài liệu tương ứng.
Chỉ cập nhật mục “đã triển khai” sau khi kiểm thử phần đó. `main` chỉ nhận
release khi người dùng duyệt; không tự merge `dev` vào `main`.

## Quy ước cập nhật

- Tên file: `<số-thứ-tự>-<tên-phần>.md`.
- Ghi rõ phạm vi, file chính, cách chạy, cấu hình, kiểm thử và giới hạn.
- Nếu phần mới thay đổi hành vi phần cũ, cập nhật cả hai tài liệu và README.
- Không đưa secrets, token, password thật hoặc dữ liệu khách hàng vào tài liệu.
- Không coi việc tạo bảng là đã hoàn thành API/use case của module đó.
