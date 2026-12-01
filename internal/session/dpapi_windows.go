//go:build windows

package session

import (
	"errors"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	magic                   = "LCLI1"
	cryptProtectUIForbidden = 0x1
)

var entropy = []byte("librus-cli/session/v1")

var (
	crypt32       = syscall.NewLazyDLL("crypt32.dll")
	kernel32      = syscall.NewLazyDLL("kernel32.dll")
	procProtect   = crypt32.NewProc("CryptProtectData")
	procUnprotect = crypt32.NewProc("CryptUnprotectData")
	procLocalFree = kernel32.NewProc("LocalFree")
)

type dataBlob struct {
	size uint32
	data *byte
}

func newBlob(b []byte) dataBlob {
	if len(b) == 0 {
		return dataBlob{}
	}
	return dataBlob{size: uint32(len(b)), data: &b[0]}
}

func (b dataBlob) bytes() []byte {
	if b.data == nil || b.size == 0 {
		return nil
	}
	return unsafe.Slice(b.data, b.size)
}

func freeBlob(b dataBlob) {
	if b.data != nil {
		procLocalFree.Call(uintptr(unsafe.Pointer(b.data)))
	}
}

// seal encrypts with DPAPI for the current Windows user and prepends the magic header.
func seal(plain []byte) ([]byte, error) {
	in := newBlob(plain)
	ent := newBlob(entropy)
	var out dataBlob
	ok, _, err := procProtect.Call(
		uintptr(unsafe.Pointer(&in)),
		0,
		uintptr(unsafe.Pointer(&ent)),
		0,
		0,
		cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&out)),
	)
	runtime.KeepAlive(plain)
	runtime.KeepAlive(entropy)
	if ok == 0 {
		return nil, err
	}
	defer freeBlob(out)
	blob := append([]byte(magic), out.bytes()...)
	return blob, nil
}

func open(blob []byte) ([]byte, error) {
	if len(blob) < len(magic) || string(blob[:len(magic)]) != magic {
		return nil, errors.New("nieprawidłowy format pliku sesji")
	}
	in := newBlob(blob[len(magic):])
	ent := newBlob(entropy)
	var out dataBlob
	ok, _, err := procUnprotect.Call(
		uintptr(unsafe.Pointer(&in)),
		0,
		uintptr(unsafe.Pointer(&ent)),
		0,
		0,
		cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&out)),
	)
	runtime.KeepAlive(blob)
	runtime.KeepAlive(entropy)
	if ok == 0 {
		return nil, err
	}
	defer freeBlob(out)
	return append([]byte(nil), out.bytes()...), nil
}
