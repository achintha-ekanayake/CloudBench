# Node calibration port of `catalog` (Story 6, spec-autoscaler-readiness).
# Built and loaded by Benchmark/Makefile's calibration targets as
# cloudbench/catalog-node:dev -- no registry, same kind/k3d load as the
# five Go images (AD-21).
#
# Build from THIS directory as the context:
#   docker build -t cloudbench/catalog-node:dev calibration/catalog-node
# Pinned to an exact patch tag, not a floating one: the runtime's own
# patch level is the largest single input to the startup behaviour Story
# 8.7 compares across runs, and a floating tag would silently change it
# between two runs of the same experiment -- the same reason the lockfile
# is committed and installed with `npm ci`.
FROM node:24.22.1-slim

WORKDIR /app

# npm ci (not install) so the image's dependency set is exactly the
# committed lockfile's: a calibration subject whose dependency versions
# drift between runs is not a controlled measurement.
COPY package.json package-lock.json ./
RUN npm ci --omit=dev && npm cache clean --force

COPY index.js ./

# Matches the chart's pod securityContext (runAsUser/runAsGroup 65532),
# so the image runs as the same non-root identity with or without
# Kubernetes enforcing it. Nothing under /app is written at runtime.
USER 65532:65532

EXPOSE 8080

# No cluster module and no process manager: one process per pod, so
# /metrics and process_cpu_seconds_total describe the whole pod
# (README.md "One process per pod").
ENTRYPOINT ["node", "/app/index.js"]
