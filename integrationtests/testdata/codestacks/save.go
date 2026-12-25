// The Go program of TestCodeStacks; see save.c.
package main

import (
	"fmt"
	"os"
	"time"
)

type store struct{}

// saveOrder is inlined into handle: the runtime's tables still name it.
func (store) saveOrder(path string) error {
	f, err := os.Create(path) // the open
	if err != nil {
		return err
	}
	return f.Close()
}

//go:noinline
func handle(s store, path string) {
	if err := s.saveOrder(path); err != nil { // the call
		panic(err)
	}
}

func main() {
	startup := os.Getenv("IORMESH_WORKLOAD_STARTUP_FILE")
	fmt.Println(os.Getpid())
	for {
		if _, err := os.Stat(startup); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	for range 50 {
		handle(store{}, os.Args[len(os.Args)-1])
		time.Sleep(100 * time.Millisecond)
	}
}
