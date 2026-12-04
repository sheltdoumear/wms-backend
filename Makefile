.PHONY: run build test test-integration up down seed reset-demo

DATA_FILE ?=
export DATA_FILE

run:
	go run -buildvcs=false ./cmd/api

build:
	go build -buildvcs=false -o bin/warehouse ./cmd/api

test:
	go test ./...

test-integration:
	@if [ -n "$$TEST_DATABASE_URL" ]; then \
		go test -count=1 -v -tags=integration ./tests; \
	else \
		docker compose run --build --rm tests; \
	fi

up:
	docker compose up --build -d

down:
	docker compose down

seed reset-demo:
	@if [ -n "$$DATA_FILE" ]; then \
		docker compose run --build --rm -T api $@ - < "$$DATA_FILE"; \
	else \
		docker compose run --build --rm -T api $@; \
	fi
