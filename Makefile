GO ?= go

.PHONY: ci fmt vet test build cross
ci: fmt vet test build

fmt:
	@test -z "$$($(GO) fmt ./...)" || (echo "gofmt needed"; exit 1)

vet:
	$(GO) vet ./...

test:
	$(GO) test -race ./...

build:
	$(GO) build -o pescoop ./cmd/pescoop

cross:
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w" -o pescoop.exe ./cmd/pescoop
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w" -o pescoop-linux ./cmd/pescoop
