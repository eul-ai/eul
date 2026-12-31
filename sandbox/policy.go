package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
)

const shell = "bash"

// Policy is what a session's tools may do without asking.
type Policy struct {
	Unrestricted bool
	Writable     []string // folders, absolute and without symlinks
	Cache        string   // replaces the user's cache folder for commands
	Authorizer   Authorizer
}

// NewPolicy allows changes in the working directory, the temp folders and a
// cache folder that all projects share.
func NewPolicy(cwd string, authorizer Authorizer) (Policy, error) {
	userCache, err := os.UserCacheDir()
	if err != nil {
		return Policy{}, fmt.Errorf("sandbox: %w", err)
	}
	cache := filepath.Join(userCache, "eul")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return Policy{}, fmt.Errorf("sandbox: %w", err)
	}

	policy := Policy{Cache: cache, Authorizer: authorizer}
	for _, folder := range append([]string{cwd, "/tmp", os.TempDir(), cache}, systemFolders...) {
		resolved, err := filepath.EvalSymlinks(folder)
		if err != nil {
			return Policy{}, fmt.Errorf("sandbox: %w", err)
		}
		if !slices.Contains(policy.Writable, resolved) {
			policy.Writable = append(policy.Writable, resolved)
		}
	}
	return policy, nil
}

// Authorize returns the access to run a command with, after asking for what the
// policy does not allow already.
func (p Policy) Authorize(ctx context.Context, request AccessRequest) (AccessRequest, error) {
	switch {
	case p.Unrestricted:
		return AccessRequest{Unsandboxed: true}, nil
	case request.Unsandboxed:
		request = AccessRequest{Subject: request.Subject, Unsandboxed: true}
		return request, p.Authorizer(ctx, request)
	}

	var folders []string
	for _, folder := range request.Write {
		if !filepath.IsAbs(folder) {
			return AccessRequest{}, fmt.Errorf("%s is not an absolute path", folder)
		}
		resolved, err := resolve(filepath.Clean(folder))
		if err != nil {
			return AccessRequest{}, err
		}
		if _, _, found := containing(p.Writable, resolved); !found {
			folders = append(folders, resolved)
		}
	}
	request.Write = folders

	if request.Network || len(folders) > 0 {
		if err := p.Authorizer(ctx, request); err != nil {
			return AccessRequest{}, err
		}
	}
	for _, folder := range folders {
		if err := os.MkdirAll(folder, 0o777); err != nil {
			return AccessRequest{}, err
		}
	}
	request.Write = slices.Concat(p.Writable, folders)
	return request, nil
}

// OpenFolder returns a folder through which the file at path can be changed,
// and the file's name in it. It asks first when the policy does not allow that.
func (p Policy) OpenFolder(ctx context.Context, path string) (*os.Root, string, error) {
	target, err := resolve(path)
	if err != nil {
		return nil, "", err
	}

	folder, name, found := containing(p.Writable, target)
	if !found {
		folder, name = filepath.Split(target)
		folder = filepath.Clean(folder)
		if _, err := p.Authorize(ctx, AccessRequest{Subject: target, Write: []string{folder}}); err != nil {
			return nil, "", err
		}
		if err := os.MkdirAll(folder, 0o777); err != nil {
			return nil, "", err
		}
	}

	root, err := os.OpenRoot(folder)
	return root, name, err
}

// resolve follows the symlinks in an absolute path, the end of which may not
// exist yet.
func resolve(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return resolved, err
	}
	if _, err := os.Lstat(path); err == nil {
		return "", fmt.Errorf("%s is a dangling symlink", path)
	}

	parent, err := resolve(filepath.Dir(path))
	return filepath.Join(parent, filepath.Base(path)), err
}

// Command prepares a script to run with the given access. It has no controlling
// terminal, so it cannot type into the one eul runs in.
func (p Policy) Command(ctx context.Context, script string, access AccessRequest) *exec.Cmd {
	command := exec.CommandContext(ctx, shell, "-c", script)
	command.Env = os.Environ()
	if !access.Unsandboxed && command.Err == nil {
		command = confine(ctx, command.Args, command.Path, access)
		// Go ignores XDG_CACHE_HOME on macOS.
		command.Env = append(os.Environ(), "XDG_CACHE_HOME="+p.Cache, "GOCACHE="+filepath.Join(p.Cache, "go-build"))
	}
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return command
}
