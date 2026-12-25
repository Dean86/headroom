//go:build windows

package main

import (
	"runtime"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The tray icon: "Headroom.exe --watch". It has no page and no browser part.

const (
	watchClass = "HeadroomWatch" // setup looks for this name too
	msgTray    = 0x8001
	msgTold    = 0x8002
	msgDone    = 0x8003
	checkEvery = 5 * 60 * 1000
)

var (
	user32       = windows.NewLazySystemDLL("user32.dll")
	u            = user32.NewProc
	pFindWindow  = u("FindWindowW")
	pPost        = u("PostMessageW")
	pForeground  = u("SetForegroundWindow")
	pShow        = u("ShowWindow")
	pIconic      = u("IsIconic")
	pDef         = u("DefWindowProcW")
	pQuit        = u("PostQuitMessage")
	pDestroy     = u("DestroyWindow")
	pMenuNew     = u("CreatePopupMenu")
	pMenuAdd     = u("AppendMenuW")
	pMenuTrack   = u("TrackPopupMenu")
	pMenuEnd     = u("DestroyMenu")
	pCursor      = u("GetCursorPos")
	pLoadImage   = u("LoadImageW")
	pRegister    = u("RegisterClassExW")
	pCreate      = u("CreateWindowExW")
	pGet         = u("GetMessageW")
	pDispatch    = u("DispatchMessageW")
	pTimer       = u("SetTimer")
	pMetric      = u("GetSystemMetrics")
	pLastInput   = u("GetLastInputInfo")
	pRegisterMsg = u("RegisterWindowMessageW")
	pNotify      = shell32.NewProc("Shell_NotifyIconW")
	pMood        = shell32.NewProc("SHQueryUserNotificationState")
	pPower       = kernel32.NewProc("GetSystemPowerStatus")
)

func utf16(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

func findWindow(class, title string) uintptr {
	var t *uint16
	if title != "" {
		t = utf16(title)
	}
	h, _, _ := pFindWindow.Call(uintptr(unsafe.Pointer(utf16(class))), uintptr(unsafe.Pointer(t)))
	return h
}

func watcherWindow() uintptr { return findWindow(watchClass, "") }

func stopWatcher() {
	if h := watcherWindow(); h != 0 {
		pPost.Call(h, 0x10, 0, 0) // WM_CLOSE
	}
}

type iconData struct {
	size             uint32
	hwnd             uintptr
	id, flags, msg   uint32
	icon             uintptr
	tip              [128]uint16
	state, stateMask uint32
	info             [256]uint16
	version          uint32
	title            [64]uint16
	infoFlags        uint32
	guid             windows.GUID
	balloon          uintptr
}

func put16(to []uint16, s string) {
	x, _ := windows.UTF16FromString(s)
	if len(x) > len(to) {
		x = x[:len(to)-1]
	}
	copy(to, x)
	to[len(to)-1] = 0
}

type tray struct {
	hwnd      uintptr
	small     uintptr
	large     uintptr
	restarted uintptr // Explorer's message after it starts again
	checking  atomic.Bool
	next      atomic.Pointer[Finding]
	peeked    int64
}

func (t *tray) data() *iconData {
	d := &iconData{hwnd: t.hwnd, id: 1, msg: msgTray, icon: t.small}
	d.size = uint32(unsafe.Sizeof(*d))
	return d
}

func (t *tray) tooltip(d *iconData) {
	free, total := diskSpace(systemDrive())
	d.flags |= 4 | 0x80 // tip, and show it
	put16(d.tip[:], "Headroom: "+gb(free)+" free of "+gb(total))
}

func (t *tray) add() {
	d := t.data()
	d.flags = 1 | 2
	t.tooltip(d)
	pNotify.Call(0, uintptr(unsafe.Pointer(d)))
	d.version = 4
	pNotify.Call(4, uintptr(unsafe.Pointer(d)))
}

func (t *tray) tell(f *Finding) bool {
	d := t.data()
	d.flags, d.infoFlags, d.balloon = 0x10, 4|0x20, t.large // own icon, large
	put16(d.title[:], f.Title)
	put16(d.info[:], f.Text)
	r, _, _ := pNotify.Call(1, uintptr(unsafe.Pointer(d)))
	return r != 0
}

// welcome is false during a full-screen game, film or presentation.
func welcome() bool {
	var s uint32
	r, _, _ := pMood.Call(uintptr(unsafe.Pointer(&s)))
	return r != 0 || s == 5 || s == 7
}

// restful is when a full scan won't get in anyone's way.
func restful() bool {
	in := struct{ size, at uint32 }{size: 8}
	pLastInput.Call(uintptr(unsafe.Pointer(&in)))
	tick, _, _ := procTick.Call()
	var p struct {
		ac, battery, percent, saver byte
		left, full                  uint32
	}
	pPower.Call(uintptr(unsafe.Pointer(&p)))
	return uint32(tick)-in.at > 10*60*1000 && p.ac != 0
}

// check looks at everything, off the window's thread.
func (t *tray) check(asked bool) {
	if !t.checking.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer func() { t.checking.Store(false); pPost.Call(t.hwnd, msgDone, 0, 0) }()
		if !readWatch().On {
			stopWatcher()
			return
		}
		if asked || now()-t.peeked >= 3600 {
			t.peeked = now()
			peekLinux()
		}
		if asked || now()-readWatch().LastScan > 20*3600 && restful() {
			me := windows.CurrentProcess()
			_ = windows.SetPriorityClass(me, windows.PROCESS_MODE_BACKGROUND_BEGIN)
			found, err := daily()
			_ = windows.SetPriorityClass(me, windows.PROCESS_MODE_BACKGROUND_END)
			if err == nil {
				_ = editWatch(func(w *Watch) { w.Scanned, w.LastScan = found, now() })
			}
		}
		free, total := diskSpace(systemDrive())
		disks := distros()
		var pick *Finding
		_ = editWatch(func(w *Watch) {
			fs := w.judge(free, total, disks, now())
			w.settle(fs)
			w.LastCheck = now()
			pick = w.choose(fs, now())
			if asked && pick == nil { // an answer is expected, even if it was told before
				pick = &Finding{Title: gb(free) + " free of " + gb(total), Text: "Nothing out of the ordinary.", Page: "clean"}
				for _, f := range fs {
					if w.Muted[f.ID] == "" {
						pick = &f
						break
					}
				}
			}
		})
		if pick != nil && (asked || welcome()) {
			t.next.Store(pick)
			pPost.Call(t.hwnd, msgTold, 0, 0)
		}
	}()
}

func (t *tray) open(page string) {
	_ = editWatch(func(w *Watch) { w.Open, w.OpenAt = page, now() })
	if h := findWindow("webview", "Headroom"); h != 0 {
		if r, _, _ := pIconic.Call(h); r != 0 {
			pShow.Call(h, 9)
		}
		pForeground.Call(h)
		return
	}
	_ = launch()
}

func (t *tray) openFinding() {
	page := "clean"
	if f := readWatch().Finding; f != nil {
		page = f.Page
	} else if f := t.next.Load(); f != nil {
		page = f.Page
	}
	t.open(page)
}

func (t *tray) menu() {
	m, _, _ := pMenuNew.Call()
	defer pMenuEnd.Call(m)
	add := func(id, flags uintptr, s string) {
		pMenuAdd.Call(m, flags, id, uintptr(unsafe.Pointer(utf16(s))))
	}
	f := readWatch().Finding
	if f != nil {
		add(2, 0, f.Title)
		add(3, 0, "Remind me tomorrow")
		add(0, 0x800, "")
	}
	add(1, 0, "Open Headroom")
	if t.checking.Load() {
		add(4, 1, "Checking…")
	} else {
		add(4, 0, "Check now")
	}
	add(5, 0, "Settings")
	add(0, 0x800, "")
	add(6, 0, "Stop keeping an eye on my disk")
	var p struct{ x, y int32 }
	pCursor.Call(uintptr(unsafe.Pointer(&p)))
	pForeground.Call(t.hwnd) // otherwise the menu stays open after a click elsewhere
	id, _, _ := pMenuTrack.Call(m, 0x100|0x2, uintptr(p.x), uintptr(p.y), 0, t.hwnd, 0)
	switch id {
	case 1:
		t.open("clean")
	case 2:
		t.openFinding()
	case 3:
		_ = editWatch((*Watch).later)
	case 4:
		t.check(true)
	case 5:
		t.open("system")
	case 6:
		_ = setWatch(false)
	}
}

func (t *tray) proc(hwnd, msg, w, l uintptr) uintptr {
	switch {
	case msg == msgTray:
		switch l & 0xFFFF {
		case 0x400, 0x401: // chosen with mouse or keyboard
			t.open("clean")
		case 0x405: // notification clicked
			t.openFinding()
		case 0x7B:
			t.menu()
		}
		return 0
	case msg == msgTold:
		if f := t.next.Load(); f != nil && t.tell(f) && f.ID != "" {
			_ = editWatch(func(w *Watch) { w.told(*f, now()) })
		}
		return 0
	case msg == msgDone || msg == t.restarted && msg != 0:
		if msg == t.restarted {
			t.add()
		}
		d := t.data()
		t.tooltip(d)
		pNotify.Call(1, uintptr(unsafe.Pointer(d)))
		return 0
	case msg == 0x113: // timer
		t.check(false)
		return 0
	case msg == 0x10: // close
		pNotify.Call(2, uintptr(unsafe.Pointer(t.data())))
		pDestroy.Call(hwnd)
		return 0
	case msg == 2: // destroyed
		pQuit.Call(0)
		return 0
	}
	r, _, _ := pDef.Call(hwnd, msg, w, l)
	return r
}

func watch() {
	runtime.LockOSThread()
	if p := user32.NewProc("SetProcessDpiAwarenessContext"); p.Find() == nil {
		p.Call(^uintptr(3))
	}
	one, err := windows.CreateMutex(nil, false, utf16(`Local\Headroom.Watch`))
	if one == 0 || err == windows.ERROR_ALREADY_EXISTS || !readWatch().On {
		return
	}
	defer windows.CloseHandle(one)
	var self windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &self)
	t := &tray{}
	load := func(metric uintptr) uintptr {
		n, _, _ := pMetric.Call(metric)
		h, _, _ := pLoadImage.Call(uintptr(self), 1, 1, n, n, 0)
		return h
	}
	t.small, t.large = load(49), load(11)
	t.restarted, _, _ = pRegisterMsg.Call(uintptr(unsafe.Pointer(utf16("TaskbarCreated"))))
	name := utf16(watchClass)
	c := struct {
		size, style            uint32
		proc                   uintptr
		extra, wextra          int32
		inst, icon, cursor, bg uintptr
		menu, class            *uint16
		iconSmall              uintptr
	}{proc: windows.NewCallback(func(h, m, w, l uintptr) uintptr { return t.proc(h, m, w, l) }), inst: uintptr(self), class: name}
	c.size = uint32(unsafe.Sizeof(c))
	pRegister.Call(uintptr(unsafe.Pointer(&c)))
	// A hidden ordinary window, because message-only ones don't hear Explorer restart.
	t.hwnd, _, _ = pCreate.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(utf16("Headroom watcher"))), 0, 0, 0, 0, 0, 0, 0, uintptr(self), 0)
	if t.hwnd == 0 {
		return
	}
	t.add()
	pTimer.Call(t.hwnd, 1, checkEvery, 0)
	t.check(false)
	var m struct {
		hwnd    uintptr
		msg     uint32
		w, l    uintptr
		time    uint32
		x, y    int32
		private uint32
	}
	for {
		if r, _, _ := pGet.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			return
		}
		pDispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
}
