package cloudbench.calibration.catalog;

import redis.clients.jedis.Jedis;
import redis.clients.jedis.JedisPool;

/**
 * catalog's cache dependency (AD-7), over Jedis. Three operations, the
 * same three the Go service's CacheStore seam has: a GET that reports a
 * miss as {@code null}, a SET with no expiry, and a PING for readiness.
 *
 * <p>Nothing here swallows a connection failure: the handler turns it
 * into the Go service's own 500 {@code cache read failed} body, and the
 * read-through order (cache first, Postgres only on a miss) means
 * Postgres is never consulted when this fails.
 */
final class RedisCache {

    private final JedisPool pool;

    RedisCache(JedisPool pool) {
        this.pool = pool;
    }

    /** Returns null when nothing is cached under key (the Go ErrCacheMiss case). */
    String get(String key) {
        try (Jedis jedis = pool.getResource()) {
            return jedis.get(key);
        }
    }

    /** No expiry, as in the Go service's Set. */
    void set(String key, String value) {
        try (Jedis jedis = pool.getResource()) {
            jedis.set(key, value);
        }
    }

    void ping() {
        try (Jedis jedis = pool.getResource()) {
            jedis.ping();
        }
    }
}
