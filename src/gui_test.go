package main

import (
	"strings"
	"testing"
)

func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func argPair(args []string, key, val string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == key && args[i+1] == val {
			return true
		}
	}
	return false
}

func TestGuiQemuArgs(t *testing.T) {
	c := &Config{Memory: "4G", SSHPort: 2222, SharePort: 5640, DiskPath: "wsle.qcow2", Gui: true, GuiGL: true, DryRun: true}
	args := qemuArgs(c, modeInstalled, "", nil, vmAttempt{accel: "tcg", accelArg: "tcg", cpu: "max"}, "")
	if !argPair(args, "-display", "sdl,gl=on") {
		t.Errorf("GUI dry-run args lack -display sdl,gl=on (virgl default, SDL presentation): %v", args)
	}
	if !argPair(args, "-vga", "none") || argPair(args, "-vga", "std") {
		t.Errorf("GUI args must use -vga none (virtio-gpu instead): %v", args)
	}
	for _, dev := range []string{"virtio-vga-gl", "qemu-xhci,id=wsleusb", "usb-tablet,bus=wsleusb.0", "usb-kbd,bus=wsleusb.0"} {
		if !hasArg(args, dev) {
			t.Errorf("GUI args lack device %s: %v", dev, args)
		}
	}
	// Headless default unchanged.
	c.Gui = false
	args = qemuArgs(c, modeInstalled, "", nil, vmAttempt{accel: "tcg", accelArg: "tcg", cpu: "max"}, "")
	if !argPair(args, "-display", "none") || !argPair(args, "-vga", "std") || hasArg(args, "virtio-gpu-pci") {
		t.Errorf("headless args changed: %v", args)
	}
	// GUI never applies to live/install (serial bootstrap).
	c.Gui = true
	args = qemuArgs(c, modeLive, "arch.iso", &bootFiles{Kernel: "vmlinuz", Initrd: "initrd"}, vmAttempt{accel: "tcg", accelArg: "tcg", cpu: "max"}, "")
	if argPair(args, "-display", "gtk") || hasArg(args, "virtio-gpu-pci") {
		t.Errorf("live mode must stay headless: %v", args)
	}
}

func TestGuiConfigParse(t *testing.T) {
	t.Setenv("WSLE_DATA_DIR", t.TempDir())
	c := loadConfig()
	if c.Gui {
		t.Fatal("gui must default off")
	}
	if code, err := cmdConfig(c, []string{"gui=on"}); code != 0 || err != nil {
		t.Fatalf("cmdConfig gui=on: code=%d err=%v", code, err)
	}
	if !c.Gui {
		t.Fatal("gui=on not applied")
	}
	if c2 := loadConfig(); !c2.Gui {
		t.Fatal("gui=on not persisted in state")
	}
	if code, err := cmdConfig(c, []string{"gui=off"}); code != 0 || err != nil || c.Gui {
		t.Fatalf("cmdConfig gui=off: code=%d err=%v gui=%v", code, err, c.Gui)
	}
	if code, _ := cmdConfig(c, []string{"gui=maybe"}); code == 0 {
		t.Fatal("gui=maybe must be rejected")
	}
}

func TestGuiParseArgsAndScripts(t *testing.T) {
	c := &Config{}
	o, err := parseArgs(c, []string{"--gui", "foot", "--dry-run"})
	if err != nil || o.action != "gui" || !c.DryRun || len(o.subArgs) != 1 || o.subArgs[0] != "foot" {
		t.Fatalf("parse --gui: o=%+v dry=%v err=%v", o, c.DryRun, err)
	}
	prov := guiProvisionScript(&Config{User: "antonio"})
	for _, want := range []string{"cage", "xorg-xwayland", "foot", "mesa", "seatd", "pacman -Syu --needed --noconfirm", "systemctl enable --now seatd"} {
		if !strings.Contains(prov, want) {
			t.Errorf("provision script lacks %q", want)
		}
	}
	launch := guiLaunchCommand(&Config{GuiGL: true}, nil)
	for _, want := range []string{"cage -- foot", "XDG_RUNTIME_DIR", "LIBSEAT_BACKEND=seatd", "WAYLAND_DISPLAY", "unset GALLIUM_DRIVER MESA_LOADER_DRIVER_OVERRIDE", "WLR_RENDERER=pixman", "WSLEG_CAGE_PIXMAN_FALLBACK", "DISPLAY=\"${DISPLAY:-:0}\" glxinfo"} {
		if !strings.Contains(launch, want) {
			t.Errorf("launch command lacks %q: %s", want, launch)
		}
	}
}

func TestGuiVirglOffAndPSP(t *testing.T) {
	c := &Config{Memory: "4G", SSHPort: 2222, SharePort: 5640, DiskPath: "wsle.qcow2", Gui: true, GuiGL: false, DryRun: true}
	args := qemuArgs(c, modeInstalled, "", nil, vmAttempt{accel: "tcg", accelArg: "tcg", cpu: "max"}, "")
	if !argPair(args, "-display", "gtk") || !hasArg(args, "virtio-gpu-pci") {
		t.Errorf("gui_gl=off must be plain gtk + virtio-gpu-pci: %v", args)
	}
	// PSP: exactly 480x272 preferred mode, virgl still default on.
	c.GuiGL, c.GuiPSP = true, true
	args = qemuArgs(c, modeInstalled, "", nil, vmAttempt{accel: "tcg", accelArg: "tcg", cpu: "max"}, "")
	if !hasArg(args, "virtio-vga-gl,xres=480,yres=272") || !argPair(args, "-display", "sdl,gl=on") {
		t.Errorf("PSP args lack 480x272 virgl device: %v", args)
	}
	launch := guiLaunchCommand(c, []string{"foot"})
	for _, want := range []string{"480x272@60Hz", "wlr-randr", "vblank_mode=1"} {
		if !strings.Contains(launch, want) {
			t.Errorf("PSP launch lacks %q: %s", want, launch)
		}
	}
	// --psp alone implies --gui; --gui --psp app parses too.
	for _, argv := range [][]string{{"--psp"}, {"--gui", "--psp", "foot"}, {"--psp", "foot"}} {
		cc := &Config{GuiGL: true}
		o, err := parseArgs(cc, argv)
		if err != nil || o.action != "gui" || !cc.GuiPSP {
			t.Errorf("parse %v: action=%q psp=%v err=%v", argv, o.action, cc.GuiPSP, err)
		}
	}
	// Fallbacks: gtk readback keeps virgl device; software drops it.
	c.GuiPSP, c.GuiDisplay = false, "gtk-readback"
	args = qemuArgs(c, modeInstalled, "", nil, vmAttempt{accel: "tcg", accelArg: "tcg", cpu: "max"}, "")
	if !argPair(args, "-display", "gtk,gl=off") || !hasArg(args, "virtio-vga-gl") {
		t.Errorf("gtk-readback must keep virtio-vga-gl: %v", args)
	}
	c.GuiDisplay = "software"
	args = qemuArgs(c, modeInstalled, "", nil, vmAttempt{accel: "tcg", accelArg: "tcg", cpu: "max"}, "")
	if !argPair(args, "-display", "gtk") || !hasArg(args, "virtio-gpu-pci") {
		t.Errorf("software fallback must be gtk + virtio-gpu-pci: %v", args)
	}
	if !qemuDisplayListed("none\nsdl\ngtk\n", "sdl") || qemuDisplayListed("none\ngtk\n", "sdl") {
		t.Error("qemuDisplayListed sdl probe wrong")
	}
	// gui_gl config persists, default on.
	t.Setenv("WSLE_DATA_DIR", t.TempDir())
	cc := loadConfig()
	if !cc.GuiGL {
		t.Fatal("gui_gl must default on")
	}
	if code, err := cmdConfig(cc, []string{"gui_gl=off"}); code != 0 || err != nil || cc.GuiGL {
		t.Fatalf("gui_gl=off: code=%d err=%v gl=%v", code, err, cc.GuiGL)
	}
	if loadConfig().GuiGL {
		t.Fatal("gui_gl=off not persisted")
	}
}

func TestQemuDeviceListed(t *testing.T) {
	help := "name \"virtio-gpu-pci\", bus PCI\nname \"virtio-vga-gl\", bus PCI, desc \"Virtio VGA\"\n"
	if !qemuDeviceListed(help, "virtio-vga-gl") {
		t.Error("virtio-vga-gl must be found in -device help output")
	}
	if qemuDeviceListed(help, "virtio-vga") {
		t.Error("prefix must not match a longer device name")
	}
	if qemuDeviceListed("", "virtio-vga-gl") {
		t.Error("empty help output lists nothing")
	}
}

func TestGuiLaunchNoVirpipeOverride(t *testing.T) {
	gl := guiLaunchCommand(&Config{GuiGL: true}, nil)
	if strings.Contains(gl, "GALLIUM_DRIVER=virpipe") || strings.Contains(gl, "MESA_LOADER_DRIVER_OVERRIDE=virpipe") {
		t.Errorf("gui_gl launch must not force virpipe (breaks EGL dri2): %s", gl)
	}
	off := guiLaunchCommand(&Config{GuiGL: false}, nil)
	if !strings.Contains(off, "LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe") {
		t.Errorf("gui_gl=off must keep llvmpipe env: %s", off)
	}
	if strings.Contains(off, "WLR_RENDERER=pixman") {
		t.Errorf("pixman retry is GL-failure only, not gui_gl=off: %s", off)
	}
}
