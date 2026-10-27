package cloudbench.calibration.catalog;

import com.zaxxer.hikari.HikariConfig;
import com.zaxxer.hikari.HikariDataSource;
import jakarta.servlet.DispatcherType;
import org.springframework.boot.SpringApplication;
import org.springframework.boot.autoconfigure.SpringBootApplication;
import org.springframework.boot.web.servlet.FilterRegistrationBean;
import org.springframework.context.ApplicationContextInitializer;
import org.springframework.context.ConfigurableApplicationContext;
import org.springframework.context.annotation.Bean;
import org.springframework.core.Ordered;
import redis.clients.jedis.JedisPool;
import redis.clients.jedis.JedisPoolConfig;

import java.util.EnumSet;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * The Java (Spring Boot on Tomcat) calibration port of the Go `catalog`
 * domain service -- Story 6, spec-autoscaler-readiness, CAP-8, and the
 * JVM subject in Story 8.7's runtime comparison.
 *
 * <p>It is NOT part of the shipped benchmark. Everything observable is a
 * deliberate copy of cmd/catalog + internal/domain/catalog +
 * internal/metricsmw; see the calibration tree's README.md for the contract and
 * for what must never drift.
 *
 * <p>There is deliberately no warm-up dial -- the flag that configures one
 * is rejected in {@link Flags#parse} -- because a JVM's real startup and
 * JIT warm-up is the article this port exists to measure. A dial on a
 * calibration subject would measure the dial against itself.
 *
 * <p>One JVM per pod, one Tomcat: {@code /metrics} and
 * {@code process_cpu_seconds_total} therefore describe the whole pod,
 * which is what served-rate-per-CPU is computed from.
 */
@SpringBootApplication
public class CatalogApplication {

    public static void main(String[] args) {
        try {
            start(args);
        } catch (StartupException e) {
            // One line on stderr and a non-zero exit, like the Go
            // service's run() -- never a stack trace.
            System.err.println(Contract.PROG + ": " + e.getMessage());
            System.exit(1);
        }
    }

    private static void start(String[] args) throws StartupException {
        Flags flags = Flags.parse(args);
        Metrics.assertProcessCpuExported();

        // The password comes from the environment only (a Kubernetes
        // Secret), never a flag, so it never appears in this process's
        // argv or in the rendered pod spec.
        String password = System.getenv("POSTGRES_PASSWORD");
        if (password == null || password.isEmpty()) {
            throw new StartupException("POSTGRES_PASSWORD environment variable is required");
        }

        ProductStore store = new ProductStore(postgresPool(flags, password));
        // Each step gets its own independent budget, mirroring
        // cmd/catalog's two startup.Retry calls.
        Startup.retry(Contract.SERVICE + ": prepare postgres schema", store::ensureSchema);
        Startup.retry(Contract.SERVICE + ": seed product", store::seed);

        RedisCache cache = new RedisCache(redisPool(flags));

        SpringApplication application = new SpringApplication(CatalogApplication.class);
        application.setDefaultProperties(serverProperties(flags));
        // The two dependency clients are built before Spring starts and
        // handed in as singletons, so the controller can take them in its
        // constructor without any of Spring's own DataSource
        // auto-configuration (which would need its own property set, and
        // would be a second place the connection details live).
        application.addInitializers((ApplicationContextInitializer<ConfigurableApplicationContext>) context -> {
            context.getBeanFactory().registerSingleton("productStore", store);
            context.getBeanFactory().registerSingleton("redisCache", cache);
        });
        // Deliberately no args: Spring never sees this process's flags,
        // so there is exactly one parser for them (Flags) and no chance
        // of relaxed binding quietly interpreting one of them.
        application.run();
    }

    private static Map<String, Object> serverProperties(Flags flags) {
        Map<String, Object> properties = new LinkedHashMap<>();
        properties.put("server.port", flags.port());
        if (!flags.host().isEmpty()) {
            // An empty host means every interface, matching Go's ":8080".
            properties.put("server.address", flags.host());
        }
        properties.put("spring.main.banner-mode", "off");
        properties.put("server.shutdown", "graceful");
        properties.put("spring.lifecycle.timeout-per-shutdown-phase", Contract.SHUTDOWN_TIMEOUT_SECONDS + "s");
        return properties;
    }

    /**
     * Hikari over the Postgres JDBC driver. initializationFailTimeout is
     * -1 so constructing the pool neither connects nor fails when
     * postgres-catalog is still starting: pgxpool.New does not connect
     * either, and the startup retry chain is what owns that race.
     *
     * <p>connectionTimeout is the readiness budget rather than Hikari's
     * 30s default. Postgres is off this service's hot path -- after the
     * first cache miss every request is a Redis hit -- so a short
     * acquisition bound costs nothing under load and keeps /readyz
     * answering inside the probe's own window.
     */
    private static HikariDataSource postgresPool(Flags flags, String password) {
        HikariConfig config = new HikariConfig();
        config.setJdbcUrl("jdbc:postgresql://" + flags.postgresHost() + ":" + flags.postgresPort()
                + "/" + flags.postgresDb() + "?sslmode=disable");
        config.setUsername(flags.postgresUser());
        config.setPassword(password);
        config.setPoolName("catalog");
        config.setMaximumPoolSize(10);
        config.setMinimumIdle(1);
        config.setConnectionTimeout(Contract.READINESS_TIMEOUT_MS);
        config.setInitializationFailTimeout(-1);
        return new HikariDataSource(config);
    }

    /**
     * Jedis' own pool, sized for the hot path (every request after the
     * first is a cache hit) and bounded by the readiness budget so an
     * unreachable Redis fails a request fast instead of holding a Tomcat
     * thread. Construction connects nothing, so an unreachable Redis
     * fails /readyz rather than startup -- as with go-redis.
     */
    private static JedisPool redisPool(Flags flags) {
        JedisPoolConfig config = new JedisPoolConfig();
        config.setMaxTotal(64);
        config.setMaxIdle(16);
        config.setMinIdle(4);
        return new JedisPool(config, flags.redisHost(), flags.redisPort(), Contract.READINESS_TIMEOUT_MS);
    }

    /**
     * internal/metricsmw is middleware around the domain route; here it is
     * a filter in front of Tomcat's dispatcher, on REQUEST dispatches
     * only. The dispatcher-type restriction is load-bearing: Tomcat's
     * ERROR dispatch re-enters the chain, so including it would count one
     * failed request twice.
     */
    @Bean
    FilterRegistrationBean<MetricsFilter> metricsFilter() {
        FilterRegistrationBean<MetricsFilter> registration = new FilterRegistrationBean<>(new MetricsFilter());
        registration.addUrlPatterns("/*");
        registration.setDispatcherTypes(EnumSet.of(DispatcherType.REQUEST));
        registration.setOrder(Ordered.HIGHEST_PRECEDENCE);
        return registration;
    }
}
