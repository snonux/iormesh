//go:build !amd64

package internal_test

import "golang.org/x/sys/unix"

// childDup2 is dup3 without flags on an architecture without dup2(2)
// (arm64): the same copy, through the handler that judges both
// descriptors the same way.
func childDup2(oldfd, newfd int) error { return unix.Dup3(oldfd, newfd, 0) }
