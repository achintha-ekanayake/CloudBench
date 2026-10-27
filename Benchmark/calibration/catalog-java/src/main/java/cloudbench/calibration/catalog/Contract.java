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
     * client_golang's 11 default bucket boundaries, pinned so quantiles
     * are comparable across the four runtimes.
     */
    static final double[] BUCKETS = {0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10};

    /** internal/domain/catalog.CacheKey. */
    static String cacheKey(String productId) {
        return "catalog:product:" + productId;
    }

    private Contract() {}
}
