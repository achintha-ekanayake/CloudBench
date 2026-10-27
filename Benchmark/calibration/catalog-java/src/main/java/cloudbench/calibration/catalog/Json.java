package cloudbench.calibration.catalog;

/**
 * Just enough JSON writing to reproduce the Go service's response bodies
 * byte for byte, including Go's encoder's HTML escaping of {@code <},
 * {@code >} and {@code &} -- an error body carrying a product id is the
 * one place a caller-supplied string reaches the output, and a reviewer
 * comparing the two runtimes' bodies should see no difference.
 *
 * <p>Jackson is on the classpath (it comes with spring-boot-starter-web)
 * and is deliberately not used for these: it neither escapes the HTML
 * characters the same way nor guarantees the field order the Go struct
 * fixes.
 *
 * <p>Not covered, because no CloudBench id or message contains them:
 * Go's additional escaping of U+2028/U+2029.
 */
final class Json {

    /** {@code {"error":"<message>"}} with json.Encoder's trailing newline. */
    static String error(String message) {
        return "{\"error\":\"" + escape(message) + "\"}\n";
    }

    /** The Product struct's own field order: id, name, price_cents. */
    static String product(String id, String name, long priceCents) {
        return "{\"id\":\"" + escape(id) + "\",\"name\":\"" + escape(name)
                + "\",\"price_cents\":" + priceCents + "}";
    }

    static String escape(String raw) {
        StringBuilder out = new StringBuilder(raw.length() + 8);
        for (int i = 0; i < raw.length(); i++) {
            char c = raw.charAt(i);
            switch (c) {
                case '"' -> out.append("\\\"");
                case '\\' -> out.append("\\\\");
                case '\n' -> out.append("\\n");
                case '\r' -> out.append("\\r");
                case '\t' -> out.append("\\t");
                case '<' -> out.append("\\u003c");
                case '>' -> out.append("\\u003e");
                case '&' -> out.append("\\u0026");
                default -> {
                    if (c < 0x20) {
                        out.append(String.format("\\u%04x", (int) c));
                    } else {
                        out.append(c);
                    }
                }
            }
        }
        return out.toString();
    }

    private Json() {}
}
