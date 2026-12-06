package iormesh.agent.http;

import static iormesh.agent.AgentTests.check;
import static iormesh.agent.AgentTests.equal;

import iormesh.agent.AgentTests;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.CountDownLatch;

/**
 * ConnIds (task 9u4, decision #70): ids count from 1 in the order the
 * connection objects are first met, stay with their object, and reach
 * the record's meta through the request; a request whose library has no
 * connection object gets 0.
 */
public final class ConnIdsTest {
    private ConnIdsTest() {}

    public static List<AgentTests.Case> cases() {
        return List.of(new AgentTests.Case("http/connection ids", ConnIdsTest::ids),
                new AgentTests.Case("http/connection ids under threads", ConnIdsTest::threads),
                new AgentTests.Case("http/connection id in the record", ConnIdsTest::record));
    }

    static void ids() {
        ConnIds ids = new ConnIds();
        Object a = new Object();
        Object b = new Object();
        equal(0L, ids.of(null), "no object, no id");
        equal(1L, ids.of(a), "first object");
        equal(2L, ids.of(b), "second object");
        equal(1L, ids.of(a), "the same object keeps its id");
        equal(3L, ids.of(new Object()), "a new object takes the next");
    }

    /** Racing threads still give one id per object and never the same id twice. */
    static void threads() throws Exception {
        ConnIds ids = new ConnIds();
        Object[] objs = new Object[64];
        for (int i = 0; i < objs.length; i++) {
            objs[i] = new Object();
        }
        int n = 4;
        long[][] seen = new long[n][objs.length];
        CountDownLatch go = new CountDownLatch(1);
        List<Thread> ts = new ArrayList<>();
        for (int t = 0; t < n; t++) {
            int me = t;
            Thread th = new Thread(() -> {
                try {
                    go.await();
                } catch (InterruptedException e) {
                    return;
                }
                for (int i = 0; i < objs.length; i++) {
                    seen[me][i] = ids.of(objs[i]);
                }
            });
            th.start();
            ts.add(th);
        }
        go.countDown();
        for (Thread th : ts) {
            th.join();
        }
        java.util.Set<Long> distinct = new java.util.HashSet<>();
        for (int i = 0; i < objs.length; i++) {
            for (int t = 1; t < n; t++) {
                equal(seen[0][i], seen[t][i], "one id per object");
            }
            check(seen[0][i] >= 1 && seen[0][i] <= objs.length, "ids are 1..n");
            distinct.add(seen[0][i]);
        }
        equal(objs.length, distinct.size(), "no id twice");
    }

    /** The request's connection reaches the record's M_CONN word; none stays 0. */
    static void record() {
        Request r = new Request();
        long[] meta = new long[8];
        r.toRecord(meta);
        equal(0L, meta[Request.M_CONN], "no connection object: no id");
        Object sock = new Object();
        r.connection(sock);
        r.toRecord(meta);
        check(meta[Request.M_CONN] > 0, "an id");
        long id = meta[Request.M_CONN];
        Request again = new Request();
        again.connection(sock);
        again.toRecord(meta);
        equal(id, meta[Request.M_CONN], "the next request on the object has its id");
        Request other = new Request();
        other.connection(new Object());
        other.toRecord(meta);
        check(meta[Request.M_CONN] != id, "another object, another id");
    }
}
