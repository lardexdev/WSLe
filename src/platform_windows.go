//go:build windows

package main

// Native Windows integration via syscalls (no PowerShell): UTF-8
// console, title, raw input for Ctrl+C to the guest, SHBrowseForFolderW
// folder dialog, RAM/disk space, processes, daemon detach.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")

	procSetConsoleOutputCP   = kernel32.NewProc("SetConsoleOutputCP")
	procGetConsoleOutputCP   = kernel32.NewProc("GetConsoleOutputCP")
	procSetConsoleCP         = kernel32.NewProc("SetConsoleCP")
	procGetConsoleCP         = kernel32.NewProc("GetConsoleCP")
	procSetConsoleTitleW     = kernel32.NewProc("SetConsoleTitleW")
	procGetConsoleTitleW     = kernel32.NewProc("GetConsoleTitleW")
	procGetStdHandle         = kernel32.NewProc("GetStdHandle")
	procGetConsoleMode       = kernel32.NewProc("GetConsoleMode")
	procSetConsoleMode       = kernel32.NewProc("SetConsoleMode")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetDiskFreeSpaceExW  = kernel32.NewProc("GetDiskFreeSpaceExW")
	procGetConsoleScreenBuf  = kernel32.NewProc("GetConsoleScreenBufferInfo")
	procSHBrowseForFolderW   = shell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDListW = shell32.NewProc("SHGetPathFromIDListW")
	procCoInitializeEx       = ole32.NewProc("CoInitializeEx")
	procCoTaskMemFree        = ole32.NewProc("CoTaskMemFree")
)

const (
	stdInputHandle  = uintptr(0xFFFFFFF6) // -10
	stdOutputHandle = uintptr(0xFFFFFFF5) // -11

	enableProcessedInput       = 0x0001
	enableLineInput            = 0x0002
	enableEchoInput            = 0x0004
	enableVirtualTerminalInput = 0x0200
	enableVirtualTerminalProc  = 0x0004 // output
)

func stdHandle(which uintptr) syscall.Handle {
	h, _, _ := procGetStdHandle.Call(which)
	return syscall.Handle(h)
}

// consoleUTF8 sets codepage 65001 in/out and returns the restore
// function. Without it, Arch UTF-8 characters arrive garbled.
func consoleUTF8() func() {
	oldOut, _, _ := procGetConsoleOutputCP.Call()
	oldIn, _, _ := procGetConsoleCP.Call()
	procSetConsoleOutputCP.Call(65001)
	procSetConsoleCP.Call(65001)
	// Enable VT output sequences (colors/clear) if possible.
	out := stdHandle(stdOutputHandle)
	var mode uint32
	procGetConsoleMode.Call(uintptr(out), uintptr(unsafe.Pointer(&mode)))
	procSetConsoleMode.Call(uintptr(out), uintptr(mode|enableVirtualTerminalProc))
	return func() {
		if oldOut != 0 {
			procSetConsoleOutputCP.Call(oldOut)
		}
		if oldIn != 0 {
			procSetConsoleCP.Call(oldIn)
		}
	}
}

func setConsoleTitle(title string) func() {
	buf := make([]uint16, 512)
	n, _, _ := procGetConsoleTitleW.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	old := ""
	if n > 0 {
		old = syscall.UTF16ToString(buf[:n])
	}
	p, _ := syscall.UTF16PtrFromString(title)
	procSetConsoleTitleW.Call(uintptr(unsafe.Pointer(p)))
	return func() {
		if old != "" {
			p, _ := syscall.UTF16PtrFromString(old)
			procSetConsoleTitleW.Call(uintptr(unsafe.Pointer(p)))
		}
	}
}

// rawConsoleInput puts stdin in a raw-ish mode: Ctrl+C becomes byte
// 0x03 towards the Arch serial console (like a real terminal), no
// Windows echo or line buffering. Returns the restore function.
func rawConsoleInput() func() {
	in := stdHandle(stdInputHandle)
	var mode uint32
	r, _, _ := procGetConsoleMode.Call(uintptr(in), uintptr(unsafe.Pointer(&mode)))
	if r == 0 {
		return func() {}
	}
	newMode := (mode &^ (enableProcessedInput | enableLineInput | enableEchoInput)) | enableVirtualTerminalInput
	procSetConsoleMode.Call(uintptr(in), uintptr(newMode))
	return func() { procSetConsoleMode.Call(uintptr(in), uintptr(mode)) }
}

// readPasswordNoEcho reads a line from the console without echoing it.
func readPasswordNoEcho() (string, error) {
	in := stdHandle(stdInputHandle)
	var mode uint32
	r, _, _ := procGetConsoleMode.Call(uintptr(in), uintptr(unsafe.Pointer(&mode)))
	if r == 0 {
		return readLineStdin()
	}
	procSetConsoleMode.Call(uintptr(in), uintptr(mode&^enableEchoInput))
	line, err := readLineStdin()
	procSetConsoleMode.Call(uintptr(in), uintptr(mode))
	fmt.Println()
	return strings.TrimRight(line, "\r\n"), err
}

func isTerminal(f *os.File) bool {
	var mode uint32
	r, _, _ := procGetConsoleMode.Call(f.Fd(), uintptr(unsafe.Pointer(&mode)))
	return r != 0
}

func consoleSize() (int, int) {
	type coord struct{ X, Y int16 }
	type smallRect struct{ Left, Top, Right, Bottom int16 }
	type csbi struct {
		Size              coord
		CursorPosition    coord
		Attributes        uint16
		Window            smallRect
		MaximumWindowSize coord
	}
	var info csbi
	r, _, _ := procGetConsoleScreenBuf.Call(uintptr(stdHandle(stdOutputHandle)), uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		return 0, 0
	}
	return int(info.Window.Right-info.Window.Left) + 1, int(info.Window.Bottom-info.Window.Top) + 1
}

func totalRAM() int64 {
	type memStatus struct {
		Length               uint32
		MemoryLoad           uint32
		TotalPhys            uint64
		AvailPhys            uint64
		TotalPageFile        uint64
		AvailPageFile        uint64
		TotalVirtual         uint64
		AvailVirtual         uint64
		AvailExtendedVirtual uint64
	}
	var ms memStatus
	ms.Length = uint32(unsafe.Sizeof(ms))
	r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms)))
	if r == 0 {
		return 0
	}
	return int64(ms.TotalPhys)
}

func freeSpace(path string) int64 {
	root := filepath.VolumeName(path)
	if root == "" {
		root = path
	}
	root += `\`
	p, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return 0
	}
	var freeAvail, total, totalFree uint64
	r, _, _ := procGetDiskFreeSpaceExW.Call(uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&freeAvail)), uintptr(unsafe.Pointer(&total)),
		uintptr(unsafe.Pointer(&totalFree)))
	if r == 0 {
		return 0
	}
	return int64(freeAvail)
}

// chooseFolderDialog opens the native Windows folder-picker dialog
// (SHBrowseForFolderW). Returns "" if cancelled.
func chooseFolderDialog(initial string) (string, error) {
	procCoInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED
	title, _ := syscall.UTF16PtrFromString(L("WSLe: pick the shared folder (visible in Arch as ~/shared)", "WSLe: scegli la cartella shared (visibile in Arch come ~/shared)"))
	type browseInfo struct {
		HwndOwner   uintptr
		PidlRoot    uintptr
		DisplayName *uint16
		Title       *uint16
		Flags       uint32
		Callback    uintptr
		LParam      uintptr
		Image       int32
	}
	display := make([]uint16, 260)
	bi := browseInfo{
		DisplayName: &display[0],
		Title:       title,
		Flags:       0x00000001 | 0x00000040 | 0x00000200, // RETURNONLYFSDIRS|NEWDIALOGSTYLE|... -> see below
	}
	bi.Flags = 0x00000001 | 0x00000040 // BIF_RETURNONLYFSDIRS | BIF_NEWDIALOGSTYLE
	pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return "", nil // cancelled
	}
	defer procCoTaskMemFree.Call(pidl)
	buf := make([]uint16, 32768)
	r, _, _ := procSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&buf[0])))
	if r == 0 {
		return "", fmt.Errorf(L("could not read the path picked in the dialog", "impossibile leggere il percorso scelto dal dialog"))
	}
	return syscall.UTF16ToString(buf), nil
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	// On Windows FindProcess opens a handle: if it fails, the process
	// does not exist. Signal(0) is not supported, so probe with
	// OpenProcess via syscall instead (no tasklist).
	h, err := syscall.OpenProcess(0x1000, false, uint32(pid)) // PROCESS_QUERY_LIMITED_INFORMATION
	if err != nil {
		return false
	}
	syscall.CloseHandle(h)
	_ = p
	return true
}

func killProcess(pid int) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Kill()
}

// Windows process-creation flags for invisible helpers.
const (
	createNewProcessGroup = 0x00000200
	createNoWindow        = 0x08000000
)

// detachAttrs: daemon process with NO console window at all; it
// survives the terminal that launched it being closed.
// CREATE_NO_WINDOW (not DETACHED_PROCESS): a detached console app
// makes its console children (QEMU) allocate a brand-new visible
// console window. CREATE_NO_WINDOW gives the daemon a hidden
// console that QEMU inherits, so no QEMU/cmd window or taskbar
// button ever appears.
func detachAttrs(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNoWindow | createNewProcessGroup,
		HideWindow:    true,
	}
}

// hiddenChildAttrs: QEMU/qemu-img helpers never get a visible
// window, in daemon, foreground, live and install modes alike.
func hiddenChildAttrs(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNoWindow,
		HideWindow:    true,
	}
}

// guiChildAttrs: WSLEG QEMU gets a REAL visible display window
// (-display gtk), so no CREATE_NO_WINDOW/HideWindow here.
func guiChildAttrs(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNewProcessGroup,
	}
}

func qemuCandidates() []string {
	c := []string{
		`C:\Program Files\qemu\qemu-system-x86_64.exe`,
		`C:\Program Files (x86)\qemu\qemu-system-x86_64.exe`,
	}
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		c = append(c, filepath.Join(v, "Programs", "qemu", "qemu-system-x86_64.exe"))
	}
	return c
}

func sshClientName() string { return "ssh.exe" }

var (
	procGetUserDefaultLocaleName = kernel32.NewProc("GetUserDefaultLocaleName")
	procOpenProcessToken         = advapi32.NewProc("OpenProcessToken")
	procGetTokenInformation      = advapi32.NewProc("GetTokenInformation")
)

// platformLocale returns the Windows user locale name, e.g. "it-IT".
func platformLocale() string {
	buf := make([]uint16, 85) // LOCALE_NAME_MAX_LENGTH
	n, _, _ := procGetUserDefaultLocaleName.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n <= 1 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n-1])
}

// isElevated reports whether this process runs with an elevated
// (administrator) token: TokenElevation from the process token.
func isElevated() bool {
	proc, err := syscall.GetCurrentProcess()
	if err != nil {
		return false
	}
	var token syscall.Handle
	r, _, _ := procOpenProcessToken.Call(uintptr(proc), 0x0008, uintptr(unsafe.Pointer(&token))) // TOKEN_QUERY
	if r == 0 {
		return false
	}
	defer syscall.CloseHandle(token)
	var elevation uint32
	var size uint32
	// TokenElevation = 20
	r, _, _ = procGetTokenInformation.Call(uintptr(token), 20,
		uintptr(unsafe.Pointer(&elevation)), uintptr(unsafe.Sizeof(elevation)),
		uintptr(unsafe.Pointer(&size)))
	return r != 0 && elevation != 0
}

// hypervisorPlatformDLL reports whether WinHvPlatform.dll is present
// in System32. That DLL ships with the "Windows Hypervisor Platform"
// optional feature and is what QEMU's WHPX accelerator loads, so its
// presence is a no-admin proxy for the feature being enabled (the
// authoritative DISM/WMI feature query needs elevation). It is only
// a proxy: the last-boot accelerator recorded in state is the truth
// about what actually ran.
func hypervisorPlatformDLL() bool {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	_, err := os.Stat(filepath.Join(root, "System32", "WinHvPlatform.dll"))
	return err == nil
}

var procGetDynamicTimeZoneInformation = kernel32.NewProc("GetDynamicTimeZoneInformation")

type dynamicTimeZoneInformation struct {
	Bias                   int32
	StandardName           [32]uint16
	StandardDate           [8]uint16
	StandardBias           int32
	DaylightName           [32]uint16
	DaylightDate           [8]uint16
	DaylightBias           int32
	TimeZoneKeyName        [128]uint16
	DynamicDaylightTimeOff uint8
}

// platformTimezone returns the guest IANA timezone mapped from the
// Windows time zone key name (e.g. "W. Europe Standard Time" ->
// Europe/Rome), or "" when it cannot be detected/mapped reliably.
func platformTimezone() string {
	var info dynamicTimeZoneInformation
	r, _, _ := procGetDynamicTimeZoneInformation.Call(uintptr(unsafe.Pointer(&info)))
	if r == 0xFFFFFFFF { // TIME_ZONE_ID_INVALID
		return ""
	}
	return ianaTimezone(syscall.UTF16ToString(info.TimeZoneKeyName[:]))
}

// --- Windows clipboard (CF_UNICODETEXT) for wsle --clipboard ---

var (
	procOpenClipboard    = user32.NewProc("OpenClipboard")
	procCloseClipboard   = user32.NewProc("CloseClipboard")
	procEmptyClipboard   = user32.NewProc("EmptyClipboard")
	procGetClipboardData = user32.NewProc("GetClipboardData")
	procSetClipboardData = user32.NewProc("SetClipboardData")
	procGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
	procGlobalLock       = kernel32.NewProc("GlobalLock")
	procGlobalUnlock     = kernel32.NewProc("GlobalUnlock")
	procGlobalFree       = kernel32.NewProc("GlobalFree")
)

const cfUnicodeText = 13

func getWindowsClipboard() (string, error) {
	if r, _, _ := procOpenClipboard.Call(0); r == 0 {
		return "", fmt.Errorf("%s", L("OpenClipboard failed", "OpenClipboard fallita"))
	}
	defer procCloseClipboard.Call()
	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return "", nil // empty / non-text clipboard
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return "", fmt.Errorf("%s", L("GlobalLock failed", "GlobalLock fallita"))
	}
	defer procGlobalUnlock.Call(h)
	// Read UTF-16 until NUL (bounded).
	var u []uint16
	var base *byte
	*(*uintptr)(unsafe.Pointer(&base)) = p
	mem := unsafe.Slice(base, 1<<23)
	for i := 0; i < 1<<22; i++ {
		c := uint16(mem[i*2]) | uint16(mem[i*2+1])<<8
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return syscall.UTF16ToString(u), nil
}

func setWindowsClipboard(text string) error {
	u, err := syscall.UTF16FromString(text)
	if err != nil {
		return err
	}
	size := uintptr(len(u) * 2)
	h, _, _ := procGlobalAlloc.Call(0x0002 /*GMEM_MOVEABLE*/, size)
	if h == 0 {
		return fmt.Errorf("%s", L("GlobalAlloc failed", "GlobalAlloc fallita"))
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return fmt.Errorf("%s", L("GlobalLock failed", "GlobalLock fallita"))
	}
	var base *byte
	*(*uintptr)(unsafe.Pointer(&base)) = p
	mem := unsafe.Slice(base, int(size))
	for i, c := range u {
		mem[i*2] = byte(c)
		mem[i*2+1] = byte(c >> 8)
	}
	procGlobalUnlock.Call(h)
	if r, _, _ := procOpenClipboard.Call(0); r == 0 {
		procGlobalFree.Call(h)
		return fmt.Errorf("%s", L("OpenClipboard failed", "OpenClipboard fallita"))
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	if r, _, _ := procSetClipboardData.Call(cfUnicodeText, h); r == 0 {
		procGlobalFree.Call(h)
		return fmt.Errorf("%s", L("SetClipboardData failed", "SetClipboardData fallita"))
	}
	return nil // clipboard owns the memory now
}
