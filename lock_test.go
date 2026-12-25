//go:build windows

package main

import (
	"syscall"
	"testing"
)

// lockFile opens a file without sharing, as a running program would.
func lockFile(t *testing.T, p string) func() {
	u, _ := syscall.UTF16PtrFromString(p)
	h, err := syscall.CreateFile(u, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return func() { syscall.CloseHandle(h) }
}
