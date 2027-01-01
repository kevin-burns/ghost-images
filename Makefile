VERSION ?= dev

.PHONY: build test test-race lint vuln secrets-scan release-check cover cover-html tidy clean precommit-install precommit-run

build:
	go build -trimpath -ldflags "-s -w -X github.com/kevin-burns/ghost-images/internal/version.Version=$(VERSION)" -o ghost-images .

test:
	go test ./...

# Race detector enabled. Slower (~2x) but catches concurrency bugs that
# only surface under load. CI uses this target.
test-race:
	go test -race ./...

lint:
	golangci-lint run ./...

# Go's official vuln DB; call-graph-aware so noise is low.
vuln:
	go install golang.org/x/vuln/cmd/govulncheck@latest
	govulncheck ./...

# Same scan CI and pre-commit run. Useful when adding fixtures.
secrets-scan:
	gitleaks detect --source . --config .gitleaks.toml --no-banner

# Everything a release builds, into dist/. Publishes nothing.
release-check:
	goreleaser check
	goreleaser release --snapshot --clean --skip=publish

# Coverage gate: fails the build below the threshold.
COVER_MIN := 70.0
cover:
	@go test -coverprofile=coverage.out ./... > /dev/null
	@total=$$(go tool cover -func=coverage.out | tail -1 | awk '{print $$3}' | tr -d '%'); \
	echo "coverage: $${total}%"; \
	awk -v p="$$total" -v m="$(COVER_MIN)" \
	    'BEGIN { exit (p+0 < m+0) }' || \
	    { echo "FAIL: coverage $${total}% below threshold $(COVER_MIN)%"; exit 1; }

cover-html: cover
	go tool cover -html=coverage.out -o coverage.html
	@echo "open coverage.html"

tidy:
	go mod tidy

clean:
	rm -f ghost-images ghost-images.exe coverage.out coverage.html THIRD_PARTY_LICENSES
	rm -rf dist/

# Pre-commit hook runner. Prefers prek (Rust, fast) when available;
# falls back to the canonical Python pre-commit.
precommit-install:
	@if command -v prek >/dev/null 2>&1; then \
		prek install; \
	else \
		pre-commit install; \
	fi

precommit-run:
	@if command -v prek >/dev/null 2>&1; then \
		prek run --all-files; \
	else \
		pre-commit run --all-files; \
	fi
