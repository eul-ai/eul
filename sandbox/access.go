// Package sandbox limits what tools can change and reach, and asks for the
// access that goes beyond those limits.
package sandbox

import (
	"context"
	"path/filepath"
	"slices"
)

// AccessRequest is what a command or file change needs beyond reading files.
type AccessRequest struct {
	Subject     string   `json:"subject"` // command or path
	Network     bool     `json:"network,omitempty"`
	Write       []string `json:"write,omitempty"`       // folders, absolute and without symlinks
	Unsandboxed bool     `json:"unsandboxed,omitempty"` // no limits at all
}

// Authorizer returns nil to allow a request. The error tells the agent why it
// was denied.
type Authorizer func(context.Context, AccessRequest) error

// Covers reports whether other needs nothing beyond access. Running without
// limits is never covered, so it always takes a new approval.
func (access AccessRequest) Covers(other AccessRequest) bool {
	switch {
	case other.Unsandboxed:
		return false
	case other.Network && !access.Network:
		return false
	}
	return !slices.ContainsFunc(other.Write, func(folder string) bool {
		_, _, found := containing(access.Write, folder)
		return !found
	})
}

// containing returns the folder that path is in, and its name relative to it.
func containing(folders []string, path string) (folder, name string, found bool) {
	for _, folder := range folders {
		name, err := filepath.Rel(folder, path)
		if err == nil && filepath.IsLocal(name) {
			return folder, name, true
		}
	}
	return "", "", false
}
