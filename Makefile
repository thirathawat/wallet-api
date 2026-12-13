.PHONY: dev test integration lint vuln generate build run

dev:
	go run .

test:
	go vet ./...
	go test -race -count=1 ./...

integration:
	go test -race -count=1 -tags=integration ./...

lint:
	go mod tidy -diff
	golangci-lint run ./...

vuln:
	go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

generate:
	mkdir -p docs
	go run github.com/itchyny/gojq/cmd/gojq@v0.12.20 --yaml-input . internal/swagger/openapi.yaml > docs/swagger.json
	cp internal/swagger/openapi.yaml docs/swagger.yaml

build:
	docker compose build api

run:
	docker compose up --build
