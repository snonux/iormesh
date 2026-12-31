//+build ignore

// The code behind a syscall enter, in the traced program's own terms
// (decision #91, iormesh run -native-stacks). Included by iormesh.bpf.c
// after stack.c.
//
// One program, handle_code_stack, runs on raw_syscalls:sys_enter right
// after the dispatcher (internal/bpf/codestack.go attaches it second). When
// the generated handler sent an enter, it left a note in code_pending_map
// (iormesh_stack_on_enter), and this program sends the code behind it. The
// two run back to back with preemption off, so the note is always this
// syscall's. A syscall nobody traces costs one array lookup.
//
// What it sends depends on the executable, which userspace looks at once
// (internal/langs) and describes in lang_exe_map:
//   - Go keeps frame pointers: the kernel's own walk (stack.c), 40 bytes.
//   - C, C++ and Rust mostly do not. The registers and 8 KiB of stack go to
//     userspace, which unwinds them with the files' .eh_frame tables, as
//     perf's --call-graph dwarf does.
//   - Python, Ruby and Bash: their native stack shows the interpreter and
//     not the script. The walkers below follow the interpreter's own frames
//     in its memory. That is done here and not from userspace because the
//     frames are only right while the thread sits in this syscall.
//
// All reads of the traced process are bpf_probe_read_user: a wrong offset or
// a frame changed under a read gives a failed read or a wrong name, never a
// change of the process.

// Kinds, the slots of code_stack_progs and word IORMESH_L_KIND.
#define IORMESH_KIND_COPY 0
#define IORMESH_KIND_FRAMEPTR 1
#define IORMESH_KIND_PYTHON 2
#define IORMESH_KIND_RUBY 3
#define IORMESH_KIND_BASH 4

// The words of struct iormesh_lang; internal/langs/words.go has the same.
#define IORMESH_L_KIND 0
#define IORMESH_L_EXE_CODE 1
#define IORMESH_L_EXE_DEBUG 2
#define IORMESH_L_LIB_DYN 3
#define IORMESH_L_SYM0 4
#define IORMESH_L_SYM1 5
#define IORMESH_L_SYM2 6
#define IORMESH_L_MINOR 7
// Python.
#define IORMESH_L_I_THREADS 8
#define IORMESH_L_T_NEXT 9
#define IORMESH_L_T_ID 10
#define IORMESH_L_T_NATIVE 11
#define IORMESH_L_T_FRAME 12
#define IORMESH_L_CFRAME 13
#define IORMESH_L_C_FRAME 14
#define IORMESH_L_F_BACK 15
#define IORMESH_L_F_CODE 16
#define IORMESH_L_F_INSTR 17
#define IORMESH_L_F_OWNER 18
#define IORMESH_L_INSTR_MODE 19
#define IORMESH_L_CO_ADAPTIVE 20
#define IORMESH_L_CO_NAME 21
#define IORMESH_L_CO_FILE 22
#define IORMESH_L_CO_FIRST 23
#define IORMESH_L_CO_TABLE 24
#define IORMESH_L_STR_ASCII 25
#define IORMESH_L_STR_COMPACT 26
// Ruby.
#define IORMESH_L_CFP_SIZE 8
#define IORMESH_L_INSNS_INFO 9
#define IORMESH_L_ENTRY_SIZE 10
#define IORMESH_L_STR_NEW 11

// How a Python frame says where it is (IORMESH_L_INSTR_MODE).
#define IORMESH_INSTR_BYTES 0
#define IORMESH_INSTR_UNITS 1
#define IORMESH_INSTR_POINTER 2
#define IORMESH_INSTR_NONE 3

#define IORMESH_PY_THREADS 128
// PyFrame owners from FRAME_OWNED_BY_CSTACK (3.12) and _BY_INTERPRETER
// (3.14) up are the interpreter's own entry frames, not code.
#define IORMESH_PY_OWNER_INTERNAL 3
#define IORMESH_LINK_MAPS 64

static __always_inline __u64 iormesh_user_u64(__u64 addr) {
    __u64 v = 0;

    if (bpf_probe_read_user(&v, sizeof(v), (void *)addr))
        return 0;
    return v;
}

static __always_inline __u32 iormesh_user_u32(__u64 addr) {
    __u32 v = 0;

    if (bpf_probe_read_user(&v, sizeof(v), (void *)addr))
        return 0;
    return v;
}

static __always_inline struct iormesh_code_pending *iormesh_code_note(void) {
    __u32 zero = 0;

    return bpf_map_lookup_elem(&code_pending_map, &zero);
}

static __always_inline __u64 iormesh_image_tag(void) {
    struct task_struct *task = (struct task_struct *)bpf_get_current_task();

    return BPF_CORE_READ(task, mm, arg_start);
}

// iormesh_exe_of names the current process's executable by its inode.
static __always_inline int iormesh_exe_of(struct iormesh_exe_key *key) {
    struct task_struct *task = (struct task_struct *)bpf_get_current_task();
    struct inode *inode = BPF_CORE_READ(task, mm, exe_file, f_inode);

    if (!inode)
        return 0;
    key->ino = BPF_CORE_READ(inode, i_ino);
    key->dev = BPF_CORE_READ(inode, i_sb, s_dev);
    key->size = BPF_CORE_READ(inode, i_size);
    return 1;
}

static __always_inline struct iormesh_lang *iormesh_lang_of(void) {
    struct iormesh_code_pending *p = iormesh_code_note();

    if (!p)
        return NULL;
    return bpf_map_lookup_elem(&lang_exe_map, &p->exe);
}

// iormesh_code_walk_of is this CPU's stack being built. The walkers' loops keep
// their state in it and take each step in a global function: the verifier
// then checks a step once and not at every turn, which would be more than
// its million instructions.
static __always_inline struct iormesh_code_walk *iormesh_code_walk_of(void) {
    __u32 zero = 0;

    return bpf_map_lookup_elem(&code_walk_map, &zero);
}

// iormesh_has_user_regs: Linux 5.15 has the helper, and RHEL 9.
static __always_inline int iormesh_has_user_regs(void) {
    return bpf_core_enum_value_exists(enum bpf_func_id, BPF_FUNC_task_pt_regs) &&
           bpf_core_enum_value_exists(enum bpf_func_id, BPF_FUNC_get_current_task_btf);
}

static __always_inline struct pt_regs *iormesh_user_regs(void) {
    return (struct pt_regs *)bpf_task_pt_regs(bpf_get_current_task_btf());
}

#if defined(__TARGET_ARCH_arm64)
// The release builder's x86 vmlinux.h has no user_pt_regs. As in exec.c,
// use a CO-RE flavor so libbpf finds these fields in the target kernel.
struct user_pt_regs___iormesh {
    __u64 regs[31];
    __u64 sp;
    __u64 pc;
} __attribute__((preserve_access_index));
#endif

static __always_inline __u64 iormesh_user_ip(void) {
    struct pt_regs *regs;

    if (!iormesh_has_user_regs())
        return 0;
    regs = iormesh_user_regs();
#if defined(__TARGET_ARCH_arm64)
    return BPF_CORE_READ((struct user_pt_regs___iormesh *)regs, pc);
#else
    return BPF_CORE_READ(regs, ip);
#endif
}

// iormesh_thread_pointer is the thread's TLS base on x86_64, which is also
// its pthread_self(). arm64 writes the register from user mode, so the
// kernel's copy may be stale: 0 there, and the callers do without.
static __always_inline __u64 iormesh_thread_pointer(void) {
#if defined(__TARGET_ARCH_arm64)
    return 0;
#else
    struct task_struct *task = (struct task_struct *)bpf_get_current_task();

    return BPF_CORE_READ(task, thread.fsbase);
#endif
}

// iormesh_own_tid is the thread id gettid() returns to the thread itself.
static __always_inline __u32 iormesh_own_tid(void) {
    struct task_struct *task = (struct task_struct *)bpf_get_current_task();
    struct pid *p = BPF_CORE_READ(task, thread_pid);
    __u32 level;
    __s32 nr = 0;

    if (!p)
        return 0;
    level = BPF_CORE_READ(p, level);
    if (level > IORMESH_MAX_PID_NS_LEVEL)
        return 0;
    if (bpf_core_read(&nr, sizeof(nr), &p->numbers[level].nr))
        return 0;
    return (__u32)nr;
}

// iormesh_find_base is where the module holding the interpreter is loaded:
// the executable itself, or the shared library whose dynamic section lies at
// w[LIB_DYN] of its file. The dynamic linker's list of loaded libraries is
// followed for that, from the executable's DT_DEBUG entry, as debuggers do.
// Only a found base is cached, by process image.
__noinline __u64 iormesh_find_base(__u32 pid) {
    struct task_struct *task = (struct task_struct *)bpf_get_current_task();
    struct iormesh_lang *l = iormesh_lang_of();
    struct iormesh_image_key key = {.pid = pid};
    __u64 exe, map, base, *cached;

    if (!l)
        return 0;
    exe = BPF_CORE_READ(task, mm, start_code) - l->w[IORMESH_L_EXE_CODE];
    if (!l->w[IORMESH_L_LIB_DYN])
        return exe;
    key.image = iormesh_image_tag();
    cached = bpf_map_lookup_elem(&lang_base_map, &key);
    if (cached)
        return *cached;
    map = iormesh_user_u64(exe + l->w[IORMESH_L_EXE_DEBUG]); // struct r_debug
    if (!map)
        return 0;
    map = iormesh_user_u64(map + 8); // r_map
    for (int i = 0; i < IORMESH_LINK_MAPS && map; i++) {
        __u64 link[4] = {}; // l_addr, l_name, l_ld, l_next

        if (bpf_probe_read_user(link, sizeof(link), (void *)map))
            return 0;
        if (link[2] - link[0] == l->w[IORMESH_L_LIB_DYN]) {
            base = link[0];
            bpf_map_update_elem(&lang_base_map, &key, &base, BPF_ANY);
            return base;
        }
        map = link[3];
    }
    return 0;
}

// iormesh_bounded_text copies the last cap bytes of size at src: of a long
// path the end says more than the start.
static __always_inline void iormesh_bounded_text(__u8 *dst, __u32 cap, __u64 src, __u64 size) {
    __u32 n;

    if (size > cap) {
        src += size - cap;
        size = cap;
    }
    n = (__u32)size;
    barrier_var(n);
    if (n > cap)
        return;
    bpf_probe_read_user(dst, n, (void *)src);
}

// iormesh_code_seen reports whether code object id was described already.
static __always_inline int iormesh_code_seen(struct iormesh_code_key *key) {
    return bpf_map_lookup_elem(&lang_seen_map, key) != NULL;
}

static __always_inline struct lang_code_event *iormesh_code_event(struct iormesh_code_pending *p, __u64 id,
                                                                  __u64 image) {
    struct lang_code_event *ev = bpf_ringbuf_reserve(&event_map, sizeof(struct lang_code_event), 0);

    if (!ev) {
        ior_count_ringbuf_drop();
        return NULL;
    }
    ev->event_type = LANG_CODE_EVENT;
    ev->trace_id = 0;
    ev->time = p->time;
    ev->pid = p->pid;
    ev->tid = p->tid;
    ev->id = id;
    ev->image = image;
    ev->first_line = 0;
    ev->table_len = 0;
    ev->name_kind = ev->file_kind = 0;
    ev->name_len = ev->file_len = 0;
    ev->name[0] = ev->file[0] = 0;
    return ev;
}

// ---- Python ----

// iormesh_py_text copies the str object at obj: its storage kind, length and
// bytes (PyASCIIObject: length at 16, state at 32: interned 2 bits, kind 3,
// compact 1, ascii 1).
static __always_inline void iormesh_py_text(struct iormesh_lang *l, __u64 obj, __u32 *kind, __u32 *len,
                                            __u8 *dst, __u32 cap) {
    __u32 state = iormesh_user_u32(obj + 32);
    __u64 n = iormesh_user_u64(obj + 16);
    __u64 data = obj + l->w[state & (1 << 6) ? IORMESH_L_STR_ASCII : IORMESH_L_STR_COMPACT];

    *kind = (state >> 2) & 7;
    if (n > (1 << 20))
        n = 0;
    *len = (__u32)n;
    iormesh_bounded_text(dst, cap, data, n * *kind);
}

// iormesh_py_table sends one part of a line table (a bytes object: size at
// 16, data at 32).
static __always_inline int iormesh_py_table(struct iormesh_code_pending *p, __u64 id, __u64 image, __u64 table,
                                            __u32 offset, __u32 size) {
    struct lang_table_event *ev;
    __u32 n = size - offset;

    ev = bpf_ringbuf_reserve(&event_map, sizeof(struct lang_table_event), 0);
    if (!ev) {
        ior_count_ringbuf_drop();
        return 0;
    }
    if (n > IORMESH_LANG_TABLE)
        n = IORMESH_LANG_TABLE;
    ev->event_type = LANG_TABLE_EVENT;
    ev->trace_id = 0;
    ev->time = p->time;
    ev->pid = p->pid;
    ev->tid = p->tid;
    ev->id = id;
    ev->image = image;
    ev->offset = offset;
    ev->len = n;
    barrier_var(n);
    if (n > IORMESH_LANG_TABLE) {
        bpf_ringbuf_discard(ev, 0);
        return 0;
    }
    if (bpf_probe_read_user(ev->table, n, (void *)(table + 32 + offset)))
        ev->len = 0;
    bpf_ringbuf_submit(ev, 0);
    return 1;
}

// iormesh_py_code describes the code object at code as id, once per process
// image. A global function: the verifier checks it once, not at each of the
// frame loop's turns.
__noinline int iormesh_py_code(__u64 code, __u64 id) {
    struct iormesh_code_pending *p = iormesh_code_note();
    struct iormesh_lang *l = iormesh_lang_of();
    struct iormesh_code_key key = {.id = id};
    struct lang_code_event *ev;
    __u64 table, image, size;
    __u32 one = 1;

    if (!p || !l)
        return 0;
    image = iormesh_image_tag();
    key.pid = p->pid;
    key.image = image;
    if (iormesh_code_seen(&key))
        return 0;
    ev = iormesh_code_event(p, id, image);
    if (!ev)
        return 0;
    table = iormesh_user_u64(code + l->w[IORMESH_L_CO_TABLE]);
    size = table ? iormesh_user_u64(table + 16) : 0;
    if (l->w[IORMESH_L_INSTR_MODE] == IORMESH_INSTR_NONE)
        size = 0;
    if (size > IORMESH_LANG_TABLE * IORMESH_LANG_TABLES)
        size = IORMESH_LANG_TABLE * IORMESH_LANG_TABLES;
    ev->first_line = (__s32)iormesh_user_u32(code + l->w[IORMESH_L_CO_FIRST]);
    ev->table_len = (__u32)size;
    iormesh_py_text(l, iormesh_user_u64(code + l->w[IORMESH_L_CO_NAME]), &ev->name_kind, &ev->name_len, ev->name,
                    sizeof(ev->name));
    iormesh_py_text(l, iormesh_user_u64(code + l->w[IORMESH_L_CO_FILE]), &ev->file_kind, &ev->file_len, ev->file,
                    sizeof(ev->file));
    bpf_ringbuf_submit(ev, 0);
    for (__u32 i = 0; i < IORMESH_LANG_TABLES; i++) {
        if (i * IORMESH_LANG_TABLE >= size)
            break;
        if (!iormesh_py_table(p, id, image, table, i * IORMESH_LANG_TABLE, (__u32)size))
            return 0; // not marked as seen: described again next time
    }
    bpf_map_update_elem(&lang_seen_map, &key, &one, BPF_ANY);
    return 0;
}

// iormesh_py_thread finds the current thread's PyThreadState among the main
// interpreter's: by pthread_self() where the kernel knows it, else by the
// thread id Python 3.11 and later keep, else the only one there is.
__noinline __u64 iormesh_py_thread(__u64 head) {
    struct iormesh_lang *l = iormesh_lang_of();
    __u64 self = iormesh_thread_pointer(), t = head, id;
    __u32 tid = iormesh_own_tid();

    if (!l)
        return 0;
    if (!self && !l->w[IORMESH_L_T_NATIVE])
        return iormesh_user_u64(head + l->w[IORMESH_L_T_NEXT]) ? 0 : head;
    for (int i = 0; i < IORMESH_PY_THREADS && t; i++) {
        id = iormesh_user_u64(t + l->w[self ? IORMESH_L_T_ID : IORMESH_L_T_NATIVE]);
        if (id == (self ? self : (__u64)tid))
            return t;
        t = iormesh_user_u64(t + l->w[IORMESH_L_T_NEXT]);
    }
    return 0;
}

// iormesh_py_pos is where in its bytecode a frame is, in bytes.
static __always_inline __s32 iormesh_py_pos(struct iormesh_lang *l, __u64 frame, __u64 code) {
    __u64 mode = l->w[IORMESH_L_INSTR_MODE], at = frame + l->w[IORMESH_L_F_INSTR];

    if (mode == IORMESH_INSTR_POINTER)
        return (__s32)(iormesh_user_u64(at) - code - l->w[IORMESH_L_CO_ADAPTIVE]);
    if (mode == IORMESH_INSTR_UNITS)
        return (__s32)iormesh_user_u32(at) * 2;
    if (mode == IORMESH_INSTR_BYTES)
        return (__s32)iormesh_user_u32(at);
    return -1;
}

// iormesh_code_walk_begin starts an interpreter's stack at frame.
static __always_inline struct iormesh_code_walk *iormesh_code_walk_begin(struct iormesh_code_pending *p,
                                                                    struct iormesh_lang *l, __u32 kind,
                                                                    __u64 frame, __u64 end) {
    struct iormesh_code_walk *w = iormesh_code_walk_of();
    struct lang_stack_event *ev;

    if (!w)
        return NULL;
    w->frame = frame;
    w->end = end;
    ev = &w->ev;
    ev->event_type = LANG_STACK_EVENT;
    ev->trace_id = 0;
    ev->time = p->time;
    ev->pid = p->pid;
    ev->tid = p->tid;
    ev->lang = kind;
    ev->minor = (__u32)l->w[IORMESH_L_MINOR];
    ev->reserved = 0;
    ev->nr = 0;
    ev->image = iormesh_image_tag();
    ev->ip = iormesh_user_ip();
    return w;
}

// iormesh_code_walk_add appends a frame. What is left of the arrays when the
// stack is sent is an earlier stack's: ev.nr says how much counts.
static __always_inline void iormesh_code_walk_add(struct iormesh_code_walk *w, __u64 id, __s32 pos) {
    __u32 nr = w->ev.nr;

    if (nr >= IORMESH_STACK_DEPTH)
        return;
    w->ev.id[nr] = id;
    w->ev.pos[nr] = pos;
    w->ev.nr = nr + 1;
}

static __always_inline void iormesh_code_walk_send(struct iormesh_code_walk *w) {
    if (bpf_ringbuf_output(&event_map, &w->ev, sizeof(w->ev), 0))
        ior_count_ringbuf_drop();
}

// iormesh_py_step takes the walk's frame and goes to its caller; 0 at the
// end.
__noinline int iormesh_py_step(void) {
    struct iormesh_lang *l = iormesh_lang_of();
    struct iormesh_code_walk *w = iormesh_code_walk_of();
    __u64 frame, code, id;
    __u8 owner = 0;

    if (!l || !w || !w->frame)
        return 0;
    frame = w->frame;
    w->frame = iormesh_user_u64(frame + l->w[IORMESH_L_F_BACK]);
    // The low bits of an executable are a tag since 3.14.
    code = iormesh_user_u64(frame + l->w[IORMESH_L_F_CODE]) & ~3ULL;
    if (l->w[IORMESH_L_F_OWNER])
        bpf_probe_read_user(&owner, sizeof(owner), (void *)(frame + l->w[IORMESH_L_F_OWNER]));
    if (!code || owner >= IORMESH_PY_OWNER_INTERNAL)
        return 1;
    // An address is reused once its code object is freed; its name and line
    // table make another object another id.
    id = iormesh_sample_mix(code) ^ iormesh_user_u64(code + l->w[IORMESH_L_CO_NAME]) ^
         iormesh_sample_mix(iormesh_user_u64(code + l->w[IORMESH_L_CO_TABLE]));
    iormesh_code_walk_add(w, id, iormesh_py_pos(l, frame, code));
    iormesh_py_code(code, id);
    return 1;
}

SEC("tracepoint/raw_syscalls/sys_enter")
int handle_code_python(void *ctx) {
    struct iormesh_code_pending *p = iormesh_code_note();
    struct iormesh_lang *l = iormesh_lang_of();
    __u64 base, interp, thread, frame;
    struct iormesh_code_walk *w;

    if (!p || !l)
        return 0;
    base = iormesh_find_base(p->pid);
    if (!base && l->w[IORMESH_L_LIB_DYN])
        goto native;
    interp = iormesh_user_u64(base + l->w[IORMESH_L_SYM0]);
    if (!interp)
        goto native;
    thread = iormesh_py_thread(iormesh_user_u64(interp + l->w[IORMESH_L_I_THREADS]));
    if (!thread)
        goto native;
    if (l->w[IORMESH_L_CFRAME])
        frame = iormesh_user_u64(iormesh_user_u64(thread + l->w[IORMESH_L_CFRAME]) + l->w[IORMESH_L_C_FRAME]);
    else
        frame = iormesh_user_u64(thread + l->w[IORMESH_L_T_FRAME]);
    if (!frame)
        goto native;
    w = iormesh_code_walk_begin(p, l, IORMESH_KIND_PYTHON, frame, 0);
    if (!w)
        return 0;
    for (int i = 0; i < IORMESH_STACK_DEPTH; i++)
        if (!iormesh_py_step())
            break;
    if (!w->ev.nr)
        goto native;
    iormesh_code_walk_send(w);
    return 0;
native:
    bpf_tail_call(ctx, &code_stack_progs, IORMESH_KIND_COPY);
    return 0;
}

// ---- Ruby ----

// RString and RArray: T_STRING 5 and T_ARRAY 7 in the flags' low 5 bits,
// FL_USER1 says a string is not embedded and an array is.
#define IORMESH_RB_T_MASK 0x1f
#define IORMESH_RB_T_ARRAY 7
#define IORMESH_RB_USER1 (1ULL << 13)

static __always_inline void iormesh_rb_text(struct iormesh_lang *l, __u64 obj, __u32 *len, __u8 *dst, __u32 cap) {
    __u64 flags = iormesh_user_u64(obj), n, data;

    if (flags & IORMESH_RB_USER1) {
        n = iormesh_user_u64(obj + 16);
        data = iormesh_user_u64(obj + 24);
    } else if (l->w[IORMESH_L_STR_NEW]) {
        n = iormesh_user_u64(obj + 16);
        data = obj + 24;
    } else {
        n = (flags >> 14) & 0x1f;
        data = obj + 16;
    }
    if (n > (1 << 20))
        n = 0;
    *len = (__u32)n;
    iormesh_bounded_text(dst, cap, data, n);
}

// iormesh_rb_code describes the method body at body as id, once.
__noinline int iormesh_rb_code(__u64 body, __u64 id) {
    struct iormesh_code_pending *p = iormesh_code_note();
    struct iormesh_lang *l = iormesh_lang_of();
    struct iormesh_code_key key = {.id = id};
    struct lang_code_event *ev;
    __u64 image, path, flags;
    __u32 one = 1;

    if (!p || !l)
        return 0;
    image = iormesh_image_tag();
    key.pid = p->pid;
    key.image = image;
    if (iormesh_code_seen(&key))
        return 0;
    ev = iormesh_code_event(p, id, image);
    if (!ev)
        return 0;
    // location.pathobj: the path, or an array of the path and the real path.
    path = iormesh_user_u64(body + 64);
    flags = iormesh_user_u64(path);
    if ((flags & IORMESH_RB_T_MASK) == IORMESH_RB_T_ARRAY)
        path = iormesh_user_u64(flags & IORMESH_RB_USER1 ? path + 16 : iormesh_user_u64(path + 32));
    iormesh_rb_text(l, iormesh_user_u64(body + 80), &ev->name_len, ev->name, sizeof(ev->name));
    iormesh_rb_text(l, path, &ev->file_len, ev->file, sizeof(ev->file));
    bpf_ringbuf_submit(ev, 0);
    bpf_map_update_elem(&lang_seen_map, &key, &one, BPF_ANY);
    return 0;
}

static __always_inline __u32 iormesh_popcount(__u64 x) {
    x -= (x >> 1) & 0x5555555555555555ULL;
    x = (x & 0x3333333333333333ULL) + ((x >> 2) & 0x3333333333333333ULL);
    x = (x + (x >> 4)) & 0x0f0f0f0f0f0f0f0fULL;
    return (__u32)((x * 0x0101010101010101ULL) >> 56);
}

// iormesh_rb_line is iseq.c's calc_lineno: the line of instruction pos of a
// method body, through its succinct index (succ_index_table: 6 words of
// 7-bit ranks for the first 54 instructions, then blocks of 512: a 4-byte
// rank, 9-bit ranks of the 64-bit words, 8 words of bits; 80 bytes).
__noinline int iormesh_rb_line(__u64 body, __u32 pos) {
    struct iormesh_lang *l = iormesh_lang_of();
    __u64 info, entries, succ, bits, ranks;
    __u32 size, index, block, bit, word;

    if (!l)
        return 0;
    info = body + l->w[IORMESH_L_INSNS_INFO];
    entries = iormesh_user_u64(info);
    size = iormesh_user_u32(info + 16);
    succ = iormesh_user_u64(info + 24);
    if (!entries || !size)
        return 0;
    if (size == 1) {
        index = 1;
    } else if (!succ) {
        return 0;
    } else if (pos < 54) {
        bits = iormesh_user_u64(succ + (pos / 9) * 8);
        index = (__u32)(bits >> ((pos % 9) * 7)) & 0x7f;
    } else {
        block = (pos - 54) / 512;
        bit = (pos - 54) % 512;
        word = bit / 64;
        succ += 48 + (__u64)block * 80;
        ranks = iormesh_user_u64(succ + 8);
        bits = iormesh_user_u64(succ + 16 + word * 8);
        index = iormesh_user_u32(succ) + (word ? (__u32)(ranks >> ((word - 1) * 9)) & 0x1ff : 0) +
                iormesh_popcount(bits << (63 - bit % 64));
    }
    if (!index || index > size)
        return 0;
    return (int)iormesh_user_u32(entries + (__u64)(index - 1) * l->w[IORMESH_L_ENTRY_SIZE]);
}

// iormesh_rb_context is the thread's execution context: the thread-local
// ruby_current_ec, in the executable's TLS block or, for a libruby, in the
// block the dynamic thread vector names (glibc: at fs:8, 16 bytes a module).
static __always_inline __u64 iormesh_rb_context(struct iormesh_lang *l, __u64 base) {
    __u64 tp = iormesh_thread_pointer(), module, block;

    if (!tp)
        return 0;
    if (!l->w[IORMESH_L_SYM0])
        return iormesh_user_u64(tp + l->w[IORMESH_L_SYM1]);
    module = iormesh_user_u64(base + l->w[IORMESH_L_SYM0]);
    if (!module || module > 4096)
        return 0;
    block = iormesh_user_u64(iormesh_user_u64(tp + 8) + module * 16);
    if (!block || block == ~0ULL)
        return 0;
    return iormesh_user_u64(block + l->w[IORMESH_L_SYM1]);
}

// iormesh_rb_step takes the walk's control frame (rb_control_frame_t: pc, sp,
// iseq) and goes to its caller; 0 at the end.
__noinline int iormesh_rb_step(void) {
    struct iormesh_lang *l = iormesh_lang_of();
    struct iormesh_code_walk *w = iormesh_code_walk_of();
    __u64 f[3] = {}, body, code, id;
    __u32 pos;

    if (!l || !w || w->frame >= w->end || w->ev.nr >= IORMESH_STACK_DEPTH ||
        bpf_probe_read_user(f, sizeof(f), (void *)w->frame))
        return 0;
    w->frame += l->w[IORMESH_L_CFP_SIZE];
    // A frame without pc is a C method's or a C block's.
    if (!f[0] || !f[2])
        return 1;
    body = iormesh_user_u64(f[2] + 16);
    code = iormesh_user_u64(body + 8);
    if (!body || !code)
        return 1;
    // The pc is already at the next instruction.
    pos = (__u32)((f[0] - code) / 8);
    if (pos)
        pos--;
    id = iormesh_sample_mix(body) ^ iormesh_sample_mix(code) ^ iormesh_user_u64(body + 80);
    iormesh_code_walk_add(w, id, iormesh_rb_line(body, pos));
    iormesh_rb_code(body, id);
    return 1;
}

SEC("tracepoint/raw_syscalls/sys_enter")
int handle_code_ruby(void *ctx) {
    struct iormesh_code_pending *p = iormesh_code_note();
    struct iormesh_lang *l = iormesh_lang_of();
    __u64 base, ec, end, cfp, head[3] = {};
    struct iormesh_code_walk *w;

    if (!p || !l)
        return 0;
    base = iormesh_find_base(p->pid);
    if (!base && l->w[IORMESH_L_LIB_DYN])
        goto native;
    ec = iormesh_rb_context(l, base);
    // rb_execution_context_t: vm_stack, vm_stack_size, cfp. The control
    // frames grow down from the stack's end.
    if (!ec || bpf_probe_read_user(head, sizeof(head), (void *)ec))
        goto native;
    end = head[0] + head[1] * 8;
    cfp = head[2];
    if (!cfp)
        goto native;
    w = iormesh_code_walk_begin(p, l, IORMESH_KIND_RUBY, cfp, end);
    if (!w)
        return 0;
    for (int i = 0; i < IORMESH_STACK_DEPTH * 2; i++)
        if (!iormesh_rb_step())
            break;
    if (!w->ev.nr)
        goto native;
    iormesh_code_walk_send(w);
    return 0;
native:
    bpf_tail_call(ctx, &code_stack_progs, IORMESH_KIND_COPY);
    return 0;
}

// ---- Bash ----

// hash_string (hashlib.c, 32-bit FNV-1) of the array variables' names.
#define IORMESH_BASH_HASH_FUNCNAME 0x2c56946aU
#define IORMESH_BASH_HASH_SOURCE 0x929d46fdU
#define IORMESH_BASH_HASH_LINENO 0x59e6c8adU

// iormesh_bash_array is the first element of the array variable whose name
// hashes to hash, in the hash table at table (HASH_TABLE: buckets, their
// number, a power of two; BUCKET_CONTENTS: next, key, data, hash). data is a
// SHELL_VAR, its value at 8 an ARRAY with the list's head at 16, or up to
// Bash 5.1 the number of elements there and the head at 24.
__noinline __u64 iormesh_bash_array(__u64 table, __u32 hash) {
    __u32 buckets = iormesh_user_u32(table + 8);
    __u64 item, array, head;

    if (!buckets)
        return 0;
    item = iormesh_user_u64(iormesh_user_u64(table) + (__u64)(hash & (buckets - 1)) * 8);
    for (int i = 0; i < 32 && item; i++) {
        if (iormesh_user_u32(item + 24) == hash) {
            array = iormesh_user_u64(iormesh_user_u64(item + 16) + 8);
            head = array ? iormesh_user_u64(array + 16) : 0;
            if (head < (1 << 20))
                head = array ? iormesh_user_u64(array + 24) : 0;
            return head ? iormesh_user_u64(head + 16) : 0;
        }
        item = iormesh_user_u64(item);
    }
    return 0;
}

// iormesh_bash_next copies element *item's value (ARRAY_ELEMENT: ind, value,
// next) and steps to the next. The list is a ring: its head has index -1.
static __always_inline int iormesh_bash_next(__u64 *item, __u8 *dst, __u32 size) {
    __u64 e[3] = {};

    dst[0] = 0;
    if (!*item || bpf_probe_read_user(e, sizeof(e), (void *)*item) || (__s64)e[0] < 0)
        return 0;
    bpf_probe_read_user_str(dst, size, (void *)e[1]);
    *item = e[2];
    return 1;
}

SEC("tracepoint/raw_syscalls/sys_enter")
int handle_code_bash(void *ctx) {
    struct iormesh_code_pending *p = iormesh_code_note();
    struct iormesh_lang *l = iormesh_lang_of();
    __u64 base, table, func, file, line;
    struct bash_stack_event *ev;
    __u32 nr = 0;

    if (!p || !l)
        return 0;
    base = iormesh_find_base(p->pid);
    // global_variables is a VAR_CONTEXT, its hash table at 32.
    table = iormesh_user_u64(iormesh_user_u64(base + l->w[IORMESH_L_SYM0]) + 32);
    if (!table)
        goto native;
    ev = bpf_ringbuf_reserve(&event_map, sizeof(struct bash_stack_event), 0);
    if (!ev) {
        ior_count_ringbuf_drop();
        return 0;
    }
    ev->event_type = BASH_STACK_EVENT;
    ev->trace_id = 0;
    ev->time = p->time;
    ev->pid = p->pid;
    ev->tid = p->tid;
    ev->image = iormesh_image_tag();
    ev->ip = iormesh_user_ip();
    ev->line = (__s32)iormesh_user_u32(base + l->w[IORMESH_L_SYM1]);
    ev->script[0] = 0;
    bpf_probe_read_user_str(ev->script, sizeof(ev->script),
                            (void *)iormesh_user_u64(base + l->w[IORMESH_L_SYM2]));
    func = iormesh_bash_array(table, IORMESH_BASH_HASH_FUNCNAME);
    file = iormesh_bash_array(table, IORMESH_BASH_HASH_SOURCE);
    line = iormesh_bash_array(table, IORMESH_BASH_HASH_LINENO);
    for (__u32 i = 0; i < IORMESH_BASH_FRAMES; i++) {
        int ok = iormesh_bash_next(&func, &ev->func[i * IORMESH_BASH_FUNC], IORMESH_BASH_FUNC);

        iormesh_bash_next(&file, &ev->file[i * IORMESH_BASH_FILE], IORMESH_BASH_FILE);
        iormesh_bash_next(&line, &ev->lineno[i * IORMESH_BASH_LINE], IORMESH_BASH_LINE);
        if (!ok)
            break;
        nr = i + 1;
    }
    ev->nr = nr;
    bpf_ringbuf_submit(ev, 0);
    return 0;
native:
    bpf_tail_call(ctx, &code_stack_progs, IORMESH_KIND_COPY);
    return 0;
}

// ---- Native code ----

// iormesh_stack_regs copies the registers an unwinder needs
// (stack_copy_event) and returns the stack pointer.
static __always_inline __u64 iormesh_stack_regs(__u64 *out) {
    struct pt_regs *regs = iormesh_user_regs();
#if defined(__TARGET_ARCH_arm64)
    struct user_pt_regs___iormesh *u = (struct user_pt_regs___iormesh *)regs;

    out[0] = BPF_CORE_READ(u, pc);
    out[1] = BPF_CORE_READ(u, sp);
    out[2] = BPF_CORE_READ(u, regs[29]);
    out[3] = BPF_CORE_READ(u, regs[30]);
    bpf_core_read(&out[4], 10 * sizeof(__u64), &u->regs[19]);
    out[14] = out[15] = 0;
#else
    out[0] = BPF_CORE_READ(regs, ip);
    out[1] = BPF_CORE_READ(regs, sp);
    out[2] = BPF_CORE_READ(regs, bp);
    out[3] = BPF_CORE_READ(regs, bx);
    out[4] = BPF_CORE_READ(regs, r12);
    out[5] = BPF_CORE_READ(regs, r13);
    out[6] = BPF_CORE_READ(regs, r14);
    out[7] = BPF_CORE_READ(regs, r15);
    out[8] = out[9] = out[10] = out[11] = 0;
    out[12] = out[13] = out[14] = out[15] = 0;
#endif
    return out[1];
}

// iormesh_copy_room says whether the ring has room for stack copies: they
// are ~200 times an event's size, and must never cost a traced call its
// record. Past a quarter of the ring the call goes without its stack.
static __always_inline int iormesh_copy_room(void) {
    __u64 *skipped;
    __u32 zero = 0;

    if (bpf_ringbuf_query(&event_map, BPF_RB_AVAIL_DATA) < bpf_ringbuf_query(&event_map, BPF_RB_RING_SIZE) / 4)
        return 1;
    skipped = bpf_map_lookup_elem(&code_stack_skip, &zero);
    if (skipped)
        (*skipped)++;
    return 0;
}

#define IORMESH_COPY_STEP 512

SEC("tracepoint/raw_syscalls/sys_enter")
int handle_code_copy(void *ctx) {
    struct iormesh_code_pending *p = iormesh_code_note();
    struct stack_copy_event *ev;
    __u32 len = 0;
    __u64 sp;

    if (!p)
        return 0;
    if (!iormesh_has_user_regs()) {
        iormesh_stack_send(ctx, p->pid, p->tid, p->time);
        return 0;
    }
    if (!iormesh_copy_room())
        return 0;
    ev = bpf_ringbuf_reserve(&event_map, sizeof(struct stack_copy_event), 0);
    if (!ev) {
        ior_count_ringbuf_drop();
        return 0;
    }
    ev->event_type = STACK_COPY_EVENT;
    ev->trace_id = 0;
    ev->time = p->time;
    ev->pid = p->pid;
    ev->tid = p->tid;
    ev->reserved = 0;
    ev->image = iormesh_image_tag();
    sp = iormesh_stack_regs(ev->regs);
    // The whole copy at once, or, near the stack's end, step by step.
    if (!bpf_probe_read_user(ev->stack, sizeof(ev->stack), (void *)sp)) {
        len = sizeof(ev->stack);
    } else {
        for (__u32 off = 0; off < IORMESH_STACK_COPY; off += IORMESH_COPY_STEP) {
            if (bpf_probe_read_user(&ev->stack[off], IORMESH_COPY_STEP, (void *)(sp + off)))
                break;
            len = off + IORMESH_COPY_STEP;
        }
    }
    ev->len = len;
    bpf_ringbuf_submit(ev, 0);
    return 0;
}

SEC("tracepoint/raw_syscalls/sys_enter")
int handle_code_frameptr(void *ctx) {
    struct iormesh_code_pending *p = iormesh_code_note();

    if (p)
        iormesh_stack_send(ctx, p->pid, p->tid, p->time);
    return 0;
}

// iormesh_ask_exe tells userspace about an executable it has not described
// yet, once: the zero entry stands until it answers.
static __always_inline void iormesh_ask_exe(struct iormesh_code_pending *p, struct iormesh_exe_key *key) {
    struct lang_exe_event *ev;
    struct iormesh_lang *none;
    __u32 zero = 0;

    none = bpf_map_lookup_elem(&lang_zero_map, &zero);
    if (!none || bpf_map_update_elem(&lang_exe_map, key, none, BPF_NOEXIST))
        return;
    ev = bpf_ringbuf_reserve(&event_map, sizeof(struct lang_exe_event), 0);
    if (!ev) {
        ior_count_ringbuf_drop();
        bpf_map_delete_elem(&lang_exe_map, key);
        return;
    }
    ev->event_type = LANG_EXE_EVENT;
    ev->trace_id = 0;
    ev->time = p->time;
    ev->pid = p->pid;
    ev->tid = p->tid;
    ev->ino = key->ino;
    ev->dev = key->dev;
    ev->size = key->size;
    ev->image = iormesh_image_tag();
    bpf_ringbuf_submit(ev, 0);
}

SEC("tracepoint/raw_syscalls/sys_enter")
int handle_code_stack(void *ctx) {
    struct iormesh_code_pending *p = iormesh_code_note();
    struct iormesh_lang *l;
    __u32 kind = IORMESH_KIND_COPY;

    if (!p || !p->armed)
        return 0;
    p->armed = 0;
    if (p->pid_tgid != bpf_get_current_pid_tgid())
        return 0;
    p->exe.ino = p->exe.dev = p->exe.size = 0;
    if (iormesh_exe_of(&p->exe)) {
        l = bpf_map_lookup_elem(&lang_exe_map, &p->exe);
        if (l)
            kind = (__u32)l->w[IORMESH_L_KIND];
        else
            iormesh_ask_exe(p, &p->exe);
    }
    bpf_tail_call(ctx, &code_stack_progs, kind);
    return 0;
}
