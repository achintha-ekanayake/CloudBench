package cloudbench.calibration.catalog;

import jakarta.servlet.FilterChain;
import jakarta.servlet.ServletException;
import jakarta.servlet.http.HttpFilter;
import jakarta.servlet.http.HttpServletRequest;
import jakarta.servlet.http.HttpServletResponse;

import java.io.IOException;
import java.util.Set;

/**
 * internal/metricsmw, as a servlet filter: offered incremented at request
 * start, duration observed for every request, served incremented only for
 * a 2xx/3xx, and the probe/scrape surface excluded entirely.
 *
 * <p>Excluding the probes is not a detail -- counting them would make
 * {@code /metrics} measure its own scrapes and would put probe traffic
 * into the served and offered rates the benchmark scores.
 *
 * <p>The route label is the matched pattern string, never the raw request
 * path: an unmatched request is labeled {@code unmatched}, which is
 * metricsmw's own rule and what keeps label cardinality bounded.
 */
final class MetricsFilter extends HttpFilter {

    private static final long serialVersionUID = 1L;

    static final Set<String> PROBE_PATHS = Set.of("/healthz", "/readyz", "/metrics");

    @Override
    protected void doFilter(HttpServletRequest request, HttpServletResponse response, FilterChain chain)
            throws IOException, ServletException {
        String path = request.getRequestURI();
        if (PROBE_PATHS.contains(path)) {
            chain.doFilter(request, response);
            return;
        }

        String route = isDomainRoute(request.getMethod(), path) ? Contract.DOMAIN_ROUTE : "unmatched";
        Metrics.OFFERED.labels(Contract.SERVICE, route).inc();
        long startedNanos = System.nanoTime();
        try {
            chain.doFilter(request, response);
        } finally {
            Metrics.DURATION.labels(Contract.SERVICE, route)
                    .observe((System.nanoTime() - startedNanos) / 1_000_000_000.0);
            int status = response.getStatus();
            if (status >= 200 && status < 400) {
                Metrics.SERVED.labels(Contract.SERVICE, route).inc();
            }
        }
    }

    /**
     * Mirrors Go's {@code GET /catalog/{id}} pattern: GET only, and the
     * wildcard is exactly one non-empty path segment.
     */
    private static boolean isDomainRoute(String method, String path) {
        if (!"GET".equals(method) || !path.startsWith("/catalog/")) {
            return false;
        }
        String id = path.substring("/catalog/".length());
        return !id.isEmpty() && !id.contains("/");
    }
}
