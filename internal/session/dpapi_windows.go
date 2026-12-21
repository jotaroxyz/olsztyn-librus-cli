//go:build windows

package session

import (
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

func crypt(proc *syscall.LazyProc, input, prefix []byte) ([]byte, error) {
	in := newBlob(input)
	ent := newBlob(entropy)
	var out dataBlob
	ok, _, err := proc.Call(
		uintptr(unsafe.Pointer(&in)),
		0,
		uintptr(unsafe.Pointer(&ent)),
		0,
		0,
		cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&out)),
	)
	runtime.KeepAlive(input)
	runtime.KeepAlive(entropy)
	if ok == 0 {
		return nil, err
	}
	defer freeBlob(out)
	data := out.bytes()
	if data == nil && prefix == nil {
		return nil, nil
	}
	result := make([]byte, len(prefix)+len(data))
	copy(result, prefix)
	copy(result[len(prefix):], data)
	return result, nil
}

func seal(plain []byte) ([]byte, error) {
	return crypt(procProtect, plain, []byte(magic))
}

func open(blob []byte) ([]byte, error) {
	if len(blob) < len(magic) || string(blob[:len(magic)]) != magic {
		return nil, ErrSessionCorrupt
	}
	return crypt(procUnprotect, blob[len(magic):], nil)
}
