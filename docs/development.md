# Development

Headroom is written in Go, with one HTML page shown through WebView2.

## Build

You need Go 1.25. Any Go from 1.21 on downloads it by itself.

    git clone https://github.com/Dean86/headroom.git
    cd headroom
    sh build.sh

This works from WSL, Linux or Git Bash. It makes `Headroom.exe`, and also `Headroom-Setup.exe` if NSIS is installed (`sudo apt install nsis`).

The version number is in `winres/winres.json`.

## Release

Set the version in `winres/winres.json`, write `docs/releases/<version>.md`, and push a tag such as `v1.4.0`. GitHub runs the tests, builds both files and publishes them.

## Test

    go test ./...      # on Windows
    sh wsl_test.sh     # in Linux, against a made-up home folder

GitHub runs both on every push.

`TestRealLinux` is skipped unless `HEADROOM_TEST_DISTRO` names a throwaway distribution starting with `headroom-test`. It compacts a copy of that disk, because a real shrink stops all of WSL.

To try the setup wizard without touching a real install, build it with `-DAPP="Headroom Test"`. Silent installs of an unsigned program can make antivirus tools stop the terminal they were started from, so save your work or use a virtual machine.

## Where things are

| File | What it does |
|---|---|
| `main.go` | Window, and the calls the page can make |
| `ui/index.html` | The whole interface |
| `scan.go` | Reads the disk |
| `rules.go`, `clean.go` | What can be cleaned, and the guarded deleting |
| `growth.go` | Saved scans, and what grew |
| `speed.go` | What starts with Windows, and setting a service to start when needed |
| `system.go` | Windows information and administrator actions |
| `wsl.go`, `wsl.sh` | Linux: `wsl.sh` runs inside the distribution |
| `compact.go` | Shrinks a virtual disk file |
| `watch.go`, `tray.go` | Notifications and the tray icon (`Headroom.exe --watch`) |
| `ai.go`, `advice.go` | Optional Claude explanations and suggestions |
| `installer/` | Setup wizard |

## Add a cleanup rule

Windows rules go in `rules.go`. Linux rules go in `wsl.sh`, with their texts in `LINUX` in `ui/index.html`.

A rule needs a fixed, documented location, the programs that must be closed first, and a plain sentence on what the user loses. Use `safe` only if programs make the files again without the user noticing much, `rebuild` if something must download or build again, and `choice` if it is gone for good.

## Safety rules to keep

- The page sends ids from the last scan, never paths to delete.
- Links and junctions are never followed.
- Personal folders, Windows and Program Files are refused, whatever asks.
- Project folders are checked again just before they are removed.
- AI answers are only shown as text. They never select or delete.
- Only a service's start type is ever changed, between automatic and manual. Services of Windows, security programs and drivers are refused, and the old setting is saved first.
- The watcher only looks and notifies.
- Headroom doesn't add itself to Windows startup while it is unsigned, because antivirus tools rightly distrust that.
