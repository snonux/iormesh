package iormesh.agent.http;

import java.util.Collections;
import java.util.Map;
import java.util.WeakHashMap;

/**
 * A per-JVM id for each connection object an HTTP hook sees (decision
 * #70, task 9u4): 1, 2, 3 in the order the hooks first meet the objects,
 * 0 for none. The tracer counts a connection's requests by this id, so
 * the object must live exactly as long as one TCP connection: a Netty
 * Channel, the Socket of OkHttp or HttpURLConnection, the JDK
 * HttpServer's HttpConnection. A library object that can reconnect on a
 * new socket (Apache's connection) or that names no connection (a
 * servlet request, java.net.http) gets no id, and its requests keep the
 * tracer's strict rule (#62).
 *
 * Keyed weakly, by the hashCode/equals of the object, which none of
 * these classes override (a Netty Channel's are its unique id's), so a
 * closed connection frees its entry. One synchronized lookup per
 * recorded request: no syscall, and small beside the stack walk the
 * record already costs (measurement: docs/schema/java.md).
 */
final class ConnIds {
    private final Map<Object, Long> ids = Collections.synchronizedMap(new WeakHashMap<>());
    private long next;

    /** The id of connection, assigned at its first sight; 0 for null. */
    long of(Object connection) {
        if (connection == null) {
            return 0;
        }
        synchronized (ids) {
            Long id = ids.get(connection);
            if (id == null) {
                id = ++next;
                ids.put(connection, id);
            }
            return id;
        }
    }
}
