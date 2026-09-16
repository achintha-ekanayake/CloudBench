# Shared multi-stage build for every Go binary in this monorepo (AD-21).
# ARG SERVICE selects which cmd/<service> package to build, so the same
# Dockerfile serves control-plane and frontend today and catalog/checkout/
# orders once Epic 2 adds them, instead of one Dockerfile per service.
#
# Build with: docker build --build-arg SERVICE=<service> -t cloudbench/<service>:dev .

FROM golang:1.27 AS build
ARG SERVICE
WORKDIR /src

# Validated before anything else in the build: failing here costs nothing,
# whereas failing after COPY go.mod go.sum/go mod download would waste a
# full module download on a misconfigured build every time.
RUN test -n "$SERVICE" || (echo "SERVICE build-arg is required, e.g. --build-arg SERVICE=control-plane" >&2 && exit 1)

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/service ./cmd/${SERVICE}

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/service /service
USER nonroot:nonroot
ENTRYPOINT ["/service"]
