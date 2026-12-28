# Developer shortcuts. Requires Go (see go.mod) and Node 26.
GO_PKGS := ./cmd/... ./internal/... ./web
TAGS    := -tags nodynamic

.PHONY: all web build test lint vet sec sqlc run docker clean

all: web build

web:
	cd web && npm ci && npm run build

build:
	CGO_ENABLED=0 go build $(TAGS) -trimpath -o bin/drivestead ./cmd/drivestead

test:
	go test $(TAGS) -race -timeout 20m $(GO_PKGS)
	cd web && npm test

lint:
	go vet $(TAGS) $(GO_PKGS)
	go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 $(TAGS) $(GO_PKGS)
	cd web && npm run typecheck && npm run lint

sec:
	go run github.com/securego/gosec/v2/cmd/gosec@v2.31.0 -quiet -exclude-generated -exclude=G104 $(TAGS) ./cmd/... ./internal/...
	go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 $(TAGS) $(GO_PKGS)
	cd web && npm audit --audit-level=moderate

sqlc:
	go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1 generate

run: build
	DRIVESTEAD_BASE_URL=http://localhost:8080 DRIVESTEAD_DATA_DIR=./data DRIVESTEAD_LOG_FORMAT=text ./bin/drivestead serve

docker:
	docker build -t drivestead:local .

clean:
	rm -rf bin web/dist/assets web/dist/index.html
