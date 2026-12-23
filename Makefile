.PHONY: build test check fmt vet lint install release-check release-snapshot

build:
	go build -o bin/xianyu ./cmd/xianyu

test:
	go test ./... -count=1

fmt:
	gofmt -w .

vet:
	go vet ./...

# lint pins staticcheck rather than tracking @latest, and lets it fetch the
# toolchain it needs, so a new staticcheck release cannot fail the lint by
# requiring a newer Go than go.mod names.
lint:
	GOTOOLCHAIN=auto go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...

check: vet lint test
	test -z "$$(gofmt -l .)"

install:
	go install -ldflags "-X main.version=$$(git describe --tags --always --dirty)" ./cmd/xianyu

# release-check validates .goreleaser.yaml without building or publishing.
release-check:
	goreleaser check

# release-snapshot builds every archive the release would publish, without
# tagging, publishing or touching a remote.
release-snapshot:
	goreleaser release --snapshot --clean
