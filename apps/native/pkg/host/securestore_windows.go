//go:build windows

package host

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	advapi32New = windows.NewLazySystemDLL("advapi32.dll")
	credWriteW  = advapi32New.NewProc("CredWriteW")
	credDeleteW = advapi32New.NewProc("CredDeleteW")
)

const credPersistLocalMachine = 2

// windowsSecretStore uses the Credential Manager; secrets are passed in the
// API call, never in a command line.
type windowsSecretStore struct{}

func systemSecretStore() SecretStore { return windowsSecretStore{} }

func (windowsSecretStore) Available() bool { return true }

func credTarget(service, account string) (string, error) {
	return service + "/" + account, nil
}

func (windowsSecretStore) Get(service, account string) (string, error) {
	target, err := windows.UTF16PtrFromString(service + "/" + account)
	if err != nil {
		return "", ErrSecretStoreUnavailable
	}
	var c *credential
	if ok, _, _ := credReadW.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&c))); ok == 0 || c == nil {
		return "", ErrSecretNotFound
	}
	defer credFree.Call(uintptr(unsafe.Pointer(c)))
	if c.CredentialBlob == nil || c.CredentialBlobSize == 0 {
		return "", nil
	}
	return string(unsafe.Slice(c.CredentialBlob, c.CredentialBlobSize)), nil
}

func (windowsSecretStore) Set(service, account, secret string) error {
	target, err := windows.UTF16PtrFromString(service + "/" + account)
	if err != nil {
		return ErrSecretStoreUnavailable
	}
	user, err := windows.UTF16PtrFromString(account)
	if err != nil {
		return ErrSecretStoreUnavailable
	}
	bytes := []byte(secret)
	var blob *byte
	if len(bytes) > 0 {
		blob = &bytes[0]
	}
	c := credential{
		Type:               credTypeGeneric,
		TargetName:         target,
		UserName:           user,
		CredentialBlobSize: uint32(len(bytes)),
		CredentialBlob:     blob,
		Persist:            credPersistLocalMachine,
	}
	ok, _, callErr := credWriteW.Call(uintptr(unsafe.Pointer(&c)), 0)
	if ok == 0 {
		_ = callErr
		return ErrSecretStoreUnavailable
	}
	return nil
}

func (windowsSecretStore) Delete(service, account string) error {
	target, err := windows.UTF16PtrFromString(service + "/" + account)
	if err != nil {
		return ErrSecretStoreUnavailable
	}
	ok, _, _ := credDeleteW.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0)
	if ok == 0 {
		// ERROR_NOT_FOUND is 1168; deleting a missing secret is fine.
		return nil
	}
	return nil
}
