# Headroom user guide

[Clean up](#clean-up) · [What grew](#what-grew) · [Explore](#explore) · [Projects](#projects) · [Fix](#fix) · [Linux (WSL)](#linux-wsl) · [System](#system) · [Notifications](#keep-an-eye-on-my-disk) · [AI](#ai-suggestions-and-explanations) · [Privacy](#privacy) · [Questions](#questions) · [Limits](#limits)

## Clean up

Choose **Scan C:** first. The scale at the top is your whole disk, the needle is what is in use, and orange is what you have selected to clear.

| Group | Switched on at first | What it means |
|---|---|---|
| Safe to clear | Yes | Caches that programs make again by themselves |
| Your choice | No | Each item says whether it downloads again or is gone for good |
| Inside Linux | No | Only if you use WSL. Windows gets this space after you [shrink the Linux disk](#linux-wsl) |

It looks for:

- **System:** old temporary files, crash dumps
- **Apps:** Chrome, Edge, VS Code, Cursor and Discord caches, Chrome's built-in AI model, older CapCut versions
- **Developer tools:** npm, Yarn, pip, uv, Go, Gradle and Cypress

If an item says to close a program, close it and scan again.

### More than one drive

With two or more drives, a list next to **Scan again** lets you choose which one to scan. Everything on the page is then about that drive only. Programs keep most caches on the Windows drive, so there is often little to clear on the others. **Explore** shows what fills them. External hard drives are listed if they were connected before you opened Headroom. Ordinary USB sticks aren't.

### Linux in the same scan

If you use WSL, the start page has a switch, **Also look inside Linux**. It is on at first, and Headroom remembers your choice. Windows results don't wait for Linux: those fill in when they are ready.

One **Free** button clears what you selected in both. The Linux amount is shown separately, because Windows can't use that space until the Linux disk is shrunk. Headroom offers that step when the cleanup is finished and never does it by itself.

### I need … GB free

Type how much free space you need. Headroom picks the least painful way there: safe items first, then things that download again, then packages of projects you haven't touched for 60 days. It never picks anything that is gone for good. If that isn't enough, it lists what else could help.

## What grew

This page compares the latest scan with an earlier one. It shows which apps grew, where, and when the disk will be full at the same pace.

The first scan has nothing to compare with, so it shows files created in the last 30 days instead. The forecast needs scans at least three days apart.

## Explore

Folders are drawn as blocks by size. Double-click one to look inside. Solid orange is safe to clear and striped orange is your choice. The largest files are listed below.

Personal files can be opened in File Explorer, but not deleted from Headroom.

## Projects

Lists folders that build tools can make again: `node_modules`, `.next`, `target` from Rust and Maven, and Python environments. Each shows when the project last changed, so you can clear the ones you no longer work on. Reinstall or rebuild to get them back.

## Speed

Shows what starts with Windows and how much memory it uses right now.

- **Programs that start when you sign in** come from the registry, the Startup folders and Store apps. **Choose startup apps** opens the switches in Windows Settings; Headroom doesn't switch them itself. Programs started through Task Scheduler aren't listed.
- **Services that run in the background:** open one to see what it does. **Start only when needed** stops it from starting with Windows, but programs can still start it. Windows asks for permission, and it works from the next restart. **Start with Windows again** undoes it.
- **What else slows a PC:** memory, free space, time since the last restart, items on the desktop, and popular tips that don't help.

Headroom never changes services that belong to Windows or sit in its folder, or those of security programs and drivers it recognises. Memory is the private memory of each program and its helpers, so the total can differ a little from Task Manager.

Fewer startup programs mostly give you memory back. Windows itself won't start much faster.

With an AI key, **Suggest what I don't need** picks out what most people can do without. It only suggests.

![The Speed page with suggestions from Claude, shown with example programs](images/speed.png)

## Fix

Pick what is wrong. Headroom starts the repair tool that Windows already has for it. No scan is needed, and nothing runs until you press a button.

![The Fix page: pick what is wrong](images/fix.png)

| Problem | What it runs |
|---|---|
| Windows crashes, freezes or parts of it don't work | `DISM /RestoreHealth`, then `sfc /scannow` |
| Damaged files or disk errors | `chkdsk /scan`, and `chkdsk /spotfix` if errors are left |
| Some websites don't open | `ipconfig /flushdns` |
| The internet doesn't work at all | `netsh winsock reset`, `netsh int ip reset` and `ipconfig /flushdns` |
| Microsoft Store doesn't open or download | `wsreset` |
| Anything else | Opens the right page in Windows Settings |

Repairs that need administrator rights ask first and run in a window that stays open, so you can read the result. Resetting the network clears a fixed IP address set by hand, may affect a VPN, and needs a restart.

If Windows is waiting for a restart, the page says so. Restart before you try a repair.

There is no registry cleaner. Microsoft has warned that they can cause problems serious enough to need a reinstall.

## Linux (WSL)

Windows can run Linux inside it through WSL, the Windows Subsystem for Linux. Its files take space on your Windows drive, which is why Headroom looks there too. The main scan shows what can be cleared. Choose **See everything in Linux** on Clean up for the full page, which also lists large files and covers Docker Desktop's disk. It works with WSL 2.

WSL keeps all Linux files in one big disk file. It grows when Linux needs space, but doesn't shrink when you delete things. Getting the space back takes two steps:

1. **Clear.** Choose what to remove inside Linux, such as download caches, old temporary files and project packages.
2. **Shrink.** Headroom makes the disk file smaller, so Windows gets the space.

![Shrinking has three steps: mark empty space, stop Linux, shrink](images/linux-shrink.png)

**Before you shrink:**

- Save your work. Shrinking closes every Linux window and program, including terminals and dev servers.
- Quit Docker Desktop. Headroom refuses to shrink while it is running.
- Back up what you can't lose. Some people have reported damaged disks after compacting. In PowerShell, `wsl --export Ubuntu D:\ubuntu-backup.tar` saves a full copy, with your distribution's name in place of `Ubuntu`.
- Don't start Linux until it is done.

The file usually stays somewhat larger than what is inside. That is normal.

## System

- **Free space through Windows:** the hibernation file, old Windows update files and Windows' own automatic cleanup. Actions that need administrator rights open a visible window and ask first.
- **Past cleanups:** what was cleared, and how much it freed.

## Keep an eye on my disk

![The setting on the System page](images/watch.png)

The first time you close Headroom, it asks whether to keep watching from an icon near the clock. You can change your answer under **System**. Windows may hide it behind the **^** arrow. You are told when:

- space is running low, or will run out within a week
- something grew much more than usual
- at least 5 GB can be cleared safely
- Linux can give back 10 GB or more

You get at most one notification a day, unless the disk is almost full. Click it to open the right page, where you can choose **Remind me tomorrow** or **Don't tell me again**.

Free space is checked every five minutes. The whole disk is read once a day, when you are away and the PC is plugged in. The watcher never deletes anything, never starts Linux, and uses no AI or network.

It runs until you sign out or restart, and comes back the next time you open Headroom. It doesn't start with Windows. Right-click the icon to check now or turn it off.

## AI suggestions and explanations

This is optional and off until you save your own [Claude API key](https://platform.claude.com/) under **System**. Anthropic charges you for what you use.

- **Suggest what to clear**, on Clean up and Linux, sorts what was found into good to clear, check first and keep, with reasons.
- **Suggest what I don't need**, on Speed, picks startup programs and services you can probably do without.
- **What is this?**, in Explore, explains a folder and what removing it would do.

The AI only writes text. It can't select, change or delete anything, and it can be wrong.

| Setting | Model | Cost per answer |
|---|---|---|
| Best | Claude Opus 5.6 | A few cents |
| Cheaper | Claude Haiku 5.5 | Well under a cent |

*Best* needs Anthropic's 30-day data retention. If its safety filter declines a question, Anthropic's fallback model answers instead.

## Privacy

**Without an AI key, Headroom sends nothing.** There is no account, tracking or update check.

When you ask the AI for something:

| Sent | Never sent |
|---|---|
| Names, sizes and dates of the caches, project folders and large folders found | File contents |
| On Speed: names, makers and descriptions of startup programs and services, with their memory | |
| For an explanation: the folder's location, size, file count and last change, and up to 20 folders inside it | File names |
| | Your Windows user name, which is replaced with `[user]` |

Folder and project names can be private too. **See exactly what is sent** shows the text before you send it.

Your key is kept in Windows Credential Manager, for your Windows user only. **Remove** deletes it. Headroom doesn't use keys it finds elsewhere on the PC.

Stored on your PC, in `%LOCALAPPDATA%\Headroom`:

- `scans`: folder names and sizes for **What grew**, about 30 KB a day. Kept daily for two months and monthly for two years. **Delete saved scans** removes them.
- `history.jsonl`: past cleanups
- `watch.json`: notification settings
- `services.json`: how the services you changed on **Speed** used to start, so you can undo it
- `ai.json`: AI settings, without the key

## Questions

**Why does Windows or my antivirus warn me?**
Headroom isn't code-signed, and an unsigned program that reads the whole disk and deletes files can look suspicious. If your antivirus blocks it, please open an issue with the detection name. Don't turn off your antivirus to run it.

**Will clearing npm, Yarn or similar caches break my projects?**
Your source code isn't touched. The tools download packages again when they need them, so you need to be online and the next install is slower.

**Can I undo a cleanup?**
No. Files are deleted permanently. Most of what Headroom clears is made or downloaded again, and items that aren't say **Gone for good**.

**Why did I get less space than shown?**
Sizes are estimates. Files in use are skipped, and some package managers share one file between several folders. After a cleanup, Headroom shows the measured change.

**How do I update or remove it?**
To update, close Headroom and run the new setup. To remove it, use **Installed apps** in Windows Settings. Your scans, history and AI key stay unless you tick them. For the portable version, delete the file and `%LOCALAPPDATA%\Headroom`, after removing your key under **System**.

## Limits

- Notifications, **Speed** and the disk check under **Fix** only cover the drive Windows is on.
- Some system folders can't be read without administrator rights, so they are left out of the totals.
- **What grew** matches folders to apps by location, so a few entries may show a folder's name instead.
- Linux caches are looked for in their standard places only. System files owned by root, such as apt's, are not cleaned.
- Shrinking stops all of WSL, not just one distribution.
