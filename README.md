# Headroom

**See what fills your Windows disk, and free the parts that are safe to free.**

Headroom is a free, open-source disk cleanup app for Windows 10 and 11. It finds caches and leftovers, tells you what happens if you clear them, and shows which apps are growing. It also cleans and shrinks WSL 2 Linux disks.

**[Website and download](https://dean86.github.io/headroom/)**

- No account, ads or tracking
- Nothing is deleted until you confirm
- Works offline. AI advice is optional and uses your own key

![The Clean up page: how full the disk is, and what is safe to clear](docs/images/clean-up.png)

## Get it

Download one of these from [Releases](https://github.com/Dean86/headroom/releases):

| File | Choose it if |
|---|---|
| `Headroom-Setup.exe` | You want a Start menu entry and a normal uninstall. No administrator rights needed. |
| `Headroom.exe` | You want one portable file to run from anywhere. |

You can also [build it yourself](docs/development.md).

It needs 64-bit Windows 10 or 11 with the [WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/), which Windows 11 includes.

> **Expect a warning.** Headroom isn't code-signed, so Windows SmartScreen or your antivirus may warn about it or block it. Only run a copy from this repository, or build it from the source.

## Quick start

1. Open Headroom and choose **Scan C:**. Scanning deletes nothing.
2. Look through **Safe to clear**, which is already switched on, and **Your choice**, which isn't.
3. Press **Free**, check the list, and confirm.

Cleared files are deleted permanently. They don't go to the Recycle Bin, because that wouldn't free any space.

![The confirmation lists everything that will be deleted](docs/images/confirm.png)

## What it can do

### See what grew
Compare today with an earlier scan to see which apps filled the disk and when it will be full at that pace.

![The What grew page lists apps by how much they grew](docs/images/what-grew.png)

### Explore the disk
Every folder is drawn by size. Orange shows what can be cleared.

![The Explore page shows folders as blocks](docs/images/explore.png)

### Clean and shrink Linux inside Windows (WSL 2)
If you use Linux through WSL, all its files sit on your Windows drive in one big disk file. Deleting files inside Linux doesn't give the space back to Windows by itself. The same scan looks inside Linux too, unless you switch that off. Headroom clears caches there, then offers to shrink the Linux or Docker disk file.

![Suggestions for what to clear inside Linux](docs/images/linux-suggestions.png)

### Fix common Windows problems
Pick what is wrong, such as crashes, disk errors, no internet or a broken Microsoft Store, and Headroom runs Windows' own repair tool for it. There is no registry cleaner, on purpose.

![The Fix page: pick what is wrong](docs/images/fix.png)

### See what starts with Windows
The **Speed** page lists the programs and background services that start by themselves, with the memory they use. Set a service to start only when needed, and undo it at any time. Services that belong to Windows, security programs and drivers are never changed.

![The Speed page with suggestions from Claude, shown with example programs](docs/images/speed.png)

### Keep an eye on the disk
Keep an icon near the clock and get a notification when space runs low or something grows unusually. Headroom asks the first time you close it, and it never deletes anything.

![The setting that turns on disk watching](docs/images/watch.png)

There is also a **Projects** page for old `node_modules` and build folders, and a **System** page for hibernation and Windows update leftovers. The [user guide](docs/guide.md) covers every page.

## How it avoids deleting the wrong thing

- Only known cache locations are cleaned. Nothing is chosen by guessing from a name or size.
- Personal folders, Windows and Program Files are always refused.
- Project folders are cleared only when a file such as `package.json` or `Cargo.toml` proves what they are.
- Links are never followed, so a cleanup can't end up in another folder.
- A cache is skipped while its program is open, and so are files in use.
- Temporary files go only when they are at least three days old.

No cleanup tool can promise zero risk. Keep backups of anything you can't lose, especially before shrinking a Linux disk.

## Privacy

Headroom sends nothing anywhere unless you add your own Claude API key and ask for advice. Even then, file names and file contents are never sent, and you can see the exact text first. [What is sent and stored](docs/guide.md#privacy)

## Documentation

- [User guide](docs/guide.md): every page, Linux, notifications, AI, privacy, questions and limits
- [Development](docs/development.md): building, testing and adding cleanup rules

Found a bug or a cache that Headroom misses? [Open an issue](https://github.com/Dean86/headroom/issues). Check screenshots for private folder names first. To suggest a change, read [how to contribute](CONTRIBUTING.md).

## License

[MIT](LICENSE). The Inter typeface is included under the [SIL Open Font License](ui/Inter-LICENSE.txt).
