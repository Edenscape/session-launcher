//go:build windows

// Session Launcher: one window (WebView2) showing index.html, a tray icon, and
// the few things the page may ask of Windows. The page calls in through call().
package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

//go:embed index.html
var page string

// Set only in test builds, to point at a WebView2 copy that isn't installed.
var testBrowser, testArgs string

const (
	title    = "Session Launcher"
	class    = "SessionLauncherWindow"
	wmTray   = wmApp + 1
	wmDo     = wmApp + 2
	wmShow   = wmApp + 3
	idOpen   = 1
	idQuit   = 2
	idFirst  = 100
	hotkeyID = 1
)

type trayMenu struct {
	Tip   string `json:"tip"`
	Items []struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	} `json:"items"`
}

var (
	hwnd      uintptr
	web       *edge.Chromium
	webReady  bool
	qmu       sync.Mutex
	queue     []func()
	menu      trayMenu
	icon      uintptr
	told      bool
	taskbarUp uint32
	saveMu    sync.Mutex
)

func dataDir() string { return filepath.Join(os.Getenv("APPDATA"), title) }

// ui runs f on the window's own thread.
func ui(f func()) {
	qmu.Lock()
	queue = append(queue, f)
	qmu.Unlock()
	pPostMessage.Call(hwnd, wmDo, 0, 0)
}

func eval(js string) { ui(func() { web.Eval(js) }) }

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

func onMessage(msg string) {
	var m struct {
		ID   int      `json:"id"`
		Fn   string   `json:"fn"`
		Args []string `json:"args"`
	}
	if json.Unmarshal([]byte(msg), &m) != nil || m.ID == 0 {
		return
	}
	go func() {
		v, err := call(m.Fn, m.Args)
		e := ""
		if err != nil {
			e = err.Error()
			if e == "" {
				e = "failed"
			}
		}
		eval(fmt.Sprintf("__done(%d,%s,%s)", m.ID, js(e), js(v)))
	}()
}

func call(fn string, a []string) (v any, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	arg := func(i int) string {
		if i < len(a) {
			return a[i]
		}
		return ""
	}
	num := func(i int) int { n, _ := strconv.Atoi(arg(i)); return n }
	switch fn {
	case "load":
		b, err := os.ReadFile(filepath.Join(dataDir(), "sessions.json"))
		if errors.Is(err, os.ErrNotExist) {
			return "null", nil
		}
		if err == nil && !json.Valid(b) { // keep a damaged file instead of saving over it
			os.Rename(filepath.Join(dataDir(), "sessions.json"), filepath.Join(dataDir(), "sessions.damaged.json"))
			return "null", nil
		}
		return string(b), err
	case "save":
		return nil, saveState(arg(0))
	case "sleep":
		time.Sleep(time.Duration(min(num(0), 5000)) * time.Millisecond)
		return nil, nil
	case "apps":
		return scanApps(), nil
	case "procs":
		return listProcs(), nil
	case "shortcut":
		return resolveShortcut(arg(0))
	case "open":
		return nil, openTarget(arg(0))
	case "closeName":
		return closeProcs(func(p proc) bool { return p.Name == arg(0) }, num(1) == 1), nil
	case "closePath":
		return closeProcs(func(p proc) bool { return pathHit(arg(0), num(1) == 1, p.Path) }, num(2) == 1), nil
	case "place":
		return place(arg(0), num(1) == 1, num(2), 3*time.Minute, 40*time.Second), nil
	case "tray":
		var t trayMenu
		if err := json.Unmarshal([]byte(arg(0)), &t); err != nil {
			return nil, err
		}
		ui(func() { menu = t; setTray(nimModify, "") })
		return nil, nil
	}
	return nil, errors.New("unknown call")
}

func saveState(s string) error {
	saveMu.Lock()
	defer saveMu.Unlock()
	if !json.Valid([]byte(s)) {
		return errors.New("not saved")
	}
	if err := os.MkdirAll(dataDir(), 0o755); err != nil {
		return err
	}
	f := filepath.Join(dataDir(), "sessions.json")
	if err := os.WriteFile(f+".tmp", []byte(s), 0o644); err != nil {
		return err
	}
	return os.Rename(f+".tmp", f)
}

/* ---------- window ---------- */

func showWindow() {
	if iconic(hwnd) {
		pShowWindow.Call(hwnd, swRestore)
	} else {
		pShowWindow.Call(hwnd, swShow)
	}
	pSetForegroundWindow.Call(hwnd)
	if webReady {
		web.Focus()
	}
}

func darkTitle() {
	v := uint32(0)
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE); err == nil {
		if n, _, err := k.GetIntegerValue("AppsUseLightTheme"); err == nil && n == 0 {
			v = 1
		}
		k.Close()
	}
	if pDwmSetWindowAttribute.Find() == nil {
		pDwmSetWindowAttribute.Call(hwnd, 20, uintptr(unsafe.Pointer(&v)), 4)
	}
}

func dpiOf(h uintptr) int32 {
	if pGetDpiForWindow.Find() == nil {
		if d, _, _ := pGetDpiForWindow.Call(h); d != 0 {
			return int32(d)
		}
	}
	return 96
}

func setTray(op uintptr, tell string) {
	d := notifyIconData{HWnd: hwnd, UID: 1, UFlags: nifMessage | nifIcon | nifTip, UCallbackMessage: wmTray, HIcon: icon}
	d.CbSize = uint32(unsafe.Sizeof(d))
	tip := menu.Tip
	if tip == "" {
		tip = title
	}
	put(d.SzTip[:], tip)
	if tell != "" {
		d.UFlags |= nifInfo
		put(d.SzInfoTitle[:], title)
		put(d.SzInfo[:], tell)
	}
	pShellNotifyIcon.Call(op, uintptr(unsafe.Pointer(&d)))
}

func trayPopup() {
	m, _, _ := pCreatePopupMenu.Call()
	add := func(id uintptr, s string) { pAppendMenu.Call(m, 0, id, uintptr(unsafe.Pointer(w16(s)))) }
	items := menu.Items
	for i, it := range items {
		add(uintptr(idFirst+i), escapeAmp(it.Label))
	}
	if len(items) > 0 {
		pAppendMenu.Call(m, mfSeparator, 0, 0)
	}
	add(idOpen, "Open launcher")
	add(idQuit, "Quit")
	var pt point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	pSetForegroundWindow.Call(hwnd)
	id, _, _ := pTrackPopupMenu.Call(m, tpmReturnCmd|tpmRightButton, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	pPostMessage.Call(hwnd, 0, 0, 0)
	pDestroyMenu.Call(m)
	switch {
	case id == idOpen:
		showWindow()
	case id == idQuit:
		pDestroyWindow.Call(hwnd)
	case int(id) >= idFirst && int(id)-idFirst < len(items):
		web.Eval("__tray(" + js(items[int(id)-idFirst].ID) + ")")
	}
}

func wndProc(h, msg, w, l uintptr) uintptr {
	if taskbarUp != 0 && uint32(msg) == taskbarUp { // Explorer restarted, put the icon back
		setTray(nimAdd, "")
		return 0
	}
	switch msg {
	case wmDo:
		qmu.Lock()
		fs := queue
		queue = nil
		qmu.Unlock()
		if !webReady { // nothing to run against yet
			return 0
		}
		for _, f := range fs {
			f()
		}
		return 0
	case wmShow:
		showWindow()
		return 0
	case wmHotkey:
		showWindow()
		return 0
	case wmTray:
		switch l & 0xffff {
		case wmLButtonUp:
			showWindow()
		case wmRButtonUp:
			trayPopup()
		}
		return 0
	case wmSize:
		if webReady && w != sizeMinimized {
			web.Resize()
		}
		return 0
	case wmMove:
		if webReady {
			web.NotifyParentWindowPositionChanged()
		}
	case wmSetFocus:
		if webReady {
			web.Focus()
		}
		return 0
	case wmDpiChanged:
		r := (*rect)(ptr(l))
		pSetWindowPos.Call(h, 0, uintptr(r.L), uintptr(r.T), uintptr(r.R-r.L), uintptr(r.B-r.T), swpNoZOrder|swpNoActivate)
		if webReady {
			if c := web.GetController().GetICoreWebView2Controller3(); c != nil {
				c.PutRasterizationScale(float64(w&0xffff) / 96)
			}
			web.Resize()
		}
		return 0
	case wmSettingChange:
		darkTitle()
	case wmGetMinMaxInfo:
		d := dpiOf(h)
		m := (*minMaxInfo)(ptr(l))
		m.MinTrack = point{396 * d / 96, 560 * d / 96}
		return 0
	case wmClose: // keep running so sessions can start with the game
		pShowWindow.Call(h, swHide)
		if !told {
			told = true
			setTray(nimModify, "Still running here. Right-click this icon to quit.")
		}
		return 0
	case wmDestroy:
		setTray(nimDelete, "")
		if webReady {
			web.ShuttingDown()
		}
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProc.Call(h, msg, w, l)
	return r
}

func alert(s string) {
	windows.MessageBox(windows.HWND(hwnd), w16(s), w16(title), windows.MB_OK|windows.MB_ICONINFORMATION)
}

func main() {
	runtime.LockOSThread()

	// Only one copy at a time: a second start shows the first one.
	_, err := windows.CreateMutex(nil, false, w16("SessionLauncherOneCopy"))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if h, _, _ := pFindWindow.Call(uintptr(unsafe.Pointer(w16(class))), 0); h != 0 {
			pAllowSetForegroundWindow.Call(^uintptr(0))
			pPostMessage.Call(h, wmShow, 0, 0)
		}
		return
	}
	windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)

	inst, _, _ := pGetModuleHandle.Call(0)
	icon, _, _ = pLoadImage.Call(inst, 1, 1, 0, 0, 0x40)
	cur, _, _ := pLoadCursor.Call(0, 32512)
	wc := wndClassEx{WndProc: windows.NewCallback(wndProc), Instance: inst, Icon: icon, Cursor: cur, Background: 6, ClassName: w16(class)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
	hwnd, _, _ = pCreateWindowEx.Call(windowStyle(), uintptr(unsafe.Pointer(w16(class))), uintptr(unsafe.Pointer(w16(title))), wsOverlappedWindow,
		cwUseDefault, cwUseDefault, 496, 800, 0, 0, inst, 0)
	if hwnd == 0 {
		alert("Session Launcher couldn't open its window. Restart the PC and try again.")
		return
	}
	// Size for this screen's scaling, never taller than the space available.
	d, wa := dpiOf(hwnd), workArea(hwnd)
	ht := min(800*d/96, wa.B-wa.T-20)
	wd := 496 * d / 96
	pSetWindowPos.Call(hwnd, 0, uintptr(wa.L+(wa.R-wa.L-wd)/2), uintptr(wa.T+(wa.B-wa.T-ht)/2), uintptr(wd), uintptr(ht), swpNoZOrder)
	darkTitle()

	web = edge.NewChromium()
	web.DataPath = filepath.Join(os.Getenv("LOCALAPPDATA"), title)
	web.BrowserPath = testBrowser
	// The window is often hidden while playing; without these its timers slow right down.
	web.AdditionalBrowserArgs = []string{"--disable-background-timer-throttling", "--disable-renderer-backgrounding", "--disable-backgrounding-occluded-windows"}
	if testArgs != "" {
		web.AdditionalBrowserArgs = append(web.AdditionalBrowserArgs, testArgs)
	}
	web.SetErrorCallback(func(err error) {
		if webReady {
			alert("Session Launcher ran into a problem and needs to close.\n\n" + err.Error())
		} else {
			alert("Session Launcher needs Microsoft Edge WebView2, which comes with Windows 11.\n\nInstall it from Microsoft (search for \"WebView2 Runtime\"), then open Session Launcher again.\n\n" + err.Error())
		}
		os.Exit(1)
	})
	web.MessageCallback = func(m string, _ *edge.ICoreWebView2, _ *edge.ICoreWebView2WebMessageReceivedEventArgs) { onMessage(m) }
	web.ProcessFailedCallback = func(_ *edge.ICoreWebView2, a *edge.ICoreWebView2ProcessFailedEventArgs) {
		if k, err := a.GetProcessFailedKind(); err == nil && k <= 1 { // the browser or the page itself crashed
			restart()
		}
	}
	// WebView2 can stay blank if its window was hidden when it was made, so show
	// the window first and nudge the view once the page is in.
	web.NavigationCompletedCallback = func(*edge.ICoreWebView2, *edge.ICoreWebView2NavigationCompletedEventArgs) {
		web.Hide()
		web.Show()
	}
	pShowWindow.Call(hwnd, swShow)
	if !web.Embed(hwnd) {
		return
	}
	if s, err := web.GetSettings(); err == nil && s != nil {
		s.PutAreDevToolsEnabled(false)
		s.PutIsStatusBarEnabled(false)
		s.PutIsZoomControlEnabled(false)
		s.PutAreBrowserAcceleratorKeysEnabled(false) // no reload or print shortcuts
	}
	webReady = true
	web.Resize()
	if frost(hwnd) {
		web.SetBackgroundColour(0, 0, 0, 0) // clear, so the blur shows through
		page = strings.Replace(page, "<html ", `<html class="frost" `, 1)
	}
	web.NavigateToString(page)

	taskbarUp = registerMessage("TaskbarCreated")
	setTray(nimAdd, "")
	pRegisterHotKey.Call(hwnd, hotkeyID, modAlt|modShift|modNoRepeat, 'G')
	web.Focus()

	go func() {
		for range time.Tick(6 * time.Second) {
			eval("window.tick&&tick()")
		}
	}()

	var m msgT
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// restart opens a fresh copy after the page crashes. Everything is already saved.
func restart() {
	setTray(nimDelete, "")
	alert("The launcher window crashed. Your sessions are saved. Open Session Launcher again to carry on.")
	os.Exit(1)
}
