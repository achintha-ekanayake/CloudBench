package cloudbench.calibration.catalog;

import io.prometheus.client.Counter;
import io.prometheus.client.Histogram;
import io.prometheus.client.CollectorRegistry;
import io.prometheus.client.hotspot.DefaultExports;

/**
 * The three AD-4 metric families, with the same names, help text, label
 * names, types and histogram bucket boundaries as internal/metricsmw --
 * plus the Prometheus Java client's JVM/process exports, which is where
 * {@code process_cpu_seconds_total} comes from.
 *
 * <p>That last series is not optional decoration:
 * internal/scaleout.parseScrape rejects a scrape without it, so a pod
 * missing it would never leave {@code ready-warming}. Its presence is
 * asserted once at startup rather than discovered as a stuck
 * measurement.
 */
final class Metrics {

    static final String PROCESS_CPU_METRIC = "process_cpu_seconds_total";

    static final Counter OFFERED = Counter.build()
            .name("cloudbench_requests_offered_total")
            .help("Total number of requests offered to a domain service, labeled by service and route.")
            .labelNames("service", "route")
            .register();

    static final Counter SERVED = Counter.build()
            .name("cloudbench_requests_served_total")
            .help("Total number of requests a domain service served successfully (2xx/3xx only), labeled by service and route.")
            .labelNames("service", "route")
            .register();

    static final Histogram DURATION = Histogram.build()
            .name("cloudbench_request_duration_seconds")
            .help("Observed request duration in seconds for a domain service, labeled by service and route.")
            .labelNames("service", "route")
            .buckets(Contract.BUCKETS)
            .register();

    static {
        // StandardExports (inside DefaultExports) is what publishes
        // process_cpu_seconds_total on Linux; the JVM exports come with
        // it and are harmless extra series.
        DefaultExports.initialize();
    }

    /** Fails fast if the process CPU series the recorder needs is absent. */
    static void assertProcessCpuExported() throws StartupException {
        if (CollectorRegistry.defaultRegistry.getSampleValue(PROCESS_CPU_METRIC) == null) {
            throw new StartupException(PROCESS_CPU_METRIC + " is not exported by the Prometheus client's"
                    + " default JVM/process exports on this platform; the scale-out delay recorder cannot"
                    + " judge this pod without it");
        }
    }

    private Metrics() {}
}
