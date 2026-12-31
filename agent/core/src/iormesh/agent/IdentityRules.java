package iormesh.agent;

import iormesh.agent.shaded.asm.Type;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.regex.Pattern;

/** Trusted version 1 rules. No application class is loaded here. */
final class IdentityRules {
    static final Pattern NAME = Pattern.compile("[a-zA-Z0-9_$-]{1,80}");
    static final Pattern CLASS = Pattern.compile("[a-zA-Z_$][a-zA-Z0-9_$]*(?:[.][a-zA-Z_$][a-zA-Z0-9_$]*)*");
    static final Pattern DESCRIPTOR = Pattern.compile(
            "[(](?:\\[*(?:[BCDFIJSZ]|L[\\w$/]+;))*[)](?:V|\\[*(?:[BCDFIJSZ]|L[\\w$/]+;))");
    static final Set<String> SCOPE = Set.of("socket", "local", "remote", "http-method", "http-path");
    static final Set<String> OBSERVE = Set.of("type", "subject", "user");

    record Method(String owner, String name, String descriptor) {}
    static final class Rule {
        final String name;
        final boolean scope;
        final List<Method> methods = new ArrayList<>();
        final Set<String> rejected = new HashSet<>();
        final Map<String,String> types = new HashMap<>();
        final Map<String,IdentityPath> paths = new HashMap<>();
        String direction;
        String outcome;
        boolean optional;

        Rule(String name, boolean scope) {
            require(NAME.matcher(name).matches());
            this.name = name;
            this.scope = scope;
        }

        void add(String key, String value) {
            switch (key) {
                case "optional" -> {
                    require(!optional && value.isEmpty());
                    optional = true;
                }
                case "direction" -> {
                    require(direction == null && Set.of("in", "out").contains(value));
                    direction = value;
                }
                case "method" -> {
                    String[] m = value.split("\\s+");
                    require(m.length == 3 && CLASS.matcher(m[0]).matches()
                            && !m[0].matches("(?:java|javax|sun|jdk|iormesh)\\..*")
                            && (m[1].matches("[a-zA-Z_$][\\w$]*") || (!scope && m[1].equals("<init>") && m[2].endsWith(")V")))
                            && DESCRIPTOR.matcher(m[2]).matches());
                    methods.add(new Method(m[0].replace('.', '/'), m[1], m[2]));
                }
                case "outcome" -> {
                    require(!scope && outcome == null && Set.of("claimed","checked","sent").contains(value));
                    outcome = value;
                }
                case "rejected-on" -> {
                    require(!scope && CLASS.matcher(value).matches());
                    rejected.add(value);
                }
                case "type-map" -> {
                    require(!scope);
                    for (String pair : value.split("\\s+")) {
                        String[] kv = pair.split("=", -1);
                        require(kv.length == 2 && NAME.matcher(kv[0]).matches()
                                && NAME.matcher(kv[1]).matches() && types.put(kv[0],kv[1]) == null);
                    }
                }
                default -> {
                    require((scope ? SCOPE : OBSERVE).contains(key) && !paths.containsKey(key));
                    paths.put(key, new IdentityPath(value, key));
                }
            }
        }

        void validate() {
            require(direction != null && !methods.isEmpty());
            if (scope) {
                require(paths.containsKey("local") == paths.containsKey("remote")
                        && !(paths.containsKey("socket") && paths.containsKey("local")));
            } else {
                require(outcome != null && paths.containsKey("type")
                        && direction.equals("out") == outcome.equals("sent")
                        && (rejected.isEmpty() || outcome.equals("checked")));
            }
            for (Method method : methods) {
                for (IdentityPath path : paths.values()) {
                    path.validate(Type.getArgumentTypes(method.descriptor()), Type.getReturnType(method.descriptor()));
                }
            }
        }
    }

    final List<Rule> rules = new ArrayList<>();
    final Map<Method,Integer> targets = new HashMap<>();
    final Set<String> owners = new HashSet<>();
    final byte[] digest;

    static void require(boolean valid) {
        if (!valid) { throw new IllegalArgumentException("invalid identity rule"); }
    }

    static IdentityRules load(String file) throws Exception {
        Path path = Path.of(file).toRealPath();
        long uid = ((Number) Files.getAttribute(Path.of("/proc/self"), "unix:uid")).longValue();
        for (Path p = path; p != null; p = p.getParent()) {
            int mode = (Integer) Files.getAttribute(p, "unix:mode");
            long owner = ((Number) Files.getAttribute(p, "unix:uid")).longValue();
            if ((owner != 0 && owner != uid) || ((mode & 0022) != 0
                    && !(Files.isDirectory(p) && (mode & 01000) != 0))) {
                throw new IOException("untrusted identity rules path");
            }
        }
        require(Files.isRegularFile(path) && Files.size(path) <= 65536);
        return new IdentityRules(Files.readAllBytes(path));
    }

    IdentityRules(byte[] bytes) throws Exception {
        require(bytes.length <= 65536);
        digest = MessageDigest.getInstance("SHA-256").digest(bytes);
        Rule rule = null;
        boolean version = false;
        Set<String> names = new HashSet<>();
        int line = 0;
        try {
            for (String raw : new String(bytes, StandardCharsets.UTF_8).split("\\R")) {
                line++;
                String text = raw.split("#", 2)[0].strip();
                if (text.isEmpty()) { continue; }
                if (!version) {
                    require(text.equals("version 1"));
                    version = true;
                    continue;
                }
                String[] parts = text.split("\\s+", 2);
                if (Character.isWhitespace(raw.charAt(0))) {
                    require(rule != null);
                    rule.add(parts[0], parts.length == 1 ? "" : parts[1]);
                } else {
                    require(parts.length == 2 && Set.of("scope","observe").contains(parts[0])
                            && names.add(parts[1]) && rules.size() < 128);
                    rule = new Rule(parts[1], parts[0].equals("scope"));
                    rules.add(rule);
                }
            }
            require(rules.stream().anyMatch(r -> r.scope));
            for (int i = 0; i < rules.size(); i++) {
                Rule r = rules.get(i);
                r.validate();
                for (Method method : r.methods) {
                    require(targets.put(method, i) == null);
                    owners.add(method.owner());
                }
            }
        } catch (IllegalArgumentException ex) {
            throw new IllegalArgumentException("invalid identity rules near line " + line);
        }
    }
}
