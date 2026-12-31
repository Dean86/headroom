//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	kernel32       = windows.NewLazySystemDLL("kernel32.dll")
	shell32        = windows.NewLazySystemDLL("shell32.dll")
	procCompressed = kernel32.NewProc("GetCompressedFileSizeW")
	procMemory     = kernel32.NewProc("GlobalMemoryStatusEx")
	procTick       = kernel32.NewProc("GetTickCount64")
	procQueryBin   = shell32.NewProc("SHQueryRecycleBinW")
	procEmptyBin   = shell32.NewProc("SHEmptyRecycleBinW")
)

func compressedSize(path string) (int64, bool) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, false
	}
	var high uint32
	low, _, e := procCompressed.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&high)))
	if uint32(low) == 0xFFFFFFFF && e != syscall.Errno(0) {
		return 0, false
	}
	return int64(high)<<32 | int64(uint32(low)), true
}

func diskSpace(drive string) (free, total int64) {
	p, _ := syscall.UTF16PtrFromString(drive)
	var f, t, tf uint64
	_ = windows.GetDiskFreeSpaceEx(p, &f, &t, &tf)
	return int64(tf), int64(t)
}

func systemDrive() string {
	d := os.Getenv("SystemDrive")
	if d == "" {
		d = "C:"
	}
	return d + `\`
}

func fixedDrives() []string {
	mask, _ := windows.GetLogicalDrives()
	var out []string
	for i := 0; i < 26; i++ {
		if mask&(1<<i) != 0 {
			d := string(rune('A'+i)) + `:\`
			p, _ := syscall.UTF16PtrFromString(d)
			if windows.GetDriveType(p) == windows.DRIVE_FIXED {
				out = append(out, d)
			}
		}
	}
	return out
}

func running() map[string]bool {
	out := map[string]bool{}
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return out
	}
	defer windows.CloseHandle(h)
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(h, &e); err == nil; err = windows.Process32Next(h, &e) {
		out[strings.ToLower(windows.UTF16ToString(e.ExeFile[:]))] = true
	}
	return out
}

func blockers(r Rule, live map[string]bool) []string {
	var out []string
	for _, p := range r.Procs {
		if live[strings.ToLower(p)] {
			out = append(out, p)
		}
	}
	return out
}

type binInfo struct {
	cb          uint32
	_           uint32
	size, items int64
}

func recycleBin() (int64, int64) {
	b := binInfo{}
	b.cb = uint32(unsafe.Sizeof(b))
	p, _ := syscall.UTF16PtrFromString(systemDrive())
	procQueryBin.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&b)))
	return b.size, b.items
}

func emptyBin() error {
	p, _ := syscall.UTF16PtrFromString(systemDrive())
	r, _, _ := procEmptyBin.Call(0, uintptr(unsafe.Pointer(p)), 7) // no prompt, progress or sound
	if int32(r) < 0 {
		return errors.New("Windows could not empty the Recycle Bin")
	}
	return nil
}

type Startup struct {
	Name string `json:"name"`
	On   bool   `json:"on"`
}

type SystemInfo struct {
	MemTotal   uint64    `json:"memTotal"`
	MemFree    uint64    `json:"memFree"`
	UptimeSecs uint64    `json:"uptime"`
	Trim       string    `json:"trim"`
	Startup    []Startup `json:"startup"`
	Hiber      int64     `json:"hiber"`
	Page       int64     `json:"page"`
}

func systemInfo() SystemInfo {
	var s SystemInfo
	var m struct {
		Length, Load                                       uint32
		Total, Avail, PageTotal, PageAvail, VTotal, VAvail uint64
		Ext                                                uint64
	}
	m.Length = uint32(unsafe.Sizeof(m))
	procMemory.Call(uintptr(unsafe.Pointer(&m)))
	s.MemTotal, s.MemFree = m.Total, m.Avail
	t, _, _ := procTick.Call()
	s.UptimeSecs = uint64(t) / 1000
	s.Hiber, s.Page = fileSize("hiberfil.sys"), fileSize("pagefile.sys")

	c := exec.Command(sys32("fsutil.exe"), "behavior", "query", "DisableDeleteNotify")
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, _ := c.Output()
	switch {
	case strings.Contains(string(out), "NTFS DisableDeleteNotify = 0"):
		s.Trim = "on"
	case strings.Contains(string(out), "NTFS DisableDeleteNotify = 1"):
		s.Trim = "off"
	default:
		s.Trim = "unknown"
	}

	const run = `Software\Microsoft\Windows\CurrentVersion\`
	seen := map[string]bool{}
	for _, k := range []struct {
		root      registry.Key
		run, okay string
	}{
		{registry.CURRENT_USER, run + "Run", run + `Explorer\StartupApproved\Run`},
		{registry.LOCAL_MACHINE, run + "Run", run + `Explorer\StartupApproved\Run`},
		{registry.LOCAL_MACHINE, `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Run`, run + `Explorer\StartupApproved\Run32`},
	} {
		key, err := registry.OpenKey(k.root, k.run, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		names, _ := key.ReadValueNames(-1)
		key.Close()
		ok, okErr := registry.OpenKey(k.root, k.okay, registry.QUERY_VALUE)
		for _, n := range names {
			if n == "" || seen[n] {
				continue
			}
			seen[n] = true
			on := true
			if okErr == nil {
				if b, _, err := ok.GetBinaryValue(n); err == nil && len(b) > 0 && b[0]&1 == 1 {
					on = false
				}
			}
			s.Startup = append(s.Startup, Startup{n, on})
		}
		if okErr == nil {
			ok.Close()
		}
	}
	return s
}

// fileSize reads locked system files' sizes from the folder listing.
func fileSize(name string) int64 {
	var d windows.Win32finddata
	p, _ := syscall.UTF16PtrFromString(systemDrive() + name)
	h, err := windows.FindFirstFile(p, &d)
	if err != nil {
		return 0
	}
	windows.FindClose(h)
	return int64(d.FileSizeHigh)<<32 | int64(d.FileSizeLow)
}

func sys32(exe string) string {
	d, err := windows.GetSystemDirectory()
	if err != nil {
		d = `C:\Windows\System32`
	}
	return filepath.Join(d, exe)
}

// Only these fixed commands can ever be run as administrator. Each opens a
// visible window that stays open, so the result can be read.
var adminTasks = map[string]string{
	"dism":         `Dism.exe /Online /Cleanup-Image /StartComponentCleanup`,
	"hiberReduced": `powercfg.exe /hibernate /type reduced`,
	"hiberOff":     `powercfg.exe /hibernate off`,
	"hiberFull":    `powercfg.exe /hibernate on & powercfg.exe /hibernate /type full`,

	// Repairs, in the order Microsoft gives them.
	"repairWindows": `Dism.exe /Online /Cleanup-Image /RestoreHealth & sfc.exe /scannow`,
	"checkDisk":     `chkdsk.exe %SystemDrive% /scan`,
	"fixDisk":       `chkdsk.exe %SystemDrive% /spotfix`,
	"resetNetwork":  `netsh.exe winsock reset & netsh.exe int ip reset & ipconfig.exe /flushdns`,
}

// userTasks are fixed commands that need no administrator rights.
var userTasks = map[string][]string{
	"flushDNS":   {"ipconfig.exe", "/flushdns"},
	"storeCache": {"wsreset.exe"},
}

func userTask(id string) error {
	t, ok := userTasks[id]
	if !ok {
		return errors.New("unknown task")
	}
	c := exec.Command(sys32(t[0]), t[1:]...)
	if id == "storeCache" { // it opens the Store when done, so don't wait
		return c.Start()
	}
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if c.Run() != nil {
		return errors.New("Windows could not do this")
	}
	return nil
}

// restartPending reports whether Windows waits for a restart to finish an
// update. Repairs often fail until then.
func restartPending() bool {
	for _, p := range []string{`WindowsUpdate\Auto Update\RebootRequired`, `Component Based Servicing\RebootPending`} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, `Software\Microsoft\Windows\CurrentVersion\`+p, registry.QUERY_VALUE|registry.WOW64_64KEY)
		if err == nil {
			k.Close()
			return true
		}
	}
	return false
}

var links = map[string]string{
	"key":          "https://platform.claude.com/settings/keys",
	"startup":      "ms-settings:startupapps",
	"apps":         "ms-settings:appsfeatures",
	"storage":      "ms-settings:storagesense",
	"troubleshoot": "ms-settings:troubleshoot",
	"update":       "ms-settings:windowsupdate",
	"recovery":     "ms-settings:recovery",
	"sfc":          "https://support.microsoft.com/en-us/topic/use-the-system-file-checker-tool-to-repair-missing-or-corrupted-system-files-79aa86cb-ca52-166a-92a3-966e85d4094e",
	"chkdsk":       "https://learn.microsoft.com/en-us/windows-server/administration/windows-commands/chkdsk",
	"network":      "https://support.microsoft.com/en-us/windows/experience/connectivity-networking/fix-wi-fi-connection-issues-in-windows",
	"store":        "https://support.microsoft.com/en-us/accounts-billing/microsoft-store-doesn-t-open",
	"reinstall":    "https://support.microsoft.com/en-us/windows/deployment/install-upgrade/fix-issues-by-reinstalling-the-current-version-of-windows",
	"aging":        "https://arxiv.org/abs/2401.08858",
	"cvss":         "https://www.usenix.org/system/files/fast24-jiao.pdf",
	"winsxs":       "https://learn.microsoft.com/en-us/windows-hardware/manufacture/desktop/clean-up-the-winsxs-folder?view=windows-11",
	"installer":    "https://learn.microsoft.com/en-us/troubleshoot/windows-client/application-management/missing-windows-installer-cache",
	"wsl":          "https://learn.microsoft.com/en-us/windows/wsl/disk-space",
	"wslissue":     "https://github.com/microsoft/WSL/issues/4699",
	"power":        "https://learn.microsoft.com/en-us/windows/win32/power/system-power-states",
	"registry":     "https://news.softpedia.com/news/are-registry-cleaners-still-needed-on-windows-10-microsoft-says-they-re-not-498103.shtml",
	"storagedocs":  "https://learn.microsoft.com/en-us/windows/configuration/storage/storage-sense",
}

func shellOpen(verb, file, args string) error {
	v, _ := syscall.UTF16PtrFromString(verb)
	f, _ := syscall.UTF16PtrFromString(file)
	var a *uint16
	if args != "" {
		a, _ = syscall.UTF16PtrFromString(args)
	}
	return windows.ShellExecute(0, v, f, a, nil, windows.SW_SHOWNORMAL)
}

func adminTask(id string) error {
	cmd, ok := adminTasks[id]
	if !ok {
		return errors.New("unknown task")
	}
	err := shellOpen("runas", sys32("cmd.exe"), `/k cd /d "`+filepath.Dir(sys32("x"))+`" & `+cmd)
	if errors.Is(err, windows.ERROR_CANCELLED) {
		return errors.New("Administrator permission was not given, so nothing changed")
	}
	return err
}

func reveal(path string) error {
	if _, err := os.Lstat(path); err != nil {
		return errors.New("That item is no longer there")
	}
	c := exec.Command("explorer.exe")
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	return c.Start()
}

// titleBar matches the window's title bar to the page on Windows 11. Older
// versions ignore it.
func titleBar(hwnd uintptr, dark bool) {
	p := windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
	if hwnd == 0 || p.Find() != nil {
		return
	}
	on, colour := uint32(0), uint32(0xECF0F1) // 0xBBGGRR
	if dark {
		on, colour = 1, 0x1E1F20
	}
	p.Call(hwnd, 20, uintptr(unsafe.Pointer(&on)), 4)
	p.Call(hwnd, 35, uintptr(unsafe.Pointer(&colour)), 4)
}

func now() int64 { return time.Now().Unix() }
