package iormesh.agent;

import iormesh.agent.shaded.asm.Type;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** Resolve against the runtime value. ClassValue never pins an application loader. */
final class IdentityPath {
    private static final Pattern ROOT = Pattern.compile("this|return|arg([0-9]{1,3})");
    private static final Pattern STEP = Pattern.compile(
            "[.]([a-zA-Z_$][\\w$]*)([(][)])?|\\[\"([a-zA-Z0-9_$.-]+)\"\\]");
    private static final Pattern DENIED = Pattern.compile(
            "(?i)password|passwd|secret|signature|nonce|token|credential|privatekey|authorization|cookie|apikey|sessionid|classloader");
    final int argument;
    final String constant;
    final List<Step> steps = new ArrayList<>();

    IdentityPath(String expression, String key) {
        if (key.equals("type") && expression.matches("\"[a-zA-Z0-9_$-]{1,80}\"")) {
            constant = expression.substring(1, expression.length() - 1);
            argument = -3;
            return;
        }
        constant = null;
        Matcher root = ROOT.matcher(expression);
        IdentityRules.require(root.lookingAt());
        argument = root.group(1) != null ? Integer.parseInt(root.group(1))
                : root.group().equals("this") ? -1 : -2;
        Matcher m = STEP.matcher(expression);
        for (int pos = root.end(); pos < expression.length(); pos = m.end()) {
            IdentityRules.require(m.region(pos, expression.length()).lookingAt() && steps.size() < 12);
            String name = m.group(3) != null ? m.group(3) : m.group(1);
            IdentityRules.require(!DENIED.matcher(name.replaceAll("[^a-zA-Z]", "")).find()
                    && !List.of("toString", "getClass", "wait", "notify", "notifyAll").contains(name));
            steps.add(new Step(name, m.group(2) != null, m.group(3) != null));
        }
    }

    void validate(Type[] args, Type result) {
        IdentityRules.require(argument < args.length);
        if (argument >= 0 || argument == -2) {
            Type type = argument >= 0 ? args[argument] : result;
            IdentityRules.require(type.getSort() == Type.OBJECT || type.getSort() == Type.ARRAY);
        }
    }

    Object read(Object[] args) throws ReflectiveOperationException {
        if (constant != null) { return constant; }
        Object value = args[argument + 2];
        for (Step step : steps) {
            if (value == null) { break; }
            value = step.get(value);
        }
        return value;
    }

    interface Reader {
        Object get(Object value) throws ReflectiveOperationException;
    }

    static final class Step extends ClassValue<Reader> {
        final String name;
        final boolean method;
        final boolean map;
        Step(String name, boolean method, boolean map) {
            this.name = name;
            this.method = method;
            this.map = map;
        }
        Object get(Object receiver) throws ReflectiveOperationException {
            return get(receiver.getClass()).get(receiver);
        }
        @Override protected Reader computeValue(Class<?> type) {
            if (map) { return value -> ((Map<?,?>) value).get(name); }
            if (method) {
                Method m = accessible(type);
                if (m != null) { return value -> m.invoke(value); }
            } else {
                for (Class<?> c = type; c != null; c = c.getSuperclass()) {
                    try {
                        Field f = c.getDeclaredField(name);
                        if (!Modifier.isStatic(f.getModifiers()) && f.trySetAccessible()) { return f::get; }
                        break;
                    } catch (NoSuchFieldException ignored) {
                        // Search inherited fields.
                    }
                }
            }
            return value -> { throw new NoSuchFieldException(); };
        }

        private Method accessible(Class<?> c) {
            if (c == null) { return null; }
            if (Modifier.isPublic(c.getModifiers())) {
                try {
                    Method m = c.getDeclaredMethod(name);
                    if (Modifier.isPublic(m.getModifiers()) && !Modifier.isStatic(m.getModifiers())) { return m; }
                } catch (NoSuchMethodException ignored) {
                    // May be inherited.
                }
            }
            for (Class<?> parent : c.getInterfaces()) {
                Method m = accessible(parent);
                if (m != null) { return m; }
            }
            return accessible(c.getSuperclass());
        }
    }
}
