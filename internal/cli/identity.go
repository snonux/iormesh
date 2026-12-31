package cli

import (
	"context"
	"crypto/sha256"
	"flag"
	"fmt"
	"io"
	"strings"

	"git.buetow.org/iormesh/internal/identity"
	"git.buetow.org/iormesh/internal/javaattach"
	"git.buetow.org/iormesh/internal/release"
)

func identityCheck(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("identity-check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("rules", "", "version 1 application identity rules")
	cp := fs.String("classpath", "", "classpath of application jars (colon separated)")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *file == "" || *cp == "" {
		return fmt.Errorf("%w: identity-check needs -rules FILE -classpath JARS", errUsage)
	}
	b, err := release.ReadFile(*file, identity.MaxBytes, nil)
	if err != nil {
		return err
	}
	rules, err := identity.Parse(b)
	if err != nil {
		return err
	}
	return identity.Check(stdout, rules, *cp)
}

func (cfg *runConfig) identityRules(path string) error {
	if cfg.spool == "" || strings.ContainsAny(path, ",\n\r") {
		return fmt.Errorf("%w: -identity-rules needs -spool and a path without commas", errUsage)
	}
	file, err := trustedAgent(path)
	if err != nil {
		return fmt.Errorf("%w: -identity-rules: %v", errUsage, err)
	}
	if strings.ContainsAny(file, ",\n\r") {
		return fmt.Errorf("%w: invalid identity path", errUsage)
	}
	cfg.identity = file
	return nil
}

// Read only after confinement has checked the resolved path.
func identityDigest(path string) ([32]byte, error) {
	if path == "" {
		return [32]byte{}, nil
	}
	b, err := release.ReadFile(path, identity.MaxBytes, nil)
	if err != nil {
		return [32]byte{}, err
	}
	if _, err := identity.Parse(b); err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(b), nil
}

type identityLoader struct {
	agentLoader
	file string
}

func (l identityLoader) Load(ctx context.Context, r javaattach.Request) error {
	if !sameMountNS(r.PID) {
		return fmt.Errorf("identity rules require a shared mount namespace or a preloaded agent")
	}
	if err := agentReachable(r.PID, l.file, strings.TrimPrefix(r.Options, "spool=")); err != nil {
		return fmt.Errorf("identity rules: %w", err)
	}
	r.Options += ",identity=" + l.file
	return l.agentLoader.Load(ctx, r)
}
