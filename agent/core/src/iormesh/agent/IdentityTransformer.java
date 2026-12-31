package iormesh.agent;

import iormesh.agent.shaded.asm.ClassReader;
import iormesh.agent.shaded.asm.ClassVisitor;
import iormesh.agent.shaded.asm.ClassWriter;
import iormesh.agent.shaded.asm.Label;
import iormesh.agent.shaded.asm.MethodVisitor;
import iormesh.agent.shaded.asm.Opcodes;
import iormesh.agent.shaded.asm.Type;
import java.lang.instrument.ClassFileTransformer;
import java.lang.instrument.Instrumentation;
import java.security.ProtectionDomain;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.HashSet;
import java.util.Set;

/** Same two-pass and bridge visibility checks as the HTTP transformer. */
final class IdentityTransformer implements ClassFileTransformer {
    private final BridgeSight sight;
    private final IdentityProbe probe;

    IdentityTransformer(BridgeSight sight, IdentityProbe probe) {
        this.sight = sight;
        this.probe = probe;
    }

    static void install(Instrumentation inst, Bridge bridge, IdentityProbe probe) throws Exception {
        bridge.hooksClass().getMethod("identityProbe", java.util.function.BiFunction.class)
                .invoke(null, probe);
        IdentityTransformer t = new IdentityTransformer(new BridgeSight(bridge.hooksClass(), inst), probe);
        inst.addTransformer(t, true);
        for (Class<?> c : inst.getAllLoadedClasses()) {
            if (probe.rules.owners.contains(c.getName().replace('.', '/')) && inst.isModifiableClass(c)) {
                try { inst.retransformClasses(c); }
                catch (Throwable ignored) { System.err.println("iormesh-agent: identity hook skipped on " + c.getName()); }
            }
        }
    }

    @Override public byte[] transform(Module module, ClassLoader loader, String owner,
                                      Class<?> old, ProtectionDomain pd, byte[] bytes) {
        if (loader == null || loader == ClassLoader.getPlatformClassLoader() || owner == null
                || !probe.rules.owners.contains(owner)) { return null; }
        try {
            if (!sight.linkable(loader, module, owner)) { return null; }
            ClassReader reader = new ClassReader(bytes);
            Set<String> unsafe = new HashSet<>();
            ArrayList<Integer> applied = new ArrayList<>();
            ClassWriter writer = new ClassWriter(reader, ClassWriter.COMPUTE_MAXS);
            for (boolean scan : new boolean[]{true,false}) {
                reader.accept(new ClassVisitor(Opcodes.ASM9, scan ? null : writer) {
                    @Override public MethodVisitor visitMethod(int access, String name, String desc,
                                                              String signature, String[] exceptions) {
                        MethodVisitor mv = super.visitMethod(access, name, desc, signature, exceptions);
                        Integer id = probe.rules.targets.get(new IdentityRules.Method(owner, name, desc));
                        if (id == null || (access & (Opcodes.ACC_ABSTRACT | Opcodes.ACC_NATIVE)) != 0
                                || unsafe.contains(name + desc)) { return mv; }
                        IdentityRules.Rule rule = probe.rules.rules.get(id);
                        boolean stat = (access & Opcodes.ACC_STATIC) != 0;
                        Set<Integer> selected = new HashSet<>();
                        for (IdentityPath path : rule.paths.values()) {
                            if (stat && path.argument == -1) { return mv; }
                            if (path.argument >= 0) { selected.add(path.argument); }
                        }
                        Type[] args = Type.getArgumentTypes(desc);
                        int[] slots = new int[args.length];
                        Arrays.fill(slots, -1);
                        for (int i : selected) {
                            slots[i] = HttpTransformer.argSlot(desc, i, stat);
                            if (slots[i] < 0) { return mv; }
                        }
                        if (scan) {
                            return HttpTransformer.guardStores((slot, size) -> {
                                if (!stat && slot == 0) { return true; }
                                for (int s : slots) {
                                    if (s >= slot && s < slot + size) { return true; }
                                }
                                return false;
                            }, () -> unsafe.add(name + desc));
                        }
                        applied.add(id);
                        return new Advice(mv, owner, id, stat, slots, args, rule.scope, name.equals("<init>"));
                    }
                }, scan ? ClassReader.SKIP_DEBUG | ClassReader.SKIP_FRAMES : 0);
            }
            if (applied.isEmpty()) { return null; }
            byte[] out = writer.toByteArray();
            probe.applied(loader, applied);
            return out;
        } catch (Throwable ignored) {
            System.err.println("iormesh-agent: identity hook skipped on " + owner);
            return null;
        }
    }

    private static final class Advice extends MethodVisitor {
        private final Label start = new Label();
        private final String owner;
        private final int id;
        private final boolean stat, scope, ctor;
        private final int[] slots;
        private final Type[] args;

        Advice(MethodVisitor mv, String owner, int id, boolean stat, int[] slots,
               Type[] args, boolean scope, boolean ctor) {
            super(Opcodes.ASM9, mv);
            this.owner = owner;
            this.id = id;
            this.stat = stat;
            this.slots = slots;
            this.args = args;
            this.scope = scope;
            this.ctor = ctor;
        }

        @Override public void visitCode() {
            super.visitCode();
            if (scope) { invoke(0); }
            super.visitLabel(start);
        }

        @Override public void visitInsn(int op) {
            if (op >= Opcodes.IRETURN && op <= Opcodes.RETURN) {
                if (op == Opcodes.ARETURN) { super.visitInsn(Opcodes.DUP); }
                else { super.visitInsn(Opcodes.ACONST_NULL); }
                invoke(1);
            }
            super.visitInsn(op);
        }

        // Slot zero in the array is filled by the bridge with the result,
        // followed by this and just the arguments the rule actually reads.
        private void invoke(int mode) {
            if (mode == 0) {
                super.visitInsn(Opcodes.ACONST_NULL);
                super.visitInsn(Opcodes.ACONST_NULL);
            } else {
                super.visitLdcInsn(slots.length + 2);
                super.visitTypeInsn(Opcodes.ANEWARRAY, "java/lang/Object");
                if (!stat) { store(1, 0); }
                for (int i = 0; i < slots.length; i++) {
                    if (slots[i] >= 0) { store(i + 2, slots[i]); }
                }
            }
            super.visitLdcInsn(Type.getObjectType(owner));
            super.visitLdcInsn(id);
            super.visitLdcInsn(mode);
            super.visitMethodInsn(Opcodes.INVOKESTATIC, BoundaryTransformer.HOOKS,
                    "identity", "(Ljava/lang/Object;[Ljava/lang/Object;Ljava/lang/Class;II)V", false);
        }

        private void store(int index, int slot) {
            super.visitInsn(Opcodes.DUP);
            super.visitLdcInsn(index);
            super.visitVarInsn(Opcodes.ALOAD, slot);
            super.visitInsn(Opcodes.AASTORE);
        }

        @Override public void visitMaxs(int maxStack, int maxLocals) {
            if (!ctor) {
                Label end = new Label();
                super.visitLabel(end);
                int n = stat ? 0 : 1;
                for (int s : slots) { n = Math.max(n, s + 1); }
                Object[] locals = new Object[n];
                Arrays.fill(locals, Opcodes.TOP);
                if (!stat) { locals[0] = owner; }
                for (int i = 0; i < slots.length; i++) {
                    if (slots[i] >= 0) { locals[slots[i]] = args[i].getInternalName(); }
                }
                super.visitFrame(Opcodes.F_FULL, n, locals, 1, new Object[]{"java/lang/Throwable"});
                super.visitInsn(Opcodes.DUP);
                invoke(2);
                super.visitInsn(Opcodes.ATHROW);
                super.visitTryCatchBlock(start, end, end, null);
            }
            super.visitMaxs(maxStack, maxLocals);
        }
    }
}
