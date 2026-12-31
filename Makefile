.PHONY: run build test test-race vet fmt-check db-up db-down test-integration migrate-up migrate-status migrate-down image test-e2e test-release test-scripts container-up container-migrate container-down seed-dev frontend-install frontend-dev frontend-check test-frontend-e2e docker-build docker-up docker-root docker-down docker-logs test-docker prod-init prod-up prod-root prod-update prod-backup prod-backup-install prod-restore prod-status prod-logs prod-down test-prod deploy-key test-deploy

APP_IMAGE ?= restaurant-management:dev
VCS_REF ?= working-tree

run:
	cd backend && go run ./cmd/server

build:
	cd backend && go build -o /dev/null ./cmd/server
	cd backend && go build -o /dev/null ./cmd/migrate
	cd backend && go build -o /dev/null ./cmd/admin
	cd backend && go build -o /dev/null ./cmd/healthcheck

test:
	cd backend && go test ./...

test-race:
	cd backend && go test -race ./...

vet:
	cd backend && go vet ./...

fmt-check:
	@test -z "$$(cd backend && gofmt -l cmd internal migrations tests)"

db-up:
	docker compose --env-file backend/.env up -d --wait postgres

db-down:
	docker compose --env-file backend/.env down

test-integration:
	@test -n "$$TEST_DATABASE_URL" || (echo "TEST_DATABASE_URL must point to a dedicated test database"; exit 1)
	cd backend && go test -race -count=1 ./...

migrate-up:
	cd backend && go run ./cmd/migrate up

migrate-status:
	cd backend && go run ./cmd/migrate status

# Explicitly opt in: make migrate-down ALLOW_DESTRUCTIVE=1
migrate-down:
	@test "$(ALLOW_DESTRUCTIVE)" = "1" || (echo "Requires ALLOW_DESTRUCTIVE=1; back up the database first"; exit 1)
	cd backend && go run ./cmd/migrate down --allow-destructive

image:
	docker build --build-arg VCS_REF="$(VCS_REF)" -f backend/Dockerfile -t "$(APP_IMAGE)" .

test-e2e:
	@test -n "$$TEST_DATABASE_URL" || (echo "TEST_DATABASE_URL must point to a dedicated test database"; exit 1)
	cd backend && go test -race -count=1 ./tests/e2e

test-scripts:
	python3 -m unittest discover -s scripts/tests -v
	for file in scripts/*.sh scripts/lib/*.sh; do bash -n "$$file" || exit 1; done

test-release:
	python3 scripts/release_smoke.py --image "$(APP_IMAGE)"

container-migrate:
	docker compose --env-file backend/.env -f compose.yaml -f compose.app.yaml run --rm migrate up

container-up:
	docker compose --env-file backend/.env -f compose.yaml -f compose.app.yaml up -d --wait app

container-down:
	docker compose --env-file backend/.env -f compose.yaml -f compose.app.yaml down

seed-dev:
	python3 scripts/dev_seed.py --allow-dev-seed

frontend-install:
	cd frontend && npm ci

frontend-dev:
	cd frontend && npm run dev

frontend-check:
	cd frontend && npm run lint && npm test && npm run build

# Needs Docker, Go and: cd frontend && npx playwright install chromium
test-frontend-e2e:
	python3 scripts/frontend_e2e.py

# Whole app in Docker: PostgreSQL, API and UI. Needs backend/.env.
ROOT_USERNAME ?= owner
COMPOSE_ALL = docker compose --env-file backend/.env -f compose.yaml -f compose.app.yaml

docker-build:
	$(COMPOSE_ALL) build app web

# Order matters: the API only becomes ready after migrations.
docker-up: docker-build
	$(COMPOSE_ALL) up -d --wait postgres
	$(COMPOSE_ALL) run --rm migrate up
	$(COMPOSE_ALL) up -d --wait app web

# First run only; asks for the password in the terminal.
docker-root:
	$(COMPOSE_ALL) run --rm admin bootstrap-root --username "$(ROOT_USERNAME)"

# Keeps the database volume.
docker-down:
	$(COMPOSE_ALL) down

docker-logs:
	$(COMPOSE_ALL) logs -f app web

test-docker:
	python3 scripts/frontend_e2e.py --docker

# Server deployment with HTTPS. Needs .env.production; see documentation/15-production.md.
COMPOSE_PROD = VCS_REF="$$(git rev-parse HEAD)" docker compose --env-file .env.production -f compose.yaml -f compose.app.yaml -f compose.prod.yaml

prod-init:
	bash scripts/prod_init.sh "$(DOMAIN)"

prod-up:
	$(COMPOSE_PROD) build app web
	$(COMPOSE_PROD) up -d --wait postgres
	$(COMPOSE_PROD) run --rm migrate up
	$(COMPOSE_PROD) up -d --wait app web caddy

prod-root:
	$(COMPOSE_PROD) run --rm admin bootstrap-root --username "$(ROOT_USERNAME)"

# Never migrate a live database without a fresh backup.
prod-update: prod-backup
	$(MAKE) prod-up

prod-backup:
	bash scripts/backup_daily.sh

prod-backup-install:
	bash scripts/install_backup_timer.sh

# New server only: restores into an empty database, then starts the app.
prod-restore:
	@test -n "$(FILE)" || (echo "Usage: make prod-restore FILE=backup.dump.gpg"; exit 1)
	$(COMPOSE_PROD) up -d --wait postgres
	bash scripts/prod_restore.sh "$(FILE)"
	$(MAKE) prod-up

prod-status:
	$(COMPOSE_PROD) ps

prod-logs:
	$(COMPOSE_PROD) logs -f --tail 100 caddy app

# Keeps the database and certificates.
prod-down:
	$(COMPOSE_PROD) down

test-prod:
	python3 scripts/frontend_e2e.py --prod

# On the server: allow the GitHub deploy key to run deployments and nothing else.
deploy-key:
	bash scripts/deploy_setup.sh "$(KEY)"

test-deploy:
	python3 scripts/deploy_test.py
