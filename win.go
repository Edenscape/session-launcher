//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	user32  = windows.NewLazySystemDLL("user32.dll")
	shell32 = windows.NewLazySystemDLL("shell32.dll")
	kern32  = windows.NewLazySystemDLL("kernel32.dll")
	dwm     = windows.NewLazySystemDLL("dwmapi.dll")

	pPostMessage              = user32.NewProc("PostMessageW")
	pShowWindow               = user32.NewProc("ShowWindow")
	pSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	pAllowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")
	pFindWindow               = user32.NewProc("FindWindowW")
	pLoadImage                = user32.NewProc("LoadImageW")
	pLoadCursor               = user32.NewProc("LoadCursorW")
	pRegisterClassEx          = user32.NewProc("RegisterClassExW")
	pCreateWindowEx           = user32.NewProc("CreateWindowExW")
	pDestroyWindow            = user32.NewProc("DestroyWindow")
	pDefWindowProc            = user32.NewProc("DefWindowProcW")
	pGetMessage               = user32.NewProc("GetMessageW")
	pTranslateMessage         = user32.NewProc("TranslateMessage")
	pDispatchMessage          = user32.NewProc("DispatchMessageW")
	pPostQuitMessage          = user32.NewProc("PostQuitMessage")
	pSetWindowPos             = user32.NewProc("SetWindowPos")
	pGetDpiForWindow          = user32.NewProc("GetDpiForWindow")
	pRegisterHotKey           = user32.NewProc("RegisterHotKey")
	pRegisterWindowMessage    = user32.NewProc("RegisterWindowMessageW")
	pCreatePopupMenu          = user32.NewProc("CreatePopupMenu")
	pAppendMenu               = user32.NewProc("AppendMenuW")
	pTrackPopupMenu           = user32.NewProc("TrackPopupMenu")
	pDestroyMenu              = user32.NewProc("DestroyMenu")
	pGetCursorPos             = user32.NewProc("GetCursorPos")
	pEnumWindows              = user32.NewProc("EnumWindows")
	pIsWindowVisible          = user32.NewProc("IsWindowVisible")
	pIsIconic                 = user32.NewProc("IsIconic")
	pGetWindow                = user32.NewProc("GetWindow")
	pGetWindowTextLength      = user32.NewProc("GetWindowTextLengthW")
	pGetClassName             = user32.NewProc("GetClassNameW")
	pGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	pEnumDisplayMonitors      = user32.NewProc("EnumDisplayMonitors")
	pGetMonitorInfo           = user32.NewProc("GetMonitorInfoW")
	pMonitorFromWindow        = user32.NewProc("MonitorFromWindow")
	pShellNotifyIcon          = shell32.NewProc("Shell_NotifyIconW")
	pGetModuleHandle          = kern32.NewProc("GetModuleHandleW")
	pDwmSetWindowAttribute    = dwm.NewProc("DwmSetWindowAttribute")
)

const (
	wmMove, wmSize, wmSetFocus, wmClose, wmDestroy = 0x3, 0x5, 0x7, 0x10, 0x2
	wmSettingChange, wmGetMinMaxInfo               = 0x1A, 0x24
	wmLButtonUp, wmRButtonUp                       = 0x202, 0x205
	wmDpiChanged, wmHotkey, wmApp                  = 0x2E0, 0x312, 0x8000
	sizeMinimized                                  = 1
	swHide, swMaximize, swShow, swRestore          = 0, 3, 5, 9
	swpNoZOrder, swpNoActivate                     = 0x4, 0x10
	wsOverlappedWindow                             = 0xCF0000
	cwUseDefault                                   = 0x80000000
	nimAdd, nimModify, nimDelete                   = 0, 1, 2
	nifMessage, nifIcon, nifTip, nifInfo           = 1, 2, 4, 0x10
	mfSeparator, tpmReturnCmd, tpmRightButton      = 0x800, 0x100, 0x2
	modAlt, modShift, modNoRepeat                  = 1, 4, 0x4000
)

type point struct{ X, Y int32 }
type rect struct{ L, T, R, B int32 }
type minMaxInfo struct{ Reserved, MaxSize, MaxPos, MinTrack, MaxTrack point }
type msgT struct {
	HWnd    uintptr
	Message uint32
	W, L    uintptr
	Time    uint32
	Pt      point
	Private uint32
}
type wndClassEx struct {
	Size, Style                        uint32
	WndProc                            uintptr
	ClsExtra, WndExtra                 int32
	Instance, Icon, Cursor, Background uintptr
	MenuName, ClassName                *uint16
	IconSm                             uintptr
}
type notifyIconData struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     uintptr
}
type monitorInfo struct {
	Size          uint32
	Monitor, Work rect
	Flags         uint32
}

func w16(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	return p
}

// ptr reads a pointer that Windows passed as a message parameter.
func ptr(l uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&l)) }

func put(dst []uint16, s string) {
	u, _ := windows.UTF16FromString(strings.ReplaceAll(s, "\x00", ""))
	if n := copy(dst, u); n == len(dst) {
		dst[n-1] = 0
	}
}
func escapeAmp(s string) string { return strings.ReplaceAll(s, "&", "&&") }
func iconic(h uintptr) bool     { r, _, _ := pIsIconic.Call(h); return r != 0 }
func visible(h uintptr) bool    { r, _, _ := pIsWindowVisible.Call(h); return r != 0 }
func registerMessage(s string) uint32 {
	r, _, _ := pRegisterWindowMessage.Call(uintptr(unsafe.Pointer(w16(s))))
	return uint32(r)
}
func workArea(h uintptr) rect {
	m, _, _ := pMonitorFromWindow.Call(h, 2)
	mi := monitorInfo{Size: 40}
	pGetMonitorInfo.Call(m, uintptr(unsafe.Pointer(&mi)))
	return mi.Work
}

/* ---------- windows and programs ---------- */

type win struct {
	h      uintptr
	pid    uint32
	vis    bool
	titled bool
	class  string
}

var enumCB = windows.NewCallback(func(h uintptr, l uintptr) uintptr {
	out := (*[]win)(ptr(l))
	if owner, _, _ := pGetWindow.Call(h, 4); owner != 0 {
		return 1
	}
	w := win{h: h, vis: visible(h)}
	pGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&w.pid)))
	n, _, _ := pGetWindowTextLength.Call(h)
	w.titled = n > 0
	var b [64]uint16
	pGetClassName.Call(h, uintptr(unsafe.Pointer(&b[0])), 64)
	w.class = windows.UTF16ToString(b[:])
	*out = append(*out, w)
	return 1
})

func listWindows() []win {
	out := new([]win)
	pEnumWindows.Call(enumCB, uintptr(unsafe.Pointer(out)))
	runtime.KeepAlive(out)
	return *out
}

type proc struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Win  bool   `json:"win"`
	pid  uint32
}

func listProcs() []proc {
	out := []proc{}
	has := map[uint32]bool{}
	for _, w := range listWindows() {
		if w.vis && w.titled {
			has[w.pid] = true
		}
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return out
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		p := proc{Name: strings.ToLower(windows.UTF16ToString(e.ExeFile[:])), Win: has[e.ProcessID], pid: e.ProcessID}
		if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, e.ProcessID); err == nil {
			b := make([]uint16, 2048)
			n := uint32(len(b))
			if windows.QueryFullProcessImageName(h, 0, &b[0], &n) == nil {
				p.Path = windows.UTF16ToString(b[:n])
			}
			windows.CloseHandle(h)
		}
		out = append(out, p)
	}
	return out
}

func pathHit(m string, dir bool, path string) bool {
	p, m := strings.ToLower(path), strings.ToLower(m)
	if p == "" || m == "" {
		return false
	}
	if dir {
		return strings.HasPrefix(p, m+`\`)
	}
	return p == m
}

func running(match func(proc) bool) []proc {
	var out []proc
	self := uint32(os.Getpid())
	for _, p := range listProcs() {
		if p.pid > 4 && p.pid != self && match(p) {
			out = append(out, p)
		}
	}
	return out
}

// closeProcs asks programs to quit the way their X button does, waits, and only
// ends them outright when force is set. True means they are really gone.
func closeProcs(match func(proc) bool, force bool) bool {
	ps := running(match)
	ids := map[uint32]bool{}
	for _, p := range ps {
		ids[p.pid] = true
	}
	var vis, all []uintptr
	for _, w := range listWindows() {
		if !ids[w.pid] || w.class == "Progman" || w.class == "WorkerW" || w.class == "Shell_TrayWnd" {
			continue // never the desktop or taskbar
		}
		all = append(all, w.h)
		if w.vis {
			vis = append(vis, w.h)
		}
	}
	if len(vis) == 0 {
		vis = all
	}
	for _, h := range vis {
		pPostMessage.Call(h, wmClose, 0, 0)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(250 * time.Millisecond) {
		if len(running(match)) == 0 {
			return true
		}
	}
	if !force {
		return false
	}
	for _, p := range running(match) {
		if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, p.pid); err == nil {
			windows.TerminateProcess(h, 1)
			windows.CloseHandle(h)
		}
	}
	time.Sleep(400 * time.Millisecond)
	return len(running(match)) == 0
}

func openTarget(t string) error {
	if t == "" {
		return errors.New("nothing to open")
	}
	var dir *uint16
	if len(t) > 3 && (t[1] == ':' || strings.HasPrefix(t, `\\`)) {
		t = filepath.FromSlash(t)
		if _, err := os.Stat(t); err != nil {
			return err
		}
		if strings.EqualFold(filepath.Ext(t), ".exe") {
			dir = w16(filepath.Dir(t))
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED) == nil {
		defer windows.CoUninitialize()
	}
	return windows.ShellExecute(0, nil, w16(t), nil, dir, windows.SW_SHOWNORMAL)
}

/* ---------- screens ---------- */

var monCB = windows.NewCallback(func(m, dc, r, l uintptr) uintptr {
	out := (*[]monitorInfo)(ptr(l))
	mi := monitorInfo{Size: 40}
	pGetMonitorInfo.Call(m, uintptr(unsafe.Pointer(&mi)))
	*out = append(*out, mi)
	return 1
})

func screens() []monitorInfo {
	out := new([]monitorInfo)
	pEnumDisplayMonitors.Call(0, 0, monCB, uintptr(unsafe.Pointer(out)))
	runtime.KeepAlive(out)
	s := *out
	sort.SliceStable(s, func(i, j int) bool {
		if a, b := s[i].Flags&1, s[j].Flags&1; a != b {
			return a == 1 // main screen first
		}
		return s[i].Monitor.L < s[j].Monitor.L
	})
	return s
}

// place moves a program's window to a screen and maximises it there. It waits
// up to wait for the first window, then keeps watching for settle longer, since
// a game often swaps a splash or launcher window for its real one.
func place(m string, dir bool, screen int, wait, settle time.Duration) string {
	s := screens()
	if screen < 1 || screen > len(s) {
		return "noscreen"
	}
	a := s[screen-1].Work
	done := map[uintptr]bool{}
	hard := time.Now().Add(wait + settle)
	for end := time.Now().Add(wait); time.Now().Before(end) && time.Now().Before(hard); time.Sleep(700 * time.Millisecond) {
		ids := map[uint32]bool{}
		for _, p := range running(func(p proc) bool { return pathHit(m, dir, p.Path) }) {
			ids[p.pid] = true
		}
		for _, w := range listWindows() {
			if ids[w.pid] && w.vis && w.titled && !done[w.h] {
				pShowWindow.Call(w.h, swRestore)
				pSetWindowPos.Call(w.h, 0, uintptr(a.L), uintptr(a.T), uintptr(a.R-a.L), uintptr(a.B-a.T), swpNoZOrder|swpNoActivate)
				pShowWindow.Call(w.h, swMaximize)
				done[w.h] = true
				end = time.Now().Add(settle)
			}
		}
	}
	if len(done) > 0 {
		return "placed"
	}
	return "nowindow"
}

/* ---------- installed apps and games ---------- */

type app struct {
	Name   string `json:"name"`
	Target string `json:"target"`
	Kind   string `json:"kind"`
	Note   string `json:"note"`
	Dir    string `json:"dir,omitempty"`
}

var (
	skipApp  = regexp.MustCompile(`(?i)uninstall|readme|help|website|documentation|license`)
	skipGame = regexp.MustCompile(`(?i)redistributable|proton|steam linux runtime|steamworks`)
	vdfPath  = regexp.MustCompile(`"path"\s+"([^"]+)"`)
	acfID    = regexp.MustCompile(`^appmanifest_(\d+)\.acf$`)
	acfName  = regexp.MustCompile(`"name"\s+"([^"]+)"`)
	acfDir   = regexp.MustCompile(`"installdir"\s+"([^"]+)"`)
	urlLine  = regexp.MustCompile(`(?mi)^URL=(.+?)\s*$`)
)

func scanApps() []app {
	out := []app{}
	seen := map[string]bool{}
	for _, base := range []string{os.Getenv("APPDATA"), os.Getenv("ProgramData")} {
		if base == "" {
			continue
		}
		filepath.WalkDir(filepath.Join(base, `Microsoft\Windows\Start Menu\Programs`), func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(p))
			name := strings.TrimSuffix(d.Name(), filepath.Ext(p))
			if (ext != ".lnk" && ext != ".url") || skipApp.MatchString(name) || seen[strings.ToLower(name)] {
				return nil
			}
			seen[strings.ToLower(name)] = true
			out = append(out, app{Name: name, Target: p, Kind: "app", Note: "Start menu"})
			return nil
		})
	}
	return append(out, steamGames(steamPath())...)
}

func steamPath() string {
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam`, registry.QUERY_VALUE); err == nil {
		defer k.Close()
		if s, _, err := k.GetStringValue("SteamPath"); err == nil && s != "" {
			return filepath.FromSlash(s)
		}
	}
	return `C:\Program Files (x86)\Steam`
}

func steamGames(root string) []app {
	var out []app
	libs := []string{}
	b, _ := os.ReadFile(filepath.Join(root, `steamapps\libraryfolders.vdf`))
	for _, m := range vdfPath.FindAllStringSubmatch(string(b), -1) {
		libs = append(libs, strings.ReplaceAll(m[1], `\\`, `\`))
	}
	if len(libs) == 0 {
		libs = []string{root}
	}
	seen := map[string]bool{}
	for _, lib := range libs {
		es, _ := os.ReadDir(filepath.Join(lib, "steamapps"))
		for _, e := range es {
			id := acfID.FindStringSubmatch(e.Name())
			if id == nil || seen[id[1]] {
				continue
			}
			t, _ := os.ReadFile(filepath.Join(lib, "steamapps", e.Name()))
			n := acfName.FindStringSubmatch(string(t))
			if n == nil || skipGame.MatchString(n[1]) {
				continue
			}
			seen[id[1]] = true
			a := app{Name: n[1], Target: "steam://rungameid/" + id[1], Kind: "link", Note: "Steam"}
			if d := acfDir.FindStringSubmatch(string(t)); d != nil {
				a.Dir = filepath.Join(lib, `steamapps\common`, d[1])
			}
			out = append(out, a)
		}
	}
	return out
}

// resolveShortcut returns what a .lnk or .url points at.
func resolveShortcut(p string) (string, error) {
	if strings.EqualFold(filepath.Ext(p), ".url") {
		b, err := os.ReadFile(p)
		if m := urlLine.FindStringSubmatch(string(b)); m != nil {
			return m[1], nil
		}
		return "", err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err == nil {
		defer ole.CoUninitialize()
	}
	u, err := oleutil.CreateObject("WScript.Shell")
	if err != nil {
		return "", err
	}
	defer u.Release()
	sh, err := u.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return "", err
	}
	defer sh.Release()
	v, err := oleutil.CallMethod(sh, "CreateShortcut", p)
	if err != nil {
		return "", err
	}
	defer v.Clear()
	t, err := oleutil.GetProperty(v.ToIDispatch(), "TargetPath")
	if err != nil {
		return "", err
	}
	defer t.Clear()
	return t.ToString(), nil
}
