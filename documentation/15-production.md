# 15 — Đưa lên server

## Trạng thái

Đã có cấu hình server: HTTPS tự động, chỉ mở cổng web, giới hạn đăng nhập theo từng thiết
bị, backup mã hóa hằng ngày và khôi phục. Đã test local và trong CI với chứng chỉ thử;
**chưa chạy trên server và tên miền thật**. Việc merge `main` và release vẫn chờ duyệt.

```text
Internet → Caddy (80/443, HTTPS) → web (nginx, giao diện) → app (API Go) → postgres
```

Chỉ Caddy mở cổng ra ngoài. Database, API và nginx nằm trong mạng Docker riêng.

## Cần có

- VPS Linux dùng systemd (ví dụ Ubuntu 24.04), nên có 2 CPU, 4 GB RAM để build image tại chỗ.
- Tên miền có bản ghi **A** trỏ về IPv4 của server. Không tạo bản ghi AAAA: qua IPv6,
  Docker có thể gộp mọi thiết bị thành một IP và làm chung giới hạn đăng nhập.
- Docker Engine với Compose 2.24 trở lên, `git`, `make`, `gnupg`, `curl`; `rclone` nếu gửi
  backup ra ngoài.
- Firewall chỉ mở 22 (hoặc cổng SSH), 80 và 443. SSH chỉ dùng key.

## Cài lần đầu

Đăng nhập bằng user thường thuộc nhóm `docker` (nhóm này có quyền tương đương root):

```sh
git clone https://github.com/ntcong4700/RestaurantManagementApp.git
cd RestaurantManagementApp
make prod-init DOMAIN=app.example.com    # tạo .env.production, mật khẩu DB ngẫu nhiên
make prod-up
make prod-root                           # tạo root "owner"; tên khác: ROOT_USERNAME=...
```

Mở `https://app.example.com`. Caddy tự xin và gia hạn chứng chỉ; cổng 80 và 443 phải vào
được từ Internet. Nếu chưa có HTTPS, xem `make prod-logs`.

Lưu một bản `.env.production` vào trình quản lý mật khẩu. File này không được commit.

## Backup hằng ngày

Khóa giải mã **không để trên server**. Trên máy cá nhân, tạo khóa và xuất phần công khai:

```sh
gpg --quick-generate-key "Restaurant backup" default default never
gpg --list-keys --with-fingerprint "Restaurant backup"
gpg --armor --export "Restaurant backup" > backup-public.asc
```

Giữ bản sao khóa riêng và passphrase ở nơi an toàn khác: **mất khóa là mất mọi backup**.
Trên server:

```sh
gpg --import backup-public.asc
# Điền BACKUP_RECIPIENT trong .env.production bằng fingerprint đầy đủ, viết liền 40 ký tự.
make prod-backup            # chạy thử một lần
make prod-backup-install    # chạy mỗi ngày lúc 04:30 giờ Berlin
```

| Biến | Ý nghĩa |
|---|---|
| `BACKUP_KEEP_DAYS` | Số ngày giữ bản trên server, mặc định 30 |
| `BACKUP_REMOTE` | Đích `rclone`, ví dụ `storage:restaurant`. **Nên đặt**: server hỏng thì bản trên server cũng mất |
| `BACKUP_PING_URL` | URL giám sát (ví dụ healthchecks.io) để được báo khi backup ngừng chạy |

Backup cũ chỉ bị xóa sau khi bản mới thành công. Bản ở `BACKUP_REMOTE` không tự xóa.
Xem kết quả: `systemctl list-timers restaurant-backup.timer` và
`journalctl -u restaurant-backup`.

## Cập nhật phiên bản

Tự động bằng GitHub Actions: [phần 16](16-deploy.md). Cập nhật bằng tay:

```sh
git switch main && git pull --ff-only
make prod-update            # backup trước, rồi build, migrate và khởi động lại
```

App gián đoạn ngắn khi container được thay. Backup lỗi thì cập nhật dừng lại.

## Khôi phục khi mất server

Trên server mới: clone code đúng phiên bản, `make prod-init`, import **khóa riêng** tạm
thời, rồi:

```sh
make prod-restore FILE=/duong-dan/restaurant-....dump.gpg
```

Lệnh từ chối nếu app đang chạy hoặc database không rỗng. Mọi phiên đăng nhập cũ bị thu
hồi; tài khoản và mật khẩu trở về lúc backup. Đối chiếu các khoản thu/hoàn sau thời điểm
backup, đổi DNS, rồi xóa khóa riêng khỏi server. Nên tập khôi phục định kỳ trên máy khác.

## Lệnh khác

`make prod-status`, `make prod-logs`, `make prod-down` (giữ dữ liệu). Không dùng
`docker compose down --volumes`: lệnh đó xóa database và chứng chỉ.

## Kiểm thử

`make test-prod` dựng stack tạm và kiểm tra: E2E trình duyệt qua HTTPS, chuyển HTTP sang
HTTPS, chỉ Caddy mở cổng, IP giả không vượt được giới hạn, thiết bị này không khóa thiết
bị khác, backup, xoay vòng backup, và khôi phục khớp dữ liệu.

## Giới hạn

- Một server, không có dự phòng nóng. Server hỏng có thể mất dữ liệu từ lần backup gần nhất
  (tối đa khoảng một ngày).
- App dùng role chủ database do image PostgreSQL tạo, chưa tách role ít quyền. Kết nối DB
  không TLS vì chỉ đi trong mạng Docker cùng máy.
- Không có đăng nhập hai lớp và "quên mật khẩu" cho root.
- Ai biết tên tài khoản và có từ 10 IP trở lên vẫn khóa tạm được đăng nhập tài khoản đó (50 lần sai/15
  phút). Không nên đặt tên root dễ đoán như `root` hay `admin`.
- Chưa có TSE, VAT, hóa đơn thuế. Hỏi kế toán trước khi dùng bán hàng tại Đức.
