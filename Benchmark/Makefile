# CloudBench Benchmark Makefile
#
# `make verify` is the whole gate -- there is no CI. `make setup` builds a
# local kind cluster to run against.

.PHONY: help build-images load-images-kind load-images-k3d
.PHONY: build-calibration-images load-calibration-images-kind load-calibration-images-k3d
.PHONY: setup install reset delete wait-metrics load-dependency-images
.PHONY: verify build vet fmt-check test test-race
.PHONY: check-calibration check-trace-replay check-probe check-conformance check-profiles

help: ## Show available commands
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "%-28s %s\n", $$1, $$2}'

# -----------------------------------------------------------------------------
# Service Images
# -----------------------------------------------------------------------------

# No registry: images are tagged cloudbench/<service>:dev and loaded straight
# into the local cluster.
IMAGE_TAG ?= dev
SERVICES  := control-plane frontend catalog checkout orders

# Both tools default to a cluster named after themselves (`kind`, `k3s-default`)
# and this project's is neither, so the load targets need the name explicitly.
KIND_CLUSTER ?= cloudbench
K3D_CLUSTER  ?= cloudbench

build-images: ## Build the service images
	@for svc in $(SERVICES); do \
		echo "building cloudbench/$$svc:$(IMAGE_TAG)"; \
		docker build --build-arg SERVICE=$$svc -t cloudbench/$$svc:$(IMAGE_TAG) -f Dockerfile . || exit 1; \
	done
	@echo "building cloudbench/fault-daemon:$(IMAGE_TAG)"
	@docker build -t cloudbench/fault-daemon:$(IMAGE_TAG) -f Dockerfile.fault-daemon . || exit 1

load-images-kind: build-images ## Build the service images and load them into kind
	@for svc in $(SERVICES) fault-daemon; do \
		echo "loading cloudbench/$$svc:$(IMAGE_TAG) into kind cluster $(KIND_CLUSTER)"; \
		kind load docker-image cloudbench/$$svc:$(IMAGE_TAG) --name $(KIND_CLUSTER) || exit 1; \
	done

load-images-k3d: build-images ## Build the service images and import them into k3d
	@for svc in $(SERVICES) fault-daemon; do \
		echo "loading cloudbench/$$svc:$(IMAGE_TAG) into k3d cluster $(K3D_CLUSTER)"; \
		k3d image import cloudbench/$$svc:$(IMAGE_TAG) --cluster $(K3D_CLUSTER) || exit 1; \
	done

# -----------------------------------------------------------------------------
# Calibration Images
# -----------------------------------------------------------------------------

# Java, Node and Python ports of `catalog`, used to measure real runtime startup
# behaviour. Deliberately not in SERVICES: each has its own Dockerfile and build
# context, and the default install must not pick a ported image up by accident.
# Deploy one with an image override on the shipped chart:
#   helm upgrade --install ... --set catalog.image.repository=cloudbench/catalog-java
CALIBRATION_RUNTIMES := java node python

build-calibration-images: ## Build the Java, Node and Python catalog ports
	@for rt in $(CALIBRATION_RUNTIMES); do \
		echo "building cloudbench/catalog-$$rt:$(IMAGE_TAG)"; \
		docker build -t cloudbench/catalog-$$rt:$(IMAGE_TAG) calibration/catalog-$$rt || exit 1; \
	done

load-calibration-images-kind: build-calibration-images ## Build the catalog ports and load them into kind
	@for rt in $(CALIBRATION_RUNTIMES); do \
		echo "loading cloudbench/catalog-$$rt:$(IMAGE_TAG) into kind cluster $(KIND_CLUSTER)"; \
		kind load docker-image cloudbench/catalog-$$rt:$(IMAGE_TAG) --name $(KIND_CLUSTER) || exit 1; \
	done

load-calibration-images-k3d: build-calibration-images ## Build the catalog ports and import them into k3d
	@for rt in $(CALIBRATION_RUNTIMES); do \
		echo "importing cloudbench/catalog-$$rt:$(IMAGE_TAG) into k3d cluster $(K3D_CLUSTER)"; \
		k3d image import cloudbench/catalog-$$rt:$(IMAGE_TAG) --cluster $(K3D_CLUSTER) || exit 1; \
	done

# -----------------------------------------------------------------------------
# Local Cluster Lifecycle
# -----------------------------------------------------------------------------

# Pinned so the Kubernetes version does not move when the kind binary is
# upgraded -- the recorded runs under probe/ and conformance/ assume it.
KIND_NODE_IMAGE ?= kindest/node:v1.34.0@sha256:7416a61b42b1662ca6ca89f02028ac133a309a2a30ba309614e8ec94d976dc5a
NAMESPACE       ?= cloudbench
RELEASE         ?= cloudbench-benchmark
CHART           := deploy/helm/cloudbench-benchmark

# Postgres, Redis, NATS, Prometheus and metrics-server are pulled from the
# internet on a cold cluster, which takes minutes. The domain services give each
# startup step 30s (internal/startup.StepTimeout) and exit when it expires, so
# they crash-loop until the pull finishes. Preloading removes that wait. The
# list is read back from the rendered chart so it cannot drift from values.yaml.
#
# Loaded as a single-platform archive, not with `kind load docker-image`: with
# Docker's containerd image store a registry-pulled image keeps its whole
# multi-platform index but only the host platform's blobs, and kind imports with
# --all-platforms, which then fails on the blobs that were never fetched.
load-dependency-images: ## Pull the chart's upstream images and load them into kind
	@command -v helm >/dev/null 2>&1 || { echo "load-dependency-images: helm not found"; exit 1; }
	@platform=$$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}') || exit 1; \
	images=$$(helm template $(RELEASE) $(CHART) --namespace $(NAMESPACE) \
		| sed -nE 's/^[[:space:]]*-?[[:space:]]*image:[[:space:]]*"?([^"]+)"?[[:space:]]*$$/\1/p' \
		| grep -v '^cloudbench/' | sort -u); \
	if [ -z "$$images" ]; then \
		echo "load-dependency-images: the chart rendered no upstream images -- refusing to continue silently"; exit 1; \
	fi; \
	tmp=$$(mktemp -d) || exit 1; \
	trap 'rm -rf "$$tmp"' EXIT; \
	for img in $$images; do \
		docker image inspect "$$img" >/dev/null 2>&1 || { echo "pulling $$img"; docker pull -q "$$img" >/dev/null || exit 1; }; \
		echo "loading $$img into kind cluster $(KIND_CLUSTER)"; \
		docker save --platform "$$platform" "$$img" -o "$$tmp/image.tar" || exit 1; \
		kind load image-archive "$$tmp/image.tar" --name $(KIND_CLUSTER) || exit 1; \
	done

setup: ## Create the kind cluster, load the images and install the chart
	@command -v kind >/dev/null 2>&1 || { echo "setup: kind not found"; exit 1; }
	@if kind get clusters 2>/dev/null | grep -qx '$(KIND_CLUSTER)'; then \
		echo "Cluster '$(KIND_CLUSTER)' already exists, leaving it alone"; \
	else \
		kind create cluster --name $(KIND_CLUSTER) --image $(KIND_NODE_IMAGE) || exit 1; \
	fi
	@$(MAKE) load-images-kind
	@$(MAKE) load-dependency-images
	@$(MAKE) install

# The statefulsets are waited on first: catalog, checkout and orders give their
# database 30s and exit if it is not up, so on a cold cluster they crash-loop
# until Postgres is ready, and the deployment wait has to outlast the backoff.
install: ## Install or upgrade the chart on the current cluster
	helm upgrade --install $(RELEASE) $(CHART) --namespace $(NAMESPACE) --create-namespace
	kubectl -n $(NAMESPACE) rollout status statefulset --timeout=5m
	kubectl -n $(NAMESPACE) rollout status deploy --timeout=10m
	@$(MAKE) wait-metrics

reset: ## Remove the chart and namespace, then install again (keeps the cluster)
	-helm uninstall $(RELEASE) --namespace $(NAMESPACE)
	-kubectl delete namespace $(NAMESPACE) --wait=true
	@$(MAKE) install

delete: ## Delete the kind cluster
	kind delete cluster --name $(KIND_CLUSTER)

# An HPA with no metrics reports <unknown> and never scales, which looks exactly
# like an autoscaler that chose to do nothing. Gate runs on this.
wait-metrics:
	@echo "Waiting for metrics-server to serve..."
	@for i in $$(seq 1 30); do \
		kubectl top pods -n $(NAMESPACE) >/dev/null 2>&1 && { echo "metrics-server serving"; exit 0; }; \
		sleep 5; \
	done; \
	echo "metrics-server not serving after 150s -- do not start a measured run"; exit 1

# -----------------------------------------------------------------------------
# Verification Gate
# -----------------------------------------------------------------------------

GO_PKGS ?= ./...

verify: build vet fmt-check test check-calibration check-trace-replay check-probe check-conformance check-profiles ## Run the full gate: build, vet, fmt, go test and the Python suites

build: ## Compile every package
	go build $(GO_PKGS)

vet: ## Run go vet
	go vet $(GO_PKGS)

fmt-check: ## Fail if any file is unformatted
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then \
		echo "gofmt -l reports unformatted files:"; echo "$$unformatted"; exit 1; \
	fi

# Never passes -short. Five tests skip under it, including the only lower-bound
# throughput assertions, so a regression to the old ticker ceiling would pass a
# short run clean.
test: ## Run the Go tests (never -short)
	go test $(GO_PKGS)

# Required for any change touching goroutines, channels or mutexes.
test-race: ## Run the Go tests under -race
	go test -race $(GO_PKGS)

# The five targets below test the Python tools that decide what may be quoted.
# check-profiles alone runs ten suites. The count is graded against the
# recipe's actual suite list -- never against a bare word -- by the Wiring
# cases of test_generate.py, test_compile.py, test_split.py and
# test_classification.py. All four derive the number from the list; TWO of
# them -- test_compile.py and test_split.py -- carried a hardcoded literal
# beside the derivation until Story 9.13 removed both, which is the
# stale-count defect this component kept hitting. test_classification.py also
# asserts the direction a derivation cannot see: every test_*.py in profiles/
# must appear in this recipe, since a forgotten suite would simply lower the
# derived count and agree with itself.
# `go test` never sees them, and a grader that passes everything is
# indistinguishable from no grader.
#
# Each is skipped, for real, without python3: it prints the notice and exits 0.
# The guard must stay joined to its run with `; \`. Split across two recipe
# lines -- as four of the five were until 2026-12-20 -- `exit 0` ends only the
# guard's own shell, so the suite runs anyway and fails with error 127, which
# made `make verify` fail outright on a host without python3 instead of
# degrading. Verified on all five after the fix.

check-calibration: ## Test the calibration tools (which runs are measurements, and what a detection rung is graded by)
	@command -v python3 >/dev/null 2>&1 || { echo "check-calibration: python3 not found, SKIPPED (the calibration tools are unverified in this run)"; exit 0; }; \
	cd calibration && python3 test_calibration.py && python3 test_records.py && \
	python3 test_validation_plan.py && \
	python3 test_regime.py && \
	python3 test_campaign_ledger.py && \
	python3 test_coverage.py && \
	python3 test_witness.py && \
	python3 test_rungs.py && \
	python3 test_estimator.py && \
	python3 test_loadpath.py && \
	python3 test_analyse_loadpath.py && \
	python3 records.py && \
	python3 validation_plan.py && \
	python3 witness.py && \
	python3 rungs.py && \
	python3 estimator.py && \
	python3 loadpath.py && \
	for f in thresholds/*.yaml; do python3 records.py --verify-baseline "$$f" >/dev/null || exit 1; done

check-trace-replay: ## Test the trace-replay tools (which figures may be quoted)
	@command -v python3 >/dev/null 2>&1 || { echo "check-trace-replay: python3 not found, SKIPPED (the trace-replay tools are unverified in this run)"; exit 0; }; \
	cd trace-replay && python3 test_trace_replay.py

check-probe: ## Test the probe tools (whether the two arms were comparable)
	@command -v python3 >/dev/null 2>&1 || { echo "check-probe: python3 not found, SKIPPED (the probe tools are unverified in this run)"; exit 0; }; \
	cd probe && python3 test_probe.py && python3 test_render_f4.py

check-conformance: ## Test the E1 judge (a row with no evidence is UNPROVEN)
	@command -v python3 >/dev/null 2>&1 || { echo "check-conformance: python3 not found, SKIPPED (the E1 tools are unverified in this run)"; exit 0; }; \
	cd conformance && python3 test_e1.py

check-profiles: ## Test the load-profile invariants, the characterization tool, the declared vocabulary, the admission criteria, the scenario schema, the window extraction, the synthetic shape generator, the scenario-to-profile compiler, the split assignment and the family classification boundaries
	@command -v python3 >/dev/null 2>&1 || { echo "check-profiles: python3 not found, SKIPPED (the profiles invariants, the characterization tool, the declared vocabulary, the admission criteria, the scenario schema, the window extraction, the synthetic shape generator, the scenario-to-profile compiler, the split assignment and the family classification boundaries are unverified in this run)"; exit 0; }; \
	cd profiles || exit 1; rc=0; \
	python3 test_profiles.py || rc=1; \
	python3 test_characterize.py || rc=1; \
	python3 test_vocabulary.py || rc=1; \
	python3 test_criteria.py || rc=1; \
	python3 test_scenario_schema.py || rc=1; \
	python3 test_extract.py || rc=1; \
	python3 test_generate.py || rc=1; \
	python3 test_compile.py || rc=1; \
	python3 test_split.py || rc=1; \
	python3 test_classification.py || rc=1; \
	exit $$rc
