package demo;

import java.net.Socket;
import java.net.SocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.Arrays;
import java.util.Map;

/** Synthetic application API. No real credentials or authentication. */
public final class Library {
    public enum Scheme { SIGNED, TOKEN, BASIC }
    public record Account(String getUser) {}
    public static class Denied extends RuntimeException {
        private static final long serialVersionUID = 1;
    }
    public static final class Result {
        public Map<String,String> getPayload() { return Map.of("sub", "id-17"); }
    }
    private static final class Connection extends Socket {
        private final Socket real;
        Connection(Socket real) { this.real = real; }
        @Override public SocketAddress getLocalSocketAddress() { return real.getLocalSocketAddress(); }
        @Override public SocketAddress getRemoteSocketAddress() { return real.getRemoteSocketAddress(); }
    }
    public static final class Request {
        private final Socket socket;
        final String path;
        final String user;
        Request(Socket socket, String path, String user) {
            this.socket = new Connection(socket);
            this.path = path;
            this.user = user;
        }
        public SocketAddress local() { return socket.getLocalSocketAddress(); }
        public SocketAddress remote() { return socket.getRemoteSocketAddress(); }
        public String getUri() { return path + "?password=private-data"; }
        public String getMethod() { return "GET"; }
    }
    public static final class Signed {
        final Request request;
        public Signed(Request r) {
            if (r.path.equals("/none")) { throw new Denied(); }
            request = r;
        }
        public Scheme getScheme() {
            if (request.path.startsWith("/bearer")) { return Scheme.TOKEN; }
            return request.path.equals("/basic") ? Scheme.BASIC : Scheme.SIGNED;
        }
        public String getUser() {
            if (request.path.equals("/broken")) { throw new Denied(); }
            return getScheme() == Scheme.SIGNED ? request.user : null;
        }
    }
    public void verify(Signed s, Account a) {
        if (s.request.path.equals("/deny")) { throw new Denied(); }
    }
    public Result verify(Signed s) { return new Result(); }
    public void permit(Result result) { throw new Denied(); }
    public void login(byte[] name) { throw new IllegalStateException(); }
    public void sign(Account account) {}
    public void send(Socket socket, Account a) { sign(a); }
    public void wrapped(Account a) { sign(a); sign(a); }
    public void uncovered(Account a) { sign(a); }
    public void retry(Socket socket, Account a) { send(null, a); send(socket, a); }
    public record Addresses(SocketAddress local, SocketAddress remote) {}
    public static final class Alternate {
        public void alternate(Addresses addresses) {
            new Library().process(new Request(null, "/ok", "other"));
        }
    }
    public void handle(Request r) { process(r); }

    Socket outgoing;
    private void process(Request r) {
        try {
            Signed s = new Signed(r);
            if (r.path.equals("/open") || r.path.equals("/broken")) { return; }
            switch (s.getScheme()) {
                case TOKEN -> {
                    Result result = verify(s);
                    if (r.path.endsWith("deny")) { permit(result); }
                }
                case BASIC -> {
                    byte[] name = r.user.getBytes(StandardCharsets.UTF_8);
                    try { login(name); } finally { Arrays.fill(name, (byte) 0); }
                }
                case SIGNED -> {
                    verify(s, new Account(r.user));
                    if (r.path.equals("/nested")) { send(outgoing, new Account("out-user")); }
                }
            }
        } catch (Denied | IllegalStateException expected) {
            // The application's response is independent of instrumentation.
        }
    }
}
