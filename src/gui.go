package main

// WSLEG: Wayland GUI support, the WSLe equivalent of WSLg.
//   wsle --gui [app...]     start/reuse the VM with a QEMU display
//                           window and launch app (default: foot)
//                           inside cage, a real Wayland compositor
//   wsle --config gui=on    persist the display for every VM start
//
// Mechanism, honestly: QEMU presents a virtio-gpu + usb-tablet and a
// gtk display window on Windows; inside Arch, cage (wlroots) is the
// session compositor on that DRM/KMS device, with XWayland for X11
// apps. This is ONE QEMU window holding the guest desktop, not
// per-app RAIL windows like WSLg. Rendering is mesa/llvmpipe
// software unless the QEMU build offers virgl. GUI clipboard is not
// synced with Windows yet (terminal copy/paste is unchanged).

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// guiPackages are the guest packages WSLEG needs. cage pulls in
// wlroots/libseat; seatd gives the compositor DRM/input access
// without a logind seat on tty1; xorg-xwayland serves X11 apps;
// foot is the default terminal; mesa provides llvmpipe/virgl GL.
var guiPackages = []string{"cage", "xorg-xwayland", "foot", "mesa", "seatd", "wlr-randr", "mesa-utils"}

// guiProvisionScript installs missing GUI packages (first --gui run
// only), enables seatd and puts the user in the seat/video/input/
// render groups. Idempotent; run as root via sshRunScript (sudo).
func guiProvisionScript(c *Config) string {
	script := fmt.Sprintf(`#!/bin/bash
set -e
export LANG=C.UTF-8
WSLE_USER=%q
missing=""
for p in %s; do
  pacman -Q "$p" >/dev/null 2>&1 || missing="$missing $p"
done
if [ -n "$missing" ]; then
  echo "[WSLe] __M_GUI_INSTALL__$missing"
  # -Syu, never -Sy alone: Arch does not support partial upgrades.
  pacman -Syu --needed --noconfirm $missing
else
  echo "[WSLe] __M_GUI_PRESENT__"
fi
systemctl enable --now seatd.service >/dev/null 2>&1 || systemctl start seatd.service || true
for g in seat video input render; do
  getent group "$g" >/dev/null 2>&1 && usermod -aG "$g" "$WSLE_USER" || true
done
echo "[WSLe] __M_GUI_READY__"
`, c.User, strings.Join(guiPackages, " "))
	return strings.NewReplacer(
		"__M_GUI_INSTALL__", L("WSLEG: installing GUI packages (first run):", "WSLEG: installo i pacchetti GUI (prima esecuzione):"),
		"__M_GUI_PRESENT__", L("WSLEG: GUI packages already installed.", "WSLEG: pacchetti GUI già installati."),
		"__M_GUI_READY__", L("WSLEG: seatd enabled, user groups set.", "WSLEG: seatd attivo, gruppi utente impostati."),
	).Replace(script)
}

// guiLaunchCommand is the guest shell command that starts cage with
// the app, or launches the app inside the already-running cage.
// WAYLAND_DISPLAY/XDG_RUNTIME_DIR are exported for the session; cage
// itself sets WAYLAND_DISPLAY and DISPLAY (XWayland) for its child.
// With gui_gl on (default) no mesa driver override is exported:
// mesa auto-selects the virtio_gpu DRI driver on virtio-vga-gl and
// guest OpenGL goes through virglrenderer to the host OpenGL
// driver. Forcing GALLIUM_DRIVER/MESA_LOADER_DRIVER_OVERRIDE=virpipe
// breaks EGL (virpipe is not a DRI driver name; virtio_gpu is):
// cage died with "failed to create dri2 screen" on Windows SDL GL.
// If cage still fails to start with GL, it is retried once with
// WLR_RENDERER=pixman (software compositor, window works) and a
// bilingual warning, so the GUI never dead-ends. PSP mode
// pins the cage output to exactly 480x272@60 (wlr-randr custom mode
// when the preferred mode differs) and caps frames at 60 via vsync.
func guiLaunchCommand(c *Config, app []string) string {
	if len(app) == 0 {
		app = []string{"foot"}
	}
	parts := make([]string, len(app))
	for i, a := range app {
		parts[i] = shellQuote(a)
	}
	appCmd := strings.Join(parts, " ")
	env := `export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}" XDG_SESSION_TYPE=wayland LIBSEAT_BACKEND=seatd; `
	if c.GuiGL {
		env += `unset GALLIUM_DRIVER MESA_LOADER_DRIVER_OVERRIDE LIBGL_ALWAYS_SOFTWARE; `
	} else {
		env += `export LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe; `
	}
	if c.GuiPSP {
		env += `export WSLE_PSP=1 vblank_mode=1; `
	}
	pspMode := ""
	if c.GuiPSP {
		// Exactly 480x272@60 on the cage output (fullscreen app at
		// PSP resolution, 60Hz frame cap for PSP streaming).
		pspMode = `out=$(wlr-randr 2>/dev/null | head -n1 | awk '{print $1}'); ` +
			`[ -n "$out" ] && wlr-randr --output "$out" --custom-mode 480x272@60Hz >/dev/null 2>&1 || true; `
	}
	fallback := ""
	if c.GuiGL {
		// Cage GL/EGL failure must not dead-end the GUI: retry once
		// with the pixman software renderer (compositor on CPU,
		// window still works); host prints the bilingual warning
		// when it sees the marker.
		fallback = `if ! pgrep -x cage >/dev/null 2>&1; then echo WSLEG_CAGE_PIXMAN_FALLBACK; ` +
			`WLR_RENDERER=pixman nohup cage -- ` + appCmd + ` >>~/.cache/wsle-gui.log 2>&1 & sleep 2; fi; `
	}
	return env +
		`mkdir -p "$XDG_RUNTIME_DIR" ~/.cache; ` +
		`if pgrep -x cage >/dev/null 2>&1; then ` +
		`sock=$(ls "$XDG_RUNTIME_DIR"/wayland-* 2>/dev/null | grep -v '\.lock$' | head -n1); ` +
		`export WAYLAND_DISPLAY="$(basename "$sock")" DISPLAY="${DISPLAY:-:0}"; ` + pspMode +
		`nohup ` + appCmd + ` >>~/.cache/wsle-gui.log 2>&1 & ` +
		`else nohup cage -- ` + appCmd + ` >>~/.cache/wsle-gui.log 2>&1 & fi; ` +
		`sleep 2; ` + fallback + pspMode +
		`renderer=$(DISPLAY="${DISPLAY:-:0}" glxinfo -B 2>/dev/null | grep -i 'OpenGL renderer' | head -n1); ` +
		`echo "WSLEG_RENDERER: ${renderer:-unknown}"; ` +
		`pgrep -x cage >/dev/null && echo WSLEG_CAGE_RUNNING || { echo WSLEG_CAGE_FAILED; tail -n 20 ~/.cache/wsle-gui.log; exit 1; }`
}

// cmdGui implements `wsle --gui [app...]`.
func cmdGui(c *Config, app []string) int {
	if c.DryRun {
		c.Gui = true
		qemuPath, err := requireQemu(c)
		if err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		attempt := vmAttempts(c)[0]
		args := qemuArgs(c, modeInstalled, "", nil, attempt, "")
		fmt.Println(L("WSLe dry-run (WSLEG GUI): QEMU command that would run:", "WSLe dry-run (GUI WSLEG): comando QEMU che verrebbe eseguito:"))
		fmt.Println(formatCommand(qemuPath, args))
		if len(app) == 0 {
			app = []string{"foot"}
		}
		fmt.Println(L("Guest: cage (Wayland) + XWayland, app:", "Nel guest: cage (Wayland) + XWayland, applicazione:"), strings.Join(app, " "))
		if c.GuiPSP {
			fmt.Println(L("PSP mode: exactly 480x272@60Hz, fullscreen app, 60fps cap.", "Modalità PSP: esattamente 480x272@60Hz, app a schermo intero, cap 60fps."))
		}
		return 0
	}
	if !c.installed() {
		fmt.Fprintln(os.Stderr, L("WSLe: Arch is not installed. First: wsle --install", "WSLe: Arch non installato. Prima: wsle --install"))
		return 1
	}
	if vmRunning(c) > 0 && !c.Gui {
		// QEMU display devices cannot be hot-added to a running VM.
		fmt.Fprintln(os.Stderr, L(
			"WSLe: Arch is already running without a display (headless). A QEMU display cannot be added to a running VM: run wsle --shutdown first, then wsle --gui. To keep the display on every start: wsle --config gui=on",
			"WSLe: Arch è già in esecuzione senza display (headless). Un display QEMU non si può aggiungere a una VM accesa: esegui prima wsle --shutdown, poi wsle --gui. Per tenere il display a ogni avvio: wsle --config gui=on"))
		return 1
	}
	c.Gui = true
	if _, err := ensureRunning(c); err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		return 1
	}
	fmt.Println(L("WSLEG: waiting for SSH in Arch...", "WSLEG: attendo SSH in Arch..."))
	if err := waitSSH(c, 180*time.Second); err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		return 1
	}
	fmt.Println(L("WSLEG: checking GUI packages in Arch (cage, XWayland, foot, mesa, seatd, wlr-randr; installed only if missing, sudo may ask your Arch password)...",
		"WSLEG: controllo i pacchetti GUI in Arch (cage, XWayland, foot, mesa, seatd, wlr-randr; installati solo se mancano, sudo può chiedere la password Arch)..."))
	code, err := sshRunScript(c, guiProvisionScript(c))
	if err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		return 1
	}
	if code != 0 {
		fmt.Fprintln(os.Stderr, L("WSLe: GUI provisioning did not complete (code %d): check the password/network and retry wsle --gui", "WSLe: provisioning GUI non completato (codice %d): controlla password/rete e riprova wsle --gui"), code)
		return code
	}
	if len(app) == 0 {
		app = []string{"foot"}
	}
	fmt.Println(L("WSLEG: launching in the QEMU window (cage/Wayland):", "WSLEG: avvio nella finestra QEMU (cage/Wayland):"), strings.Join(app, " "))
	out, code, err := sshExecCapture(c, []string{"bash", "-lc", guiLaunchCommand(c, app)})
	fmt.Print(out)
	if err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		return 1
	}
	if strings.Contains(out, "WSLEG_CAGE_PIXMAN_FALLBACK") {
		fmt.Println(L("WSLEG WARNING: cage GL renderer failed to start, retried with WLR_RENDERER=pixman: the compositor is software-rendered but the window works. Guest OpenGL acceleration is unavailable in this session; see ~/.cache/wsle-gui.log.",
			"WSLEG AVVISO: renderer GL di cage non partito, riprovato con WLR_RENDERER=pixman: il compositor è renderizzato via software ma la finestra funziona. Accelerazione OpenGL guest non disponibile in questa sessione; vedi ~/.cache/wsle-gui.log."))
	}
	if c.GuiGL && strings.Contains(strings.ToLower(out), "llvmpipe") {
		fmt.Println(L("WSLEG WARNING: virgl GL context unavailable, fell back to llvmpipe software rendering. Check the host OpenGL driver / QEMU gtk GL; disable with wsle --config gui_gl=off to silence this.",
			"WSLEG AVVISO: contesto GL virgl non disponibile, fallback a rendering software llvmpipe. Controlla driver OpenGL host / GL gtk di QEMU; disattiva con wsle --config gui_gl=off per silenziare."))
	}
	if code != 0 {
		fmt.Fprintln(os.Stderr, L("WSLe: cage did not start; guest log: ~/.cache/wsle-gui.log (wsle -- cat ~/.cache/wsle-gui.log)", "WSLe: cage non è partito; log guest: ~/.cache/wsle-gui.log (wsle -- cat ~/.cache/wsle-gui.log)"))
		return code
	}
	fmt.Println(L("WSLEG: GUI session running in the QEMU window. More apps: wsle --gui <app>. Stop Arch with wsle --shutdown.",
		"WSLEG: sessione GUI attiva nella finestra QEMU. Altre app: wsle --gui <app>. Spegni Arch con wsle --shutdown."))
	return 0
}

// guiLabel describes the WSLEG GUI state for --status/--doctor.
func guiLabel(c *Config) string {
	if c.Gui {
		return L("on (WSLEG: QEMU display window + cage/Wayland; wsle --gui [app])", "attivo (WSLEG: finestra display QEMU + cage/Wayland; wsle --gui [app])")
	}
	return L("off (headless; wsle --gui [app] for a Wayland window, wsle --config gui=on to keep it)", "disattivo (headless; wsle --gui [app] per una finestra Wayland, wsle --config gui=on per mantenerla)")
}
