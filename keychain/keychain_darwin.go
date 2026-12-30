//go:build darwin

package keychain

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

const (
	securityCommand = "/usr/bin/security"
	exitNotFound    = 44
)

func (Keychain) Get(ctx context.Context, account string) (string, error) {
	output, err := exec.CommandContext(ctx, securityCommand, "find-generic-password", "-s", service, "-a", account, "-w").Output()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() == exitNotFound:
		return "", ErrNotFound
	case errors.As(err, &exit):
		return "", fmt.Errorf("keychain: read secret: %s", strings.TrimSpace(string(exit.Stderr)))
	case err != nil:
		return "", fmt.Errorf("keychain: read secret: %w", err)
	}
	return strings.TrimSuffix(string(output), "\n"), nil
}

// Set gives the secret to the command as input, because other processes can see
// its arguments. It reads the secret back, because the command may exit with
// success when saving failed.
func (keychain Keychain) Set(ctx context.Context, account, secret string) error {
	command := exec.CommandContext(ctx, securityCommand, "-i")
	command.Stdin = strings.NewReader(fmt.Sprintf("add-generic-password -U -s %s -a %s -X %x\n", service, account, secret))
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("keychain: save secret: %w", err)
	}

	if saved, err := keychain.Get(ctx, account); err != nil || saved != secret {
		return fmt.Errorf("keychain: save secret: %s", strings.TrimSpace(string(output)))
	}
	return nil
}
