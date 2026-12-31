# 13 — Frontend React

## Trạng thái

Giao diện web **tiếng Anh** cho toàn bộ API hiện có, dùng được trên máy tính, máy tính
bảng và điện thoại. Tiền hiện dạng `€12.99`, ngày giờ theo kiểu Anh, múi giờ Berlin. React 19, TypeScript, Vite, React Router, TanStack Query; CSS thuần.

| Màn hình | Đường dẫn | Quyền |
|---|---|---|
| Đăng nhập, đổi mật khẩu (bắt buộc với mật khẩu tạm) | `/`, `/password` | Tất cả |
| Danh sách bàn, mở bàn | `/` | Tất cả |
| Gọi món, hóa đơn, chia bill, thu tiền, chuyển bàn, đóng bàn | `/sessions/:id` | Tất cả |
| Hủy món, hoàn tiền (trong hóa đơn) | `/sessions/:id` | Root |
| Phiên đã đóng trên thiết bị này | `/history` | Tất cả |
| Thực đơn, bàn, nhân viên, doanh thu | `/admin/*` | Root |

Ẩn menu theo quyền chỉ để dễ dùng; quyền thật vẫn do backend kiểm tra.

## Chạy local

Cần Node.js 22.12 trở lên và backend đang chạy ở `127.0.0.1:8080` (xem README).

```sh
make frontend-install
make frontend-dev        # http://localhost:5173
```

Vite chuyển tiếp `/api` sang backend nên không cần CORS. Backend ở địa chỉ khác:
`API_PROXY_TARGET=http://127.0.0.1:9000 make frontend-dev`.

Thử bằng điện thoại trong cùng mạng: `cd frontend && npm run dev -- --host`. Kết nối này
là HTTP không mã hóa, chỉ dùng với dữ liệu thử.

## Files

| File | Vai trò |
|---|---|
| `src/api.ts` | Gọi API, phiên đăng nhập, tự gia hạn token, phân trang |
| `src/intent.ts` | Thu/hoàn tiền với `Idempotency-Key`, giữ key khi chưa rõ kết quả |
| `src/draft.ts` | Món chưa gửi, gửi từng dòng |
| `src/format.ts` | Tiền (integer cents), ngày Berlin, tìm không dấu |
| `src/menuFile.ts` | Đọc và kiểm tra file JSON khi import menu |
| `src/pages/` | Các màn hình |
| `e2e/app.spec.ts`, `scripts/frontend_e2e.py` | E2E bằng trình duyệt thật |

## Hành vi cần biết

- **Thu/hoàn tiền khi mất mạng:** key và nội dung được lưu trước khi gửi. Nếu không rõ
  kết quả, màn hình hiện “Check again” và gửi đúng key cũ, kể cả sau khi tải lại trang,
  nên không ghi hai lần. Trạng thái này nằm trong tab; đóng tab thì phải xem lịch sử
  thanh toán trước khi thu lại.
- **Thu tiền** luôn gửi đúng các dòng và số lượng đang hiện, không dùng `pay_all`, để món
  người khác vừa thêm không bị thu ngoài ý muốn. Tối đa 100 dòng mỗi lần theo backend.
- **Món có size:** bấm món hoặc gõ số rồi Enter sẽ hiện bảng chọn size; Enter lần nữa lấy size đầu.
- **Ghi chú:** bấm “+ Note” ở món chưa gửi. Món có ghi chú đứng dòng riêng, nên gọi thêm cùng món sẽ
  tạo dòng mới không ghi chú. Ghi chú hiện trên bill và khi chọn món để thu tiền.
- **Gửi món** chưa có idempotency ở API. Dòng bị mất phản hồi được đánh dấu để nhân viên
  đối chiếu hóa đơn; ứng dụng không tự gửi lại.
- **Token** lưu trong `sessionStorage` của tab: tải lại trang vẫn đăng nhập, đóng tab thì
  hết. JavaScript chạy trong trang đọc được token, nên không nhúng script bên ngoài.
- Danh sách bàn và hóa đơn tự cập nhật mỗi 10 giây. Báo cáo chỉ tải khi bấm vì mỗi lần
  xem đều được ghi audit.

## Giao diện

Theo phong cách iOS: nền xám nhạt, khối trắng bo tròn, thanh trên trong mờ, công tắc và nút chia đoạn
kiểu iPhone. Màn hình tới 860px có thanh tab ở đáy; tới 600px hộp thoại trượt lên từ dưới.
Đỏ sơn mài và vàng cho thương hiệu, xanh ngọc cho nút hành động, đỏ tươi chỉ dùng cho xóa/hủy/hoàn
tiền. Không dùng đường viền: các khối tách nhau bằng màu nền và bóng mềm. Màu nằm trong `:root` của
`src/styles.css`; mỗi danh mục có một trong bốn màu (`data-tone`).
Chữ dùng San Francisco có sẵn trên máy Apple, máy khác dùng Be Vietnam Pro tự host. Icon ở `src/Icon.tsx`.
Trên iPhone có thể “Add to Home Screen” để mở toàn màn hình với icon riêng (`src/icon.png`). Phiên đăng
nhập và món chưa gửi nằm trong `sessionStorage`, nên tắt hẳn app là phải đăng nhập lại và mất món chưa gửi.
Hình tô phở ở `src/Bowl.tsx`; hơi nước đứng yên khi máy bật giảm chuyển động.

## Kiểm thử

```sh
make frontend-check      # lint, unit test, typecheck, build
(cd frontend && npx playwright install chromium)
make test-frontend-e2e   # cần Docker và Go
```

E2E tự tạo PostgreSQL tạm và server Go thật rồi dọn sạch, không đụng database của bạn.
Test đi hết một buổi: tạo menu/bàn/nhân viên, đổi mật khẩu tạm, gọi món trên màn hình
điện thoại, chia bill, mất phản hồi khi thu tiền, hủy, đóng, hoàn, báo cáo, khóa nhân
viên, token hết hạn. E2E còn mở từng trang ở sáu cỡ màn hình (gồm iPhone 15 Pro Max dọc, ngang và
phóng to) để bắt phần tử đè nhau hoặc tràn màn hình. Thêm `--dev` vào `scripts/frontend_e2e.py` để thử với Vite dev.
CI chạy các bước này trong `.github/workflows/frontend.yml`.

## Giới hạn

- API **chưa có danh sách phiên đã đóng**. Trang “Closed bills” chỉ nhớ 50 phiên gần
  nhất được đóng trên trình duyệt đó. Muốn tìm bill cũ từ máy khác cần thêm endpoint.
- Image nginx và Compose có ở [phần 14](14-docker.md), HTTPS ở [phần 15](15-production.md).
- Chạy local/dev, mọi thiết bị chung một IP nên chung giới hạn đăng nhập; phần 15 đã tách.
- Chưa in hóa đơn, chưa dùng offline, chưa có chức năng đổi ngôn ngữ.
