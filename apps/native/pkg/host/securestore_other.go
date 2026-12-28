//go:build !darwin && !windows && !linux

package host

type unavailableSecretStore struct{}

func systemSecretStore() SecretStore { return unavailableSecretStore{} }

func (unavailableSecretStore) Get(string, string) (string, error) {
	return "", ErrSecretStoreUnavailable
}
func (unavailableSecretStore) Set(string, string, string) error { return ErrSecretStoreUnavailable }
func (unavailableSecretStore) Delete(string, string) error      { return ErrSecretStoreUnavailable }
func (unavailableSecretStore) Available() bool                  { return false }
