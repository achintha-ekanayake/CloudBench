# Java (Spring Boot / Tomcat) calibration port of `catalog` (Story 6,
# spec-autoscaler-readiness). Built and loaded by Benchmark/Makefile's
# calibration targets as cloudbench/catalog-java:dev -- no registry, same
# kind/k3d load as the five Go images (AD-21).
#
# Build from THIS directory as the context:
#   docker build -t cloudbench/catalog-java:dev calibration/catalog-java
# Pinned to an exact patch tag, not a floating one: the runtime's own
# patch level is the largest single input to the startup behaviour Story
# 8.7 compares across runs, and a floating tag would silently change it
# between two runs of the same experiment. (This builder tag pins Maven
# exactly and the JDK to the temurin-21 line, which is all Maven's own
# tag scheme offers; the measured JVM is the runtime stage below, and
# that one is pinned to the patch.)
FROM maven:3.9.16-eclipse-temurin-21 AS build
WORKDIR /src

# The POM alone first, so a source-only change does not re-resolve every
# dependency.
COPY pom.xml ./
RUN mvn -B -q -Dmaven.test.skip=true dependency:go-offline

COPY src ./src
RUN mvn -B -q -Dmaven.test.skip=true package

FROM eclipse-temurin:21.0.12.1_1-jre
WORKDIR /app
COPY --from=build /src/target/catalog-java.jar /app/catalog.jar

# Matches the chart's pod securityContext (runAsUser/runAsGroup 65532),
# so the image runs as the same non-root identity with or without
# Kubernetes enforcing it.
USER 65532:65532

EXPOSE 8080

# -XX:-UsePerfData stops the JVM writing /tmp/hsperfdata_* -- that one
# file only. It does NOT make this image filesystem-free: Spring Boot's
# embedded Tomcat still needs a writable /tmp for its work directory, so
# this is the one port that does. See README.md "Writable paths" for what
# that costs (nothing, under the shipped chart) and what an operator who
# sets readOnlyRootFilesystem must add.
#
# MaxRAMPercentage is set because the JVM's own default heap sizing (a
# quarter of the container's memory limit) leaves ~64Mi of the chart's
# 256Mi limit for a Spring Boot context -- and the pod being OOM-killed
# or GC-thrashing is a startup behaviour of the deployment, not of the
# runtime Story 8.7 means to measure. Nothing else is tuned: no tiered-
# compilation, AppCDS or AOT flag, because the JIT's own warm-up IS the
# measurement subject.
ENTRYPOINT ["java", "-XX:-UsePerfData", "-XX:MaxRAMPercentage=75.0", "-jar", "/app/catalog.jar"]
