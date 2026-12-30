.PHONY: run build test test-race vet fmt-check db-up db-down test-integration migrate-up migrate-status migrate-down

run:
	cd backend && go run ./cmd/server

build:
	cd backend && go build -o /dev/null ./cmd/server
	cd backend && go build -o /dev/null ./cmd/migrate
	cd backend && go build -o /dev/null ./cmd/admin

test:
	cd backend && go test ./...

test-race:
	cd backend && go test -race ./...

vet:
	cd backend && go vet ./...

fmt-check:
	@test -z "$$(cd backend && gofmt -l cmd internal migrations)"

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
