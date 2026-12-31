# 12 — E2E, image, dev seed và backup/restore

## Trạng thái

Đã thêm kiểm thử HTTP qua binary thật, image non-root, Compose app/tools, dev seed
qua API, backup mã hóa và restore drill vào DB mới. CI chạy cả Go/race/E2E và
container/restore acceptance. **Đây là chuẩn bị release của MVP**, không phải
deployment production, release tag, registry publish hoặc phê duyệt merge `main`.

Frontend có ở [phần 13](13-frontend.md), Docker toàn bộ app ở [phần 14](14-docker.md). Chưa có terminal thật, VAT/tip/discount/hóa đơn thuế hoặc xác nhận
POS/TSE/thuế Đức. Chưa benchmark dữ liệu lớn, HA, PITR/WAL archive hoặc chứng minh
RPO/RTO thực tế. Những việc này cần chốt với người vận hành/kế toán trước bán hàng.

## Files và yêu cầu

| File | Vai trò |
|---|---|
| `backend/Dockerfile`, `.dockerignore` | Multi-stage build và runtime scratch |
| `backend/cmd/healthcheck/` | Quiet readiness probe, không cần shell/curl trong image |
| `compose.app.yaml` | App và explicit migrate/admin tools, ghép với Compose DB gốc |
| `backend/tests/e2e/`, `scripts/e2e.py` | Binary thật, PostgreSQL schema test cách ly, private PTY |
| `scripts/smoke_workflow.py` | Shared acceptance flow qua HTTP |
| `scripts/release_smoke.py` | Disposable containers, encrypted backup và restore drill |
| `scripts/dev_seed.py` | Explicit local-only demo menu/table seeding |
| `scripts/{backup,restore}.sh`, `scripts/lib/pg_client.sh` | PostgreSQL 17 clients qua Docker, GnuPG |

Go 1.27.5, Python 3 có `zoneinfo`, Docker/Compose v2, Bash/GNU coreutils và GnuPG
(`gpg`, `gpgconf`) trên Linux. Binary/PTy E2E cũng hỗ trợ macOS; Windows không chạy
test PTY này. CI dùng Ubuntu. Unit tests không cần DB; đặt `TEST_DATABASE_URL` vào
**DB test riêng**, không bao giờ production.

## Kiểm thử tự động

```sh
make fmt-check vet build test-scripts
export TEST_DATABASE_URL='postgres://user:password@127.0.0.1:5432/restaurant_test?sslmode=disable'
make test-integration
make test-e2e
make image
make test-release
```

`go test -race -count=1 ./...` bao gồm real-binary E2E khi có test DSN. Test tạo
schema UUID riêng, chạy migrations, bootstrap root qua PTY kín, khởi động server
thật trên loopback port tạm và cleanup. Không đưa password vào args/env/file.
Process group của harness bị dọn nếu test timeout; stdout/stderr không in credentials.

Shared HTTP flow kiểm tra auth/forced change/refresh, seed 2 lần không ghi đè,
menu lookup và snapshot, hủy root-only, split/free units/pay-all, partial-payment add,
hai key tranh payment cuối, cùng key replay refund, hai key tranh refund cuối,
close/new session, collector disabled, report gross/refunds/net, restart và receipts.
Các tests phần 01–11 vẫn kiểm tra RBAC, DST, rollback, migrations và concurrency.

`make test-release` không dùng DB của người dùng: tự tạo network/container riêng
với tên `rma-release-<random>`, hai PostgreSQL 17 tmpfs DB và image được chỉ định.
Không publish DB ports. App publish loopback port tạm, read-only, cap-drop ALL,
no-new-privileges, non-root. Script dọn đúng containers/network/key agent của nó.
Nếu host bị kill cứng giữa test, kiểm tra và dọn **đúng resource của lần test đó**;
không dùng prune toàn Docker hoặc xóa volume dự án thật.

Restore drill:

1. Tạo dữ liệu qua real HTTP; stop source app để quiesce writes.
2. Tạo GPG key **test tạm**, backup custom-format qua encrypted stream, file mode 0600.
3. Từ chối overwrite backup, archive hỏng và nonempty target.
4. Restore sang DB mới; so sánh toàn bộ rows của business tables, users, receipts/cache,
   audit và migration history trong memory; không in/plaintext dump dữ liệu đó.
5. Auth session rows được khôi phục nhưng **revoked** trước khi chạy app đích.
6. Old bearer bị `401`; login mới, report/occupancy đúng, payment/refund key cũ replay
   đúng receipt trong retention. Staff disabled vẫn không login được.

Không biến phép thử nhỏ này thành cam kết tốc độ restore dữ liệu production.

Đã pass local: full PostgreSQL/race suite, real-binary E2E/restart, seed hai lần,
script tests/shell syntax, image build, Compose migrate/app/readiness và encrypted
restore drill (kể cả archive hỏng/user schema/nonempty target). Dữ liệu financial,
cache và audit khớp sau restore; bearer cũ bị revoke, login mới replay receipt đúng.
`go mod verify` và scan shipped entrypoints sau cập nhật dependency đều pass.

Dependency integrity: `go mod verify`; shipped entrypoints được scan bằng
`govulncheck@v1.11.0`. Đã cập nhật `golang.org/x/crypto` từ 0.58.0 lên 0.59.0 sau
module advisory GO-2026-5932 (package openpgp không được app import). Backup dùng
GnuPG của hệ điều hành, không dùng Go openpgp. Scan phải chạy lại lúc release;
không coi kết quả hôm nay là bảo đảm không có lỗ hổng tương lai hoặc legacy APIs.

## Image và Compose local

Builder Go 1.27.5 được pin digest. Runtime `scratch`, static binaries
`/app/{server,migrate,admin,healthcheck}`, UID/GID `65532:65532`, CA bundle cho TLS.
Timezone report có embedded fallback. Không chứa shell, Go compiler, source,
test files, `.env`, backup hoặc Gin/GORM legacy entrypoint. Docker context là allowlist.

```sh
make image APP_IMAGE=restaurant-management:dev
cp backend/.env.example backend/.env
# Sửa POSTGRES_PASSWORD, DATABASE_URL (host), APP_DATABASE_URL (service postgres).
# URL-encode password components; không dùng ví dụ cho production.
docker compose --env-file backend/.env -f compose.yaml -f compose.app.yaml up -d --wait postgres
make container-migrate
docker compose --env-file backend/.env -f compose.yaml -f compose.app.yaml \
  run --rm admin bootstrap-root --username owner
make container-up
```

Admin command cần terminal tương tác, password kín hai lần. Không có default root
hoặc auto-bootstrap. `DATABASE_URL` dùng host loopback cho `go run`; `APP_DATABASE_URL`
dùng hostname `postgres` trong network Compose. CLI không tự đọc `.env`.
`make container-up` không tự migrate/bootstrap; schema chưa đủ thì readiness fail.
Không publish Docker socket vào app; service chạy read-only, giảm capabilities,
healthcheck `/health/ready`, stop grace 20s. Image không push lên registry trong CI.

`make container-down` dừng stack, **giữ DB volume**. Không thêm `--volumes` vào DB thật.
Binary image cần rebuild sau đổi source/dependencies. `VCS_REF=working-tree` không
giả là release SHA; bản được duyệt nên build từ clean commit:

```sh
make image APP_IMAGE=restaurant-management:reviewed VCS_REF="$(git rev-parse HEAD)"
```

Production nên pin app và PostgreSQL image digest đã review; tag DB test `17-alpine`
có thể thay minor/security patch. Không tự publish/tag/promote bản reviewed.

## Dev seed

```sh
python3 scripts/dev_seed.py --allow-dev-seed --username owner \
  --base-url http://127.0.0.1:8080
```

Root password nhập qua private terminal, không qua args/env. Chỉ nhận plain loopback
HTTP origin, không redirect credentials. Tạo `Demo food`, D01/D02 và Demo 01/02.
Chạy lại giữ nguyên data; collision khác nội dung/inactive thì fail, không tự sửa/
reactivate/xóa. Không tạo staff/default password, order, payment hoặc refund.
Nhiều API calls không phải một transaction: lỗi có thể đã tạo một phần demo data.
Logout phiên seed khi xong/lỗi. Chỉ dùng DB dev mới, không chạy qua tunnel vào DB thật.

## Backup mã hóa

Chỉ backup DB nhà hàng đã được phép truy cập; archive chứa password/token digests và
business data. Dùng backup role riêng với read permissions cần thiết; không dùng
superuser của Compose test cho production. Role definitions/ownership/ACL, secret
manager, TLS certs và GPG keys **không** được backup bởi scripts này.

Export libpq variables, không đặt password trong command line/DSN:

```sh
export PGHOST=db.example.internal PGPORT=5432 PGUSER=restaurant_backup PGDATABASE=restaurant
export PGSSLMODE=verify-full
export PGSSLROOTCERT=/absolute/private/config/postgres-ca.crt
export PGPASSFILE=/absolute/private/secrets/pgpass
# pgpass phải private, ví dụ mode 0600. Có thể dùng exported PGPASSWORD thay thế.
# Không gõ password thật vào shell history; dùng secret manager/private prompt.
mkdir -p backups
chmod 700 backups
bash scripts/backup.sh "backups/restaurant-$(date -u +%Y%m%dT%H%M%SZ).dump.gpg" \
  VERIFIED_FULL_RECIPIENT_FINGERPRINT
```

Recipient phải là full 40/64-hex fingerprint đã xác minh ngoài luồng; không dùng
short key ID/email. Import public key và bảo vệ private key/passphrase riêng, không
commit repo. Script chỉ dùng đúng local key; không tải key tự động.
`PGSSLMODE` mặc định verify-full, CA file mount read-only. `PGPASSFILE` và CA cần
absolute path host có thể mount; không đặt `:` trong path mount.

Client chạy image PostgreSQL 17 qua Docker. Linux mặc định `PG_NETWORK=host`.
Với Compose private network: đặt `PG_NETWORK=<project>_default`, `PGHOST=postgres`,
`PGPORT=5432`; local-only có thể explicit `PGSSLMODE=disable`. Không dùng disable cho
production. `PGDATABASE` là plain identifier, không URI; hỗ trợ default public schema.
`PG_CLIENT_IMAGE` có thể override bằng PostgreSQL 17 client image/digest đã review.

pg_dump consistent snapshot → GPG encryption, không plaintext archive trên disk.
Output 0600, atomic/no-clobber; failure không cài backup đích. Diagnostic tạm private
được xóa, không echo connection/password. Không có cron/retention/upload tự động.
Lưu encrypted copies off-host, giữ key recovery riêng, xác minh fingerprint và
restore định kỳ; checksum riêng không thay thế authenticated decrypt và restore.

## Restore an toàn vào DB mới

Chỉ dùng archive tin cậy: pg_restore thực thi SQL/functions trong archive. Tạo trước
PostgreSQL 17 DB **mới, rỗng**, role restorer phù hợp. Dừng/không mở app, jobs và
client mutations vào target trong toàn quy trình. Thay libpq variables sang target,
không dùng lại source theo thói quen:

```sh
export PGHOST=restore.example.internal PGUSER=restaurant_restore PGDATABASE=restaurant_recovered
# PGPASSFILE/CA/TLS cho target; unlock private GPG key qua gpg-agent/private prompt.
ALLOW_RESTORE_TO_EMPTY_DATABASE=1 bash scripts/restore.sh backups/restaurant-TIMESTAMP.dump.gpg
```

Script từ chối system DB hoặc target có user schema/object/function/type; không
`--clean`, DROP DATABASE hay tự tạo role. Encrypted input được copy private và
decrypt/authenticate trọn vẹn trước khi execute SQL; lần decrypt thứ hai stream vào
pg_restore single-transaction/exit-on-error/no-owner/no-acl. Không plaintext archive
trên disk; cần chỗ cho một encrypted staging copy. GPG passphrase không qua args/env.

Sau restore, script **revoke tất cả restored auth sessions** trong `public.auth_sessions`.
Nếu bước này lỗi, data có thể đã restore nhưng script fail: **không start app**.
Giữ target cô lập, sửa permissions/revoke hoặc làm lại ở DB mới. Không giả rằng
failure luôn có nghĩa target chưa thay đổi; kiểm tra trước retry. Empty check không
thay thế việc độc quyền target: operator không được cho writer khác chạy cùng lúc.

Trước switch traffic:

- Kiểm tra schema/status bằng image đúng version, root mới login, users/status,
  order/occupancy, counts/totals/audits, payment/refund history và cache trong retention.
- Khôi phục/review least-privilege ACL cho app, tách migration owner/backup/restorer.
  Runtime không cần CREATE/ALTER/DROP schema hoặc ghi migration history; vẫn cần
  SELECT/INSERT/UPDATE đúng business tables và SELECT Goose history theo use case.
- Review accounts/passwords/status: point-in-time restore có thể khôi phục password
  cũ hoặc staff từng bị khóa sau backup; revoke tokens không giải quyết hết vấn đề này.
  Đổi root/reset staff/re-disable theo hồ sơ vận hành trước mở traffic.
- Reconcile mọi payment/refund sau thời điểm backup với receipts/terminal/sổ bên ngoài.
  Idempotency keys mới có thể đã mất hoặc hết hạn; không retry key cũ bằng key mới
  để “khôi phục” giao dịch khi chưa xác nhận. Chấp nhận/chốt RPO trước cutover.
- Đo RTO/dung lượng thực; không hướng client tới target chỉ vì pg_restore exit 0.

## Checklist duyệt release

1. Người dùng kiểm tra `dev`, smoke UI/client nếu có; chốt scope/version.
2. CI Go/race/E2E, script tests, image/restore và vulnerability scan pass trên clean SHA.
3. Chốt HTTPS/reverse proxy, secrets/TLS/least-privilege roles, backup/key recovery,
   rollback/restore/reconciliation, monitoring/log retention và RPO/RTO.
4. Login limiter hiện in-memory theo peer IP; sau proxy có thể gom nhiều người vào
   một budget, restart làm reset limiter. Review perimeter limits trước production;
   không bật trust mọi X-Forwarded-For để né vấn đề này.
5. Chuyên gia xác minh POS/TSE/thuế/hóa đơn áp dụng tại nơi kinh doanh.
6. **Chỉ sau user duyệt** mới merge `dev` → `main`, tag/publish image/release hoặc deploy.

Không có migration mới ở phần 12; API không đổi, schema versions 1–9.
