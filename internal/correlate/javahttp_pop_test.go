package correlate

import (
	"testing"
	"unsafe"
)

// TestPopHTTPDoesNotShift: taking the next queued record off the front
// moves no other record (task 1s4). Shifting the queue down on every pop
// made draining a backlog of n records cost n*n record copies: measured
// on the laptop, 10000 queued records took 1.9 s to drain and 50000 took
// 46 s, while a ring's backlog is bounded only by the ring's size.
func TestPopHTTPDoesNotShift(t *testing.T) {
	j, v := &JavaJoin{}, &jvm{} // a record always has its JVM, which counts it
	for i := range 4 {
		j.queue(pendingHTTP{boot: uint64(i + 1), v: v})
	}
	second := unsafe.Pointer(&j.https[1])
	if h := j.popHTTP(); h.boot != 1 {
		t.Fatalf("popped boot %d, want 1", h.boot)
	}
	if unsafe.Pointer(&j.https[0]) != second {
		t.Errorf("the queue's second record moved when the first was popped")
	}
	if len(j.https) != 3 || j.https[0].boot != 2 {
		t.Errorf("queue after pop: %d records, front boot %d; want 3, 2", len(j.https), j.https[0].boot)
	}
	j.queue(pendingHTTP{boot: 0, v: v}) // an earlier stamp still sorts to the front
	if j.https[0].boot != 0 || j.https[1].boot != 2 {
		t.Errorf("queue order after pop and insert: %d, %d; want 0, 2", j.https[0].boot, j.https[1].boot)
	}
	if v.queued != len(j.https) {
		t.Errorf("the JVM counts %d records queued, the queue holds %d", v.queued, len(j.https))
	}
}
