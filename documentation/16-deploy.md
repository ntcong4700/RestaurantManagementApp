# 16 — Tự động deploy (CI/CD)

## Trạng thái

Gắn tag phiên bản trên `main` thì GitHub Actions tự test, build image, backup và cập nhật
server. Script phía server đã test bằng server giả lập (local và CI). **Chưa chạy với
server thật**: cần điền secrets và cài lần đầu trước.

```text
tag v1.0.0 → kiểm tra tag nằm trên main → chạy toàn bộ CI → build và đẩy image lên GHCR
           → SSH vào server: tải image → backup → migrate → khởi động → kiểm tra HTTPS
```

Push vào `dev` hoặc `main` chỉ chạy test, không deploy.

| File | Vai trò |
|---|---|
| `.github/workflows/deploy.yml` | Workflow |
| `scripts/deploy_receive.sh` | Script duy nhất mà key deploy được chạy trên server |
| `scripts/deploy_setup.sh` | Cài key deploy trên server |
| `scripts/deploy_test.py` | Diễn tập: `make test-deploy` |

## Cài đặt một lần

**1. Server:** cài app lần đầu và bật backup theo [phần 15](15-production.md).
`make prod-backup` phải chạy được, vì backup lỗi thì deploy dừng. `git remote` trên server
dùng địa chỉ HTTPS của repo public nên không cần key GitHub.

**2. Tạo key deploy** trên máy cá nhân, không đặt passphrase:

```sh
ssh-keygen -t ed25519 -N "" -C github-deploy -f ~/.ssh/restaurant_deploy
cat ~/.ssh/restaurant_deploy.pub
```

**3. Cho phép key trên server**, đăng nhập bằng user đang chạy app:

```sh
cd RestaurantManagementApp
make deploy-key KEY="ssh-ed25519 AAAA... github-deploy"
```

Lệnh in ra giá trị cần điền. Key này không mở được shell, chỉ chạy được script deploy, và
script chỉ nhận tag có trên `main`.

**4. GitHub:** Settings → Environments → New environment → `production`, rồi thêm secrets:

| Secret | Giá trị |
|---|---|
| `SSH_HOST` | Tên miền hoặc IP server |
| `SSH_USER` | User chạy app trên server |
| `SSH_KNOWN_HOSTS` | Dòng do `make deploy-key` in ra |
| `SSH_PRIVATE_KEY` | Toàn bộ nội dung `~/.ssh/restaurant_deploy` (file không có `.pub`) |
| `SSH_PORT` | Chỉ cần nếu SSH không dùng cổng 22; khi đó `SSH_KNOWN_HOSTS` bắt đầu bằng `[host]:port` |

`SSH_HOST` phải giống hệt tên ở đầu `SSH_KNOWN_HOSTS`. Trong environment này nên bật:

- **Required reviewers:** chọn chính bạn, để mỗi lần deploy phải bấm duyệt.
- **Deployment branches and tags:** chỉ cho tag `v*.*.*`, để branch khác không đọc được secrets.

Mật khẩu database và `.env.production` chỉ nằm trên server, không đưa lên GitHub.

## Phát hành

```sh
git switch main && git pull
git tag v1.0.0
git push origin v1.0.0
```

Theo dõi ở tab Actions. App gián đoạn ngắn khi container được thay, nên deploy lúc vắng
khách. Không dùng lại một tag đã phát hành cho code khác: image đã có sẽ được dùng lại và
server từ chối vì không khớp commit.

## Khi bản mới lỗi

- **Không khởi động được, không đổi database:** server tự quay về bản đang chạy trước đó,
  workflow báo đỏ.
- **Chạy được nhưng có lỗi nghiệp vụ:** Actions → Deploy → Run workflow → chọn tag cũ. Image
  cũ được dùng lại nên không phải chạy lại test.
- **Bản mới đã đổi database:** script từ chối quay về tag cũ, vì code cũ không chạy được với
  database mới. Nên sửa lỗi và phát hành bản tiếp theo. Khôi phục backup là cách cuối, sẽ
  mất giao dịch sau lúc backup.

Nhật ký trên server: `deploy.log` trong thư mục app.

## Bảo mật và giới hạn

- Repo public nên log Actions ai cũng xem được. Script không in secrets; tên miền có hiện.
- Server tải image bằng token tạm của GitHub, hết hạn khi job kết thúc và không lưu lại.
- Server kiểm tra commit, digest image và nhãn commit trong image trước khi chạy.
- Người push được tag và merge được `main` thì deploy được. Nên bảo vệ `main` và tag `v*`
  trong Settings → Rules.
- Nếu đổi repo sang private, server cần deploy key chỉ đọc để `git fetch`.
