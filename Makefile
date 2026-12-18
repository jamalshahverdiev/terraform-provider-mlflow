# Setting SHELL to bash allows bash commands to be executed by recipes.
# Options are set to exit when a recipe line exits non-zero or a piped command fails.
SHELL = /usr/bin/env bash -o pipefail
.SHELLFLAGS = -ec

# The MLflow release the test servers run. The acceptance workflow sets it
# for every lane; this default is the newest release the provider is tested
# against and is held to the workflows and the docs by a test.
MLFLOW_VERSION ?= 3.18.1
export MLFLOW_VERSION

# Which servers `make server-up` starts and the acceptance tests may use.
MLFLOW_ACC_SERVERS ?= plain,auth,authws,authws-pg
export MLFLOW_ACC_SERVERS

# The CLI the acceptance tests drive: terraform or tofu.
TF_CLI ?= terraform

# The release that CLI has to be, when a run is about one release: the
# acceptance tests then refuse to start with another. Empty accepts any
# supported release.
TF_CLI_VERSION ?=
export TF_CLI_VERSION

.PHONY: all
all: build

##@ General

.PHONY: help
help: ## Display this help.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

##@ Development

.PHONY: fmt
fmt: ## Run go fmt against code.
	go fmt ./...

.PHONY: vet
vet: ## Run go vet against code.
	go vet ./...

.PHONY: build
build: ## Build the provider binary into bin/.
	go build -o bin/terraform-provider-mlflow .

# Two steps: the compatibility guide is rendered from the capability table
# into templates/, then the documentation generator writes docs/ from the
# schema of the built provider, templates/ and examples/. It needs a
# terraform binary on the PATH.
.PHONY: docs
docs: ## Generate docs/ from the schema, the capability table, templates/ and examples/.
	go generate ./...
	cd tools && go generate ./...

.PHONY: lint
lint: golangci-lint ## Run golangci-lint linter
	"$(GOLANGCI_LINT)" run

.PHONY: lint-fix
lint-fix: golangci-lint ## Run golangci-lint linter and perform fixes
	"$(GOLANGCI_LINT)" run --fix

.PHONY: lint-config
lint-config: golangci-lint ## Verify golangci-lint linter configuration
	"$(GOLANGCI_LINT)" config verify

# govulncheck asks the `go` on the PATH for the packages and reads the
# standard library that `go` belongs to. Both have to be the toolchain of
# go.mod, also on a machine with an older Go installed: switching toolchains
# through GOTOOLCHAIN alone leaves govulncheck reading the newer standard
# library by the rules of the older language. So the toolchain's own
# directory goes first on the PATH, and a GOROOT that a version manager left
# in the environment is dropped, because it would point the newer `go` at
# the older standard library.
.PHONY: govulncheck
govulncheck: govulncheck-bin ## Report known vulnerabilities in code the provider can reach.
	toolchain="$$(GOTOOLCHAIN="$(GO_MOD_TOOLCHAIN)" go env GOROOT)"; \
	env -u GOROOT PATH="$${toolchain}/bin:$${PATH}" "$(GOVULNCHECK)" ./...

##@ Tests

.PHONY: test
test: fmt vet ## Unit tests and the tests of the repository itself; needs no server.
	go test ./... -race -count=1 -coverprofile cover.out

.PHONY: server-up
server-up: ## Start the MLflow test servers (MLFLOW_VERSION, MLFLOW_ACC_SERVERS).
	hack/server.sh up $(subst $(comma), ,$(MLFLOW_ACC_SERVERS))

.PHONY: server-down
server-down: ## Stop and remove the MLflow test servers.
	hack/server.sh down

.PHONY: testacc
testacc: ## Acceptance tests against the running test servers (TF_CLI=terraform|tofu, TF_CLI_VERSION, TESTARGS).
	hack/testacc.sh "$(TF_CLI)" $(TESTARGS)

comma := ,

# What .github/workflows/upstream.yml runs every day. The release is the
# newest one MLflow has published, which hack/mlflow-upstream.sh finds: no
# variable names it, and MLFLOW_VERSION does not choose it.
.PHONY: upstream-routes
upstream-routes: ## Fail when the client calls a route that the newest MLflow release does not serve.
	hack/mlflow-upstream.sh routes

##@ Release

# RELEASING.md has the steps of a release. A pushed tag does the rest, in
# .github/workflows/release.yml: no target here publishes anything.

.PHONY: release-prepare
release-prepare: ## Make the section of the release in CHANGELOG.md (VERSION=v1.2.3).
	hack/release.sh prepare "$(VERSION)"

.PHONY: release-check
release-check: ## Fail unless the tree is the release a tag names (TAG=v1.2.3).
	hack/release.sh check "$(TAG)"

.PHONY: release-notes
release-notes: ## Print the notes of a release (TAG=v1.2.3).
	@hack/release.sh notes "$(TAG)"

.PHONY: release-config
release-config: goreleaser ## Verify the configuration of goreleaser.
	"$(GORELEASER)" check

.PHONY: release-snapshot
release-snapshot: goreleaser ## Build the archives of a release from the working tree into dist/, unsigned.
	"$(GORELEASER)" release --snapshot --clean --skip=sign

# The tag is named because one commit can carry two, and goreleaser alone
# would build the higher one. The check says that it built this one.
.PHONY: release-build
release-build: goreleaser ## Build the archives of the tag that is checked out into dist/, unsigned (TAG=v1.2.3).
	GORELEASER_CURRENT_TAG="$(TAG)" "$(GORELEASER)" release --clean --skip=publish,sign
	hack/archives.sh check "$(TAG:v%=%)"

.PHONY: release-try
release-try: ## Check the archives in dist/ and install the provider from them (TF_CLI=terraform|tofu).
	hack/archives.sh try "$(TF_CLI)"

##@ Dependencies

## Location to install dependencies to
LOCALBIN ?= $(shell pwd)/bin
$(LOCALBIN):
	mkdir -p "$(LOCALBIN)"

## Tool Binaries
GOLANGCI_LINT = $(LOCALBIN)/golangci-lint
GOVULNCHECK ?= $(LOCALBIN)/govulncheck
GORELEASER ?= $(LOCALBIN)/goreleaser

## Tool Versions
GOLANGCI_LINT_VERSION ?= v2.15.0
GOVULNCHECK_VERSION ?= v1.11.0
GORELEASER_VERSION ?= v2.20.6

.PHONY: golangci-lint
golangci-lint: $(GOLANGCI_LINT) ## Download golangci-lint locally if necessary.
$(GOLANGCI_LINT): $(LOCALBIN)
	$(call go-install-tool,$(GOLANGCI_LINT),github.com/golangci/golangci-lint/v2/cmd/golangci-lint,$(GOLANGCI_LINT_VERSION))

.PHONY: govulncheck-bin
govulncheck-bin: $(GOVULNCHECK) ## Download govulncheck locally if necessary.
$(GOVULNCHECK): $(LOCALBIN)
	$(call go-install-tool,$(GOVULNCHECK),golang.org/x/vuln/cmd/govulncheck,$(GOVULNCHECK_VERSION))

.PHONY: goreleaser
goreleaser: $(GORELEASER) ## Download goreleaser locally if necessary.
$(GORELEASER): $(LOCALBIN)
	$(call go-install-tool,$(GORELEASER),github.com/goreleaser/goreleaser/v2,$(GORELEASER_VERSION))

# Tools are built with at least the toolchain of go.mod, whatever `go` is
# installed locally: a linter or govulncheck built with an older Go cannot
# read code (or a standard library) written for a newer one.
GO_MOD_TOOLCHAIN := go$(shell sed -n 's/^go \([0-9][0-9.]*\).*/\1/p' go.mod)+auto

# go-install-tool will 'go install' any package with custom target and name of binary, if it doesn't exist
# $1 - target path with name of binary
# $2 - package url which can be installed
# $3 - specific version of package
define go-install-tool
@[ -f "$(1)-$(3)" ] && [ "$$(readlink -- "$(1)" 2>/dev/null)" = "$(1)-$(3)" ] || { \
set -e; \
package=$(2)@$(3) ;\
echo "Downloading $${package}" ;\
rm -f "$(1)" ;\
GOTOOLCHAIN="$(GO_MOD_TOOLCHAIN)" GOBIN="$(LOCALBIN)" go install $${package} ;\
mv "$(LOCALBIN)/$$(basename "$(1)")" "$(1)-$(3)" ;\
} ;\
ln -sf "$$(realpath "$(1)-$(3)")" "$(1)"
endef
