SHELL := /bin/bash
export GO111MODULE=on
export GOPROXY=https://proxy.golang.org
export TZ=UTC

.DEFAULT_GOAL := all

TOOLS_BIN := $(CURDIR)/bin
GOLANGCI_LINT_VERSION := v2.16.0
GOVULNCHECK_VERSION := v1.11.0
TEST_PROJECT ?= trixorm-test
COMPOSE := LOCAL_IP=127.0.0.1 docker compose --project-name $(TEST_PROJECT) --env-file docker/.env -f docker/docker-compose.yml

.PHONY: all build check clean format format-check formatting-check lint lint-tools test tidy security cover cover-html test-up test-down test-logs help

all: format-check test

build:
	go build ./...

clean:
	rm -rf ./bin ./resources/cover

lint-tools:
	GOBIN=$(TOOLS_BIN) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

format: lint-tools
	$(TOOLS_BIN)/golangci-lint fmt

formatting-check: lint-tools
	$(TOOLS_BIN)/golangci-lint fmt --diff

# Run every quality/security stage, even when an earlier stage reports findings.
format-check:
	@failed_checks=""; \
	for target in formatting-check lint security; do \
		$(MAKE) --no-print-directory "$$target" || failed_checks="$$failed_checks $$target"; \
	done; \
	if [ -n "$$failed_checks" ]; then \
		printf '\nFailed checks:%s\n' "$$failed_checks"; exit 1; \
	fi; \
	echo "All formatting, lint, and security checks passed."

lint: lint-tools
	$(TOOLS_BIN)/golangci-lint run ./...

test:
	go test -race -p 1 -count=1 -timeout 30m ./...

test-up:
	$(COMPOSE) up -d --wait --wait-timeout 180

test-down:
	$(COMPOSE) down --volumes --remove-orphans

test-logs:
	$(COMPOSE) logs --no-color

tidy:
	go mod tidy

check: format-check

security:
	GOBIN=$(TOOLS_BIN) go install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)
	$(TOOLS_BIN)/govulncheck -scan=module
	mkdir -p $(TOOLS_BIN)/security
	go test -c -o $(TOOLS_BIN)/security/trixorm.test .
	go test -c -o $(TOOLS_BIN)/security/tools.test ./tools
	$(TOOLS_BIN)/govulncheck -mode=binary $(TOOLS_BIN)/security/trixorm.test
	$(TOOLS_BIN)/govulncheck -mode=binary $(TOOLS_BIN)/security/tools.test

cover:
	mkdir -p ./resources/cover
	go test -race -p 1 -count=1 -timeout 30m -covermode=atomic -coverprofile=resources/cover/cover.out ./...

cover-html: cover
	go tool cover -html resources/cover/cover.out

help:
	@echo "Targets: format-check build check lint test test-up test-down test-logs format format-check tidy security cover cover-html clean"

git-tag-patch:
	$(eval NEW_VERSION=$(shell git describe --tags --abbrev=0 | awk -F'[a-z.]' '{$$4++;print "v" $$2 "." $$3 "." $$4}'))
	git tag -a $(NEW_VERSION) -m "new patch release"
	git push origin $(NEW_VERSION)

git-tag-minor:
	$(eval NEW_VERSION=$(shell git describe --tags --abbrev=0 | awk -F'[a-z.]' '{$$3++;print "v" $$2 "." $$3 "." 0}'))
	git tag -a $(NEW_VERSION) -m "new minor release"
	git push origin $(NEW_VERSION)

git-tag-major:
	$(eval NEW_VERSION=$(shell git describe --tags --abbrev=0 | awk -F'[a-z.]' '{$$2++;print "v" $$2 "." 0 "." 0}'))
	git tag -a $(NEW_VERSION) -m "new major release"
	git push origin $(NEW_VERSION)
