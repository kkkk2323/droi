//go:build linux

package host

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// linuxSecretStore uses Secret Service through libsecret's secret-tool. The
// secret is written on standard input, never in the arguments.
type linuxSecretStore struct{}

func systemSecretStore() SecretStore { return linuxSecretStore{} }

func (linuxSecretStore) Available() bool {
	_, err := exec.LookPath("secret-tool")
	return err == nil
}

func secretToolRun(ctx context.Context, stdin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "secret-tool", args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func (linuxSecretStore) Get(service, account string) (string, error) {
	if !(linuxSecretStore{}).Available() {
		return "", ErrSecretStoreUnavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := secretToolRun(ctx, "", "lookup", "service", service, "account", account)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", ErrSecretNotFound
		}
		return "", ErrSecretStoreUnavailable
	}
	return string(out), nil
}

func (linuxSecretStore) Set(service, account, secret string) error {
	if !(linuxSecretStore{}).Available() {
		return ErrSecretStoreUnavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := secretToolRun(ctx, secret, "store", "--label=Droi Git providers", "service", service, "account", account)
	if err != nil {
		return ErrSecretStoreUnavailable
	}
	return nil
}

func (linuxSecretStore) Delete(service, account string) error {
	if !(linuxSecretStore{}).Available() {
		return ErrSecretStoreUnavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := secretToolRun(ctx, "", "clear", "service", service, "account", account)
	if err != nil {
		// Clearing a missing item is fine.
		return nil
	}
	return nil
}
