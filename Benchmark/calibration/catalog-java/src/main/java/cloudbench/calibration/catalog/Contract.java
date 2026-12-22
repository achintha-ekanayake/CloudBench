package cloudbench.calibration.catalog;

/**
 * The shared calibration contract, in one place: every value here is
 * copied from the Go `catalog` service and must stay identical across all
 * four runtimes (see the calibration tree's README.md).
 *
 * <p>Story 6, spec-autoscaler-readiness. Nothing here is a tuning choice;
 * each constant has a named source in the Go tree.
 */
final class Contract {
    /** The AD-4 {@code service} label value. */
    static final String SERVICE = "catalog";
    /** Named in the --warmup-config rejection so the operator sees which port refused. */
    static final String RUNTIME = "java";
    /** Prefix on every line this process logs to stdout/stderr. */
    static final String PROG = "catalog-java";

    /**
     * The AD-4 {@code route} label value for the one domain route. It is
     * the Go ServeMux pattern string verbatim, because metricsmw resolves
     * the label from that pattern and Prometheus and the scale-out delay
     * recorder both select on the value.
     */
    static final String DOMAIN_ROUTE = "GET /catalog/{id}";

    /** internal/domain/catalog.DefaultProductID and cmd/catalog's seed row. */
    static final String DEFAULT_PRODUCT_ID = "widget-1";
    static final String SEED_PRODUCT_NAME = "Widget";
    static final long SEED_PRODUCT_PRICE_CENTS = 1999L;

    /** internal/startup: one independent 30s budget per step, 1s between attempts. */
    static final long STEP_TIMEOUT_MS = 30_000L;
    static final long RETRY_INTERVAL_MS = 1_000L;

    /** cmd/catalog's readinessCheckTimeout. */
    static final int READINESS_TIMEOUT_MS = 2_000;

    /** cmd/catalog's shutdownTimeout. */
    static final int SHUTDOWN_TIMEOUT_SECONDS = 10;

    /**
     * internal/metricsmw's bucket boundaries, pinned so quantiles are
     * comparable across the four runtimes. The sub-millisecond half was
     * added by Story 10.1 (spec-calibration-records, 2026-12-22): the
     * previous eleven were client_golang's defaults, whose 5ms floor sat
     * ABOVE this service's whole latency distribution, so every runtime's
     * p95 interpolated to ~4.75ms whatever it did. Measured at the ratified
     * 200 req/s, catalog's mean is 0.1294ms. CHANGE ALL FOUR RUNTIMES AND
     * conformance.sh's EXPECTED_BUCKETS TOGETHER -- test_calibration.py's
     * HistogramBucketsAgreeAcrossEveryRuntime fails otherwise, which is how
     * the drift this comment used to permit was found.
     */
    static final double[] BUCKETS = {
        0.00005, 0.0001, 0.00025, 0.0005, 0.001, 0.0025,
        0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10
    };

    /** internal/domain/catalog.CacheKey. */
    static String cacheKey(String productId) {
        return "catalog:product:" + productId;
    }

    private Contract() {}
}
