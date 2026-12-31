package release

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"aead.dev/minisign"

	"git.buetow.org/iormesh/internal/identity"
	"git.buetow.org/iormesh/internal/project"
)

// IdentityFile accepts only project-scoped basenames, never a path.
func IdentityFile(name string) bool {
	p, ok := strings.CutSuffix(name, ".identity")
	return ok && project.Valid(p)
}

// SignIdentity requires explicit selection outside the release signing loop.
func SignIdentity(key minisign.PrivateKey, path, version string, now time.Time) error {
	name := filepath.Base(path)
	if !IdentityFile(name) {
		return fmt.Errorf("rules must be named PROJECT.identity")
	}
	data, err := ReadFile(path, identity.MaxBytes, nil)
	if err != nil {
		return err
	}
	if _, err := identity.Parse(data); err != nil {
		return err
	}
	sig, err := Sign(key, data, Meta{File: name, Version: version}, now)
	if err != nil {
		return err
	}
	return replaceFile(path+SigSuffix, sig)
}
