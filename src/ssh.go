package main

// SSH to Arch (localhost:2222): ed25519 key generated and kept by
// wsle.exe (provisioned by the automatic installation or by wsle --fix),
// Windows/OpenSSH ssh.exe client. Used for `wsle -- command`, sessions
// when the VM is already on in the background, clean shutdown, and the
// fix without pasting anything into the guest.

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// --- OpenSSH key format (hand-written, stdlib only) ---

func sshString(b []byte) []byte {
	out := make([]byte, 4, 4+len(b))
	binary.BigEndian.PutUint32(out, uint32(len(b)))
	return append(out, b...)
}

func opensshPublicLine(pub ed25519.PublicKey) string {
	blob := append(sshString([]byte("ssh-ed25519")), sshString(pub)...)
	return "ssh-ed25519 " + base64.StdEncoding.EncodeToString(blob) + " wsle"
}

func opensshPrivatePEM(priv ed25519.PrivateKey, pub ed25519.PublicKey) []byte {
	// openssh-key-v1, cipher/kdf "none"
	check := make([]byte, 4)
	rand.Read(check)
	var privBlock bytes.Buffer
	privBlock.Write(check)
	privBlock.Write(check)
	privBlock.Write(sshString([]byte("ssh-ed25519")))
	privBlock.Write(sshString(pub))
	privBlock.Write(sshString(priv)) // 64 bytes: seed+pub
	privBlock.Write(sshString([]byte("wsle")))
	// Padding 1,2,3... up to a multiple of 8
	for i := 1; privBlock.Len()%8 != 0; i++ {
		privBlock.WriteByte(byte(i))
	}
	var body bytes.Buffer
	body.WriteString("openssh-key-v1\x00")
	body.Write(sshString([]byte("none"))) // cipher
	body.Write(sshString([]byte("none"))) // kdf
	body.Write(sshString(nil))            // kdf options
	body.Write([]byte{0, 0, 0, 1})        // nkeys
	pubBlob := append(sshString([]byte("ssh-ed25519")), sshString(pub)...)
	body.Write(sshString(pubBlob))
	body.Write(sshString(privBlock.Bytes()))
	return pem.EncodeToMemory(&pem.Block{Type: "OPENSSH PRIVATE KEY", Bytes: body.Bytes()})
}

// ensureSSHKey generates the pair if missing; returns the authorized_keys line.
func ensureSSHKey(c *Config) (string, error) {
	pubPath := c.KeyPath + ".pub"
	if fileExists(c.KeyPath) && fileExists(pubPath) {
		b, err := os.ReadFile(pubPath)
		if err == nil && strings.HasPrefix(string(b), "ssh-ed25519 ") {
			return strings.TrimSpace(string(b)), nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(c.KeyPath), 0o700); err != nil {
		return "", err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(c.KeyPath, opensshPrivatePEM(priv, pub), 0o600); err != nil {
		return "", err
	}
	line := opensshPublicLine(pub)
	if err := os.WriteFile(pubPath, []byte(line+"\n"), 0o644); err != nil {
		return "", err
	}
	return line, nil
}

func sshArgs(c *Config, tty bool) []string {
	args := []string{
		"-p", fmt.Sprint(c.SSHPort),
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "UserKnownHostsFile=" + c.KnownHosts,
		"-o", "ConnectTimeout=10",
	}
	if fileExists(c.KeyPath) {
		args = append(args, "-i", c.KeyPath, "-o", "IdentitiesOnly=yes")
	}
	if tty {
		args = append(args, "-tt")
	}
	args = append(args, c.User+"@127.0.0.1")
	return args
}

func findSSH() (string, error) {
	for _, n := range []string{sshClientName(), "ssh"} {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf(L("SSH client not found. On Windows: Settings > Apps > Optional features > OpenSSH Client", "client SSH non trovato. Su Windows: Impostazioni > App > Funzionalità facoltative > Client OpenSSH"))
}

// waitSSH waits for sshd to answer (open port + SSH banner).
func waitSSH(c *Config, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", c.SSHPort), 2*time.Second)
		if err == nil {
			conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			buf := make([]byte, 64)
			n, _ := conn.Read(buf)
			conn.Close()
			if n > 0 && strings.HasPrefix(string(buf[:n]), "SSH-") {
				return nil
			}
		}
		if vmRunning(c) == 0 {
			return fmt.Errorf(L("the VM powered off before SSH was ready: see %s and %s", "la VM si è spenta prima che SSH fosse pronto: vedi %s e %s"), c.SerialLog, c.QemuLog)
		}
		time.Sleep(1 * time.Second)
	}
	return fmt.Errorf(L("SSH not ready within %s on 127.0.0.1:%d (is sshd running in Arch? wsle --fix enables it)", "SSH non pronto entro %s su 127.0.0.1:%d (sshd attivo in Arch? wsle --fix lo abilita)"), timeout, c.SSHPort)
}

// shellQuote quotes one argument for bash.
func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if !strings.ContainsAny(s, " \t\n'\"\\$`!*?[]{}()<>|&;#~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// sshExec runs a command in Arch over SSH, inherited stdio, exit code
// propagated. If the key is not provisioned, ssh asks for the password.
func sshExec(c *Config, command []string, tty bool) (int, error) {
	ssh, err := findSSH()
	if err != nil {
		return 1, err
	}
	parts := make([]string, len(command))
	for i, a := range command {
		parts[i] = shellQuote(a)
	}
	args := append(sshArgs(c, tty), strings.Join(parts, " "))
	cmd := exec.Command(ssh, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode(), nil
		}
		return 1, err
	}
	return 0, nil
}

// sshExecCapture runs a command over SSH and captures its output.
func sshExecCapture(c *Config, command []string) (string, int, error) {
	ssh, err := findSSH()
	if err != nil {
		return "", 1, err
	}
	parts := make([]string, len(command))
	for i, a := range command {
		parts[i] = shellQuote(a)
	}
	args := append(sshArgs(c, false), strings.Join(parts, " "))
	cmd := exec.Command(ssh, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return string(out), ee.ExitCode(), nil
		}
		return string(out), 1, err
	}
	return string(out), 0, nil
}

// sshInteractive opens a shell session over SSH (VM already on).
func sshInteractive(c *Config) (int, error) {
	ssh, err := findSSH()
	if err != nil {
		return 1, err
	}
	cmd := exec.Command(ssh, sshArgs(c, true)...)
	// Same console proxy as the serial session: native paste is
	// paced/buffered, output (OSC 52) untouched, screen never cleared.
	guestIn, errIn := cmd.StdinPipe()
	guestOut, errOut := cmd.StdoutPipe()
	if errIn != nil || errOut != nil {
		return 1, fmt.Errorf(L("SSH console pipe failed: %v %v", "pipe console SSH fallita: %v %v"), errIn, errOut)
	}
	cmd.Stderr = os.Stderr
	restoreCP := consoleUTF8()
	defer restoreCP()
	restoreTitle := setConsoleTitle("WSLe - Arch")
	defer restoreTitle()
	restoreRaw := rawConsoleInput()
	defer restoreRaw()
	if err := cmd.Start(); err != nil {
		return 1, err
	}
	proxyOpts := defaultProxyOptions(pasteDelay)
	proxyOpts.log = clipboardProxyLogger(c)
	go proxyConsoleInputOpts(guestIn, os.Stdin, proxyOpts)
	go proxyConsoleOutput(os.Stdout, guestOut)
	if err := cmd.Wait(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode(), nil
		}
		return 1, err
	}
	return 0, nil
}

// guestFixScript is applied by `wsle --fix` (and, in equivalent form, by
// the post-install of new installations). Idempotent. Guest log lines
// follow the interface language (generated here with L); the guest
// locale/timezone are set to follow the system (see locale.go).
//   - masks systemd-vconsole-setup: on the ttyS0 serial console kbd_mode
//     fails with "KDSKBMODE: Inappropriate ioctl for device" and
//     "Couldn't open /dev/console" (ttyS0 is not a virtual console);
//     no console keymap needed on serial (input = Windows
//     terminal).
//   - serial autologin drop-in (WSL-style, Config.Autologin, default on)
//     or a reliable agetty login prompt when opted out; TERM drop-in.
//   - wsle-shared unit: mounts the shared folder via 9P TCP from
//     10.0.2.2:PORT on ~/shared (+ /mnt/shared symlink).
//   - wsle SSH key in authorized_keys, polkit poweroff for wheel,
//     sshd/NetworkManager enabled.
//   - boot tuning: GRUB_TIMEOUT=0, loglevel=3 + show_status=auto (no
//     earlyprintk installed), ModemManager/wait-online/pacman-init
//     masked.
func guestFixScript(c *Config, pubKeyLine string) string {
	autologin := 0
	if c.Autologin {
		autologin = 1
	}
	script := fmt.Sprintf(`#!/bin/bash
set -e
export LANG=C.UTF-8
WSLE_USER=%q
SHARE_PORT=%d
PUBKEY=%q
AUTOLOGIN=%d
echo "[WSLe] __M_FIX_APPLYING__"
# 1) vconsole on serial: mask the service and remove vconsole.conf
systemctl mask systemd-vconsole-setup.service >/dev/null 2>&1 || true
if [ -f /etc/vconsole.conf ]; then
  cp -a /etc/vconsole.conf /etc/vconsole.conf.wsle-bak
  rm -f /etc/vconsole.conf
fi
# The KDSKBMODE boot error also comes from the initramfs: the
# keymap/consolefont/sd-vconsole hooks run kbd_mode on the serial
# console before systemd. Remove them and regenerate the initramfs.
if grep -Eq '^HOOKS=.*\b(keymap|consolefont|sd-vconsole)\b' /etc/mkinitcpio.conf; then
  cp -a /etc/mkinitcpio.conf /etc/mkinitcpio.conf.wsle-bak
  sed -i -E '/^HOOKS=/ s/\b(keymap|consolefont|sd-vconsole)\b//g; /^HOOKS=/ s/  +/ /g; /^HOOKS=/ s/\( /(/; /^HOOKS=/ s/ \)/)/' /etc/mkinitcpio.conf
  echo "[WSLe] __M_FIX_HOOKS__"
  mkinitcpio -P
fi
# 2) Serial login: correct TERM + WSL-style autologin by default, so no
# login prompt can get buried under boot messages on ttyS0 (getty
# started but prompt invisible after the graphical target). Opt-out
# (Config.Autologin false) removes the autologin drop-in and installs a
# plain, reliable agetty prompt instead. Never --wait-cr.
mkdir -p /etc/systemd/system/serial-getty@ttyS0.service.d
printf '[Service]\nEnvironment=TERM=xterm-256color\n' > /etc/systemd/system/serial-getty@ttyS0.service.d/wsle-term.conf
if [ "$AUTOLOGIN" = 1 ]; then
  rm -f /etc/systemd/system/serial-getty@ttyS0.service.d/wsle-login-prompt.conf
  cat > /etc/systemd/system/serial-getty@ttyS0.service.d/wsle-autologin.conf <<'EOF'
[Unit]
After=systemd-user-sessions.service plymouth-quit-wait.service getty-pre.target
ConditionPathExists=/dev/ttyS0

[Service]
ExecStart=
ExecStart=-/sbin/agetty --autologin __WSLE_USER_NAME__ --noclear -o '-p -f -- \\u' 115200,38400,9600 ttyS0 xterm-256color
Restart=always
EOF
  echo "[WSLe] __M_AUTOLOGIN_ON__"
else
  rm -f /etc/systemd/system/serial-getty@ttyS0.service.d/wsle-autologin.conf
  cat > /etc/systemd/system/serial-getty@ttyS0.service.d/wsle-login-prompt.conf <<'EOF'
[Unit]
After=systemd-user-sessions.service plymouth-quit-wait.service getty-pre.target
ConditionPathExists=/dev/ttyS0

[Service]
ExecStart=
ExecStart=-/sbin/agetty --noclear -o '-p -- \\u' --keep-baud 115200,38400,9600 ttyS0 xterm-256color
Restart=always
EOF
  echo "[WSLe] __M_AUTOLOGIN_OFF__"
fi
# 3) Shared folder via 9P (retrying helper unit, see shared_unit.go)
__SHARED_SETUP__
__CLIPBOARD_SETUP__
systemctl daemon-reload
systemctl enable wsle-shared.service >/dev/null 2>&1 || true
chown "$WSLE_USER:$WSLE_USER" "/home/$WSLE_USER/shared" || true
systemctl restart wsle-shared.service >/dev/null 2>&1 || true
for i in $(seq 1 30); do mountpoint -q "/home/$WSLE_USER/shared" && break; sleep 1; done
if mountpoint -q "/home/$WSLE_USER/shared"; then
  echo "[WSLe] __M_SHARED_MOUNTED__"
else
  echo "[WSLe] __M_SHARED_WARN__"
  systemctl --no-pager --full status wsle-shared.service || true
  journalctl -u wsle-shared.service --no-pager -n 20 || true
fi
# 4) wsle SSH key (for passwordless wsle -- command)
install -d -m 700 -o "$WSLE_USER" -g "$WSLE_USER" "/home/$WSLE_USER/.ssh"
touch "/home/$WSLE_USER/.ssh/authorized_keys"
grep -qxF "$PUBKEY" "/home/$WSLE_USER/.ssh/authorized_keys" || echo "$PUBKEY" >> "/home/$WSLE_USER/.ssh/authorized_keys"
chmod 600 "/home/$WSLE_USER/.ssh/authorized_keys"
chown "$WSLE_USER:$WSLE_USER" "/home/$WSLE_USER/.ssh/authorized_keys"
# 5) Services and poweroff without a polkit prompt on serial
systemctl enable serial-getty@ttyS0.service NetworkManager.service sshd.service >/dev/null 2>&1 || true
mkdir -p /etc/polkit-1/rules.d
cat > /etc/polkit-1/rules.d/49-wsle-poweroff.rules <<'RULES'
polkit.addRule(function(action, subject) {
    if ((action.id == "org.freedesktop.login1.power-off" ||
         action.id == "org.freedesktop.login1.power-off-multiple-sessions" ||
         action.id == "org.freedesktop.login1.reboot" ||
         action.id == "org.freedesktop.login1.reboot-multiple-sessions") &&
        subject.isInGroup("wheel")) {
        return polkit.Result.YES;
    }
});
RULES
__GUEST_LOCALE_SCRIPT__
# 6) Boot speed: mask services that only slow a VM down (ModemManager
# is useless here; wait-online units block network-online.target and
# the wsle-shared helper retries its mount; pacman-init is an archiso
# leftover that would rebuild the keyring). Mask symlinks are written
# directly so absent units are fine too.
for unit in ModemManager.service NetworkManager-wait-online.service systemd-networkd-wait-online.service pacman-init.service; do
  ln -sfn /dev/null "/etc/systemd/system/$unit"
done
# GRUB: no menu wait, quieter serial boot (loglevel=3 keeps errors,
# systemd.show_status=auto hides [ OK ] spam unless slow/failing; no
# "quiet"), no earlyprintk in the installed cmdline.
if [ -f /etc/default/grub ]; then
  sed -i -E 's/ ?earlyprintk=[^ "]*//g; s/ ?quiet( |$)/ /g; s/ ?loglevel=[0-9]+//g; s/ ?systemd.show_status=[^ "]*//g' /etc/default/grub
  if [ -n '__WSLE_QUIET_PARAMS__' ]; then
    sed -i 's/^GRUB_CMDLINE_LINUX_DEFAULT="/GRUB_CMDLINE_LINUX_DEFAULT="__WSLE_QUIET_PARAMS__/' /etc/default/grub
  fi
  if grep -q '^GRUB_TIMEOUT=' /etc/default/grub; then
    sed -i 's/^GRUB_TIMEOUT=.*/GRUB_TIMEOUT=0/' /etc/default/grub
  else
    echo 'GRUB_TIMEOUT=0' >> /etc/default/grub
  fi
  if [ -f /boot/grub/grub.cfg ] && command -v grub-mkconfig >/dev/null 2>&1; then
    grub-mkconfig -o /boot/grub/grub.cfg >/dev/null 2>&1 || echo "[WSLe] __M_GRUB_WARN__"
  fi
fi
echo "[WSLe] __M_BOOT_TUNE__"
# 7) Direct kernel boot: pacman hook syncs updated kernels to shared
__KERNEL_HOOK_SETUP__
# Copy the current kernel to the shared folder (root can read
# /boot/initramfs-linux.img even when it is 0600): wsle.exe imports
# it, SHA256-verified, for direct kernel boot.
/usr/local/lib/wsle/wsle-kernel-sync || true
systemctl daemon-reload >/dev/null 2>&1 || true
echo "[WSLe] __M_FIX_DONE__"
echo "[WSLe] __M_FIX_REBOOT__"
`, c.User, c.SharePort, pubKeyLine, autologin)
	// Guest log lines in the interface language; user name for autologin.
	return strings.NewReplacer(
		"__WSLE_USER_NAME__", c.User,
		"__M_FIX_APPLYING__", L("Applying fix: serial console, shared folder, SSH key...", "Applico fix: console seriale, cartella shared, chiave SSH..."),
		"__M_FIX_HOOKS__", L("keymap/consolefont hooks removed from mkinitcpio.conf, regenerating initramfs...", "Hook keymap/consolefont rimossi da mkinitcpio.conf, rigenero initramfs..."),
		"__M_AUTOLOGIN_ON__", L("Serial console autologin enabled (WSL-style, no login prompt).", "Autologin console seriale attivo (stile WSL, niente prompt di login)."),
		"__M_AUTOLOGIN_OFF__", L("Serial autologin disabled: login prompt on ttyS0.", "Autologin seriale disattivato: prompt di login su ttyS0."),
		"__SHARED_SETUP__", sharedGuestSetup("", c.User, c.SharePort),
		"__CLIPBOARD_SETUP__", clipboardGuestSetup("", c.User),
		"__KERNEL_HOOK_SETUP__", kernelHookGuestSetup("", c.Distro, c.User),
		"__M_SHARED_MOUNTED__", L("~/shared already mounted.", "~/shared già montata."),
		"__M_SHARED_WARN__", L("WARNING: shared mount failed for now (is the 9P server running? wsle must be running); it will retry at boot.", "AVVISO: mount shared non riuscito ora (server 9P attivo? wsle deve essere in esecuzione); riproverà al boot."),
		"__WSLE_QUIET_PARAMS__", quietParams(c),
		"__GUEST_LOCALE_SCRIPT__", strings.ReplaceAll(guestLocaleScript(""), "__M_GUEST_LOCALE__", guestLocaleMessage()),
		"__M_BOOT_TUNE__", L("Boot tuning: GRUB timeout 0, loglevel=3, ModemManager/wait-online/pacman-init masked.", "Ottimizzazione avvio: timeout GRUB 0, loglevel=3, ModemManager/wait-online/pacman-init mascherati."),
		"__M_GRUB_WARN__", L("WARNING: grub-mkconfig failed; GRUB settings apply at the next regeneration.", "AVVISO: grub-mkconfig fallito; le impostazioni GRUB valgono alla prossima rigenerazione."),
		"__M_FIX_DONE__", L("Fix applied: vconsole masked (no more KDSKBMODE at boot), ~/shared ready, SSH key installed.", "Fix applicato: vconsole mascherato (niente più KDSKBMODE al boot), ~/shared pronta, chiave SSH installata."),
		"__M_FIX_REBOOT__", L("Serial login change takes effect at next boot: wsle --shutdown, then wsle.", "La modifica al login seriale vale dal prossimo avvio: wsle --shutdown, poi wsle."),
	).Replace(script)
}

// sshRunScript runs a bash script in the guest as root via sudo. The
// script travels as an SSH argument (base64): no pasting into the guest.
// sudo may ask for the user password (interactive terminal).
func sshRunScript(c *Config, script string) (int, error) {
	b64 := base64.StdEncoding.EncodeToString([]byte(script))
	remote := "echo " + b64 + " | base64 -d > /tmp/wsle-fix.sh && chmod 700 /tmp/wsle-fix.sh && sudo bash /tmp/wsle-fix.sh; rc=$?; rm -f /tmp/wsle-fix.sh; exit $rc"
	ssh, err := findSSH()
	if err != nil {
		return 1, err
	}
	args := append(sshArgs(c, true), remote)
	cmd := exec.Command(ssh, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode(), nil
		}
		return 1, err
	}
	return 0, nil
}
