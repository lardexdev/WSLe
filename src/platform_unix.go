//go:build !windows

package main

// Unix equivalents for building/testing on Linux (same codebase as
// the Windows exe). On Windows the native implementations in
// platform_windows.go apply.

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"
)

func consoleUTF8() func() { return func() {} }

func setConsoleTitle(title string) func() {
	fmt.Printf("\x1b]0;%s\x07", title)
	return func() {}
}

type termios struct {
	Iflag, Oflag, Cflag, Lflag uint32
	Line                       byte
	Cc                         [32]byte
	Ispeed, Ospeed             uint32
}

const (
	tcgets = 0x5401
	tcsets = 0x5402
	ixon   = 0x0400
	icrnl  = 0x0100
	opost  = 0x0001
	echo   = 0x0008
	icanon = 0x0002
	isig   = 0x0001
	iexten = 0x8000
	vmin   = 6
	vtime  = 5
)

func ioctlTermios(fd uintptr, req uintptr, t *termios) bool {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(unsafe.Pointer(t)))
	return errno == 0
}

// rawConsoleInput: raw terminal for the serial console (Ctrl+C =
// 0x03 towards Arch). Restore function included.
func rawConsoleInput() func() {
	fd := os.Stdin.Fd()
	var old termios
	if !ioctlTermios(fd, tcgets, &old) {
		return func() {}
	}
	raw := old
	raw.Iflag &^= ixon | icrnl
	raw.Oflag &^= opost
	raw.Lflag &^= echo | icanon | isig | iexten
	raw.Cc[vmin] = 1
	raw.Cc[vtime] = 0
	ioctlTermios(fd, tcsets, &raw)
	return func() { ioctlTermios(fd, tcsets, &old) }
}

func readPasswordNoEcho() (string, error) {
	fd := os.Stdin.Fd()
	var old termios
	if !ioctlTermios(fd, tcgets, &old) {
		return readLineStdin()
	}
	noecho := old
	noecho.Lflag &^= echo
	ioctlTermios(fd, tcsets, &noecho)
	line, err := readLineStdin()
	ioctlTermios(fd, tcsets, &old)
	fmt.Println()
	return strings.TrimRight(line, "\r\n"), err
}

func isTerminal(f *os.File) bool {
	var t termios
	return ioctlTermios(f.Fd(), tcgets, &t)
}

func consoleSize() (int, int) {
	type winsize struct{ Row, Col, X, Y uint16 }
	var ws winsize
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, os.Stdout.Fd(), 0x5413, uintptr(unsafe.Pointer(&ws)))
	if errno != 0 {
		return 0, 0
	}
	return int(ws.Col), int(ws.Row)
}

func totalRAM() int64 {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			var kb int64
			fmt.Sscanf(line, "MemTotal: %d kB", &kb)
			return kb * 1024
		}
	}
	return 0
}

func freeSpace(path string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

// chooseFolderDialog on Unix (tests only): uses
// WSLE_SHARED_DIALOG_RESULT if set, otherwise a clear error (on
// Windows this is the native dialog).
func chooseFolderDialog(initial string) (string, error) {
	if v := os.Getenv("WSLE_SHARED_DIALOG_RESULT"); v != "" {
		return v, nil
	}
	return "", fmt.Errorf(L("folder dialog is only available on Windows: pass the path, e.g. wsle --shared /path/to/folder", "dialog cartella disponibile solo su Windows: passa il percorso, es. wsle --shared /percorso/cartella"))
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func killProcess(pid int) error {
	return syscall.Kill(pid, syscall.SIGKILL)
}

func detachAttrs(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// hiddenChildAttrs: no-op on Unix (no console windows); the
// Windows build sets CREATE_NO_WINDOW + HideWindow.
func hiddenChildAttrs(cmd *exec.Cmd) {}

// guiChildAttrs: no-op on Unix; the Windows build leaves the
// WSLEG QEMU display window visible.
func guiChildAttrs(cmd *exec.Cmd) {}

func qemuCandidates() []string { return nil }

func sshClientName() string { return "ssh" }

// platformLocale: no OS locale API needed on Unix; LANG/LC_ALL is
// handled by the language detection. WSLE_TEST_LOCALE simulates the
// Windows locale for tests.
func platformLocale() string { return os.Getenv("WSLE_TEST_LOCALE") }

// isElevated: administrator auto-PATH is a Windows behavior. On Unix
// tests, WSLE_TEST_ELEVATED=1 simulates an elevated launch so the
// decision logic can be exercised without touching any real PATH.
func isElevated() bool { return os.Getenv("WSLE_TEST_ELEVATED") == "1" }

// hypervisorPlatformDLL: WHPX is Windows-only; see platform_windows.go.
func hypervisorPlatformDLL() bool { return false }

// platformTimezone follows TZ or /etc/localtime on Unix (tests and
// non-Windows hosts); WSLE_TEST_TZ simulates a Windows zone name.
func platformTimezone() string {
	if v := os.Getenv("WSLE_TEST_TZ"); v != "" {
		if tz := ianaTimezone(v); tz != "" {
			return tz
		}
		return v
	}
	if v := os.Getenv("TZ"); v != "" {
		return strings.TrimPrefix(v, ":")
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(target, "zoneinfo/"); i >= 0 {
			return target[i+len("zoneinfo/"):]
		}
	}
	return ""
}

// Clipboard bridge host side is Windows-only; on Unix the shared
// file itself is the clipboard (wsle --clipboard show).
func getWindowsClipboard() (string, error) {
	return "", fmt.Errorf("%s", L("Windows clipboard is only available on Windows", "gli appunti Windows sono disponibili solo su Windows"))
}
func setWindowsClipboard(text string) error {
	return fmt.Errorf("%s", L("Windows clipboard is only available on Windows", "gli appunti Windows sono disponibili solo su Windows"))
}
