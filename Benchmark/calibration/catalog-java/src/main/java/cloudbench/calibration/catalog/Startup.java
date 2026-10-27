package cloudbench.calibration.catalog;

/**
 * internal/startup.Retry: each startup step gets its own independent 30s
 * budget with a 1s pause between attempts, so a slow schema prepare
 * cannot starve the seed of its own chance to succeed, and a dependency
 * that is merely still starting does not need this container to be
 * crash-looped before it can win that race.
 */
final class Startup {

    interface Step {
        void run() throws Exception;
    }

    static void retry(String what, Step step) throws StartupException {
        long deadlineNanos = System.nanoTime() + Contract.STEP_TIMEOUT_MS * 1_000_000L;
        Exception lastError = null;
        while (true) {
            try {
                step.run();
                return;
            } catch (Exception e) {
                lastError = e;
            }
            if (System.nanoTime() >= deadlineNanos) {
                throw new StartupException(what + ": not ready within " + (Contract.STEP_TIMEOUT_MS / 1000)
                        + "s: " + message(lastError));
            }
            try {
                Thread.sleep(Contract.RETRY_INTERVAL_MS);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                throw new StartupException(what + ": interrupted while retrying");
            }
        }
    }

    /**
     * Some JDBC and Jedis failures carry no message at all, which would
     * leave a 500 or a startup error naming the step but not the reason.
     * The class name is a poor message but never an empty one.
     */
    static String message(Throwable error) {
        if (error == null) {
            return "unknown error";
        }
        String message = error.getMessage();
        return (message == null || message.isEmpty()) ? error.getClass().getSimpleName() : message;
    }

    private Startup() {}
}
