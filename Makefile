.DEFAULT_GOAL := help
# pipefail so a failed curl does not leave a truncated binary behind.
SHELL := bash
.SHELLFLAGS := -eo pipefail -c
.DELETE_ON_ERROR:

# renovate: datasource=github-releases depName=helm/helm
HELM_VERSION := v4.3.3
# renovate: datasource=github-releases depName=yannh/kubeconform
KUBECONFORM_VERSION := v0.8.0
# renovate: datasource=github-releases depName=helm-unittest/helm-unittest
HELM_UNITTEST_VERSION := v1.3.0
# datreeio/CRDs-catalog commit with the actions.github.com CRDs from ARC 0.15.0,
# the newest it carries. 0.15.1 only adds a few min/max bounds on top of them.
CRDS_CATALOG_REF := c4b1316c2c97f15d376ab84594a1ad880a707eb7

# Go downloads the version on the go line of go.mod. Its tools are pinned there too.
export GOTOOLCHAIN := go$(shell awk '$$1 == "go" {print $$2}' go.mod)+auto
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
GO_BUILD := CGO_ENABLED=0 go build -trimpath -ldflags '-X main.version=$(VERSION)'
PLATFORMS := linux-amd64 linux-arm64 darwin-amd64 darwin-arm64

CHART := charts/errand
REGISTRY := oci://ghcr.io/autobutler-org/charts
OS := $(shell uname -s | tr '[:upper:]' '[:lower:]')
ARCH := $(shell uname -m | sed -e 's/x86_64/amd64/' -e 's/aarch64/arm64/')
HELM := bin/helm
KUBECONFORM := bin/kubeconform
# Plugins live under bin/ so nothing in the user's own helm setup is touched.
export HELM_PLUGINS := $(CURDIR)/bin/plugins
HELM_UNITTEST := $(HELM_PLUGINS)/unittest
# One realistic runner; lint, validate and drift render with it.
CI_VALUES := $(CHART)/ci/values.yaml
# What users copy; lint and validate cover it as well.
EXAMPLE_VALUES := $(wildcard examples/*.yaml)
ARC_VERSION := $(shell awk '/^appVersion:/ {gsub(/"/, "", $$2); print $$2}' $(CHART)/Chart.yaml)
UPSTREAM := bin/gha-runner-scale-set-$(ARC_VERSION)/gha-runner-scale-set

.PHONY: help tools doctor deps lint template validate test unit build format generate golint gotest jobs vuln binaries alerts report drift check e2e stale package push clean

help: ## show this help
	@grep -E '^[a-z0-9]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-10s %s\n", $$1, $$2}'

tools: $(HELM) $(KUBECONFORM) $(HELM_UNITTEST) ## download pinned helm, kubeconform and helm-unittest into bin/

# Downloads are checked against each project's published checksums.
# ponytail: checksums come from the same host as the tarball, so this catches
# corruption, not a compromised release; pin hashes here if that matters.
HELM_TGZ := helm-$(HELM_VERSION)-$(OS)-$(ARCH).tar.gz
KUBECONFORM_TGZ := kubeconform-$(OS)-$(ARCH).tar.gz
KUBECONFORM_URL := https://github.com/yannh/kubeconform/releases/download/$(KUBECONFORM_VERSION)

bin/helm-$(HELM_VERSION):
	@mkdir -p bin/dl
	cd bin/dl && curl -fsSLO https://get.helm.sh/$(HELM_TGZ) && curl -fsSL https://get.helm.sh/$(HELM_TGZ).sha256sum | shasum -a 256 -c -
	tar -xzOf bin/dl/$(HELM_TGZ) $(OS)-$(ARCH)/helm > $@
	chmod +x $@

bin/kubeconform-$(KUBECONFORM_VERSION):
	@mkdir -p bin/dl
	cd bin/dl && curl -fsSLO $(KUBECONFORM_URL)/$(KUBECONFORM_TGZ) && curl -fsSL $(KUBECONFORM_URL)/CHECKSUMS | grep ' $(KUBECONFORM_TGZ)$$' | shasum -a 256 -c -
	tar -xzOf bin/dl/$(KUBECONFORM_TGZ) kubeconform > $@
	chmod +x $@

# Helm 4 wants a .prov signature to install a plugin tarball. Unpacking the
# checksummed platform tarball into HELM_PLUGINS loads it without an install.
HELM_UNITTEST_TGZ := helm-unittest-$(subst darwin,macos,$(OS))-$(ARCH)-$(HELM_UNITTEST_VERSION:v%=%).tgz
HELM_UNITTEST_URL := https://github.com/helm-unittest/helm-unittest/releases/download/$(HELM_UNITTEST_VERSION)

bin/helm-unittest-$(HELM_UNITTEST_VERSION)/plugin.yaml:
	@mkdir -p bin/dl $(@D)
	cd bin/dl && curl -fsSLO $(HELM_UNITTEST_URL)/$(HELM_UNITTEST_TGZ) && curl -fsSL $(HELM_UNITTEST_URL)/helm-unittest-checksum.sha | grep '/$(HELM_UNITTEST_TGZ)$$' | sed 's# \*.*/#  #' | shasum -a 256 -c -
	tar -xzf bin/dl/$(HELM_UNITTEST_TGZ) -C $(@D)

$(HELM): bin/helm-$(HELM_VERSION)
	ln -sf helm-$(HELM_VERSION) $@

$(KUBECONFORM): bin/kubeconform-$(KUBECONFORM_VERSION)
	ln -sf kubeconform-$(KUBECONFORM_VERSION) $@

$(HELM_UNITTEST): bin/helm-unittest-$(HELM_UNITTEST_VERSION)/plugin.yaml
	@mkdir -p $(HELM_PLUGINS)
	ln -sfn ../helm-unittest-$(HELM_UNITTEST_VERSION) $@

# Repositories that use the runners, and the runner group they share.
REPOS := autobutler-org/quark
RUNNER_GROUP := errand

doctor: ## check prerequisites and GitHub's fork settings, and print each fix
	@ok=1; \
	command -v go >/dev/null || { echo "missing go: install 1.21 or newer from https://go.dev/dl"; ok=0; }; \
	command -v curl >/dev/null || { echo "missing curl: install it with your package manager"; ok=0; }; \
	command -v tar >/dev/null || { echo "missing tar: install it with your package manager"; ok=0; }; \
	if python3 -c 'from datetime import UTC' 2>/dev/null; then \
	  python3 scripts/check_forks.py --group "$(RUNNER_GROUP)" $(REPOS) || ok=0; \
	else echo "missing python3 3.11 or newer: install it with your package manager"; ok=0; fi; \
	[ -x bin/helm-$(HELM_VERSION) ] || { echo "missing helm $(HELM_VERSION): run 'make tools'"; ok=0; }; \
	[ -x bin/kubeconform-$(KUBECONFORM_VERSION) ] || { echo "missing kubeconform $(KUBECONFORM_VERSION): run 'make tools'"; ok=0; }; \
	[ -f bin/helm-unittest-$(HELM_UNITTEST_VERSION)/plugin.yaml ] || { echo "missing helm-unittest $(HELM_UNITTEST_VERSION): run 'make tools'"; ok=0; }; \
	[ $$ok = 1 ] && echo "no problems found" || exit 1

# The chart pulls its dependencies into charts/errand/charts/ (gitignored).
deps: $(HELM) ## fetch the chart's dependencies from Chart.lock
	@$(HELM) dependency build $(CHART) >&2

lint: deps ## helm lint --strict the chart with the CI and example values
	for values in $(CI_VALUES) $(EXAMPLE_VALUES); do $(HELM) lint --strict $(CHART) -f $$values; done

template: deps ## render the chart with the CI values to stdout
	@$(HELM) template errand $(CHART) -f $(CI_VALUES)

# ARC's CRDs come from the pinned catalog commit, so they are validated, not
# skipped. A kind with no schema anywhere fails rather than slipping through.
# One kubeconform with one worker downloads each schema once. GitHub refuses some
# of the downloads when there are many.
validate: deps $(KUBECONFORM) ## validate rendered manifests with kubeconform
	for values in $(CI_VALUES) $(EXAMPLE_VALUES); do $(HELM) template errand $(CHART) -f $$values; done \
	  | $(KUBECONFORM) -strict -summary -n 1 \
	    -schema-location default \
	    -schema-location 'https://raw.githubusercontent.com/datreeio/CRDs-catalog/$(CRDS_CATALOG_REF)/{{.Group}}/{{.ResourceKind}}_{{.ResourceAPIVersion}}.json'

test: deps $(HELM_UNITTEST) ## run the helm-unittest suites in charts/errand/tests
	$(HELM) unittest $(CHART)

unit: ## test the job report, fork settings and canary scripts, and the manifest page
	python3 test/test_report.py
	python3 test/test_forks.py
	python3 test/test_canary.py
	python3 test/test_manifest.py

# errand run copies a Linux build of the program into its containers.
build: ## build the errand program into bin/errand, with the Linux builds that errand run needs
	$(GO_BUILD) -o bin/errand ./cmd/errand
	for arch in amd64 arm64; do GOOS=linux GOARCH=$$arch $(GO_BUILD) -o bin/errand-linux-$$arch ./cmd/errand || exit 1; done

format: ## format the Go files
	go tool golangci-lint fmt

generate: build ## write the manifest's JSON Schema from the types in manifest.go
	bin/errand schema > docs/manifest.schema.json

golint: ## check the format of the Go files and go.mod, and lint
	go tool golangci-lint fmt --diff || { echo "run 'make format' and commit the result"; exit 1; }
	go mod tidy -diff || { echo "run 'go mod tidy' and commit the result"; exit 1; }
	go tool golangci-lint run ./...

gotest: ## test the errand program, its schema and the examples in docs/manifest.md
	go test ./...

jobs: build ## run the example jobs in test/jobs with errand run (needs Docker)
	@docker info >/dev/null 2>&1 || { echo "Docker does not answer: start it, then run 'make jobs' again"; exit 1; }
	ERRAND_JOBS=1 go test -count=1 -v -timeout 15m ./test

vuln: ## scan the Go code for known vulnerabilities (needs the network)
	go tool govulncheck ./...

# dist/errand/ holds exactly what a release publishes.
binaries: ## build the errand program for Linux and macOS, with checksums, into dist/errand/
	@mkdir -p dist/errand
	for platform in $(PLATFORMS); do \
	  GOOS=$${platform%-*} GOARCH=$${platform#*-} $(GO_BUILD) -o dist/$$platform/errand ./cmd/errand || exit 1; \
	done
	for platform in $(PLATFORMS); do \
	  for arch in amd64 arm64; do cp dist/linux-$$arch/errand dist/$$platform/errand-linux-$$arch || exit 1; done; \
	  tar -C dist/$$platform -czf dist/errand/errand-$$platform.tar.gz errand errand-linux-amd64 errand-linux-arm64 || exit 1; \
	done
	cp docs/manifest.schema.json dist/errand/
	cd dist/errand && shasum -a 256 errand-*.tar.gz manifest.schema.json > SHA256SUMS

# promtool comes from the Prometheus image that make e2e runs. Needs Docker, so
# it is part of e2e and not of check.
alerts: ## check the alert rules and fire each one with promtool
	@command -v docker >/dev/null || { echo "missing docker: install it, then run 'make alerts' again"; exit 1; }
	docker run --rm -v "$(CURDIR):/errand:ro" --entrypoint promtool \
	  $$(awk '/image: prom\/prometheus/ {print $$2}' test/fixtures.yaml) test rules /errand/test/alerts.yaml

report: ## print yesterday's job report for REPOS (needs GH_TOKEN)
	@python3 scripts/report.py $(REPOS)

$(UPSTREAM)/Chart.yaml: | $(HELM)
	$(HELM) pull oci://ghcr.io/actions/actions-runner-controller-charts/gha-runner-scale-set --version $(ARC_VERSION) --untar --untardir $(dir $(UPSTREAM))

# Renders the CI runner through upstream gha-runner-scale-set and through this
# chart, then diffs them. The Source comments and values-hash (a hash of each
# side's own values) are dropped, and so is the command that starts Docker with
# files/dockerd.sh. diff -B ignores the blank lines that --show-only adds. Any
# other line is drift to look at.
DRIFT_RENDER = $(HELM) template errand $(1) -n ci-runners -f $(2) | sed -e '/^\# Source: /d' -e '/actions.github.com\/values-hash: /d' -e '/command: \["sh","-c",/d'
drift: deps $(UPSTREAM)/Chart.yaml ## diff one runner against upstream gha-runner-scale-set
	diff -uB <($(call DRIFT_RENDER,$(UPSTREAM),drift/upstream-values.yaml)) \
	  <($(call DRIFT_RENDER,$(CHART) --show-only templates/runners.yaml --set telemetry.enabled=false --set defaults.dindImage=docker:dind,$(CI_VALUES)))
	@echo "no drift from gha-runner-scale-set $(ARC_VERSION)"

check: lint validate test unit golint gotest drift ## lint, validate, test and diff against upstream (what CI runs)

e2e: alerts deps ## on throwaway kind clusters, run every query and alert test and a job's Docker
	HELM="$(CURDIR)/$(HELM)" test/telemetry.bash
	HELM="$(CURDIR)/$(HELM)" test/docker.bash

stale: ## fail when the newest chart release ships a runner more than 30 days behind
	scripts/check-runner-age.bash

package: deps ## package the chart into dist/
	$(HELM) package $(CHART) --destination dist

push: $(HELM) ## push the packaged chart to ghcr.io
	@ls dist/errand-*.tgz >/dev/null 2>&1 || { echo "no chart in dist/: run 'make package' first"; exit 1; }
	@for pkg in dist/errand-*.tgz; do \
	  $(HELM) push $$pkg $(REGISTRY) || { echo "push failed: if you are not logged in, run 'helm registry login ghcr.io'"; exit 1; }; \
	done

clean: ## remove bin/ and dist/
	rm -rf bin dist
