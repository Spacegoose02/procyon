VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test e2e run dist clean
build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/procyon ./cmd/procyon
test:
	go vet ./... && go test ./...
e2e:
	cd e2e && npm ci && npx playwright install --only-shell chromium && npm test
run: build
	PROCYON_LISTEN=127.0.0.1:8899 PROCYON_DATA=$(CURDIR)/.dev/data PROCYON_APPDATA=$(CURDIR)/.dev/appdata PROCYON_ISSUE_FILE=$(CURDIR)/.dev/setup.issue ./bin/procyon serve
dist:
	for a in amd64 arm64; do CGO_ENABLED=0 GOOS=linux GOARCH=$$a go build -trimpath -ldflags "$(LDFLAGS)" -o dist/procyon-linux-$$a ./cmd/procyon; done
	cd dist && sha256sum procyon-linux-* > checksums.txt
clean:
	rm -rf bin dist .dev
