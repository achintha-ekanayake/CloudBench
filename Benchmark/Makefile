# Local kind/k3d image build+load pipeline (AD-11, AD-21). No registry is
# used: images are tagged cloudbench/<service>:dev and loaded straight into
# the target cluster.

IMAGE_TAG ?= dev
SERVICES  := control-plane frontend catalog checkout orders

.PHONY: build-images
build-images:
	@for svc in $(SERVICES); do \
		echo "building cloudbench/$$svc:$(IMAGE_TAG)"; \
		docker build --build-arg SERVICE=$$svc -t cloudbench/$$svc:$(IMAGE_TAG) -f Dockerfile . || exit 1; \
	done
	@echo "building cloudbench/fault-daemon:$(IMAGE_TAG)"
	@docker build -t cloudbench/fault-daemon:$(IMAGE_TAG) -f Dockerfile.fault-daemon . || exit 1

.PHONY: load-images-kind
load-images-kind: build-images
	@for svc in $(SERVICES) fault-daemon; do \
		echo "loading cloudbench/$$svc:$(IMAGE_TAG) into kind"; \
		kind load docker-image cloudbench/$$svc:$(IMAGE_TAG) || exit 1; \
	done

.PHONY: load-images-k3d
load-images-k3d: build-images
	@for svc in $(SERVICES) fault-daemon; do \
		echo "loading cloudbench/$$svc:$(IMAGE_TAG) into k3d"; \
		k3d image import cloudbench/$$svc:$(IMAGE_TAG) || exit 1; \
	done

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
verify: build vet fmt-check test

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
test:
	go test $(GO_PKGS)

# Required by AGENTS.md for any change touching goroutines, channels or
# mutexes -- this repo's history has two bugs only -race plus a stress test
# caught.
.PHONY: test-race
test-race:
	go test -race $(GO_PKGS)
