package cloudbench.calibration.catalog;

/**
 * A fatal startup condition, reported on stderr as one line prefixed with
 * the program name and exited non-zero -- never a stack trace. The Go
 * service's {@code run()} returns errors the same way.
 */
final class StartupException extends Exception {
    private static final long serialVersionUID = 1L;

    StartupException(String message) {
        super(message);
    }
}
