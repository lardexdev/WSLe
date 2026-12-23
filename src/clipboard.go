package main

// Copy & paste on the serial console.
//
// Diagnosis: pasting into Windows Terminal sends the whole clipboard
// at once. QEMU -serial stdio forwards it instantly, but the guest
// tty line discipline has a small input buffer: a fast burst loses
// bytes, garbles text, and CR/LF pairs can execute lines early.
// Bracketed paste (ESC[200~ ... ESC[201~) only helps if every byte
// survives the trip.
//
// Fix: wsle.exe proxies the interactive console. Input is parsed;
// bracketed paste and large bursts are re-sent to the guest in small
// chunks with pacing, CRLF/CR normalized to LF inside paste, tabs
// preserved, bracket markers preserved so bash/vim treat the block
// as paste (no surprise execution). Normal typing, Ctrl+C, arrows
// and TUI escape sequences pass through untouched.
// Output passes through untouched, so OSC 52 sequences from the
// guest (tmux/vim) reach Windows Terminal for copy to Windows.

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
	// Chunk/pacing for paste: serial tty buffers are small; 256 B
	// every 2 ms is far below loss threshold and still fast
	// (~128 KB/s, a 10 KB paste lands in ~80 ms).
	pasteChunk   = 256
	pasteDelay   = 2 * time.Millisecond
	burstThresh  = 64 // a single read bigger than this is a paste burst
	clipboardRel = ".wsle-clipboard.txt"
)

// normalizePaste converts CRLF and lone CR to LF inside pasted text.
func normalizePaste(b []byte) []byte {
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	b = bytes.ReplaceAll(b, []byte("\r"), []byte("\n"))
	return b
}

// pasteWriter writes data to w in paced chunks.
func pasteWriter(w io.Writer, data []byte, delay time.Duration) error {
	for len(data) > 0 {
		n := pasteChunk
		if n > len(data) {
			n = len(data)
		}
		if _, err := w.Write(data[:n]); err != nil {
			return err
		}
		data = data[n:]
		if len(data) > 0 && delay > 0 {
			time.Sleep(delay)
		}
	}
	return nil
}

type proxyOptions struct {
	delay            time.Duration
	pasteIdleTimeout time.Duration // close an unterminated paste after this silence
	markerTimeout    time.Duration // flush a partial paste-start marker after this silence
	enterRescueAfter time.Duration // standalone Enter this long after paste start closes the paste first
	log              func(string)
}

func defaultProxyOptions(delay time.Duration) proxyOptions {
	return proxyOptions{
		delay:            delay,
		pasteIdleTimeout: 750 * time.Millisecond,
		markerTimeout:    100 * time.Millisecond,
		enterRescueAfter: 400 * time.Millisecond,
	}
}

func (o proxyOptions) logf(format string, args ...interface{}) {
	if o.log != nil {
		o.log(fmt.Sprintf(format, args...))
	}
}

// proxyConsoleInput copies terminal input to the guest, pacing paste.
// It is a streaming parser: bracketed paste may span many reads.
//
// Robustness (the "ls + Enter does nothing" bug): a bracketed paste
// whose end marker never arrives (lost byte, terminal focus/selection
// weirdness after Ctrl+C copy) must not swallow the keyboard forever.
// Therefore:
//   - an unterminated paste is closed and delivered after a short
//     silence (pasteIdleTimeout), so following keystrokes are normal;
//   - a standalone Enter arriving well after the paste started first
//     closes the paste, then is forwarded as Enter (never trapped);
//   - Ctrl+C always passes through immediately and cancels any
//     pending paste buffer instead of being trapped inside it;
//   - a standalone Esc cancels a pending paste and is forwarded;
//   - a partial paste-start marker held at a read boundary is flushed
//     after markerTimeout instead of holding Esc hostage.
func proxyConsoleInput(dst io.Writer, src io.Reader, delay time.Duration) error {
	return proxyConsoleInputOpts(dst, src, defaultProxyOptions(delay))
}

type inputChunk struct {
	data []byte
	err  error
}

func proxyConsoleInputOpts(dst io.Writer, src io.Reader, opts proxyOptions) error {
	chunks := make(chan inputChunk, 8)
	go func() {
		buf := make([]byte, 8192)
		for {
			n, err := src.Read(buf)
			var data []byte
			if n > 0 {
				data = append(data, buf[:n]...)
			}
			chunks <- inputChunk{data: data, err: err}
			if err != nil {
				return
			}
		}
	}()

	var pending []byte // outside: partial marker; inPaste: buffered body
	inPaste := false
	pasteStartSent := false
	var pasteStarted, lastActivity time.Time

	flushPaste := func(reason string) error {
		body := normalizePaste(pending)
		if !pasteStartSent {
			if err := pasteWriter(dst, []byte(pasteStart), 0); err != nil {
				return err
			}
		}
		if err := pasteWriter(dst, body, opts.delay); err != nil {
			return err
		}
		if err := pasteWriter(dst, []byte(pasteEnd), 0); err != nil {
			return err
		}
		opts.logf("paste closed (%s, %d bytes delivered)", reason, len(body))
		pending = nil
		inPaste = false
		pasteStartSent = false
		return nil
	}
	cancelPaste := func(reason string) error {
		opts.logf("paste cancelled (%s, %d buffered bytes discarded)", reason, len(pending))
		pending = nil
		wasSent := pasteStartSent
		inPaste = false
		pasteStartSent = false
		if wasSent {
			// Guest is inside bracketed paste: close it so the
			// following control byte acts normally.
			_, err := dst.Write([]byte(pasteEnd))
			return err
		}
		return nil
	}

	for {
		var timer <-chan time.Time
		if inPaste && opts.pasteIdleTimeout > 0 {
			wait := time.Until(lastActivity.Add(opts.pasteIdleTimeout))
			if wait < 0 {
				wait = 0
			}
			timer = time.After(wait)
		} else if !inPaste && len(pending) > 0 && opts.markerTimeout > 0 {
			wait := time.Until(lastActivity.Add(opts.markerTimeout))
			if wait < 0 {
				wait = 0
			}
			timer = time.After(wait)
		}

		select {
		case <-timer:
			if inPaste {
				if err := flushPaste("unterminated paste timeout"); err != nil {
					return err
				}
			} else if len(pending) > 0 {
				opts.logf("partial marker flushed after timeout (%d bytes)", len(pending))
				if err := writeInput(dst, pending, opts.delay); err != nil {
					return err
				}
				pending = nil
			}
			continue
		case chunk := <-chunks:
			now := time.Now()
			data := chunk.data
			if len(data) > 0 {
				// Standalone Enter while a paste has been open a
				// while: this is the user pressing Enter, not paste
				// content. Close the paste, then forward Enter.
				if inPaste && (string(data) == "\r" || string(data) == "\n" || string(data) == "\r\n") &&
					opts.enterRescueAfter > 0 && now.Sub(pasteStarted) >= opts.enterRescueAfter {
					if err := flushPaste("Enter rescue"); err != nil {
						return err
					}
					if _, err := dst.Write(data); err != nil {
						return err
					}
					lastActivity = now
					if chunk.err != nil {
						if chunk.err == io.EOF {
							return nil
						}
						return chunk.err
					}
					continue
				}
				// Standalone Esc cancels a pending paste.
				if inPaste && len(data) == 1 && data[0] == 0x1b {
					if err := cancelPaste("Esc"); err != nil {
						return err
					}
					if _, err := dst.Write(data); err != nil {
						return err
					}
					lastActivity = now
					if chunk.err != nil {
						if chunk.err == io.EOF {
							return nil
						}
						return chunk.err
					}
					continue
				}
				if len(pending) > 0 {
					// Recompose split markers / buffered paste body
					// with the new chunk before parsing.
					data = append(pending, data...)
					pending = nil
				}
				lastActivity = now
				for len(data) > 0 {
					if inPaste {
						endIdx := bytes.Index(data, []byte(pasteEnd))
						ctrlCIdx := bytes.IndexByte(data, 0x03)
						// Ctrl+C before the end marker (or with no
						// end marker): cancel and pass it through
						// immediately; never trap it in the buffer.
						if ctrlCIdx >= 0 && (endIdx < 0 || ctrlCIdx < endIdx) {
							pending = append(pending, data[:ctrlCIdx]...)
							if err := cancelPaste("Ctrl+C"); err != nil {
								return err
							}
							if _, err := dst.Write([]byte{0x03}); err != nil {
								return err
							}
							data = data[ctrlCIdx+1:]
							continue
						}
						if endIdx >= 0 {
							pending = append(pending, data[:endIdx]...)
							if err := flushPaste("end marker"); err != nil {
								return err
							}
							data = data[endIdx+len(pasteEnd):]
							continue
						}
						pending = append(pending, data...)
						data = nil
						// Runaway paste: stream it out in pieces,
						// keeping only a tail that could be a split
						// end marker. pasteStartSent tracks that the
						// guest is already inside the paste.
						if len(pending) > 1<<20 {
							keep := splitMarkerTail(pending, pasteEnd)
							flush := pending[:len(pending)-keep]
							pending = append([]byte(nil), pending[len(pending)-keep:]...)
							if !pasteStartSent {
								if err := pasteWriter(dst, []byte(pasteStart), 0); err != nil {
									return err
								}
								pasteStartSent = true
							}
							if err := pasteWriter(dst, normalizePaste(flush), opts.delay); err != nil {
								return err
							}
							opts.logf("paste streaming flush (%d bytes)", len(flush))
						}
						break
					}
					if idx := bytes.Index(data, []byte(pasteStart)); idx >= 0 {
						if idx > 0 {
							if err := writeInput(dst, data[:idx], opts.delay); err != nil {
								return err
							}
						}
						inPaste = true
						pasteStartSent = false
						pasteStarted = now
						opts.logf("paste started")
						data = data[idx+len(pasteStart):]
						continue
					}
					// Hold back a possible split pasteStart at the
					// tail (flushed by markerTimeout if it was just
					// the user pressing Esc).
					if hold := splitMarkerTail(data, pasteStart); hold > 0 && chunk.err == nil {
						if err := writeInput(dst, data[:len(data)-hold], opts.delay); err != nil {
							return err
						}
						pending = append(pending, data[len(data)-hold:]...)
						data = nil
						break
					}
					if err := writeInput(dst, data, opts.delay); err != nil {
						return err
					}
					data = nil
				}
			}
			if chunk.err != nil {
				if inPaste {
					_ = flushPaste("input EOF")
				} else if len(pending) > 0 {
					_ = writeInput(dst, pending, opts.delay)
				}
				if chunk.err == io.EOF {
					return nil
				}
				return chunk.err
			}
		}
	}
}

// clipboardProxyLogPath is the diagnostic log of the console proxy,
// read by wsle --doctor. Events only, never clipboard content.
func clipboardProxyLogPath(c *Config) string {
	return filepath.Join(c.LogDir, "clipboard-proxy.log")
}

func clipboardProxyLogger(c *Config) func(string) {
	path := clipboardProxyLogPath(c)
	return func(msg string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return
		}
		fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), msg)
		f.Close()
	}
}

// lastClipboardProxyEvent returns the last diagnostic log line.
func lastClipboardProxyEvent(c *Config) string {
	b, err := os.ReadFile(clipboardProxyLogPath(c))
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			return strings.TrimSpace(lines[i])
		}
	}
	return ""
}

// writeInput writes normal input; large bursts (paste without
// bracket markers, e.g. right-click paste in older terminals) are
// normalized and paced like bracketed paste, wrapped in markers so
// bash does not execute lines mid-paste. Escape sequences and
// control bytes in small reads pass through untouched.
func writeInput(dst io.Writer, data []byte, delay time.Duration) error {
	if len(data) == 0 {
		return nil
	}
	// Ctrl+C is never wrapped inside a paste burst: it must reach
	// the guest immediately as an interrupt.
	if idx := bytes.IndexByte(data, 0x03); idx >= 0 && len(data) > 1 {
		if err := writeInput(dst, data[:idx], delay); err != nil {
			return err
		}
		if _, err := dst.Write([]byte{0x03}); err != nil {
			return err
		}
		return writeInput(dst, data[idx+1:], delay)
	}
	if len(data) > burstThresh && !bytes.Contains(data, []byte("\x1b[")) {
		if err := pasteWriter(dst, []byte(pasteStart), 0); err != nil {
			return err
		}
		if err := pasteWriter(dst, normalizePaste(data), delay); err != nil {
			return err
		}
		return pasteWriter(dst, []byte(pasteEnd), 0)
	}
	_, err := dst.Write(data)
	return err
}

// splitMarkerTail returns how many tail bytes of data could be the
// beginning of marker split across reads.
func splitMarkerTail(data []byte, marker string) int {
	max := len(marker) - 1
	if max > len(data) {
		max = len(data)
	}
	for k := max; k > 0; k-- {
		if string(data[len(data)-k:]) == marker[:k] {
			return k
		}
	}
	return 0
}

// proxyConsoleOutput copies guest output to the terminal untouched:
// OSC 52 copy sequences, colors and TUI redraws pass as-is.
func proxyConsoleOutput(dst io.Writer, src io.Reader) error {
	_, err := io.Copy(dst, src)
	if err == io.EOF {
		return nil
	}
	return err
}

// clipboardFile is the shared-folder clipboard bridge file.
func clipboardFile(c *Config) string {
	return filepath.Join(c.SharedDir, clipboardRel)
}

// cmdClipboard: wsle --clipboard push|pull|show
// push: Windows clipboard -> shared file (guest: wsle-paste)
// pull: shared file -> Windows clipboard (guest: wsle-copy)
// show: print the shared clipboard file
func cmdClipboard(c *Config, arg string) (int, error) {
	if err := os.MkdirAll(c.SharedDir, 0o755); err != nil {
		return 1, err
	}
	switch arg {
	case "", "show":
		b, err := os.ReadFile(clipboardFile(c))
		if err != nil {
			fmt.Println(L("Shared clipboard is empty. In Arch:  echo text | wsle-copy   then  wsle --clipboard pull", "Clipboard shared vuota. In Arch:  echo testo | wsle-copy   poi  wsle --clipboard pull"))
			return 0, nil
		}
		os.Stdout.Write(b)
		if len(b) > 0 && b[len(b)-1] != '\n' {
			fmt.Println()
		}
		return 0, nil
	case "push":
		text, err := getWindowsClipboard()
		if err != nil {
			return 1, err
		}
		if err := os.WriteFile(clipboardFile(c), []byte(text), 0o644); err != nil {
			return 1, err
		}
		fmt.Printf(L("Windows clipboard (%d bytes) -> shared. In Arch: wsle-paste\n", "Clipboard Windows (%d byte) -> shared. In Arch: wsle-paste\n"), len(text))
		return 0, nil
	case "pull":
		b, err := os.ReadFile(clipboardFile(c))
		if err != nil {
			return 1, fmt.Errorf(L("shared clipboard is empty: in Arch run  echo text | wsle-copy  first", "clipboard shared vuota: in Arch esegui prima  echo testo | wsle-copy"))
		}
		if err := setWindowsClipboard(string(b)); err != nil {
			return 1, err
		}
		fmt.Printf(L("Shared clipboard (%d bytes) -> Windows clipboard. Paste anywhere with Ctrl+V.\n", "Clipboard shared (%d byte) -> clipboard Windows. Incolla ovunque con Ctrl+V.\n"), len(b))
		return 0, nil
	default:
		return 1, fmt.Errorf(L("usage: wsle --clipboard [push|pull|show]", "uso: wsle --clipboard [push|pull|show]"))
	}
}

// clipboardGuestSetup installs guest copy/paste helpers and readline
// bracketed-paste config. root is "/mnt" at install time, "" in --fix.
func clipboardGuestSetup(root, user string) string {
	return fmt.Sprintf(`# Copy & paste: readline bracketed paste + clipboard bridge helpers.
mkdir -p %[1]s/etc %[1]s/usr/local/bin %[1]s/home/%[2]s
if ! grep -qs 'enable-bracketed-paste' %[1]s/etc/inputrc; then
  printf 'set enable-bracketed-paste on\n' >> %[1]s/etc/inputrc
fi
cat > %[1]s/usr/local/bin/wsle-copy <<'WSLE_COPY'
#!/bin/sh
# wsle-copy: stdin -> shared clipboard file + OSC 52 to the terminal.
# Then on Windows: wsle --clipboard pull  (or paste directly if the
# terminal accepted OSC 52).
f="$HOME/shared/.wsle-clipboard.txt"
mkdir -p "$HOME/shared"
tmp="$(mktemp)"
cat > "$tmp"
cp "$tmp" "$f" 2>/dev/null || true
if [ -t 1 ] || [ -w /dev/tty ]; then
  printf '\033]52;c;%s\a' "$(base64 -w0 < "$tmp")" > /dev/tty 2>/dev/null || true
fi
rm -f "$tmp"
WSLE_COPY
cat > %[1]s/usr/local/bin/wsle-paste <<'WSLE_PASTE'
#!/bin/sh
# wsle-paste: print the shared clipboard file (Windows: wsle --clipboard push).
cat "$HOME/shared/.wsle-clipboard.txt" 2>/dev/null
WSLE_PASTE
chmod 755 %[1]s/usr/local/bin/wsle-copy %[1]s/usr/local/bin/wsle-paste
# tmux: copy via OSC 52 to Windows Terminal when tmux is present.
if [ ! -f %[1]s/home/%[2]s/.tmux.conf ] || ! grep -qs 'set-clipboard' %[1]s/home/%[2]s/.tmux.conf; then
  printf 'set -g set-clipboard on\nset -g mouse on\n' >> %[1]s/home/%[2]s/.tmux.conf
  chown %[2]s:%[2]s %[1]s/home/%[2]s/.tmux.conf 2>/dev/null || true
fi
`, root, user)
}

var _ = strings.TrimSpace
