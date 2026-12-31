# 14 — Chạy toàn bộ app bằng Docker

## Trạng thái

Một lệnh dựng cả PostgreSQL, API Go và giao diện React. Máy chỉ cần Docker có Compose v2
và `make`; không cần cài Go hay Node.js.

| Service | Image | Địa chỉ mặc định trên máy |
|---|---|---|
| `web` | `frontend/Dockerfile`: build bằng Node, chạy bằng nginx | http://localhost:3000 |
| `app` | `backend/Dockerfile`: binary Go trong `scratch` | `127.0.0.1:8080` |
| `postgres` | `postgres:17-alpine` | `127.0.0.1:5432` |
| `migrate`, `admin` | Cùng image với `app`, chỉ chạy khi gọi | Không có |

Trình duyệt chỉ cần gọi `web`; nginx trả giao diện và chuyển `/api` sang `app`.

## Lần đầu

```sh
cp backend/.env.example backend/.env
# Đổi mật khẩu ở POSTGRES_PASSWORD, DATABASE_URL và APP_DATABASE_URL cho khớp nhau.
make docker-up
make docker-root         # tạo tài khoản root "owner", nhập mật khẩu (12 ký tự trở lên) hai lần
```

Mở http://localhost:3000. Tên root khác: `make docker-root ROOT_USERNAME=ten`.

## Các lần sau

```sh
make docker-up           # build lại nếu code đổi, chạy migration mới, khởi động
make docker-logs
make docker-down         # dừng app, giữ nguyên dữ liệu
```

`make docker-up` chạy migration trước khi bật app. Backup trước khi nâng cấp database có
dữ liệu thật ([phần 12](12-release-readiness.md)). Không thêm `--volumes` khi dừng: tùy
chọn đó xóa database.

## Cấu hình trong `backend/.env`

| Biến | Mặc định | Ý nghĩa |
|---|---|---|
| `WEB_PORT` | `3000` | Cổng mở giao diện |
| `WEB_BIND` | `127.0.0.1` | Đặt `0.0.0.0` để điện thoại cùng mạng vào được |
| `APP_PORT`, `POSTGRES_PORT` | `8080`, `5432` | Đổi nếu cổng đang bị chiếm, ví dụ bởi `make run` |
| `WEB_IMAGE`, `APP_IMAGE` | `restaurant-management-web:dev`, `restaurant-management:dev` | Tên image |

## Bảo mật và vận hành

- `web` và `app` chạy non-root, filesystem chỉ đọc, bỏ mọi capability. Base image của hai
  Dockerfile được pin digest; cần cập nhật digest định kỳ để nhận bản vá.
- nginx gửi Content-Security-Policy, chặn nhúng iframe và chỉ log đường dẫn, không log
  query, token hay nội dung. nginx không tự gửi lại request, tránh ghi thanh toán hai lần.
- Mật khẩu root chỉ nhập trong terminal, không nằm trong image hay `.env`.

## Kiểm thử

```sh
make frontend-install && (cd frontend && npx playwright install chromium)
make test-docker
```

Test dựng một stack riêng với tên, cổng và database tạm, chạy hết E2E trình duyệt qua
nginx, kiểm tra header/cache/404, tạo lại container API để chắc `web` tự nối lại, rồi dọn
sạch. Cần Node.js và Python 3. CI chạy cùng test này và không push image.

## Giới hạn

- Stack chưa có HTTPS. `WEB_BIND=0.0.0.0` gửi mật khẩu không mã hóa qua mạng, chỉ dùng để
  thử. Dùng thật cần reverse proxy có chứng chỉ TLS đứng trước `web`.
- API thấy mọi thiết bị dưới IP của nginx, nên giới hạn đăng nhập theo IP (30 lần/15 phút)
  tính chung cho cả nhà hàng. Cần hỗ trợ proxy tin cậy ở backend trước khi mở ra Internet.
