.PHONY: dev-api dev-web test build up down smoke e2e

dev-api:
	go run ./cmd/tableorder

dev-web:
	cd web && npm ci && npm run dev

test:
	go vet ./...
	go test -race -count=1 -cover ./...

build:
	cd web && npm ci && npm run build
	mkdir -p bin
	go build -o bin/tableorder ./cmd/tableorder

up:
	docker compose up --build --wait

down:
	docker compose down

smoke:
	TABLEORDER_API_URL=$${TABLEORDER_API_URL:-http://127.0.0.1:8080} go test ./tests -run TestRestaurantFlow -count=1 -v

e2e:
	cd web && npm run test:e2e
