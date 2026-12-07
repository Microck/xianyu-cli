.PHONY: build test check fmt vet lint bundle install release-check release-snapshot

# build and install embed the pinned Galleton session engine, so the binary needs
# no Go toolchain on the machine that runs it. A plain `go install` instead
# builds the engine on first login and needs Go once for that.
build: bundle
	go build -tags galleton_bundle -o bin/xianyu ./cmd/xianyu

# bundle compiles the pinned engine for this OS/architecture and generates the
# payload the tagged build embeds. It is skipped on a source checkout with no
# network: the tag then has no payload, and bundle.Binary stays nil.
bundle:
	go run ./cmd/bundle-galleton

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

install: bundle
	go install -tags galleton_bundle -ldflags "-X main.version=$$(git describe --tags --always --dirty)" ./cmd/xianyu

# release-check validates .goreleaser.yaml without building or publishing.
release-check:
	goreleaser check

# release-snapshot builds every archive the release would publish, without
# tagging, publishing or touching a remote. goreleaser's before hook compiles
# the engine payload for all six OS/architecture pairs first; a pair without a
# payload would silently ship a binary that needs Go on first login.
release-snapshot:
	goreleaser release --snapshot --clean
