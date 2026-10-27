package cloudbench.calibration.catalog;

import javax.sql.DataSource;
import java.sql.Connection;
import java.sql.PreparedStatement;
import java.sql.ResultSet;
import java.sql.SQLException;
import java.sql.Statement;
import java.util.Optional;

/**
 * catalog's own Postgres instance (AD-8), over plain JDBC: the same
 * schema, the same seed row, the same "already exists" tolerance and the
 * same single-row read as cmd/catalog's pgProductStore.
 */
final class ProductStore {

    /** Postgres duplicate_table / unique_violation, as cmd/catalog's ignoreAlreadyExists lists them. */
    private static final String DUPLICATE_TABLE = "42P07";
    private static final String UNIQUE_VIOLATION = "23505";

    private final DataSource dataSource;

    ProductStore(DataSource dataSource) {
        this.dataSource = dataSource;
    }

    /**
     * Idempotent: catalog runs with more than one replica, so two pods can
     * race this same startup SQL. CREATE TABLE IF NOT EXISTS usually
     * absorbs that on its own, but the losing side of a genuine race can
     * still surface duplicate_table, which is tolerated as a no-op.
     */
    void ensureSchema() throws SQLException {
        try (Connection connection = dataSource.getConnection();
             Statement statement = connection.createStatement()) {
            statement.execute("""
                    CREATE TABLE IF NOT EXISTS products (
                            id TEXT PRIMARY KEY,
                            name TEXT NOT NULL,
                            price_cents BIGINT NOT NULL
                    )""");
        } catch (SQLException e) {
            if (!isAlreadyExists(e)) {
                throw e;
            }
        }
    }

    /** Idempotent for the same reason, via ON CONFLICT DO NOTHING. */
    void seed() throws SQLException {
        try (Connection connection = dataSource.getConnection();
             PreparedStatement statement = connection.prepareStatement(
                     "INSERT INTO products (id, name, price_cents) VALUES (?, ?, ?) ON CONFLICT (id) DO NOTHING")) {
            statement.setString(1, Contract.DEFAULT_PRODUCT_ID);
            statement.setString(2, Contract.SEED_PRODUCT_NAME);
            statement.setLong(3, Contract.SEED_PRODUCT_PRICE_CENTS);
            statement.executeUpdate();
        } catch (SQLException e) {
            if (!isAlreadyExists(e)) {
                throw e;
            }
        }
    }

    Optional<Product> find(String id) throws SQLException {
        try (Connection connection = dataSource.getConnection();
             PreparedStatement statement = connection.prepareStatement(
                     "SELECT id, name, price_cents FROM products WHERE id = ?")) {
            statement.setString(1, id);
            try (ResultSet rows = statement.executeQuery()) {
                if (!rows.next()) {
                    return Optional.empty();
                }
                return Optional.of(new Product(rows.getString(1), rows.getString(2), rows.getLong(3)));
            }
        }
    }

    /** The readiness ping, bounded by its own query timeout. */
    void ping() throws SQLException {
        try (Connection connection = dataSource.getConnection();
             Statement statement = connection.createStatement()) {
            statement.setQueryTimeout(Contract.READINESS_TIMEOUT_MS / 1000);
            statement.execute("SELECT 1");
        }
    }

    private static boolean isAlreadyExists(SQLException e) {
        String state = e.getSQLState();
        return DUPLICATE_TABLE.equals(state) || UNIQUE_VIOLATION.equals(state);
    }

    /** internal/domain/catalog.Product. */
    record Product(String id, String name, long priceCents) {}
}
