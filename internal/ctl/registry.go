package ctl

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"git.buetow.org/iormesh/internal/federate"
)

// ownedFlags are flags the registry entry or deploy sets itself — the
// project label, the target (-pattern, -listen-port, -pid), the trace
// output (-out) and a clone's host identity (-host-id, which deploy
// derives and records, decision #77) — plus iormeshctl's own -registry.
// Passed through as well
// they would contradict the entry — or, since Go's flag parsing stops at
// HOST, be an iormeshctl flag the operator put after the host by mistake —
// so add refuses them instead of storing them. The trace directory, spool
// and agent are not here: deploy pins them to fixed paths rather than
// owning them, and add refuses other values through checkDeployFlags.
var ownedFlags = map[string]bool{
	"project": true, "pattern": true, "listen-port": true, "pid": true,
	"out": true, "registry": true, "host-id": true,
}

// addCommand registers a project on a host: iormeshctl add -project NAME
// (-pattern GLOB | -listen-port N) [-java] [-stacks] [-home DIR] HOST [TRACER-FLAG...]. Only the
// registry file changes; nothing contacts the host until deploy. Tracer
// flags every later deploy would refuse (checkDeployFlags: a refused flag,
// or -trace-dir/-spool/-agent off its pinned path) are refused here too:
// stored, they would fail each deploy naming the host, and no command
// edits flags, so the only cure would be rm and add.
func addCommand(args []string, e env) error {
	fs := newFlagSet("add", e.stderr)
	name := fs.String("project", "", "project label (required, decision #21)")
	pattern := fs.String("pattern", "", "glob matched against the target's command line")
	port := fs.Uint("listen-port", 0, "trace whoever listens on this TCP port")
	home := fs.String("home", "", "the directory that holds everything of the tracer on HOST "+
		"(default /opt/iormesh, or the registered host's; docs/security.md names the limits of another)")
	java := fs.Bool("java", false, "trace the Java code behind every step: adds the -spool and -agent of this project")
	stacks := fs.Bool("stacks", false, "trace the Go, Rust, C, C++, Python, Ruby or Bash code behind every step: "+
		"adds -native-stacks")
	path := fs.String("registry", "", "registry file (default ~/.iormesh/servers.yaml)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("%w: add needs a HOST", errUsage)
	}
	if *port > 65535 {
		return fmt.Errorf("%w: -listen-port %d: out of range", errUsage, *port)
	}
	host, flags := fs.Arg(0), tracerFlags(fs.Args()[1:])
	if err := checkTracerFlags(flags); err != nil {
		return err
	}
	p := federate.Project{Name: *name, Flags: flags,
		Target: federate.Target{Pattern: *pattern, ListenPort: uint16(*port)}}
	return editRegistry(*path, e, func(r *federate.Registry) error {
		if *java {
			p.Flags = append(javaFlags(r, host, *home, p.Name), p.Flags...)
		}
		if *stacks {
			p.Flags = append([]string{"-native-stacks"}, p.Flags...)
		}
		if err := r.Add(host, *home, p); err != nil {
			return err
		}
		// After Add: the pinned paths are in the home the host has now.
		srv, err := r.Lookup(host)
		if err != nil {
			return err
		}
		if err := checkDeployFlags(p, srv.TracerHome()); err != nil {
			return fmt.Errorf("%w: %w", errUsage, err)
		}
		return nil
	}, fmt.Sprintf("added %s project %s", host, *name))
}

// javaFlags are the tracer flags that turn on the Java agent for project
// name on host: the one spool and jar a deployed session may use
// (checkDeployFlags), in home, or without one in the home the host is
// registered with. They are stored spelled out, so an entry reads the
// same however it was added.
func javaFlags(r *federate.Registry, host, home, name string) []string {
	h := federate.Server{Home: home}.TracerHome()
	if srv, err := r.Lookup(host); err == nil && home == "" {
		h = srv.TracerHome()
	}
	return []string{"-spool", h.Spool(name), "-agent", h.Agent()}
}

// editRegistry loads the registry, applies edit and saves it, then reports
// done on stdout. A failed edit leaves the file untouched.
func editRegistry(path string, e env, edit func(*federate.Registry) error, done string) error {
	if path == "" {
		var err error
		if path, err = e.registry(); err != nil {
			return err
		}
	}
	r, err := federate.LoadRegistry(path)
	if err != nil {
		return err
	}
	if err := edit(&r); err != nil {
		return err
	}
	if err := r.Save(path); err != nil {
		return err
	}
	_, err = fmt.Fprintf(e.stdout, "%s (%s)\n", safe(done), safe(path))
	return err
}

// tracerFlags drops the "--" an operator may put between HOST and the
// tracer flags.
func tracerFlags(rest []string) []string {
	if len(rest) > 0 && rest[0] == "--" {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return nil
	}
	return rest
}

// checkTracerFlags refuses ownedFlags in either spelling (-x, --x, -x=v).
func checkTracerFlags(flags []string) error {
	if f := firstOwnedFlag(flags); f != "" {
		return fmt.Errorf("%w: %s after HOST: iormeshctl flags go before HOST, "+
			"and the registry entry sets the tracer's", errUsage, f)
	}
	return nil
}

// firstOwnedFlag returns the first of flags naming an ownedFlags entry,
// or "". add refuses it when storing an entry, deploy when starting one
// (a hand-edited or older registry may carry it; it still loads).
func firstOwnedFlag(flags []string) string {
	for _, f := range flags {
		if !strings.HasPrefix(f, "-") {
			continue
		}
		key, _, _ := strings.Cut(strings.TrimLeft(f, "-"), "=")
		if ownedFlags[key] {
			return f
		}
	}
	return ""
}

func newFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}
