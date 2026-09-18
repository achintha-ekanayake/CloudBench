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
