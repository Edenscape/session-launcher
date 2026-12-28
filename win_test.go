//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCloseAndPlace(t *testing.T) {
	np := `C:\windows\system32\notepad.exe`
	t.Log("screens", screens())
	if err := openTarget(np); err != nil {
		t.Fatal(err)
	}
	if r := place(np, false, 1, 15*time.Second, 2*time.Second); r != "placed" {
		t.Fatal(r)
	}
	if r := place(np, false, 5, time.Second, time.Second); r != "noscreen" {
		t.Fatal(r)
	}
	var got proc
	for _, p := range listProcs() {
		if p.Name == "notepad.exe" {
			got = p
		}
	}
	t.Logf("%+v", got)
	if !got.Win || !pathHit(np, false, got.Path) {
		t.Fatal("not seen")
	}
	if !closeProcs(func(p proc) bool { return p.Name == "notepad.exe" }, false) {
		t.Fatal("still open")
	}
	if openTarget(`C:\nope\x.exe`) == nil {
		t.Fatal("should fail")
	}
}
func TestForce(t *testing.T) {
	// a console program ignores the close request
	os.WriteFile(`C:\s.bat`, []byte("ping -n 60 127.0.0.1\r\n"), 0o644)
	if err := openTarget(`C:\s.bat`); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	m := func(p proc) bool { return strings.HasPrefix(p.Name, "ping") }
	if len(running(m)) == 0 {
		t.Skip("no ping")
	}
	if closeProcs(m, false) {
		t.Log("closed politely")
	} else if !closeProcs(m, true) {
		t.Fatal("force failed")
	}
}
func TestSteam(t *testing.T) {
	r := t.TempDir()
	lib := filepath.Join(r, "lib two")
	os.MkdirAll(filepath.Join(r, "steamapps"), 0o755)
	os.MkdirAll(filepath.Join(lib, "steamapps"), 0o755)
	os.WriteFile(filepath.Join(r, `steamapps\libraryfolders.vdf`), []byte("\"0\"\n{ \"path\"\t\t\""+strings.ReplaceAll(lib, `\`, `\\`)+"\" }"), 0o644)
	os.WriteFile(filepath.Join(lib, `steamapps\appmanifest_123.acf`), []byte("\"appid\" \"123\"\n\"name\"\t\"Test Game\"\n\"installdir\"\t\"TG\""), 0o644)
	os.WriteFile(filepath.Join(lib, `steamapps\appmanifest_9.acf`), []byte("\"name\"\t\"Steamworks Common\""), 0o644)
	g := steamGames(r)
	if len(g) != 1 || g[0].Dir != filepath.Join(lib, `steamapps\common\TG`) {
		t.Fatal(g)
	}
}
func TestState(t *testing.T) {
	os.Setenv("APPDATA", t.TempDir())
	if v, err := call("load", nil); v != "null" || err != nil {
		t.Fatal(v, err)
	}
	if _, err := call("save", []string{`{"a":"é"}`}); err != nil {
		t.Fatal(err)
	}
	if _, err := call("save", []string{`{"a":2}`}); err != nil {
		t.Fatal(err)
	}
	if v, _ := call("load", nil); v != `{"a":2}` {
		t.Fatal(v)
	}
	if _, err := call("save", []string{`{`}); err == nil {
		t.Fatal("bad json saved")
	}
}
func TestURL(t *testing.T) {
	f := filepath.Join(t.TempDir(), "g.url")
	os.WriteFile(f, []byte("[InternetShortcut]\r\nURL=steam://rungameid/42\r\nIconIndex=0\r\n"), 0o644)
	if v, err := resolveShortcut(f); v != "steam://rungameid/42" {
		t.Fatal(v, err)
	}
}
