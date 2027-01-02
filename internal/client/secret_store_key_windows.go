//go:build windows

package client

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

func protectSecretKey(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty key")
	}
	in := windows.DataBlob{Size: uint32(len(raw)), Data: &raw[0]}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN|windows.CRYPTPROTECT_LOCAL_MACHINE, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	result := make([]byte, out.Size)
	copy(result, unsafe.Slice((*byte)(unsafe.Pointer(out.Data)), out.Size))
	return result, nil
}

func unprotectSecretKey(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("empty protected key")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	result := make([]byte, out.Size)
	copy(result, unsafe.Slice((*byte)(unsafe.Pointer(out.Data)), out.Size))
	return result, nil
}
