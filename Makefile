.PHONY: run build test test-race vet fmt-check db-up db-down test-integration

run:
	cd backend && go run ./cmd/server

build:
	cd backend && go build -o /dev/null ./cmd/server

test:
	cd backend && go test ./...

test-race:
	cd backend && go test -race ./...

vet:
	cd backend && go vet ./...

fmt-check:
	@test -z "$$(cd backend && gofmt -l cmd internal)"

db-up:
	docker compose --env-file backend/.env up -d --wait postgres

db-down:
	docker compose --env-file backend/.env down

test-integration:
	@test -n "$$TEST_DATABASE_URL" || (echo "TEST_DATABASE_URL must point to a dedicated test database"; exit 1)
	cd backend && go test -race -count=1 ./...
