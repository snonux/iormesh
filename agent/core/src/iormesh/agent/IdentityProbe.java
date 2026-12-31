package iormesh.agent;

import iormesh.agent.http.Redaction;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.util.ArrayDeque;
import java.util.BitSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.WeakHashMap;
import java.util.concurrent.atomic.LongAdder;
import java.util.function.BiFunction;
import java.util.regex.Pattern;

/** Only redacted strings leave this side of the bootstrap bridge. */
final class IdentityProbe implements BiFunction<Object[],long[],String[][]> {
    final IdentityRules rules;
    private final Map<ClassLoader,BitSet> installed = new WeakHashMap<>();
    private final ThreadLocal<ArrayDeque<Scope>> active = ThreadLocal.withInitial(ArrayDeque::new);
    private final LongAdder missed = new LongAdder();
    private final LongAdder withheld = new LongAdder();
    private final LongAdder failed = new LongAdder();
    private final LongAdder dropped = new LongAdder();
    private static final String[][] LOST_SCOPE = new String[0][];
    private static final Pattern CONTROLS = Pattern.compile("[\\p{Cc}\\p{Cf}]");
    private static final Pattern BEARER = Pattern.compile(
            "(?i)(?:^|\\s)(?:bearer|basic)\\s+|(?:^|\\s)[a-z0-9_-]+[.][a-z0-9_-]+[.][a-z0-9_-]+(?:$|\\s)");
    private static final List<String> ORDER = List.of("claimed","sent","verified","failed","rejected");

    private static final class Evidence {
        String user = "", subject = "", outcome = "";
    }

    private static final class Scope {
        final IdentityRules.Rule rule;
        final long start;
        final Map<String,Evidence> seen = new LinkedHashMap<>();
        long skipped;
        boolean incomplete;
        Scope(IdentityRules.Rule rule, long start) { this.rule = rule; this.start = start; }
    }

    IdentityProbe(IdentityRules rules) { this.rules = rules; }

    synchronized void applied(ClassLoader loader, List<Integer> ids) {
        BitSet bits = installed.computeIfAbsent(loader, ignored -> new BitSet());
        for (int id : ids) { bits.set(id); }
    }

    private synchronized String missing(ClassLoader loader, String direction) {
        BitSet bits = installed.get(loader);
        StringBuilder names = new StringBuilder();
        boolean covered = false;
        for (int i = 0; i < rules.rules.size(); i++) {
            IdentityRules.Rule r = rules.rules.get(i);
            if (r.scope || !r.direction.equals(direction)) { continue; }
            if (bits != null && bits.get(i)) { covered = true; continue; }
            if (!r.optional) {
                if (names.length() + r.name.length() >= 253) { return names + "..."; }
                if (!names.isEmpty()) { names.append(','); }
                names.append(r.name);
            }
        }
        if (!covered && names.isEmpty() && direction.equals("in")) { return "no incoming observer"; }
        return names.toString();
    }

    synchronized void report() {
        for (int i = 0; i < rules.rules.size(); i++) {
            IdentityRules.Rule r = rules.rules.get(i);
            int index = i;
            if (installed.values().stream().noneMatch(b -> b.get(index))) {
                System.err.println("iormesh-agent: identity rule " + r.name
                        + (r.optional ? " not used here" : " not applied"));
            }
        }
        System.err.println("iormesh-agent: identity missed=" + missed + " failed=" + failed
                + " withheld=" + withheld + " dropped=" + dropped);
    }

    @Override public String[][] apply(Object[] call, long[] meta) {
        int id = (int) meta[0], mode = (int) meta[1];
        IdentityRules.Rule rule = rules.rules.get(id);
        if (call == null) {
            active.remove();
            return rule.scope && mode != 0 ? LOST_SCOPE : null;
        }
        ArrayDeque<Scope> stack = active.get();
        if (mode == 0) {
            Scope next = new Scope(rule, meta[2]);
            next.skipped = meta[4];
            stack.push(next);
            return null;
        }
        Object[] args = (Object[]) call[0];
        ClassLoader loader = ((Class<?>) call[1]).getClassLoader();
        if (rule.scope) {
            Scope scope = stack.poll();
            if (scope == null || scope.rule != rule) {
                stack.clear();
                missed.increment();
                return null;
            }
            if (mode == 2) { args[0] = null; }
            if (scope.skipped != meta[4]) { scope.incomplete = true; }
            meta[3] = scope.start;
            return finish(scope, args, missing(loader, rule.direction));
        }
        for (Scope scope : stack) {
            if (scope.rule.direction.equals(rule.direction)) {
                observe(scope, rule, args, mode == 2);
                return null;
            }
        }
        missed.increment();
        return null;
    }

    private Object read(Scope scope, IdentityRules.Rule rule, Object[] args, String key) {
        IdentityPath path = rule.paths.get(key);
        if (path == null) { return null; }
        try { return path.read(args); }
        catch (Throwable ignored) {
            failed.increment();
            scope.incomplete = true;
            return null;
        }
    }

    private String text(Scope scope, IdentityRules.Rule rule, Object[] args, String key) {
        Object value = read(scope, rule, args, key);
        if (value == null) { return ""; }
        String s;
        if (value instanceof String string) { s = string; }
        else if (value instanceof Enum<?> constant) { s = constant.name(); }
        else if (value instanceof byte[] bytes && bytes.length <= 4096) {
            s = new String(bytes, StandardCharsets.UTF_8);
        } else {
            scope.incomplete = true;
            failed.increment();
            return "";
        }
        if (s.length() > 4096) { withheld.increment(); return ""; }
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c < 33 || c > 126 || c == '.') {
                if (BEARER.matcher(s).find()) { withheld.increment(); return ""; }
                s = CONTROLS.matcher(s).replaceAll("").strip();
                if (BEARER.matcher(s).find()) { withheld.increment(); return ""; }
                break;
            }
        }
        if (key.equals("http-path")) { s = Redaction.url(s); }
        return s.codePointCount(0, s.length()) <= 256 ? s : s.substring(0, s.offsetByCodePoints(0, 256));
    }

    private void observe(Scope scope, IdentityRules.Rule rule, Object[] args, boolean threw) {
        if (threw && !rule.outcome.equals("checked")) {
            scope.incomplete = true;
            missed.increment();
            return;
        }
        String type = text(scope, rule, args, "type");
        if (type.isEmpty()) { scope.incomplete = true; return; }
        type = rule.types.getOrDefault(type, type);
        if (scope.seen.size() >= 4 && !scope.seen.containsKey(type)) {
            dropped.increment();
            return;
        }
        Evidence e = scope.seen.computeIfAbsent(type, ignored -> new Evidence());
        String outcome = rule.outcome;
        if (outcome.equals("checked")) {
            outcome = threw ? "failed" : "verified";
            if (threw) {
                for (Class<?> c = args[0].getClass(); c != null; c = c.getSuperclass()) {
                    if (rule.rejected.contains(c.getName())) { outcome = "rejected"; break; }
                }
                args[0] = null;
            }
        }
        if (ORDER.indexOf(outcome) > ORDER.indexOf(e.outcome)) { e.outcome = outcome; }
        String user = text(scope, rule, args, "user");
        String subject = text(scope, rule, args, "subject");
        if (!user.isEmpty()) { e.user = user; }
        if (!subject.isEmpty()) { e.subject = subject; }
    }

    private static String endpoint(Object value) {
        if (!(value instanceof InetSocketAddress a) || a.isUnresolved() || a.getPort() == 0) { return ""; }
        String ip = a.getAddress().getHostAddress();
        return (ip.contains(":") ? "[" + ip + "]" : ip) + ":" + a.getPort();
    }

    private String[][] finish(Scope scope, Object[] args, String missing) {
        IdentityRules.Rule r = scope.rule;
        String method = text(scope, r, args, "http-method");
        String path = text(scope, r, args, "http-path");
        String local = endpoint(read(scope, r, args, "local"));
        String remote = endpoint(read(scope, r, args, "remote"));
        if (read(scope, r, args, "socket") instanceof Socket socket) {
            try { local = endpoint(socket.getLocalSocketAddress()); }
            catch (Throwable ex) { scope.incomplete = true; failed.increment(); }
            try { remote = endpoint(socket.getRemoteSocketAddress()); }
            catch (Throwable ex) { scope.incomplete = true; failed.increment(); }
        }
        if (scope.seen.isEmpty()) {
            Evidence e = new Evidence();
            e.outcome = r.direction.equals("in") && !scope.incomplete && missing.isEmpty() ? "none" : "unknown";
            scope.seen.put("", e);
        }
        String[][] out = new String[scope.seen.size()][];
        int i = 0;
        for (Map.Entry<String,Evidence> entry : scope.seen.entrySet()) {
            Evidence e = entry.getValue();
            out[i++] = new String[]{r.direction, entry.getKey(), e.user, e.subject, e.outcome,
                    method, path, r.name, local, remote, missing};
        }
        return out;
    }
}
