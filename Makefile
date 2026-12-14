.PHONY: env keys up core web web-admin down seed test integration stream-test browser-test lint

env: .env .env.analytics .env.notifications
	@python3 scripts/generate-dev-tls.py

.env:
	@umask 077; set -eu; tmp=$$(mktemp .env.XXXXXX); trap 'rm -f "$$tmp"' EXIT; \
	db=$$(openssl rand -hex 24); \
	printf 'POSTGRES_PASSWORD=%s\n' "$$db" > "$$tmp"; \
	ln "$$tmp" .env || test -s .env

.env.analytics:
	@umask 077; set -eu; tmp=$$(mktemp .env.analytics.XXXXXX); trap 'rm -f "$$tmp"' EXIT; \
	password=$$(openssl rand -hex 32); printf 'CLICKHOUSE_PASSWORD=%s\n' "$$password" > "$$tmp"; \
	ln "$$tmp" .env.analytics || test -s .env.analytics

.env.notifications:
	@umask 077; set -eu; tmp=$$(mktemp .env.notifications.XXXXXX); trap 'rm -f "$$tmp"' EXIT; \
	password=$$(openssl rand -hex 32); \
	printf 'POSTGRES_PASSWORD=%s\nDATABASE_URL=postgres://mail:%s@notifications-db:5432/notifications?sslmode=disable\n' "$$password" "$$password" > "$$tmp"; \
	ln "$$tmp" .env.notifications || test -s .env.notifications

keys:
	sh scripts/generate-dev-keys.sh secrets

up: env
	docker compose up --build --wait web outbox-relay analytics notifications

core: env
	docker compose up --build --wait api

web: up

web-admin:
	@python3 scripts/create-web-admin.py

down: .env .env.analytics .env.notifications
	docker compose down

seed: up
	docker compose exec -T db psql -v ON_ERROR_STOP=1 -U rooms -d rooms < scripts/seed.sql

test:
	go test -race -count=1 -coverpkg=./... ./...

integration: env
	docker compose up --wait clickhouse
	docker compose exec -T clickhouse sh -ec 'clickhouse-client --user "$$CLICKHOUSE_USER" --password "$$CLICKHOUSE_PASSWORD" --query "CREATE DATABASE IF NOT EXISTS analytics_test"'
	docker compose run --build --rm tests sh -ec 'export TEST_CLICKHOUSE_PASSWORD="$$CLICKHOUSE_PASSWORD"; exec go test -count=1 -tags=integration -coverpkg=./... ./...'

stream-test: up
	docker compose run --build --rm --no-deps -e BOOKING_URL=https://api:8080 -e WEB_URL=http://web:8083 -e ANALYTICS_URL=http://web:8083/api -e MAILPIT_URL=http://mailpit:8025 -e TEST_KAFKA_BROKERS=kafka:9092 tests go test -tags=stream -count=1 ./e2e/stream

browser-test: up
	npm --prefix e2e/browser ci --ignore-scripts
	npm --prefix e2e/browser run install-chromium
	npm --prefix e2e/browser test

lint:
	golangci-lint run --build-tags integration,stream ./...
