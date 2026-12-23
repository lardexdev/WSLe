package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestProxyBracketedPasteMultilineCRLF(t *testing.T) {
	in := "\x1b[200~echo one\r\necho\ttwo\recho three\x1b[201~"
	var out bytes.Buffer
	// bytes.Reader returns it all at once.
	if err := proxyConsoleInput(&out, strings.NewReader(in), 0); err != nil {
		t.Fatal(err)
	}
	want := "\x1b[200~echo one\necho\ttwo\necho three\x1b[201~"
	if out.String() != want {
		t.Fatalf("got %q want %q", out.String(), want)
	}
}

func TestProxySplitMarkers(t *testing.T) {
	in := "ls\x1b[200~echo a\r\necho b\x1b[201~\r"
	var out bytes.Buffer
	r := &chunkReader{data: []byte(in), n: 3}
	if err := proxyConsoleInput(&out, r, 0); err != nil {
		t.Fatal(err)
	}
	want := "ls\x1b[200~echo a\necho b\x1b[201~\r"
	if out.String() != want {
		t.Fatalf("got %q want %q", out.String(), want)
	}
}

type chunkReader struct {
	data []byte
	n    int
}

func (r *chunkReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := r.n
	if n > len(r.data) {
		n = len(r.data)
	}
	copy(p, r.data[:n])
	r.data = r.data[n:]
	return n, nil
}

func TestProxyBurstWrapped(t *testing.T) {
	long := strings.Repeat("echo hello world\r\n", 20)
	var out bytes.Buffer
	if err := proxyConsoleInput(&out, strings.NewReader(long), 0); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), pasteStart) || !strings.HasSuffix(out.String(), pasteEnd) {
		t.Fatalf("burst not wrapped: %q", out.String()[:40])
	}
	if strings.Contains(out.String(), "\r") {
		t.Fatal("CR survived burst normalization")
	}
}

func TestProxyTypingAndCtrlCPassthrough(t *testing.T) {
	in := "ls -la\r\x03\x1b[A\x1b[B"
	var out bytes.Buffer
	if err := proxyConsoleInput(&out, &chunkReader{data: []byte(in), n: 2}, 0); err != nil {
		t.Fatal(err)
	}
	if out.String() != in {
		t.Fatalf("got %q want %q", out.String(), in)
	}
}

func TestPasteWriterPacing(t *testing.T) {
	var out bytes.Buffer
	start := time.Now()
	data := bytes.Repeat([]byte("x"), pasteChunk*4)
	if err := pasteWriter(&out, data, 5*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if out.Len() != len(data) {
		t.Fatal("short write")
	}
	if time.Since(start) < 10*time.Millisecond {
		t.Fatal("pacing not applied")
	}
}

func TestClipboardGuestSetup(t *testing.T) {
	s := clipboardGuestSetup("/mnt", "antonio")
	for _, want := range []string{"enable-bracketed-paste", "wsle-copy", "wsle-paste", "52;c;", "set-clipboard on", "/mnt/usr/local/bin"} {
		if !strings.Contains(s, want) {
			t.Fatalf("setup missing %q", want)
		}
	}
}

// Direction 1 (Windows -> Arch): a large multi-line paste survives
// byte-for-byte (modulo CRLF normalization) through the proxy.
func TestPasteLargeMultilineIntact(t *testing.T) {
	var body strings.Builder
	for i := 0; i < 500; i++ {
		body.WriteString("echo line with\ttabs and unicode àèé ")
		body.WriteString(strings.Repeat("x", 40))
		body.WriteString("\r\n")
	}
	in := pasteStart + body.String() + pasteEnd
	var out bytes.Buffer
	if err := proxyConsoleInput(&out, &chunkReader{data: []byte(in), n: 1024}, 0); err != nil {
		t.Fatal(err)
	}
	want := pasteStart + normalizePasteString(body.String()) + pasteEnd
	if out.String() != want {
		t.Fatalf("paste corrupted: got %d bytes want %d", out.Len(), len(want))
	}
}

func normalizePasteString(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// Direction 2 (Arch -> Windows): guest output, including OSC 52
// copy sequences, passes through untouched to the terminal.
func TestOSC52OutputPassthrough(t *testing.T) {
	osc := "\x1b]52;c;aGVsbG8gZnJvbSBBcmNo\a"
	in := "prompt$ " + osc + "done\n"
	var out bytes.Buffer
	if err := proxyConsoleOutput(&out, strings.NewReader(in)); err != nil {
		t.Fatal(err)
	}
	if out.String() != in {
		t.Fatalf("OSC52 mangled: %q", out.String())
	}
}

// Direction 2 end-to-end (guest side): wsle-copy writes the shared
// clipboard file AND emits OSC 52; wsle-paste reads it back.
func TestGuestCopyPasteScripts(t *testing.T) {
	// The guest helpers are POSIX shell scripts with a shebang:
	// Windows cannot execute them (exec.Command reports the script
	// as not found in %PATH%). Coverage runs on Linux CI; the
	// script content itself is asserted portably in
	// TestClipboardGuestSetup.
	if runtime.GOOS == "windows" {
		t.Skip("guest shell scripts require a POSIX shell")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}
	root := t.TempDir()
	home := filepath.Join(root, "home", "antonio")
	shared := filepath.Join(home, "shared")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	script := clipboardGuestSetup(root, "antonio")
	cmd := exec.Command(bash, "-c", script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("setup: %v %s", err, out)
	}
	copyBin := filepath.Join(root, "usr", "local", "bin", "wsle-copy")
	pasteBin := filepath.Join(root, "usr", "local", "bin", "wsle-paste")
	// wsle-copy with a tty-less stdout still writes the shared file.
	c := exec.Command(bash, copyBin)
	c.Env = append(os.Environ(), "HOME="+home)
	c.Stdin = strings.NewReader("hello from Arch\nsecond line\n")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("wsle-copy: %v %s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(shared, ".wsle-clipboard.txt"))
	if err != nil || string(b) != "hello from Arch\nsecond line\n" {
		t.Fatalf("shared clipboard = %q err=%v", b, err)
	}
	p := exec.Command(bash, pasteBin)
	p.Env = append(os.Environ(), "HOME="+home)
	out, err := p.Output()
	if err != nil || string(out) != "hello from Arch\nsecond line\n" {
		t.Fatalf("wsle-paste = %q err=%v", out, err)
	}
	// inputrc enables bracketed paste for readline.
	irc, _ := os.ReadFile(filepath.Join(root, "etc", "inputrc"))
	if !strings.Contains(string(irc), "enable-bracketed-paste on") {
		t.Fatal("inputrc missing bracketed paste")
	}
}

// Regression: unterminated bracketed paste (end marker lost) must
// not swallow the keyboard. After a silence it is closed and
// delivered, and the following Enter is a normal Enter.
func TestProxyUnterminatedPasteTimeoutThenEnter(t *testing.T) {
	pr, pw := io.Pipe()
	var out bytes.Buffer
	done := make(chan error, 1)
	opts := defaultProxyOptions(0)
	opts.pasteIdleTimeout = 60 * time.Millisecond
	opts.enterRescueAfter = 30 * time.Millisecond
	go func() { done <- proxyConsoleInputOpts(&out, pr, opts) }()
	pw.Write([]byte(pasteStart + "ls"))
	time.Sleep(150 * time.Millisecond) // timeout closes the paste
	pw.Write([]byte("\r"))
	time.Sleep(30 * time.Millisecond)
	pw.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	want := pasteStart + "ls" + pasteEnd + "\r"
	if out.String() != want {
		t.Fatalf("got %q want %q", out.String(), want)
	}
}

// Regression: standalone Enter while a paste has been open a while
// closes the paste first, then executes — Enter is never trapped.
func TestProxyEnterRescueInUnterminatedPaste(t *testing.T) {
	pr, pw := io.Pipe()
	var out bytes.Buffer
	done := make(chan error, 1)
	opts := defaultProxyOptions(0)
	opts.pasteIdleTimeout = 5 * time.Second // rescue must beat timeout
	opts.enterRescueAfter = 30 * time.Millisecond
	go func() { done <- proxyConsoleInputOpts(&out, pr, opts) }()
	pw.Write([]byte(pasteStart + "ls"))
	time.Sleep(80 * time.Millisecond)
	pw.Write([]byte("\r"))
	time.Sleep(30 * time.Millisecond)
	pw.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	want := pasteStart + "ls" + pasteEnd + "\r"
	if out.String() != want {
		t.Fatalf("got %q want %q", out.String(), want)
	}
}

// Ctrl+C inside a pending paste cancels it and passes through
// immediately; Esc does the same. Typing afterwards is normal.
func TestProxyCtrlCAndEscCancelPendingPaste(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  byte
	}{
		{"ctrlc", 0x03},
		{"esc", 0x1b},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr, pw := io.Pipe()
			var out bytes.Buffer
			done := make(chan error, 1)
			opts := defaultProxyOptions(0)
			opts.pasteIdleTimeout = 5 * time.Second
			go func() { done <- proxyConsoleInputOpts(&out, pr, opts) }()
			pw.Write([]byte(pasteStart + "ls"))
			time.Sleep(20 * time.Millisecond)
			pw.Write([]byte{tc.key})
			time.Sleep(20 * time.Millisecond)
			pw.Write([]byte("pwd\r"))
			time.Sleep(20 * time.Millisecond)
			pw.Close()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			want := string([]byte{tc.key}) + "pwd\r"
			if out.String() != want {
				t.Fatalf("got %q want %q", out.String(), want)
			}
		})
	}
}

// A lone Esc (partial paste-start marker held at a read boundary)
// is flushed after the marker timeout, not held hostage.
func TestProxyLoneEscFlushed(t *testing.T) {
	pr, pw := io.Pipe()
	var out bytes.Buffer
	done := make(chan error, 1)
	opts := defaultProxyOptions(0)
	opts.markerTimeout = 40 * time.Millisecond
	go func() { done <- proxyConsoleInputOpts(&out, pr, opts) }()
	pw.Write([]byte{0x1b})
	time.Sleep(120 * time.Millisecond)
	pw.Write([]byte("\r"))
	time.Sleep(20 * time.Millisecond)
	pw.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if out.String() != "\x1b\r" {
		t.Fatalf("got %q", out.String())
	}
}
