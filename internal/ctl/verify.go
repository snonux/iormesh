package ctl

import (
	"fmt"
	"os"

	"aead.dev/minisign"

	"git.buetow.org/iormesh/internal/ctlhome"
	"git.buetow.org/iormesh/internal/release"
	"git.buetow.org/iormesh/internal/termsafe"
)

// keyFileName is the pinned release key in the controller's home, next to
// servers.yaml (decision #28: the key is pinned at the controller; the
// server's root-owned copy is etc/minisign.pub in the tracer's home).
const keyFileName = ctlhome.Key

// defaultKeyPath is minisign.pub in the controller's home.
func defaultKeyPath() (string, error) { return ctlhome.File(keyFileName) }

// pinnedKey reads the pinned release key at path, or at the default
// path when path is empty. It must be the operator's own file, writable by
// nobody else: whoever could swap it could have any build verified.
func pinnedKey(path string, e env) (minisign.PublicKey, error) {
	if path == "" {
		var err error
		if path, err = e.releaseKey(); err != nil {
			return minisign.PublicKey{}, err
		}
	}
	return release.ReadKeyFile(path, os.Getuid())
}

// verifyCommand checks release binaries against their FILE.minisig with
// the pinned key — the check deploy runs before it pushes a tracer
// (decision #28), available on its own so an operator can vet dist/ or a
// downloaded build. Every FILE is checked; one failure fails the command.
func verifyCommand(args []string, e env) error {
	fs := newFlagSet("verify", e.stderr)
	keyPath := fs.String("key", "", "pinned minisign public key (default ~/.iormesh/"+keyFileName+")")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("%w: verify takes one or more FILEs", errUsage)
	}
	key, err := pinnedKey(*keyPath, e)
	if err != nil {
		return err
	}
	failed := 0
	for _, path := range fs.Args() {
		m, err := release.VerifyFile(key, path)
		if err != nil {
			_, _ = fmt.Fprintf(e.stderr, "iormeshctl: %s: FAILED: %s\n", safe(path), errText(err))
			failed++
			continue
		}
		// Quoted like deploy's printVerified: a path may hold any byte.
		_, _ = fmt.Fprintf(e.stdout, "%s: OK, signed %s %s\n", termsafe.String(path),
			termsafe.String(m.File), termsafe.String(m.Version))
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d files failed verification", failed, fs.NArg())
	}
	return nil
}
