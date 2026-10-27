# Python calibration port of `catalog` (Story 6, spec-autoscaler-
# readiness), and Story 8.7's no-JIT control. Built and loaded by
# Benchmark/Makefile's calibration targets as cloudbench/catalog-python:dev
# -- no registry, same kind/k3d load as the five Go images (AD-21).
#
# Build from THIS directory as the context:
#   docker build -t cloudbench/catalog-python:dev calibration/catalog-python
# Pinned to an exact patch tag, not a floating one: the runtime's own
# patch level is the largest single input to the startup behaviour Story
# 8.7 compares across runs, and a floating tag would silently change it
# between two runs of the same experiment -- the same reason
# requirements.txt pins its transitives.
FROM python:3.14.10-slim

WORKDIR /app

# psycopg[binary]'s wheel carries libpq, so no build toolchain and no
# system libpq are needed in the image.
COPY requirements.txt ./
RUN pip install --no-cache-dir -r requirements.txt

COPY app.py ./

# No .pyc is written at runtime, so the image needs no writable
# filesystem. Note what this does and does not mean for startup cost:
# pip already byte-compiled site-packages during the install above, so
# the dependencies load from their cached .pyc; only app.py itself is
# compiled on each start. That is deliberate -- the dependency set is
# identical on every run either way, and leaving it precompiled is the
# same state a normal deployment of this image is in.
ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1

# Matches the chart's pod securityContext (runAsUser/runAsGroup 65532),
# so the image runs as the same non-root identity with or without
# Kubernetes enforcing it.
USER 65532:65532

EXPOSE 8080

# One process, one uvicorn worker: no gunicorn, no --workers, no reload.
# /metrics and process_cpu_seconds_total therefore describe the whole pod
# (README.md "One process per pod").
ENTRYPOINT ["python", "/app/app.py"]
