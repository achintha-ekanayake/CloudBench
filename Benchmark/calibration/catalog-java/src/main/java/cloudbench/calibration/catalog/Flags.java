package cloudbench.calibration.catalog;

import java.util.LinkedHashMap;
import java.util.Map;

/**
 * The command-line surface, parsed by hand.
 *
 * <p>Two things make hand-parsing non-negotiable here. The chart renders
 * every flag in the space-separated {@code --flag value} form, which
 * Spring Boot's own relaxed binding (which expects {@code --flag=value})
 * does not see -- so leaving the arguments to Spring would silently
 * default every one of them. And {@code --warmup-config} must be
 * *rejected*, which no binding mechanism does for free: a calibration
 * subject that accepted a dial config and ignored it would make Story 8.7
 * measure a curve that was never applied.
 */
record Flags(String host, int port, String redisHost, int redisPort,
             String postgresHost, String postgresPort, String postgresUser, String postgresDb) {

    private static final Map<String, String> DEFAULTS = new LinkedHashMap<>();

    static {
        DEFAULTS.put("--addr", ":8080");
        DEFAULTS.put("--redis-addr", "redis:6379");
        DEFAULTS.put("--postgres-host", "postgres-catalog");
        DEFAULTS.put("--postgres-port", "5432");
        DEFAULTS.put("--postgres-user", "cloudbench");
        DEFAULTS.put("--postgres-db", "catalog");
    }

    static Flags parse(String[] args) throws StartupException {
        Map<String, String> flags = new LinkedHashMap<>(DEFAULTS);
        for (int i = 0; i < args.length; i++) {
            String arg = args[i];
            // Matches `--warmup-config value` and `--warmup-config=value`
            // alike: the whole point is that no spelling of it can be
            // ignored.
            if (arg.equals("--warmup-config") || arg.startsWith("--warmup-config=")) {
                throw new StartupException("--warmup-config is not supported by the " + Contract.RUNTIME
                        + " calibration port of catalog: the warm-up dial exists only in the Go cmd/catalog,"
                        + " and these ports are measured on their own real startup behaviour"
                        + " (spec-autoscaler-readiness Story 6 / sprint 8.6)."
                        + " Deploy this image with catalog.warmup.enabled=false.");
            }
            if (!flags.containsKey(arg)) {
                throw new StartupException("unknown argument \"" + arg + "\" (flags take the form \"--flag value\")");
            }
            if (i + 1 >= args.length) {
                throw new StartupException("flag " + arg + " needs a value");
            }
            flags.put(arg, args[++i]);
        }

        HostPort listen = splitAddr(flags.get("--addr"), "--addr");
        HostPort redis = splitAddr(flags.get("--redis-addr"), "--redis-addr");
        return new Flags(listen.host(), listen.port(), redis.host().isEmpty() ? "localhost" : redis.host(),
                redis.port(), flags.get("--postgres-host"), flags.get("--postgres-port"),
                flags.get("--postgres-user"), flags.get("--postgres-db"));
    }

    private record HostPort(String host, int port) {}

    /** Splits Go's {@code host:port} / {@code :port} address form. */
    private static HostPort splitAddr(String addr, String flag) throws StartupException {
        int separator = addr.lastIndexOf(':');
        if (separator < 0) {
            throw new StartupException(flag + " \"" + addr + "\" must be in host:port form");
        }
        int port;
        try {
            port = Integer.parseInt(addr.substring(separator + 1));
        } catch (NumberFormatException e) {
            throw new StartupException(flag + " \"" + addr + "\" has no valid port");
        }
        if (port <= 0) {
            throw new StartupException(flag + " \"" + addr + "\" has no valid port");
        }
        return new HostPort(addr.substring(0, separator), port);
    }
}
