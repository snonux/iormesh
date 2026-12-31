package iormesh.agent;

import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.List;

final class IdentityRulesTest {
    private IdentityRulesTest() {}

    static void check() throws Exception {
        Path dir = Path.of("internal/identity/testdata");
        String demo = Files.readString(Path.of("docs/skills/iormesh-identity/assets/demo.identity"));
        IdentityRules rules = new IdentityRules(demo.getBytes(StandardCharsets.UTF_8));
        if (rules.rules.size() != 11) { throw new AssertionError("missing rule"); }
        checkScope();
        for (String path : Files.readAllLines(dir.resolve("invalid-paths.txt"))) {
            reject(demo.replace("arg0.getMethod()", path));
        }
        reject(demo + "\nobserve duplicate\n direction out\n method demo.Library sign "
                + "(Ldemo/Library$Account;)V\n outcome sent\n type \"other\"\n");
    }

    private static void checkScope() throws Exception {
        String text = """
                version 1
                scope request
                  direction in
                  method demo.Server handle ()V
                observe id
                  direction in
                  method demo.Server read (Ljava/lang/Object;)V
                  outcome claimed
                  type "example"
                  user arg0
                """;
        IdentityProbe probe = new IdentityProbe(new IdentityRules(text.getBytes(StandardCharsets.UTF_8)));
        Class<?> owner = IdentityRulesTest.class;
        probe.applied(owner.getClassLoader(), List.of(0, 1));
        Object bad = new Object() {
            @Override public String toString() { throw new AssertionError("unexpected formatting"); }
        };
        Object[] call = {new Object[]{null, null, bad}, owner};
        probe.apply(call, new long[]{0, 0, 1, 0, 0});
        probe.apply(call, new long[]{1, 1, 2, 0, 0});
        String[] result = probe.apply(call, new long[]{0, 1, 3, 0, 0})[0];
        if (!result[2].isEmpty() || !result[4].equals("claimed")) {
            throw new AssertionError("unsupported user");
        }
        probe.apply(call, new long[]{0, 0, 4, 0, 0});
        if (!probe.apply(call, new long[]{0, 1, 5, 0, 1})[0][4].equals("unknown")) {
            throw new AssertionError("skipped hook counted as anonymous");
        }
        probe.apply(call, new long[]{0, 0, 6, 0, 1});
        probe.apply(null, new long[]{1, 1});
        if (probe.apply(call, new long[]{0, 1, 7, 0, 1}) != null) {
            throw new AssertionError("dormant scope retained");
        }
    }

    private static void reject(String text) throws Exception {
        try {
            new IdentityRules(text.getBytes(StandardCharsets.UTF_8));
            throw new AssertionError("invalid rule accepted");
        } catch (IllegalArgumentException expected) {
            // Diagnostics must not quote the configuration.
            if (expected.getMessage().contains("arg0")) { throw new AssertionError(expected); }
        }
    }
}
