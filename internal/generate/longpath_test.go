package generate

import (
	"strings"
	"testing"
)

// TestGeneratePathHooksWrapTheCapture: each recoverable path of an enter
// handler is captured between filter.c's hooks that tell a cut path, with the
// stash of its own slot; exec's, which no exit recovers, is not.
func TestGeneratePathHooksWrapTheCapture(t *testing.T) {
	body := handlerBody(t, generateFromPair(t, FormatMoveMount, FormatExitMoveMount), "sys_enter_move_mount")
	at := 0
	for _, want := range []string{
		"    __u64 oldname_ptr = iormesh_path_begin(ev->oldname, ctx->args[1]);\n",
		"bpf_probe_read_user_str(ev->oldname,",
		"    iormesh_path_end(tid, ev->oldname, &ev->oldname_status, oldname_ptr);\n",
		"    __u64 newname_ptr = iormesh_path_begin(ev->newname, ctx->args[3]);\n",
		"bpf_probe_read_user_str(ev->newname,",
		"    iormesh_path_end2(tid, ev->newname, &ev->newname_status, newname_ptr);\n",
	} {
		i := strings.Index(body[at:], want)
		if i < 0 {
			t.Fatalf("%q missing or out of order in:\n%s", want, body)
		}
		at += i + len(want)
	}
	requireNotContains(t, generateFromPair(t, FormatExecveat, FormatExitExecveat), "iormesh_path_")
}
