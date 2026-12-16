EXECUTABLE=secure_hands
WINDOWS_AMD64=$(EXECUTABLE)_windows_amd64.exe
WINDOWS_ARM64=$(EXECUTABLE)_windows_arm64.exe
LINUX_AMD64=$(EXECUTABLE)_linux_amd64
LINUX_ARM64=$(EXECUTABLE)_linux_arm64
DARWIN_AMD64=$(EXECUTABLE)_macos_amd64
DARWIN_ARM64=$(EXECUTABLE)_macos_arm64
VERSION=0.1.0

# -trimpath leaves the paths of the build machine out of the binaries.
LDFLAGS=-s -w -X main.version=$(VERSION)
BUILD_FLAGS=-trimpath -ldflags="$(LDFLAGS)"
BIN_DIR=bin
RELEASE_DIR=release
FRONTEND_DIR=frontend

# The license files that each release archive contains next to the binary.
LEGAL_FILES=LICENSE NOTICE THIRD_PARTY_LICENSES.txt
empty=
space=$(empty) $(empty)
comma=,

# Developer tools, run with "go run" at these versions (they are not in go.mod).
STATICCHECK=honnef.co/go/tools/cmd/staticcheck@v0.8.2
GOVULNCHECK=golang.org/x/vuln/cmd/govulncheck@v1.11.0
# The S3 compatible server of make test-s3, installed into $(TOOLS_DIR) (not
# in go.mod either).
VERSITYGW=github.com/versity/versitygw/cmd/versitygw@v1.12.0
TOOLS_DIR=.tools

# The toolchain line of go.mod (the only word of go.mod that starts with
# "go1."). Release builds require exactly this Go version, and the developer
# tools are built with it so that they read the Go version of the sources.
GO_TOOLCHAIN=$(firstword $(filter go1.%,$(file < go.mod)))

# The directories below scripts/ that hold a Python script of their own,
# found by their requirements-dev.txt. make lint runs ruff check and ruff
# format --check in each of them, and make test runs its unittest tests.
PY_DIRS=$(patsubst %/requirements-dev.txt,%,$(wildcard scripts/*/requirements-dev.txt))

# PY_VENV_ONLY=1 (make lint PY_VENV_ONLY=1, make test PY_VENV_ONLY=1) makes
# the Python checks use only the venv of each directory, with the versions
# and hashes of its requirements files, and fail without one; CI sets it.
PY_VENV_ONLY ?=

# The tool $(2) of the venv (.venv) of the directory $(1) when the venv has
# it, otherwise $(3) from PATH (nothing with PY_VENV_ONLY=1).
py_tool=$(firstword $(abspath $(wildcard $(1)/.venv/bin/$(2) $(1)/.venv/Scripts/$(2).exe)) $(if $(PY_VENV_ONLY),,$(3)))

# Fails, with PY_VENV_ONLY=1, when the directory $(1) has no venv with the
# tool $(2).
define python_venv_check
	$(if $(PY_VENV_ONLY),@test -n "$(call py_tool,$(1),$(2),)" || { echo "$(1)/.venv has no $(2): create it with python3 -m venv .venv and .venv/bin/pip install --require-hashes --only-binary=:all: -r requirements-dev.txt in $(1)" >&2; exit 1; })
endef

# ruff check and ruff format --check in the directory $(1); fails with the
# way to install ruff when there is none.
define python_lint
	$(call python_venv_check,$(1),ruff)
	@command -v $(call py_tool,$(1),ruff,ruff) >/dev/null || { echo "ruff is not installed: install $(1)/requirements-dev.txt into $(1)/.venv, or put ruff on PATH" >&2; exit 1; }
	cd $(1) && $(call py_tool,$(1),ruff,ruff) check . && $(call py_tool,$(1),ruff,ruff) format --check .

endef

# The unittest tests of the directory $(1), with the Python of its venv or
# python3 from PATH.
define python_test
	$(call python_venv_check,$(1),python)
	cd $(1) && $(call py_tool,$(1),python,python3) -m unittest discover

endef

# OS detection for shell commands
ifeq ($(OS),Windows_NT)
    MKDIR = powershell -Command "New-Item -ItemType Directory -Force -Path $(BIN_DIR) | Out-Null"
    MKDIR_RELEASE = powershell -Command "New-Item -ItemType Directory -Force -Path $(RELEASE_DIR) | Out-Null"
    RM = powershell -Command "Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $(BIN_DIR), $(RELEASE_DIR)"
    # Windows targets keep the .exe extension so they remain executable after extraction.
    define ZIP_FILE
	powershell -Command "Copy-Item -Force $(BIN_DIR)/$(1) $(BIN_DIR)/$(3); Compress-Archive -Force -Path $(BIN_DIR)/$(3),$(subst $(space),$(comma),$(LEGAL_FILES)) -DestinationPath $(RELEASE_DIR)/$(2); Remove-Item $(BIN_DIR)/$(3)"
    endef
else
    MKDIR = mkdir -p $(BIN_DIR)
    MKDIR_RELEASE = mkdir -p $(RELEASE_DIR)
    RM = rm -rf $(BIN_DIR) $(RELEASE_DIR)
    # cp -p preserves the original file mode (including the executable bit) on the renamed copy.
    # zip -j stores the files without their directories, so no cd into $(BIN_DIR) is needed.
    define ZIP_FILE
	cp -p $(BIN_DIR)/$(1) $(BIN_DIR)/$(3) && rm -f $(RELEASE_DIR)/$(2) && zip -qj $(RELEASE_DIR)/$(2) $(BIN_DIR)/$(3) $(LEGAL_FILES) && rm -f $(BIN_DIR)/$(3)
    endef
endif

ZIPS=$(foreach t,windows_amd64 windows_arm64 linux_amd64 linux_arm64 macos_amd64 macos_arm64,$(RELEASE_DIR)/$(EXECUTABLE)_$(VERSION)_$(t).zip)

.PHONY: all build windows linux darwin clean prepare frontend pack release-licenses format lint vet vet-windows vet-darwin staticcheck govulncheck licenses check-toolchain test test-s3 idle-test db-load-test e2e

all: build

frontend:
	@test -d $(FRONTEND_DIR)/node_modules || (cd $(FRONTEND_DIR) && yarn install --immutable)
	cd $(FRONTEND_DIR) && yarn build

build: check-toolchain frontend windows linux darwin

# Fails unless the Go command in use is the toolchain that go.mod names.
check-toolchain:
	$(if $(GO_TOOLCHAIN),,$(error go.mod has no toolchain line))
	$(if $(filter $(GO_TOOLCHAIN),$(shell go env GOVERSION)),,$(error release builds require $(GO_TOOLCHAIN)))

# Format the Go sources (gofmt via go fmt) and the frontend sources (Prettier).
format:
	go fmt ./...
	@test -d $(FRONTEND_DIR)/node_modules || (cd $(FRONTEND_DIR) && yarn install --immutable)
	cd $(FRONTEND_DIR) && yarn format

# Static checks for both halves, in this order: go vet for Linux, Windows and
# macOS (the data directory lock, the file permission checks and the control
# socket have OS-specific files), staticcheck, govulncheck, the modernc.org/libc
# version, the third-party licenses, the absolute URLs of the frontend build
# (they break a site under a base path), yarn lint (tsc and ESLint), the
# npm audit and ruff on the Python scripts (PY_DIRS). staticcheck,
# govulncheck and the audit need access to proxy.golang.org, vuln.go.dev and
# the npm registry.
lint: frontend vet vet-windows vet-darwin staticcheck govulncheck
	go test -run '^TestModerncLibcVersion$$' -count=1 .
	go run ./tools/licensegen -check
	go test -run '^TestFrontendDistRelativeURLs$$' -count=1 .
	cd $(FRONTEND_DIR) && yarn lint
	cd $(FRONTEND_DIR) && yarn npm audit --all --recursive --severity high
	$(foreach d,$(PY_DIRS),$(call python_lint,$(d)))

vet:
	go vet ./...

vet-windows: export GOOS=windows
vet-windows:
	go vet ./...

vet-darwin: export GOOS=darwin
vet-darwin:
	go vet ./...

staticcheck: export GOTOOLCHAIN=$(GO_TOOLCHAIN)
staticcheck:
	go run $(STATICCHECK) ./...

govulncheck: export GOTOOLCHAIN=$(GO_TOOLCHAIN)
govulncheck:
	go run $(GOVULNCHECK) ./...

# Rewrites THIRD_PARTY_LICENSES.txt from the frontend build and the Go
# packages of the release targets; fails while a dependency lacks a reviewed
# entry in tools/licensegen/approved.json.
licenses: frontend
	go run ./tools/licensegen

# The Go tests, the Vitest tests of the frontend and the unittest tests of
# the Python scripts (PY_DIRS).
test: frontend
	go test ./...
	cd $(FRONTEND_DIR) && yarn test
	$(foreach d,$(PY_DIRS),$(call python_test,$(d)))

# Integration tests of the S3 storage against versitygw, which the tests
# start on 127.0.0.1 with a POSIX backend in a temporary directory, over http
# and over https: both checksum modes, ranged reads, multipart uploads
# (completed and aborted), the listings, presigned URLs, the connection
# check and the S3 checks of maintenance verify (with --content and --fix).
test-s3:
	GOBIN=$(abspath $(TOOLS_DIR)) go install $(VERSITYGW)
	go test -tags s3integration -count=1 ./app/modules/storage/ ./app/modules/services/ -run Integration -args -versitygw-dir=$(abspath $(TOOLS_DIR))

# Leaves a freshly set up server idle for 10 minutes and checks that it does
# no periodic work and opens no SMTP connection to the tools/smtpsink it
# sends its test mail to (Linux only; reads /proc).
idle-test: frontend
	SECURE_HANDS_IDLE_TEST=1 go test ./app/workers -run TestIdle -count=1 -timeout 30m

# Runs the database work of a busy server for 60 seconds in one process and
# fails on any SQLITE_BUSY or other database error.
db-load-test:
	SECURE_HANDS_DB_LOAD_TEST=1 go test ./app/modules -run '^TestDatabaseLoad$$' -count=1 -v -timeout 10m

# Browser tests (Playwright: Chromium, Firefox and WebKit, and the main flows
# on Pixel 7 and iPhone 15) against the built binary, served at the root on
# 127.0.0.1:18080, under the base path /share on 127.0.0.1:18081 and at the
# root with password resets turned off on 127.0.0.1:18082; the ones at the
# root send their mail to tools/smtpsink and the other has no SMTP. Install
# the browsers once with
#   cd frontend && yarn playwright install --with-deps
E2E_BIN=$(BIN_DIR)/e2e/$(EXECUTABLE)
E2E_SMTPSINK=$(BIN_DIR)/e2e/smtpsink

e2e: frontend
	go build -o $(E2E_BIN) .
	go build -o $(E2E_SMTPSINK) ./tools/smtpsink
	cd $(FRONTEND_DIR) && SECURE_HANDS_E2E_BIN=$(abspath $(E2E_BIN)) SECURE_HANDS_E2E_SMTPSINK_BIN=$(abspath $(E2E_SMTPSINK)) yarn e2e

prepare:
	$(MKDIR)

windows: check-toolchain frontend prepare $(WINDOWS_AMD64) $(WINDOWS_ARM64)

linux: check-toolchain frontend prepare $(LINUX_AMD64) $(LINUX_ARM64)

darwin: check-toolchain frontend prepare $(DARWIN_AMD64) $(DARWIN_ARM64)

# Build target macro
# CGO_ENABLED=0 makes every binary a static one without cgo, also when the
# build machine has the same OS and architecture as the target.
define build-target
$(1): export CGO_ENABLED=0
$(1): export GOOS=$(2)
$(1): export GOARCH=$(3)
$(1):
	go build -o $(BIN_DIR)/$(1) $(BUILD_FLAGS) .
endef

$(eval $(call build-target,$(WINDOWS_AMD64),windows,amd64))
$(eval $(call build-target,$(WINDOWS_ARM64),windows,arm64))
$(eval $(call build-target,$(LINUX_AMD64),linux,amd64))
$(eval $(call build-target,$(LINUX_ARM64),linux,arm64))
$(eval $(call build-target,$(DARWIN_AMD64),darwin,amd64))
$(eval $(call build-target,$(DARWIN_ARM64),darwin,arm64))

# Checks the licenses of the release and that NOTICE names the copyright
# holder.
release-licenses: frontend
	go run ./tools/licensegen -check -release

# Builds the release: the binaries, one zip per binary with the license
# files in $(RELEASE_DIR), and $(RELEASE_DIR)/SHA256SUMS.
pack: check-toolchain release-licenses windows linux darwin
	$(MKDIR_RELEASE)
	$(call ZIP_FILE,$(WINDOWS_AMD64),$(EXECUTABLE)_$(VERSION)_windows_amd64.zip,$(EXECUTABLE).exe)
	$(call ZIP_FILE,$(WINDOWS_ARM64),$(EXECUTABLE)_$(VERSION)_windows_arm64.zip,$(EXECUTABLE).exe)
	$(call ZIP_FILE,$(LINUX_AMD64),$(EXECUTABLE)_$(VERSION)_linux_amd64.zip,$(EXECUTABLE))
	$(call ZIP_FILE,$(LINUX_ARM64),$(EXECUTABLE)_$(VERSION)_linux_arm64.zip,$(EXECUTABLE))
	$(call ZIP_FILE,$(DARWIN_AMD64),$(EXECUTABLE)_$(VERSION)_macos_amd64.zip,$(EXECUTABLE))
	$(call ZIP_FILE,$(DARWIN_ARM64),$(EXECUTABLE)_$(VERSION)_macos_arm64.zip,$(EXECUTABLE))
	go run ./tools/checksums -o $(RELEASE_DIR)/SHA256SUMS $(ZIPS)

clean:
	$(RM)
	rm -rf $(FRONTEND_DIR)/dist
