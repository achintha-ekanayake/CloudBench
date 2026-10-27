package cloudbench.calibration.catalog;

import io.prometheus.client.CollectorRegistry;
import io.prometheus.client.exporter.common.TextFormat;
import org.springframework.http.HttpHeaders;
import org.springframework.http.HttpStatus;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.RestController;

import java.io.IOException;
import java.io.StringWriter;
import java.sql.SQLException;
import java.util.Optional;

/**
 * The whole observable HTTP surface: the one domain route plus the three
 * probe/scrape siblings, with the same status codes, bodies and headers
 * as internal/domain/catalog and cmd/catalog's withProbes.
 */
@RestController
final class CatalogController {

    private static final String JSON = "application/json";
    private static final String TEXT = "text/plain; charset=utf-8";

    private final ProductStore store;
    private final RedisCache cache;

    CatalogController(ProductStore store, RedisCache cache) {
        this.store = store;
        this.cache = cache;
    }

    /**
     * internal/domain/catalog.handleGet: Redis first, Postgres only on a
     * miss (AD-7), the cache populated before responding, and a populate
     * failure deliberately not failing the request.
     */
    @GetMapping("/catalog/{id}")
    ResponseEntity<String> product(@PathVariable("id") String id) {
        String key = Contract.cacheKey(id);

        String cached;
        try {
            cached = cache.get(key);
        } catch (RuntimeException e) {
            // Postgres is not consulted: the read-through order is part of
            // the contract, not an optimisation.
            return error(HttpStatus.INTERNAL_SERVER_ERROR, "cache read failed: " + Startup.message(e));
        }
        if (cached != null) {
            // The cached string is returned verbatim, not re-encoded.
            return ResponseEntity.ok()
                    .header(HttpHeaders.CONTENT_TYPE, JSON)
                    .header("X-Cache", "hit")
                    .body(cached);
        }

        Optional<ProductStore.Product> found;
        try {
            found = store.find(id);
        } catch (SQLException | RuntimeException e) {
            return error(HttpStatus.INTERNAL_SERVER_ERROR, "store read failed: " + Startup.message(e));
        }
        if (found.isEmpty()) {
            return error(HttpStatus.NOT_FOUND, "product \"" + id + "\" not found");
        }

        ProductStore.Product product = found.get();
        String encoded = Json.product(product.id(), product.name(), product.priceCents());

        try {
            cache.set(key, encoded);
        } catch (RuntimeException e) {
            System.err.println(Contract.PROG + ": populate cache for " + key + ": " + Startup.message(e));
        }

        return ResponseEntity.ok()
                .header(HttpHeaders.CONTENT_TYPE, JSON)
                .header("X-Cache", "miss")
                .body(encoded);
    }

    /**
     * Liveness only: "the process is up", no dependency checks and no
     * derived health judgement (AD-16).
     */
    @GetMapping("/healthz")
    ResponseEntity<String> healthz() {
        return ResponseEntity.ok().header(HttpHeaders.CONTENT_TYPE, JSON).body("{\"status\":\"ok\"}\n");
    }

    /**
     * Pings both dependencies, Postgres first, and reports 503 naming the
     * one that failed -- so Kubernetes pulls this pod out of the Service's
     * endpoints without restarting a process that is not broken.
     */
    @GetMapping("/readyz")
    ResponseEntity<String> readyz() {
        try {
            store.ping();
        } catch (SQLException | RuntimeException e) {
            return text(HttpStatus.SERVICE_UNAVAILABLE, "postgres not reachable: " + Startup.message(e) + "\n");
        }
        try {
            cache.ping();
        } catch (RuntimeException e) {
            return text(HttpStatus.SERVICE_UNAVAILABLE, "redis not reachable: " + Startup.message(e) + "\n");
        }
        return text(HttpStatus.OK, "ready");
    }

    /**
     * The classic text exposition client_golang's promhttp handler serves,
     * written from the Prometheus Java client's default registry -- the
     * same registry Metrics' families and the JVM/process exports are
     * registered in.
     */
    @GetMapping("/metrics")
    ResponseEntity<String> metrics() throws IOException {
        StringWriter writer = new StringWriter();
        TextFormat.write004(writer, CollectorRegistry.defaultRegistry.metricFamilySamples());
        return ResponseEntity.ok()
                .header(HttpHeaders.CONTENT_TYPE, TextFormat.CONTENT_TYPE_004)
                .body(writer.toString());
    }

    private static ResponseEntity<String> error(HttpStatus status, String message) {
        return ResponseEntity.status(status).header(HttpHeaders.CONTENT_TYPE, JSON).body(Json.error(message));
    }

    private static ResponseEntity<String> text(HttpStatus status, String body) {
        return ResponseEntity.status(status).header(HttpHeaders.CONTENT_TYPE, TEXT).body(body);
    }
}
