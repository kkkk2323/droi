package host

import "errors"

// Errors a SecretStore returns. A missing item is ErrSecretNotFound; a
// computer without a usable keychain is ErrSecretStoreUnavailable.
var (
	ErrSecretNotFound         = errors.New("secret not found")
	ErrSecretStoreUnavailable = errors.New("system secret store unavailable")
)

// SecretStore keeps small secrets in the operating system's credential
// store: macOS Keychain, Windows Credential Manager or Linux Secret Service.
// Implementations never put a secret on a child process's command line.
type SecretStore interface {
	Get(service, account string) (string, error)
	Set(service, account, secret string) error
	Delete(service, account string) error
	Available() bool
}

// SystemSecretStore returns this computer's SecretStore.
func SystemSecretStore() SecretStore { return systemSecretStore() }

// memorySecretStore is for tests and for platforms without a store.
type memorySecretStore struct {
	m map[string]string
}

func newMemorySecretStore() *memorySecretStore { return &memorySecretStore{m: map[string]string{}} }

func (m *memorySecretStore) key(service, account string) string { return service + "\x00" + account }

func (m *memorySecretStore) Get(service, account string) (string, error) {
	if v, ok := m.m[m.key(service, account)]; ok {
		return v, nil
	}
	return "", ErrSecretNotFound
}

func (m *memorySecretStore) Set(service, account, secret string) error {
	m.m[m.key(service, account)] = secret
	return nil
}

func (m *memorySecretStore) Delete(service, account string) error {
	delete(m.m, m.key(service, account))
	return nil
}

func (m *memorySecretStore) Available() bool { return true }
