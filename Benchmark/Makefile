# Local kind/k3d image build+load pipeline (AD-11, AD-21). No registry is
# used: images are tagged cloudbench/<service>:dev and loaded straight into
# the target cluster.

IMAGE_TAG ?= dev
SERVICES  := control-plane frontend catalog checkout orders

# The cluster every load target targets by name. Both tools default to a
# cluster named after themselves -- `kind` and `k3s-default` -- and this
# project's cluster is neither, so without these the load targets fail
# with `no nodes found for cluster "kind"` after building every image
# successfully. That cost Stories 8.5 and 8.6 a hand-run
# `kind load docker-image ... --name cloudbench` each, and AGENTS.md
# names `make load-images-kind` as the prerequisite for *any*
# live-cluster verification, so every story's live check hit it.
# Override for a differently-named cluster:
#   make load-images-kind KIND_CLUSTER=other
KIND_CLUSTER ?= cloudbench
K3D_CLUSTER  ?= cloudbench

.PHONY: build-images
build-images: ## Build the service images
	@for svc in $(SERVICES); do \
		echo "building cloudbench/$$svc:$(IMAGE_TAG)"; \
		docker build --build-arg SERVICE=$$svc -t cloudbench/$$svc:$(IMAGE_TAG) -f Dockerfile . || exit 1; \
	done
	@echo "building cloudbench/fault-daemon:$(IMAGE_TAG)"
	@docker build -t cloudbench/fault-daemon:$(IMAGE_TAG) -f Dockerfile.fault-daemon . || exit 1

.PHONY: load-images-kind
load-images-kind: build-images ## Build the service images and load them into kind
	@for svc in $(SERVICES) fault-daemon; do \
		echo "loading cloudbench/$$svc:$(IMAGE_TAG) into kind cluster $(KIND_CLUSTER)"; \
		kind load docker-image cloudbench/$$svc:$(IMAGE_TAG) --name $(KIND_CLUSTER) || exit 1; \
	done

.PHONY: load-images-k3d
load-images-k3d: build-images
	@for svc in $(SERVICES) fault-daemon; do \
		echo "loading cloudbench/$$svc:$(IMAGE_TAG) into k3d cluster $(K3D_CLUSTER)"; \
		k3d image import cloudbench/$$svc:$(IMAGE_TAG) --cluster $(K3D_CLUSTER) || exit 1; \
	done

# ---------------------------------------------------------------------------
# Calibration images (Story 6, spec-autoscaler-readiness, CAP-8): three
# non-Go ports of `catalog` in Java, Node and Python, used to measure real
# runtime startup behaviour before any warm-up preset ships.
#
# They are deliberately NOT in SERVICES above. SERVICES feeds the shared
# Go Dockerfile with --build-arg SERVICE=<cmd/...>, which none of these
# are; each has its own Dockerfile and its own build context under
# calibration/, and `make build-images` stays exactly what it was so the
# default install cannot pick a ported image up by accident.
#
# Deploy one with an image override on the shipped chart -- no new
# template and no new value:
#   helm upgrade --install ... --set catalog.image.repository=cloudbench/catalog-java

CALIBRATION_RUNTIMES := java node python

.PHONY: build-calibration-images
build-calibration-images:
	@for rt in $(CALIBRATION_RUNTIMES); do \
		echo "building cloudbench/catalog-$$rt:$(IMAGE_TAG)"; \
		docker build -t cloudbench/catalog-$$rt:$(IMAGE_TAG) calibration/catalog-$$rt || exit 1; \
	done

.PHONY: load-calibration-images-kind
load-calibration-images-kind: build-calibration-images
	@for rt in $(CALIBRATION_RUNTIMES); do \
		echo "loading cloudbench/catalog-$$rt:$(IMAGE_TAG) into kind cluster $(KIND_CLUSTER)"; \
		kind load docker-image cloudbench/catalog-$$rt:$(IMAGE_TAG) --name $(KIND_CLUSTER) || exit 1; \
	done

.PHONY: load-calibration-images-k3d
load-calibration-images-k3d: build-calibration-images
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

.PHONY: setup install reset delete wait-metrics help

setup: ## Create the kind cluster, load the images and install the chart
	@command -v kind >/dev/null 2>&1 || { echo "setup: kind not found"; exit 1; }
	@if kind get clusters 2>/dev/null | grep -qx '$(KIND_CLUSTER)'; then \
		echo "Cluster '$(KIND_CLUSTER)' already exists, leaving it alone"; \
	else \
		kind create cluster --name $(KIND_CLUSTER) --image $(KIND_NODE_IMAGE) || exit 1; \
	fi
	@$(MAKE) load-images-kind
	@$(MAKE) install

install: ## Install or upgrade the chart on the current cluster
	helm upgrade --install $(RELEASE) $(CHART) --namespace $(NAMESPACE) --create-namespace
	kubectl -n $(NAMESPACE) rollout status deploy --timeout=5m
	@$(MAKE) wait-metrics

reset: ## Remove the chart and namespace, then install again (keeps the cluster)
	-helm uninstall $(RELEASE) --namespace $(NAMESPACE)
	-kubectl delete namespace $(NAMESPACE) --wait=true
	@$(MAKE) install

delete: ## Delete the kind cluster
	kind delete cluster --name $(KIND_CLUSTER)

# An HPA with no metrics reports <unknown> and never scales, which looks
# exactly like an autoscaler that chose to do nothing. Gate runs on this.
wait-metrics:
	@echo "Waiting for metrics-server to serve..."
	@for i in $$(seq 1 30); do \
		kubectl top pods -n $(NAMESPACE) >/dev/null 2>&1 && { echo "metrics-server serving"; exit 0; }; \
		sleep 5; \
	done; \
	echo "metrics-server not serving after 150s -- do not start a measured run"; exit 1

help: ## Show available commands
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "%-20s %s\n", $$1, $$2}'

# ---------------------------------------------------------------------------
# Go verification gate (AGENTS.md "Running and verifying"). No CI exists, so
# these targets are the whole gate -- `make verify` runs everything a change
# must pass before it is called done.
#
# `test` deliberately never passes -short. Five tests skip under it, and they
# include CAP-7's and CAP-8's only lower-bound throughput assertions
# (TestGenerator_ReachesRequestedRateAboveTickerCeiling,
# TestGenerator_HoldsRateBelowOldCeiling, TestSustainedLoad_*,
# TestScaleUpReachesNewBackendWithinLifetime,
# TestGenerator_AchievedRateMeasuresOnlyTheCurrentRateWindow); everything
# left asserts upper bounds only, so a regression back to the pre-Story-7.7
# ~1000 req/s ticker ceiling would pass a short run clean. Use `make test`
# rather than `go test -short ./...` when you want the real signal.
# (epic-7 retro item 48 / finding A49.)

GO_PKGS ?= ./...

.PHONY: verify
verify: build vet fmt-check test check-calibration check-trace-replay check-probe check-conformance ## Run the full gate: build, vet, fmt, go test and the Python suites

# The calibration analysis tools decide what ships: check-run.py decides
# which runs are measurements, runs/citable.txt lists the ones that passed,
# and derive-preset.py turns those into the ramp tables three Helm presets
# carry. They are Python, so `go test` never saw them, and they had no test
# of any kind until a late review of Story 8.7 found a crash on 16 of the 48
# retained runs and two tools disagreeing by 535s about the same run. The
# suite runs off the committed artifacts in about a second.
#
# Skipped, loudly, when python3 is absent rather than failing the Go gate on
# a missing interpreter.
.PHONY: check-calibration
check-calibration:
	@command -v python3 >/dev/null 2>&1 || { echo "check-calibration: python3 not found, SKIPPED (the calibration tools are unverified in this run)"; exit 0; }
	cd calibration && python3 test_calibration.py

# The trace-replay tools decide what CAP-9's check SAYS: gen-trace.py
# decides which stages are controls and which of the generator's two
# documented floors each sits below, and analyse-run.py decides which
# figures may be quoted, which are marked unreliable, and whether the
# request path carried the trace at all (its served-load rule is
# check-run.py's rule 6 applied to a replay). They are Python, so `go
# test` never sees them, and Story 8.7's identical gap is why
# check-calibration above exists. The suite builds its fixtures in a
# tempdir and runs in about a second.
#
# Skipped, loudly, when python3 is absent -- same treatment, same reason.
.PHONY: check-trace-replay
check-trace-replay:
	@command -v python3 >/dev/null 2>&1 || { echo "check-trace-replay: python3 not found, SKIPPED (the trace-replay tools are unverified in this run)"; exit 0; }
	cd trace-replay && python3 test_trace_replay.py

# The probe tool decides what paper 1's figure F4 may QUOTE: analyse-probe.py
# decides which probe runs are measurements, which repeats are excluded and
# why, and whether the two arms were comparable at all -- and a figure whose
# arms differ in more than the preset is not evidence for anything section 6
# claims. It is Python, so `go test` never sees it, and it is the third tool
# in this repo to be in that position: check-calibration and
# check-trace-replay above both exist because the first two shipped
# untested. Its fixtures are synthesised in a tempdir, so the suite needs no
# cluster run and takes under a second.
#
# Skipped, loudly, when python3 is absent -- same treatment, same reason.
.PHONY: check-probe
check-probe:
	@command -v python3 >/dev/null 2>&1 || { echo "check-probe: python3 not found, SKIPPED (the probe tools are unverified in this run)"; exit 0; }
	cd probe && python3 test_probe.py && python3 test_render_f4.py

# analyse-e1.py decides what the E1 conformance run may claim in paper 1's
# table T1 -- one row per CloudBench interface, and a row with no positive
# evidence is UNPROVEN rather than a pass. Same reason as check-probe: a
# grader that passes everything is indistinguishable from no grader, and
# two of its fixtures are failures this project actually hit (a stale
# Metadata copy served for hours after the ConfigMap moved, and a scale()
# correctly refused autoscaler_owned being mistakable for a broken
# interface).
#
# Skipped, loudly, when python3 is absent.
.PHONY: check-conformance
check-conformance:
	@command -v python3 >/dev/null 2>&1 || { echo "check-conformance: python3 not found, SKIPPED (the E1 tools are unverified in this run)"; exit 0; }
	cd conformance && python3 test_e1.py

.PHONY: build
build:
	go build $(GO_PKGS)

.PHONY: vet
vet:
	go vet $(GO_PKGS)

.PHONY: fmt-check
fmt-check:
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then \
		echo "gofmt -l reports unformatted files:"; echo "$$unformatted"; exit 1; \
	fi

.PHONY: test
test: ## Run the Go tests (never -short)
	go test $(GO_PKGS)

# Required by AGENTS.md for any change touching goroutines, channels or
# mutexes -- this repo's history has two bugs only -race plus a stress test
# caught.
.PHONY: test-race
test-race: ## Run the Go tests under -race
	go test -race $(GO_PKGS)
