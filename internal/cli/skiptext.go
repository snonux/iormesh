package cli

import (
	"fmt"
	"strings"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/schema"
)

// skippedText is the summary's part about which programs the kernel
// skipped, and what can be missing because of it (task hs4): the host-wide
// "skipped runs N" alone named neither. It is empty when no program was
// skipped, so a clean run's line is unchanged. The same drops are in the
// trace (skipped_runs with args.program); the effect text comes from
// schema.SkipEffect, so `iormeshctl` words it the same.
func skippedText(l bpf.Losses) string {
	var b strings.Builder
	for _, s := range l.Skipped {
		fmt.Fprintf(&b, "; skipped program %s: %d runs, %s", s.Program, s.Runs, schema.SkipEffect(s.Program))
	}
	return b.String()
}
