# WSLe 1.5.0 (WSL Enhanced)

Arch Linux for Windows with WSL-style commands, native snapshots, and
a shared folder. `wsle.exe` is a native Windows executable usable from
cmd, PowerShell, or Windows Terminal.

## Architecture

WSLe runs Arch Linux on a hidden QEMU engine with a qcow2 disk and
WHPX acceleration. The Arch console runs in your terminal; the
`qemu-system-x86_64.exe` process is visible in Task Manager.

## From ArchShell to WSLe: you lose nothing

WSLe uses **the same original ArchShell paths**:

```
%LOCALAPPDATA%\ArchShell\
  archshell.qcow2     persistent Arch disk (qcow2)
  state.json          installation state
  iso\  boot\  logs\  qemu.pid
```

WSLe checks **both** data locations on every start — the current
`%LOCALAPPDATA%\WSLe\wsle.qcow2` and the legacy ArchShell location
above — and adopts whichever holds a real installation (disk plus
state). If both hold one, the WSLe location wins and `wsle --status`
reports the other disk. New installs go to the WSLe location.

If Arch is already installed by ArchShell, WSLe **detects it and reuses
it in place**: no reinstallation, no data moved. The original state is
preserved in `state.json.archshell.bak`. The only thing to do once is:

```bat
wsle --fix
```

which applies the following inside Arch (over SSH, **without pasting
commands**):

- **vconsole fix**: masks `systemd-vconsole-setup.service` and removes
  `/etc/vconsole.conf` (backup `.wsle-bak`). At boot,
  `kbd_mode: KDSKBMODE: Inappropriate ioctl for device` and
  `Couldn't open /dev/console` disappear. They were **harmless** (Arch
  booted anyway, filesystem clean): the WSLe console is serial
  (`ttyS0`), not a virtual console, and `kbd_mode` cannot set the
  keymap/font on a serial line. The `it_IT.UTF-8` locale stays; the
  console keymap is not needed, input comes from the Windows terminal.
- **shared folder**: a `wsle-shared.service` unit that mounts the
  chosen Windows folder at `~/shared` (and `/mnt/shared`).
- **WSLe SSH key** in `authorized_keys`, so `wsle -- command` works
  without a password.

`--fix` may ask for the SSH password and the `sudo` password: they are
your Arch passwords, typed in the terminal. If Arch was off, it starts
it in the background and leaves it running when the fix finishes.

**New installations** (`wsle --install`) already include the fix, the
shared folder, and the SSH key: `--fix` is not needed.

## Commands (WSL style)

| Command | What it does |
|---|---|
| `wsle` | Arch shell in the current console. If the VM is already running in the background, an SSH session. If Arch is not installed, the official live system (non-persistent) |
| `wsle -- uname -a` | Runs a command in Arch, output here, exit code propagated |
| `wsle uname -a` | Same as above, WSL style |
| `wsle --install` | **Automatic** Arch installation (see below) |
| `wsle --list --verbose` | Distros and state: `Arch Running/Stopped` |
| `wsle --status` | State, paths, configuration |
| `wsle --start` | Starts Arch in the background (like the WSL service) |
| `wsle --gui [app...]` | WSLEG: Wayland GUI window (cage + XWayland, default app `foot`); `wsle --config gui=on` keeps the display |
| `wsle --shutdown` | Clean shutdown (`poweroff` over SSH) |
| `wsle --terminate Arch` | Forced stop (like pulling the plug) |
| `wsle --unregister Arch` | Deletes disk/installation/snapshots, **always keeps the cached ISO** (confirmation `DELETE`/`ELIMINA`) |
| `wsle --uninstall-windows` | Removes the Windows component (admin); distro/data/ISO kept by default |
| `wsle --clean-cache` | Deletes the cached Arch ISO only (confirmation; the only command that removes it) |
| `wsle --shared` | Chooses the shared folder with the **native Windows dialog** |
| `wsle --shared D:\data` | Sets the shared folder from a path |
| `wsle --fix` | One-time fix for existing Arch systems (vconsole, shared, SSH key) |
| `wsle --doctor` | Pre-flight PC check, without starting Arch |
| `wsle --install-qemu` | Installs QEMU from the official site (SHA512-verified installer) |
| `wsle --update` | Downloads/verifies the latest official Arch ISO |
| `wsle --live` | Official Arch live system (non-persistent) |
| `wsle --version` / `--help` | Version / full help |

Options: `-d Arch`, `-u antonio`, `--cd /path`, `-e command...`,
`--memory 4G`, `--cpus 4`, `--disk-size 32G`, `--ssh-port 2222`,
`--shared-port 5640`, `--keep-running`, `--tcg`, `--dry-run`, `--force`.

### `wsle -- command` and lifecycle



- VM **already running** (background or session): runs over SSH and
  leaves it running.
- VM **off**: starts it in the background, runs the command, then
  **shuts it down cleanly**. With `--keep-running` it leaves it
  running, like WSL.
- The command's exit code is propagated to Windows (`echo %ERRORLEVEL%`).

The first time, on a pre-WSLe Arch without a key, SSH asks for the
password: run `wsle --fix` once and it will not ask again.

## Shared folder: talking to Windows

```bat
wsle --shared
```

opens the native Windows folder-picker dialog (no PowerShell:
`SHBrowseForFolderW` called by the exe). The choice is saved and the
folder is visible in Arch as **`~/shared`** (symlink `/mnt/shared`),
readable and writable from both sides. Default if you do not choose:
`%USERPROFILE%\WSLe\shared`, created on request.

The 9P server is **inside `wsle.exe`** (a 9P2000
implementation in Go, loopback only `127.0.0.1:5640`, jailed to the
chosen folder: no paths outside it). Arch mounts it with the kernel 9p
client over the NAT network (`10.0.2.2:5640`, `cache=none`). The server
runs while the VM is running under WSLe (foreground session or
background daemon). Limits: no guest-side symlinks/xattrs
(9P2000), approximated Windows permissions (0755/0644), local-network
performance — fine for working files, it is not a disk.

Beyond the shared folder, `scp`/`sftp` over `127.0.0.1:2222` remain
available.

## Starting WSLe

Type `wsle` in any terminal: Arch opens in that same window, exactly
like `wsl.exe`. The screen and scrollback are never cleared: your
Windows prompt and history stay above, the Arch shell appears below.
If Arch is already running, `wsle` reuses it in the current window -
no second boot, no new window. Type `exit` to return to the Windows
prompt in the same window; Arch keeps running until
`wsle --shutdown`. Startup is silent, exactly like `wsl.exe`: no
"starting in the background" message, no QEMU window, no taskbar
button - the Arch shell simply appears in your terminal.

## Copy & paste

Native, like any terminal — no commands:

- **Windows -> Arch:** copy anywhere on Windows, then **Ctrl+V**
  in the WSLe terminal. Ctrl+Shift+V and right-click paste too.
  Long or multi-line pastes arrive intact: wsle.exe buffers the
  clipboard burst and re-sends it to Arch in paced chunks, so bash
  treats it as paste, not as typed commands.
- **Arch -> Windows:** **select the text with the mouse**. The
  selection is copied to the Windows clipboard automatically
  (`copyOnSelect`); then Ctrl+V in any Windows app. In full-screen
  apps with mouse reporting (vim, tmux, htop), hold **Shift** while
  dragging to select. Ctrl+Shift+C copies a selection explicitly;
  Ctrl+C still interrupts programs, as it should.

Installing WSLe as a Windows component (right-click wsle.exe >
Run as administrator) enables this in Windows Terminal: it adds the
**WSLe** profile and sets `copyOnSelect` plus the Ctrl+V /
Ctrl+Shift+V paste and Ctrl+Shift+C copy bindings in your Windows
Terminal `settings.json` (one-time backup: `settings.json.wsle-bak`).
`copyOnSelect` is a global Windows Terminal setting, so it applies
to every profile, not just WSLe. Re-run the administrator install
after updating wsle.exe to refresh the profile and settings. If you
start WSLe from another terminal, enable its copy-on-select option
yourself; paste still works everywhere.

Trade-off: Ctrl+V pastes instead of reaching Arch, so vim's Ctrl+V
visual-block is shadowed (Windows Terminal's default behaviour).
Use Ctrl+Q in vim, or remove the binding in Windows Terminal
Settings > Actions.

Ctrl+C always interrupts programs in Arch: the installer removes any
Windows Terminal binding on Ctrl+C (copy is mouse selection or
Ctrl+Shift+C, paste is Ctrl+V). If a paste ever loses its end marker,
WSLe closes it automatically after a short silence instead of letting
it swallow the keyboard: Enter and Ctrl+C are never trapped.

Fallback only — scripting and terminals without OSC 52 /
copy-on-select. You do not need these for normal copy & paste:

```bash
echo "hello" | wsle-copy     # Arch -> Windows clipboard (OSC 52)
wsle-paste                   # print what Windows pushed
```

```bat
wsle --clipboard push    REM Windows clipboard -> Arch (wsle-paste)
wsle --clipboard pull    REM Arch wsle-copy -> Windows clipboard
wsle --clipboard show    REM print the shared clipboard
```

`wsle --fix` enables readline bracketed paste in Arch and configures
tmux for OSC 52 copy (`set-clipboard on`). Clipboard is text only.

## Automatic installation

```bat
wsle --install-qemu   (only if QEMU is missing)
wsle --doctor         (recommended)
wsle --install
```

You only answer in the Windows console: type `INSTALL` (or `INSTALLA`), the `antonio`
user password ×2, the `root` password ×2. Then watch: official Arch
live system (ISO downloaded from `geo.mirror.pkgbuild.com`, SHA256
verified, kernel extracted with the built-in ISO9660 reader — no admin,
no 7-Zip), automatic bootstrap over a loopback channel with a one-time
token, `archinstall --silent` (ext4, GRUB, hostname `wsle`,
`it_IT.UTF-8`, Europe/Rome, NetworkManager, openssh sudo vim git curl
htop fastfetch networkmanager, no desktop), serial post-install +
vconsole fix + shared folder + SSH key. When installation finishes,
Arch reboots from disk: log in as `antonio`, `df -h /` shows
`/dev/vda2`, `ls ~/shared` shows the Windows folder. Passwords exist
only in memory and in a temporary guest file deleted after hashing:
never on the Windows disk, never in logs.

If Arch is already installed, `--install` touches nothing; to reinstall
from scratch (deletes the disk): `wsle --install --force`.

## WSLEG: Wayland GUI apps

```bat
wsle --gui              :: foot terminal in a Wayland window
wsle --gui firefox      :: any installed GUI app
wsle --gui --psp        :: PSP mode: exactly 480x272@60Hz
wsle --config gui=on    :: keep the display window on every start
wsle --config gui=off   :: back to headless
wsle --config gui_gl=off :: disable virgl host GL (software rendering)
```

`--gui` starts (or reuses) the VM with a real QEMU display window
(`-display sdl,gl=on`, `virtio-vga-gl`, `usb-tablet` for an absolute
pointer). **Virgl is on by default** (`gui_gl=on`): guest OpenGL
(mesa auto-selects the `virtio_gpu` DRI driver; no driver override is forced) is translated by virglrenderer to the host OpenGL
driver, so on Windows the QEMU SDL GL context runs on your real GPU
(e.g. an RTX 4050). Presentation is SDL, not GTK: the GTK GL surface
came up transparent on Windows (alpha never composited), while SDL
presents an opaque GL window. WSLe probes `qemu -display help`:
no SDL falls back to GTK readback (`gtk,gl=off`, virgl rendering
kept, slower presentation), no virgl device falls back to software. Vulkan apps work only via virglrenderer Venus
when the QEMU build provides it; this is not CUDA or DirectX 12.
If cage's GL renderer fails to start, cage is retried once with
`WLR_RENDERER=pixman` (software compositor, window still works)
with a bilingual warning; llvmpipe app rendering is likewise
reported (`wsle --config gui_gl=off` disables virgl entirely). `--psp` (also alone, implying `--gui`)
renders at exactly **480x272@60Hz** — QEMU preferred mode
`xres=480,yres=272`, cage output pinned with `wlr-randr`, app
fullscreen, 60fps vsync cap — for PSP streaming and launches the app inside **cage**, a real Wayland
compositor (wlroots) running on the guest DRM/KMS device, with
**XWayland** for X11 apps (`DISPLAY` is set for the app;
`WAYLAND_DISPLAY`/`XDG_RUNTIME_DIR` are exported in the session).
On the first `--gui` run only, missing guest packages (`cage`,
`xorg-xwayland`, `foot`, `mesa`, `seatd`) are installed with pacman
and `seatd` is enabled. If Arch is already running headless, a QEMU
display cannot be hot-added: `wsle --shutdown` first, then
`wsle --gui`.

Honest limits: this is **one QEMU window holding the guest desktop**,
not per-app RAIL windows like WSLg; virgl accelerates OpenGL only
(Venus/Vulkan only if the QEMU build ships it, no CUDA/DX12); GUI
clipboard is not synced with Windows yet (terminal copy/paste is
unchanged). No GPU/CUDA passthrough.

## Requirements and performance

- 64-bit Windows 10/11, QEMU for Windows (`wsle --install-qemu`
  downloads the official installer directly from qemu.weilnetz.de,
  the Windows distribution linked from qemu.org, and verifies its
  published SHA512 before launching it), Windows OpenSSH Client (for
  `-- command`/`--fix`; the serial shell does not need it).
- **WHPX** (Windows Hypervisor Platform) = near-native speed. Without
  it, WSLe falls back to TCG on its own (pure emulation, slow) and
  tells you so.
- Defaults: 4 GB RAM, half the logical cores (max 8), 32 GB qcow2 disk
  (grows with use), NAT with SSH `127.0.0.1:2222`, 9P shared folder
  `127.0.0.1:5640`.
- No administrator privileges for normal use.

## Differences from WSL

- Real VM boot (seconds with WHPX), not instant startup.
- No automatic `/mnt/c`: one shared folder you choose, plus scp/sftp.
- GUI apps run in one WSLEG QEMU window (cage/Wayland), not
  per-app WSLg RAIL windows; no GPU/CUDA, no Windows `.exe`
  interop from inside Arch. VS Code connects over Remote-SSH.
- qcow2 disk with native snapshots and clones; Arch is the default
  distro, clones and imports run alongside it, each with its own
  RAM/CPU limits and ports.
- QEMU and the `wsle.exe` daemon are visible in Task Manager while
  the VM runs, but never as windows: no console, no taskbar button.

## Source and rebuild

Complete Go source in `src\` (standard library only, no external
modules). Rebuild:

```bat
src\build.bat
```

or from Linux/macOS: `src/build.sh` (cross-compile `windows/amd64`).
Tests: `cd src && go test ./...` (9P server, ISO9660 parser).

## Known issues

- **Enter does nothing / typed command never runs** (often after
  copying on Windows with Ctrl+C while text was selected in the
  terminal) → click the terminal to focus it, press **Esc**, then
  **Ctrl+C**, and type the command again. Cause: a bracketed paste
  that lost its end marker, or a Ctrl+C copy binding/selection in
  Windows Terminal, can leave the console waiting for paste input.
  Current WSLe closes an unterminated paste automatically, forwards
  Enter/Ctrl+C immediately, and its installer removes any Ctrl+C
  binding from Windows Terminal (re-run `WSLeSetup.exe` to apply).
  Diagnose with `wsle --doctor`: it reports the clipboard proxy log
  (`logs\clipboard-proxy.log`, events only, never content) and any
  Ctrl+C binding still present in Windows Terminal settings.

- **KDSKBMODE / Couldn't open /dev/console errors at boot** →
  `wsle --fix` once (see above). Harmless, Arch boots anyway.
- **`[FAILED] Failed to start WSLe ... shared folder` at boot, or
  `~/shared` empty/not mounted** → fixed by the retrying
  `wsle-shared` helper: it waits for the network and the 9P server in
  `wsle.exe` with backoff instead of failing once at boot. Update
  `wsle.exe`, then run `wsle --fix` once inside the existing Arch to
  install the new unit, and restart (`wsle --shutdown`, then `wsle`).
  The VM must be running under WSLe (the 9P server is in the exe).
  Diagnose from Windows with `wsle --status` / `wsle --doctor` (they
  report whether `~/shared` is mounted and whether the 9P port is
  listening/free), or in Arch with `systemctl status wsle-shared`,
  `journalctl -u wsle-shared -n 20`, `mount | grep 9p`. If port 5640
  is taken by another program, close it or start with
  `--shared-port <free-port>` (then `wsle --fix` to teach Arch the
  new port). Folder changed while the VM is running: restart the VM.
- **SSH asks for a password on every command** → `wsle --fix` once
  (installs the key). Also needed for a clean `--shutdown`.
- **Very slow boot** → WHPX is not active: `wsle --doctor` flags it.

## Snapshots, clones, backups

The disk is qcow2, so snapshots are **native**:

```bat
wsle --snapshot create before-upgrade "before pacman -Syu"
wsle --snapshot list
wsle --rollback
wsle --snapshot restore before-upgrade
wsle --snapshot delete before-upgrade
wsle --backup
```

- Internal qcow2 snapshots via `qemu-img`, with the VM off. If the VM is
  running, WSLe asks for confirmation and shuts it down cleanly first
  (disk consistency). Hot RAM checkpointing is on the roadmap.
- Restore always requires the `RESTORE`/`RIPRISTINA` confirmation and takes an
  **automatic safety snapshot** `pre-restore-<date>` before touching
  the disk.
- `--backup` = snapshot + qcow2 export into `shared\backups\`.

Clone/export/import and multi-distro:

```bat
wsle --clone Arch Arch2
wsle -d Arch2
wsle --export Arch backup.tar
wsle --import Arch2 D:\distros backup.tar
wsle --resize Arch 64G
```

Each distro has its own qcow2 and its own SSH/shared ports: **they can
run at the same time**. Arch remains the default in the original paths.
`--resize` expands the qcow2 and then grows the partition and
filesystem inside Arch over SSH (expansion only, no shrink).

## Features beyond WSL

WSL2 is excellent at what it does, and this table gives it full
credit: real systemd (opt-in via `wsl.conf` since 2022), a custom
kernel if you compile one yourself, Docker Engine inside a distro,
eBPF, instant startup, WSLg GUI apps, GPU/CUDA and first-class
VS Code integration. WSLe wins where a real, self-owned machine
matters: snapshots, cloning, a stock Arch kernel updated by pacman,
and boot control.

| Feature | WSLe | WSL |
|---|---|---|
| Disk snapshots/rollback | Yes, native qcow2, safety snapshot before restore | No native snapshots (tar export/import) |
| Distro clone | Yes, instant qcow2 clone, runs alongside the original | Export to tar, then import |
| Kernel | Stock Arch kernel per distro, updated by `pacman -Syu` | Shared Microsoft kernel; custom kernel possible via `.wslconfig`, compiled by you, shared by all distros |
| Kernel modules / DKMS | Yes: load modules, build DKMS against your kernel | Limited to what the Microsoft (or your custom) kernel includes |
| eBPF | Yes, on your own kernel | Yes, supported on the Microsoft kernel |
| systemd | Full systemd as PID 1, default | Real systemd, opt-in via `wsl.conf` (since 2022) |
| Docker/Podman | Standard Arch packages under systemd, no Docker Desktop | Docker Engine can run inside a distro with systemd; Docker Desktop optional |
| Boot control | Direct kernel boot, BIOS/GRUB boot, custom ISO/kernel (`--boot-iso`, `--kernel`) | No firmware, bootloader or ISO boot |
| USB devices | Direct hardware attach via QEMU (`--usb setup` guided WinUSB, then `attach VID:PID`); serial adapters appear as real tty devices | Via separate usbipd-win over the network |
| Nested virtualization | `wsle --nested` (vmx/svm, depends on WHPX/host) | Supported on Windows 11 with `nestedVirtualization` in `.wslconfig` |
| Port forwarding | Persistent, saved per distro (`--forward add 8080:80`) | Localhost forwarding automatic; LAN exposure manual |
| RAM/CPU limits | Per distro (`--memory`/`--cpus`) | Global, in `.wslconfig` for all distros |
| Multiple distros at once | Yes, separate disks and ports | Yes |
| Shared folder | One folder you choose with the Windows dialog (built-in 9P) | Automatic `/mnt/c` for every drive |
| Instant startup | No: real VM boot, seconds with WHPX | Yes |
| Linux GUI apps | Yes, WSLEG: cage/Wayland + XWayland in one QEMU window, virgl host OpenGL | Yes, WSLg per-app RAIL windows, GPU-accelerated |
| GPU / CUDA | No GPU passthrough | Yes, DirectX and CUDA |
| VS Code | Remote-SSH into Arch | Native WSL extension, one click |
| Windows `.exe` from Linux | No | Yes, interop built in |

More options: `wsle --forward list|add|remove`, `wsle --usb list|setup|attach|detach|restore`,
`wsle --nested`, `wsle --boot-iso rescue.iso`,
`wsle --kernel vmlinuz --initrd initrd --append "..."`.

## USB passthrough and WinUSB

```bat
wsle --usb list
wsle --usb setup VID:PID
wsle --usb attach VID:PID
wsle
wsle --usb restore VID:PID
```

`--usb list` shows the USB devices connected right now (present
devices only, not every device Windows remembers) with their
VID:PID and, on Windows, whether each one already uses the
**WinUSB** driver.
QEMU's `usb-host` can only claim a device that is on WinUSB (or a
libusb-family driver); with its normal Windows driver the attach
fails and Windows keeps the device.

WinUSB is a Microsoft driver already inside Windows — there is
nothing to download for the driver itself. What assigns it to one
specific device is **Zadig**, the official tool for this.
`wsle --usb setup VID:PID` (the VID:PID is optional) does the
boring parts for you:

1. explains what is about to happen and asks for confirmation;
2. downloads Zadig 2.9 over HTTPS from the official release linked
   by <https://zadig.akeo.ie/> and verifies a pinned SHA256 before
   running anything (a tampered download is deleted, never launched;
   the executable is signed by Akeo Consulting);
3. launches Zadig as administrator (accept the UAC prompt) and
   tells you exactly what to click: select the device with the
   matching USB ID (Options > List All Devices if it is missing),
   choose **WinUSB** next to the green arrow, click **Replace
   Driver** / **Install Driver**, close Zadig;
4. prints the `wsle --usb attach VID:PID` command to run next.
   Inside Arch, `lsusb` should then list the device.

The driver change itself is deliberately **not silent**: assigning
WinUSB replaces the device's normal Windows driver, so Windows
stops using it normally (a flash drive no longer opens in
Explorer, a serial adapter loses its COM port) until you restore
the original driver. Only do this for a device you really want
inside Arch — not your mouse, keyboard or everyday flash drive.
To undo, give the device back to Windows with
`wsle --usb restore VID:PID` (administrator, UAC): it detaches the
device from the WSLe configuration, removes the present device
instance, deletes exactly the libwdi WinUSB driver package for
that VID:PID (never the generic WinUSB package or another
vendor's), and rescans so Windows reinstalls the original driver
— a flash drive opens in Explorer again, a serial adapter gets
its COM port back. It refuses to touch a device that is not on
WinUSB. The full cycle is setup → attach → restore, all from
WSLe; setup is only needed again if you want the device back in
Arch.

## Install as a Windows component

**Recommended: download `WSLeSetup.exe` and double-click it.**
It asks for administrator rights (UAC), you press Enter to confirm,
and it installs WSLe as a Windows component — or updates the
existing component when one is already installed. The `wsle.exe`
payload is embedded in Setup; the installed copy in System32 never
asks for administrator rights in normal use. `WSLeSetup.exe` can be
deleted afterwards.

The direct route also works: right-click `wsle.exe`, choose
**Run as administrator** (no arguments), and confirm. Either way,
WSLe installs itself as a Windows component, like `wsl.exe`:

- copies itself to `C:\Windows\System32\wsle.exe` — System32 is
  already on the PATH for every user and writable only by
  administrators, so no PATH entry is added and no copy needs to
  stay in Downloads (delete it afterwards);
- registers **WSLe (WSL Enhanced)** in **Settings > Apps** with a
  working uninstaller;
- adds a **WSLe** profile to Windows Terminal when it is detected;
- shows status and exits — Arch is never started as administrator.

Open a **new** terminal and type `wsle` from any folder; terminals
already open keep the old PATH. Updating is the same gesture:
double-click a newer `WSLeSetup.exe` (or run a newer `wsle.exe` as
administrator) and confirm; the System32 copy is replaced (a locked
old copy is renamed aside and deleted at reboot). Release downloads:
`WSLeSetup.exe` (recommended) and `wsle.exe`, each with a `.sha256`
file.

**No administrator (user PATH only).**

```bat
wsle --setup-path
```

adds the `wsle.exe` folder to your **user PATH** only (registry
`HKCU\Environment`, idempotent), for PCs you do not administer.
`wsle --remove-path` removes that folder wherever it is present;
removing it from the system PATH requires administrator rights.

## Uninstall

```bat
wsle --uninstall-windows
```

(or Settings > Apps > WSLe > Uninstall; administrator rights are
requested with UAC when needed). This removes the System32
component, the Settings > Apps entry, the Windows Terminal profile,
and any PATH entry an older version added for the source folder.
System32 itself is never removed from the PATH.

**Your Arch distro, data and the cached Arch ISO are kept by
default.** The uninstaller asks separately whether to also delete
the distro and data (default **No**, confirmation `DELETE`/`ELIMINA`
required); even then the cached ISO stays, so reinstalling never
re-downloads it. The ISO is deleted only with the explicit
`--purge-iso` flag (or `wsle --clean-cache`), again with
confirmation.

`wsle --unregister Arch` is different: it removes only the distro
(disk, snapshots, state) and **always keeps the cached ISO** and the
Windows component. Add `--purge-iso` only if you also want the ISO
gone.

## Language

WSLe **adapts to your system by default**: the language follows your
Windows user locale (Italian locale -> Italian, anything else ->
English), and the Arch guest follows the same language
(`it_IT.UTF-8` / `en_US.UTF-8` locale, matching install-time keymap,
timezone detected from Windows, e.g. W. Europe -> Europe/Rome). On an
Italian PC everything is Italian with no command needed; on an
English PC everything is English.

Override both sides, saved for every later run:

```bat
wsle --lang en
wsle --lang it
```

For a single session, the `WSLE_LANG` environment variable (`en` or
`it`) overrides both. Precedence: `WSLE_LANG` > saved `--lang` choice
> Windows locale > English. `wsle --config` shows the effective
language, where it came from (system/saved/env), the guest locale
and the guest timezone.

Changing the language applies to Arch immediately when it is
running; otherwise `wsle --fix` applies it (new installations use
the system language from the start). The previous guest
`/etc/locale.conf` is backed up to `locale.conf.wsle-bak`; autologin,
snapshots and login are untouched. Confirmation words follow the
language (`INSTALL`/`DELETE`/`RESTORE`,
`INSTALLA`/`ELIMINA`/`RIPRISTINA`) and **both are always accepted**.

## Autologin (WSL-style) and disk adoption

`wsle` drops you straight into an Arch shell: the
serial console autologins as `antonio` (no password prompt at boot).
`sudo` still asks for your Arch password. Anyone who can open your
Windows console can enter Arch as `antonio`, exactly like WSL: if you
do not want that, turn it off and apply once:

```bat
wsle --no-autologin
wsle --fix
```

`wsle --autologin` turns it back on (then `wsle --fix` to apply).
New installations include autologin by default.

If the state file is ever lost while the qcow2 disk already contains
Arch, WSLe **adopts the disk**: a disk image with a real system in it
(hundreds of MB, an empty qcow2 is a few hundred KB) is detected,
`state.json` is repaired with a backup of whatever was there, and
WSLe tells you it adopted the existing Arch instead of suggesting a
reinstall. `wsle --status` and `wsle --doctor` show exactly which
state file and disk were checked and how installation was detected.

## Performance: why it might feel slow

WSLe speed depends almost entirely on **WHPX** (Windows Hypervisor
Platform). With WHPX, Arch runs at near-native speed; without it, QEMU
falls back to TCG software emulation, which is many times slower.
WSLe never falls back silently: if WHPX fails, the boot message says
so and gives the reason, and `wsle --doctor` / `wsle --status` report
the accelerator actually used on the last boot.

Check yours:

```bat
wsle --doctor
wsle -- systemd-analyze
wsle -- systemd-analyze blame
```

Common causes, in order:

1. **WHPX not active** (feature disabled, or another hypervisor
   conflict): enable "Windows Hypervisor Platform" in Windows
   features and reboot. `wsle --doctor` tells you what it can see.
2. **Too many vCPUs**: more virtual CPUs than about half your logical
   cores makes scheduling worse, not better. The default is half the
   logical cores, capped at 4. `wsle --cpus 2` is often faster than 6
   on a small laptop CPU.
3. **Guest services that wait**: ModemManager and network
   wait-online units are disabled by installation/`wsle --fix`; they
   only add boot delay inside a VM.
4. **Antivirus scanning the qcow2 disk** in real time: excluding the
   WSLe data folder from realtime scanning can help a lot on some
   PCs. That is your choice to make in your antivirus settings.
5. **Slow storage**: the qcow2 disk on an SSD vs a spinning disk or a
   nearly full drive makes a visible difference.

Boot is also quieter by design: GRUB timeout 0, `loglevel=3` on the
serial console, autologin straight to a shell.

## Boot modes: direct kernel vs BIOS

By default WSLe boots the installed Arch **directly from its kernel**,
skipping SeaBIOS and GRUB entirely: QEMU loads the guest's own
`/boot/vmlinuz-linux` and initramfs with `-kernel`/`-initrd` and a
kernel command line built by WSLe (`root=UUID=...`, serial console).
That removes the firmware and bootloader stages from every start.

```bat
wsle --config boot=kernel
wsle --config boot=bios
wsle --boot bios
```

- `boot=kernel` (default): direct kernel boot when the extracted
  guest kernel is present and verified; otherwise WSLe prints why
  and falls back to BIOS/GRUB for that boot. Never silent.
- `boot=bios`: classic SeaBIOS → GRUB → kernel chain, GRUB menu
  available (timeout 0 by default).
- `--boot kernel|bios` overrides the saved mode for one run.
  `wsle --config`, `wsle --status` and `wsle --doctor` show the mode,
  the extracted kernel version and the root UUID.

The extracted kernel lives per distro in `boot\installed\` next to a
`meta.json` (kernel version, root UUID, SHA256 of kernel and
initramfs). WSLe verifies both hashes before every direct boot, so it
never boots a kernel that does not match the modules on disk. It is
kept in sync automatically:

- automatic installation uploads the installed kernel to WSLe;
- `wsle --fix` extracts it from the running guest;
- a pacman hook in Arch copies a freshly updated kernel into
  `~/shared/.wsle-boot/` and WSLe imports it, hash-verified, before
  the next boot;
- `wsle --shutdown` re-syncs it over SSH before powering off.

Snapshot restore, clone and import invalidate the extracted kernel
(the disk changed underneath it): those distros boot via BIOS until
the next `wsle --fix` re-extracts it.

Limits of direct boot: no GRUB menu and no alternate kernels at boot
time (use `boot=bios` for rescue or kernel experiments), and the
kernel command line is WSLe's, not GRUB's — custom parameters belong
in `wsle --kernel ... --append "..."` or a BIOS boot.

## Configuration

```bat
wsle --config
wsle --config cpu=host machine=q35 memory=8G cpus=4
```

`wsle --config` shows the effective configuration; with `key=value`
pairs it saves them (they survive reboots and reinstalls). Per-run
flags override the saved values for that run only:
`wsle --cpu max --machine pc --memory 2G --cpus 2`.

| Key | Values | Default |
|---|---|---|
| `memory` | e.g. `4G`, `8G` | `4G` |
| `cpus` | number | half the logical cores, max 4 |
| `cpu` | `host`, `max`, `auto` | `auto`: `host` with WHPX, `max` with TCG |
| `machine` | `q35`, `pc`, `auto` | `auto`: `q35` on Windows |
| `accel` | `auto`, `whpx`, `tcg` | `auto` (WHPX, TCG fallback with a printed reason) |
| `boot` | `kernel`, `bios` | `kernel` (direct kernel boot, BIOS fallback with a printed reason) |
| `quiet` | `on`, `off` | `on` (applies via install/`wsle --fix`) |
| `autologin` | `on`, `off` | `on` (applies via install/`wsle --fix`) |
| `lang` | `en`, `it` | Windows locale |

`-cpu host` passes your real CPU through WHPX: it is the fast path.
`-cpu max` exposes extra features WHPX may trap or reject, which is
why it is only the fallback (and the TCG default). `accel=whpx` pins
WHPX: if it cannot start, WSLe errors instead of silently emulating.

Example for a 16 GB / 8-core PC:

```bat
wsle --config cpu=host machine=q35 memory=8G cpus=4 accel=auto boot=kernel quiet=on autologin=on
```

That leaves Windows half the RAM and half the cores, which is usually
the fastest balance. More vCPUs than that tends to slow WHPX down.
