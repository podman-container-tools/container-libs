

GO := go
GOBIN := $(shell go env GOBIN)
ifeq ($(GOBIN),)
GOBIN := $(shell go env GOPATH)/bin
endif

export PATH := $(PATH):${GOBIN}

EPOCH_TEST_COMMIT ?= $(shell git merge-base $${DEST_BRANCH:-main} HEAD)


validate: codespell git-validation lint check-ci-yaml

.PHONY: check-ci-yaml
check-ci-yaml:
	hack/ci/ci_yaml_test.py

.PHONY: codespell
codespell:
	codespell --dictionary=-

.PHONY: install.tools
install.tools: .install.gitvalidation .install.golangci-lint .install.md2man

.PHONY: .install.gitvalidation
.install.gitvalidation:
	@if [ ! -x "$(GOBIN)/git-validation" ]; then \
		$(GO) install github.com/vbatts/git-validation@latest; \
	fi

.PHONY: .install.golangci-lint
.install.golangci-lint:
	@if [ ! -x "$(GOBIN)/golangci-lint" ]; then \
		curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/HEAD/install.sh | sh -s -- -b $(GOBIN) \
			$(shell sed -En 's/.*LINT_VERSION:\s(.*)/\1/p' .github/workflows/validate.yml) ; \
	fi

.PHONY: .install.md2man
.install.md2man:
	@if [ ! -x $$(command -v go-md2man)  ] && [ ! -x "$(GOBIN)/go-md2man" ]; then \
		$(GO) install github.com/cpuguy83/go-md2man/v2@latest; \
	fi

.PHONY: git-validation
git-validation: .install.gitvalidation
ifndef EPOCH_TEST_COMMIT
	$(error EPOCH_TEST_COMMIT is empty)
endif
	git-validation $(if $(CI),,-q) -run DCO,short-subject,dangling-whitespace -range "$(EPOCH_TEST_COMMIT)..HEAD"

.PHONY: lint
lint: .install.golangci-lint
	@$(MAKE) -C common lint
	@$(MAKE) -C image lint
	@$(MAKE) -C storage lint

.PHONY: fmt
fmt: .install.golangci-lint
	@$(MAKE) -C common fmt
	@$(MAKE) -C image fmt
	@$(MAKE) -C storage fmt

.PHONY: tidy-in-container
tidy-in-container:
	podman run --privileged --rm --env HOME=/root -v `pwd`:/src -w /src golang make tidy

# Keep go.mod/go.sum and the workspace in sync.
#
# Do not commit a vendor/ tree: these are libraries, not a leaf binary repo.
# Downstream tools (Podman/Buildah/Skopeo/…) vendor or download modules on their
# own. A root vendor/ under go.work also made Renovate PRs consistently wrong;
# see https://github.com/podman-container-tools/container-libs/issues/438
#
# Sync first so versions are aligned across the workspace, then tidy each
# module. Tidying before sync can leave go.mod/go.sum dirty again.
.PHONY: tidy
tidy:
	$(GO) work sync
	@$(MAKE) -C common tidy
	@$(MAKE) -C image tidy
	@$(MAKE) -C storage tidy
