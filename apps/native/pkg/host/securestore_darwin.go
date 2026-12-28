//go:build darwin

package host

import (
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// macOS Keychain through Security.framework and CoreFoundation, called with
// purego so no secret ever appears in a child process's argv. The existing
// /usr/bin/security helper only takes a password as an argument, which this
// store must not do.

type darwinKeychain struct {
	once sync.Once
	err  error

	cfStringCreate func(alloc unsafe.Pointer, cStr *byte, encoding uint32) unsafe.Pointer
	cfDataCreate   func(alloc unsafe.Pointer, bytes *byte, length int64) unsafe.Pointer
	cfDictionary   func(alloc unsafe.Pointer, keys *unsafe.Pointer, values *unsafe.Pointer, n int64, keyCB, valueCB unsafe.Pointer) unsafe.Pointer
	cfRelease      func(ref unsafe.Pointer)
	cfDataGetLen   func(data unsafe.Pointer) int64
	cfDataGetBytes func(data unsafe.Pointer) *byte

	secItemAdd      func(attrs unsafe.Pointer, out *unsafe.Pointer) int32
	secItemUpdate   func(query unsafe.Pointer, attrs unsafe.Pointer) int32
	secItemCopy     func(query unsafe.Pointer, out *unsafe.Pointer) int32
	secItemDelete   func(query unsafe.Pointer) int32
	kSecClass       unsafe.Pointer
	kSecClassGen    unsafe.Pointer
	kSecAttrService unsafe.Pointer
	kSecAttrAccount unsafe.Pointer
	kSecValueData   unsafe.Pointer
	kSecReturnData  unsafe.Pointer
	kSecMatchLimit  unsafe.Pointer
	kSecMatchOne    unsafe.Pointer
	kCFBoolTrue     unsafe.Pointer
	kCFDictKeyCB    unsafe.Pointer
	kCFDictValCB    unsafe.Pointer
}

var darwinKC darwinKeychain

// pointerFromAddr holds a dlsym address in an unsafe.Pointer without a
// direct uintptr conversion, which go vet flags even for static symbols.
func pointerFromAddr(addr uintptr) unsafe.Pointer {
	var p unsafe.Pointer
	*(*uintptr)(unsafe.Pointer(&p)) = addr
	return p
}

func (k *darwinKeychain) load() error {
	k.once.Do(func() {
		sec, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			k.err = err
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			k.err = err
			return
		}
		reg := func(handle uintptr, name string, fn any) {
			if k.err != nil {
				return
			}
			sym, e := purego.Dlsym(handle, name)
			if e != nil {
				k.err = e
				return
			}
			purego.RegisterFunc(fn, sym)
		}
		reg(cf, "CFStringCreateWithCString", &k.cfStringCreate)
		reg(cf, "CFDataCreate", &k.cfDataCreate)
		reg(cf, "CFDictionaryCreate", &k.cfDictionary)
		reg(cf, "CFRelease", &k.cfRelease)
		reg(cf, "CFDataGetLength", &k.cfDataGetLen)
		reg(cf, "CFDataGetBytePtr", &k.cfDataGetBytes)
		reg(sec, "SecItemAdd", &k.secItemAdd)
		reg(sec, "SecItemUpdate", &k.secItemUpdate)
		reg(sec, "SecItemCopyMatching", &k.secItemCopy)
		reg(sec, "SecItemDelete", &k.secItemDelete)
		// kSec* symbols are CFStringRef variables: Dlsym gives the address of
		// the variable, so read the CFStringRef it holds.
		readRef := func(handle uintptr, name string) unsafe.Pointer {
			if k.err != nil {
				return nil
			}
			sym, e := purego.Dlsym(handle, name)
			if e != nil {
				k.err = e
				return nil
			}
			return *(*unsafe.Pointer)(pointerFromAddr(sym))
		}
		k.kSecClass = readRef(sec, "kSecClass")
		k.kSecClassGen = readRef(sec, "kSecClassGenericPassword")
		k.kSecAttrService = readRef(sec, "kSecAttrService")
		k.kSecAttrAccount = readRef(sec, "kSecAttrAccount")
		k.kSecValueData = readRef(sec, "kSecValueData")
		k.kSecReturnData = readRef(sec, "kSecReturnData")
		k.kSecMatchLimit = readRef(sec, "kSecMatchLimit")
		k.kSecMatchOne = readRef(sec, "kSecMatchLimitOne")
		k.kCFBoolTrue = readRef(cf, "kCFBooleanTrue")
		// Callback struct addresses (not CFStringRef variables).
		if k.err == nil {
			sym, e := purego.Dlsym(cf, "kCFTypeDictionaryKeyCallBacks")
			if e != nil {
				k.err = e
			} else {
				k.kCFDictKeyCB = pointerFromAddr(sym)
			}
		}
		if k.err == nil {
			sym, e := purego.Dlsym(cf, "kCFTypeDictionaryValueCallBacks")
			if e != nil {
				k.err = e
			} else {
				k.kCFDictValCB = pointerFromAddr(sym)
			}
		}
	})
	return k.err
}

const (
	cfUTF8       = 0x08000100
	errSecOK     = 0
	errSecDup    = -25299
	errSecNoItem = -25300
)

func (k *darwinKeychain) cstring(s string) unsafe.Pointer {
	b := append([]byte(s), 0)
	return k.cfStringCreate(nil, &b[0], cfUTF8)
}

func (k *darwinKeychain) dict(pairs ...any) unsafe.Pointer {
	n := len(pairs) / 2
	keys := make([]unsafe.Pointer, n)
	vals := make([]unsafe.Pointer, n)
	for i := 0; i < n; i++ {
		keys[i] = pairs[2*i].(unsafe.Pointer)
		vals[i] = pairs[2*i+1].(unsafe.Pointer)
	}
	return k.cfDictionary(nil, &keys[0], &vals[0], int64(n), k.kCFDictKeyCB, k.kCFDictValCB)
}

func (k *darwinKeychain) release(ptr unsafe.Pointer) {
	if ptr != nil && k.cfRelease != nil {
		k.cfRelease(ptr)
	}
}

func (k *darwinKeychain) Available() bool { return k.load() == nil }

func (k *darwinKeychain) Get(service, account string) (string, error) {
	if err := k.load(); err != nil {
		return "", ErrSecretStoreUnavailable
	}
	svc, acct := k.cstring(service), k.cstring(account)
	defer k.release(svc)
	defer k.release(acct)
	q := k.dict(k.kSecClass, k.kSecClassGen, k.kSecAttrService, svc, k.kSecAttrAccount, acct, k.kSecReturnData, k.kCFBoolTrue, k.kSecMatchLimit, k.kSecMatchOne)
	defer k.release(q)
	var out unsafe.Pointer
	status := k.secItemCopy(q, &out)
	if status == errSecNoItem {
		return "", ErrSecretNotFound
	}
	if status != errSecOK || out == nil {
		return "", ErrSecretStoreUnavailable
	}
	defer k.release(out)
	n := k.cfDataGetLen(out)
	if n <= 0 {
		return "", nil
	}
	ptr := k.cfDataGetBytes(out)
	return string(unsafe.Slice(ptr, int(n))), nil
}

func (k *darwinKeychain) Set(service, account, secret string) error {
	if err := k.load(); err != nil {
		return ErrSecretStoreUnavailable
	}
	svc, acct := k.cstring(service), k.cstring(account)
	defer k.release(svc)
	defer k.release(acct)
	bytes := []byte(secret)
	var bp *byte
	if len(bytes) > 0 {
		bp = &bytes[0]
	}
	data := k.cfDataCreate(nil, bp, int64(len(bytes)))
	defer k.release(data)
	attrs := k.dict(k.kSecValueData, data)
	defer k.release(attrs)
	add := k.dict(k.kSecClass, k.kSecClassGen, k.kSecAttrService, svc, k.kSecAttrAccount, acct, k.kSecValueData, data)
	defer k.release(add)
	status := k.secItemAdd(add, nil)
	if status == errSecOK {
		return nil
	}
	if status == errSecDup {
		q := k.dict(k.kSecClass, k.kSecClassGen, k.kSecAttrService, svc, k.kSecAttrAccount, acct)
		defer k.release(q)
		status = k.secItemUpdate(q, attrs)
		if status == errSecOK {
			return nil
		}
	}
	return ErrSecretStoreUnavailable
}

func (k *darwinKeychain) Delete(service, account string) error {
	if err := k.load(); err != nil {
		return ErrSecretStoreUnavailable
	}
	svc, acct := k.cstring(service), k.cstring(account)
	defer k.release(svc)
	defer k.release(acct)
	q := k.dict(k.kSecClass, k.kSecClassGen, k.kSecAttrService, svc, k.kSecAttrAccount, acct)
	defer k.release(q)
	status := k.secItemDelete(q)
	if status == errSecOK || status == errSecNoItem {
		return nil
	}
	return ErrSecretStoreUnavailable
}

func systemSecretStore() SecretStore { return &darwinKC }
