package internal_test

import "golang.org/x/sys/unix"

// childDup2 is dup2(2) where the architecture has it, so the root test
// runs the dup2 handler's two-descriptor judgement (fdfilter_child_test.go).
func childDup2(oldfd, newfd int) error { return unix.Dup2(oldfd, newfd) }
