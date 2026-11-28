VERSION ?= dev
IMAGE   ?= ghcr.io/metadatarr/metadatarr
LDFLAGS := -s -w -X github.com/metadatarr/metadatarr/internal/version.Version=$(VERSION)

.PHONY: all web build run test lint docker

all: web build

web:
	cd web && npm ci && npm run build

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/metadatarr ./cmd/metadatarr

run: build
	./bin/metadatarr

test:
	go test -race ./...
	cd web && npm run check

lint:
	test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)
	go vet ./...

docker:
	docker buildx build --platform linux/amd64,linux/arm64,linux/arm/v7 \
		--build-arg VERSION=$(VERSION) -t $(IMAGE):$(VERSION) .
