# Session Launcher

Opens your game and the apps you use with it in one click, and closes them again when you're done.

![Session Launcher in light and dark](docs/screenshot.png)

## Get it (Windows 10 or 11, 64-bit)

Download **Session-Launcher.exe** from the latest version on the **Releases** page and open it. There is nothing to install.

The app isn't signed, so Windows may say it doesn't recognise it the first time. If you're happy to run it, choose
**More info**, then **Run anyway**.

It needs Microsoft Edge WebView2, which Windows 11 already has. The app tells you if it's missing.

The column with the title is frosted glass over your desktop on Windows 11 version 22H2 or later, with **Transparency effects** on in
Windows settings. Older versions show the same colours on a solid background.

## What it does

- Finds your Steam games and Start menu apps, so you can pick instead of typing paths.
- Closes apps you don't want running first, and reopens them afterwards.
- Puts each window on the main or second screen.
- Starts a session by itself when the game opens, and can end it a minute after the game closes (both under the pencil button), while the launcher is running.
- Adds up your play time each week, counting only while the game is open.
- Offers to force an app closed if it won't quit when a session ends.

Closing the window keeps it running by the clock. Right-click its icon there to quit. Alt+Shift+G brings the window up.

## Your data

There's no account, and your sessions stay on your PC, in `%APPDATA%\Session Launcher`. To remove the app, quit it,
delete the exe, then delete the `Session Launcher` folders in `%APPDATA%` and `%LOCALAPPDATA%`.

## Building it

`page.html` is what you see, `main.go` and `frost.go` are the frosted window and tray icon, and `win.go` is everything that touches Windows.

```
python build_page.py
go build -trimpath -ldflags "-H windowsgui" -o Session-Launcher.exe .
```

Making a release with a tag like `v1.0.0` builds the app, opens it on a Windows machine to check it, and attaches it.
Licences for the libraries and font it uses are in `LICENCES.txt`.
