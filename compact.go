//go:build windows

package main

import (
	"errors"
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	virtdisk        = windows.NewLazySystemDLL("virtdisk.dll")
	procOpenDisk    = virtdisk.NewProc("OpenVirtualDisk")
	procCompact     = virtdisk.NewProc("CompactVirtualDisk")
	procDiskWorking = virtdisk.NewProc("GetVirtualDiskOperationProgress")
)

var errDiskInUse = errors.New("the disk file is still in use")

// compact gives the unused blocks of a virtual disk back to Windows. It is the
// same operation as diskpart's "compact vdisk", without needing administrator
// rights, because the disk is never attached. Windows refuses to open a disk
// that is in use, so a running Linux can't be compacted by accident.
func compact(path string, wait time.Duration, progress func(percent int)) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	kind := struct {
		device uint32
		vendor windows.GUID
	}{3, windows.GUID{Data1: 0xEC984AEC, Data2: 0xA0F9, Data3: 0x47E9, Data4: [8]byte{0x90, 0x1F, 0x71, 0x41, 0x5A, 0x66, 0x34, 0x5B}}} // VHDX, Microsoft
	const metaOps = 0x00200000
	var h windows.Handle
	for end := time.Now().Add(wait); ; time.Sleep(500 * time.Millisecond) {
		r, _, _ := procOpenDisk.Call(uintptr(unsafe.Pointer(&kind)), uintptr(unsafe.Pointer(p)), metaOps, 0, 0, uintptr(unsafe.Pointer(&h)))
		if r == 0 {
			break
		}
		e := windows.Errno(r)
		if e != windows.ERROR_SHARING_VIOLATION && e != windows.ERROR_LOCK_VIOLATION {
			return fmt.Errorf("Windows could not open the disk file: %w", e)
		}
		if time.Now().After(end) {
			return errDiskInUse
		}
	}
	defer windows.CloseHandle(h)
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(event)
	o := &windows.Overlapped{HEvent: event}
	params := struct{ version, reserved uint32 }{1, 0}
	r, _, _ := procCompact.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&params)), uintptr(unsafe.Pointer(o)))
	if e := windows.Errno(r); r != 0 && e != windows.ERROR_IO_PENDING {
		return fmt.Errorf("Windows could not shrink the disk file: %w", e)
	}
	for {
		var now struct {
			status        uint32
			_             uint32
			current, goal uint64
		}
		r, _, _ := procDiskWorking.Call(uintptr(h), uintptr(unsafe.Pointer(o)), uintptr(unsafe.Pointer(&now)))
		if r != 0 {
			// The operation still owns o and h, so let it end before returning.
			_, _ = windows.WaitForSingleObject(event, windows.INFINITE)
			return fmt.Errorf("Windows lost track of shrinking the disk file: %w", windows.Errno(r))
		}
		if e := windows.Errno(now.status); e != windows.ERROR_IO_PENDING {
			if e != 0 {
				return fmt.Errorf("Windows could not shrink the disk file: %w", e)
			}
			return nil
		}
		if progress != nil && now.goal > 0 {
			progress(int(now.current * 100 / now.goal))
		}
		_, _ = windows.WaitForSingleObject(event, 300)
	}
}
