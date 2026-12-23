package main

// Automatic installation (the automatic install design):
// INSTALL/INSTALLA confirmation + passwords only in the Windows console,
// loopback mini HTTP server with a one-time token, archiso script=
// bootstrap, silent archinstall, serial post-install. No TUI, no pasting
// into the guest. WSLe post-install additions: hostname wsle,
// systemd-vconsole-setup masked (KDSKBMODE error on ttyS0), wsle-shared
// unit (9P), provisioned wsle SSH key, WSL-style serial autologin.

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var stdinReader = bufio.NewReader(os.Stdin)

func readLineStdin() (string, error) {
	line, err := stdinReader.ReadString('\n')
	return strings.TrimRight(line, "\r\n"), err
}

func promptLine(label string) string {
	fmt.Print(label)
	line, _ := readLineStdin()
	return strings.TrimSpace(line)
}

// promptYes accepts yes in either language (s/si/sì/y/yes).
func promptYes(label string) bool {
	a := strings.ToLower(promptLine(label))
	return a == "s" || a == "si" || a == "sì" || a == "y" || a == "yes"
}

func readPasswordConfirmed(label string) (string, error) {
	for {
		fmt.Printf(L("%s (input hidden): ", "%s (non viene mostrata): "), label)
		p1, err := readPasswordNoEcho()
		if err != nil {
			return "", err
		}
		fmt.Print(L("Repeat the same password: ", "Ripeti la stessa password: "))
		p2, err := readPasswordNoEcho()
		if err != nil {
			return "", err
		}
		if p1 == "" {
			fmt.Println(L("Empty password not allowed, try again.", "Password vuota non ammessa, riprova."))
			continue
		}
		if p1 != p2 {
			fmt.Println(L("The two passwords do not match, try again.", "Le due password non coincidono, riprova."))
			continue
		}
		if len(p1) < 8 {
			fmt.Println(L("Warning: short password (under 8 characters). Accepted, but a longer one is better.", "Avviso: password corta (meno di 8 caratteri). La accetto, ma una più lunga è meglio."))
		}
		return p1, nil
	}
}

// bootstrapScript runs in the archiso live system via script= (invisible
// tty1 autologin), output on ttyS0 = current console. No secrets in here:
// credentials come from the one-time endpoint. Guest log lines follow the
// interface language (generated here with L); the guest locale,
// keymap and timezone follow the effective system language.
func bootstrapScript(port int, token, user, distro string, sharePort int, autologin, quiet bool) string {
	s := `#!/bin/bash
exec >/dev/ttyS0 2>&1 </dev/null
export TERM=xterm-256color LANG=C.UTF-8
BASE="http://10.0.2.2:__PORT__/t/__TOKEN__"
INSTALL_USER="__USER__"
SHARE_PORT="__SHAREPORT__"
AUTOLOGIN="__AUTOLOGIN__"
LOG=/tmp/wsle-install.log
: > "$LOG"
log() { echo "[WSLe] $*"; }
post_result() {
    STATUS="$1" MESSAGE="$2" LOGFILE="$LOG" python3 - <<'PYEOF' | curl -fsS --max-time 15 -X POST --data-binary @- "$BASE/result" >/dev/null 2>&1 || true
import json, os
tail = ""
try:
    with open(os.environ["LOGFILE"], errors="replace") as f:
        tail = "".join(f.readlines()[-60:])
except OSError:
    pass
print(json.dumps({"status": os.environ["STATUS"], "message": os.environ["MESSAGE"], "log_tail": tail}))
PYEOF
}
fail() {
    trap - ERR
    log "__M_ERROR__: $1"
    log "__M_FAIL_NOTDONE__"
    post_result error "$1"
    sync
    poweroff
    exit 1
}
trap 'fail "__M_STEP_FAILED__ $LINENO). __M_SEE_LOG__"' ERR
set -e
log "__M_STARTED__"
log "__M_NOTHING_TO_TYPE__"
log "__M_WAIT_LIVE__"
timeout 240 systemctl is-system-running --wait >/dev/null 2>&1 || true
for i in $(seq 1 60); do
    if curl -fsS --max-time 5 "$BASE/ping" >/dev/null 2>&1; then break; fi
    if [ "$i" = 60 ]; then fail "__M_CHANNEL__"; fi
    sleep 2
done
[ -b /dev/vda ] || fail "__M_NODISK__"
DISK_BYTES=$(blockdev --getsize64 /dev/vda)
log "__M_TARGET_DISK__: /dev/vda ($((DISK_BYTES / 1073741824)) GiB)__M_ERASE_SUFFIX__"
log "__M_CREDS__"
curl -fsS --max-time 15 "$BASE/creds.json" -o /tmp/wsle-creds-plain.json
chmod 600 /tmp/wsle-creds-plain.json
log "__M_GENCONFIG__"
DISK_BYTES="$DISK_BYTES" INSTALL_USER="$INSTALL_USER" python3 - <<'PYEOF'
import json, os, subprocess, uuid
def hash_password(plain):
    out = subprocess.run(["openssl", "passwd", "-6", "-stdin"],
                         input=plain.encode(), capture_output=True, check=True)
    return out.stdout.decode().strip()
with open("/tmp/wsle-creds-plain.json") as f:
    plain = json.load(f)
creds = {
    "users": [{
        "username": plain["username"],
        "enc_password": hash_password(plain["user_password"]),
        "sudo": True,
        "groups": [],
    }],
    "root_enc_password": hash_password(plain["root_password"]),
}
with open("/tmp/wsle-creds.json", "w") as f:
    json.dump(creds, f)
os.chmod("/tmp/wsle-creds.json", 0o600)
with open("/tmp/wsle-pubkey.txt", "w") as f:
    f.write(plain.get("ssh_pubkey", "") + "\n")
with open("/tmp/wsle-creds-plain.json", "r+b") as f:
    f.write(b"\0" * os.fstat(f.fileno()).st_size)
os.remove("/tmp/wsle-creds-plain.json")
total_mib = int(os.environ["DISK_BYTES"]) // (1024 * 1024)
if total_mib < 8192:
    raise SystemExit("__M_SMALLDISK__")
def size(value):
    return {"value": value, "unit": "MiB", "sector_size": {"value": 512, "unit": "B"}}
def partition(start, length, fs, mountpoint, flags):
    return {
        "obj_id": str(uuid.uuid4()), "status": "create", "type": "primary",
        "start": size(start), "size": size(length), "fs_type": fs,
        "mountpoint": mountpoint, "mount_options": [], "flags": flags,
        "btrfs": [], "dev_path": None,
    }
config = {
    "locale_config": {"kb_layout": "__KB_LAYOUT__", "sys_lang": "__GUEST_LOCALE__",
                      "sys_enc": "UTF-8", "console_font": "default8x16"},
    "disk_config": {
        "config_type": "default_layout",
        "device_modifications": [{
            "device": "/dev/vda", "wipe": True,
            "partitions": [
                partition(1, 1024, "fat32", "/boot", ["boot"]),
                partition(1025, total_mib - 1025, "ext4", "/", []),
            ],
        }],
    },
    "bootloader_config": {"bootloader": "Grub", "uki": False, "removable": False},
    "network_config": {"type": "nm"},
    "hostname": "wsle",
    "kernels": ["linux"],
    "packages": ["openssh", "sudo", "vim", "git", "curl", "htop",
                 "fastfetch", "networkmanager"],
    "timezone": "__GUEST_TZ__",
    "ntp": True,
    "services": ["NetworkManager", "sshd"],
    "pacman_config": {"parallel_downloads": 5, "color": True},
}
with open("/tmp/wsle-config.json", "w") as f:
    json.dump(config, f, indent=2)
print("[WSLe] __M_CONFIG_READY__: /boot 1 GiB FAT32, / ext4 "
      f"{total_mib - 1025} MiB, __M_USER_WORD__ {os.environ['INSTALL_USER']} __M_WITH_SUDO__.")
PYEOF
log "__M_ARCHINSTALL__"
set +e
PYTHONUNBUFFERED=1 archinstall --config /tmp/wsle-config.json --creds /tmp/wsle-creds.json \
    --silent --skip-version-check --skip-wifi-check --skip-ntp --skip-wkd 2>&1 | tee -a "$LOG"
ARCHINSTALL_RC=${PIPESTATUS[0]}
set -e
rm -f /tmp/wsle-creds.json
if [ "$ARCHINSTALL_RC" != 0 ]; then
    fail "__M_ARCHINSTALL_EXIT__ $ARCHINSTALL_RC. __M_CHECK_CONN__"
fi
log "__M_POSTINSTALL__"
mount /dev/vda2 /mnt
mount /dev/vda1 /mnt/boot
# Console order console=tty0 console=ttyS0,115200 is deliberate: the LAST
# console= wins for /dev/console, so kernel/systemd messages and the
# login go to ttyS0 (this window), tty0 stays a silent fallback.
if grep -q 'console=ttyS0' /mnt/etc/default/grub; then
    log "__M_CONSOLE_PRESENT__"
elif grep -q '^GRUB_CMDLINE_LINUX_DEFAULT="' /mnt/etc/default/grub; then
    sed -i 's/^GRUB_CMDLINE_LINUX_DEFAULT="/GRUB_CMDLINE_LINUX_DEFAULT="console=tty0 console=ttyS0,115200 /' /mnt/etc/default/grub
else
    echo 'GRUB_CMDLINE_LINUX_DEFAULT="console=tty0 console=ttyS0,115200"' >> /mnt/etc/default/grub
fi
# Boot speed: no GRUB menu wait (archinstall default is 5s), quieter
# serial boot - loglevel=3 keeps errors visible, systemd.show_status=
# auto hides the [ OK ] spam unless a unit is slow or failing (no
# "quiet": errors must stay visible), and no earlyprintk in the
# installed cmdline (that is live/install diagnostics only).
sed -i -E 's/ ?earlyprintk=[^ "]*//g' /mnt/etc/default/grub
if [ -n '__WSLE_QUIET_PARAMS__' ]; then
    sed -i 's/^GRUB_CMDLINE_LINUX_DEFAULT="/GRUB_CMDLINE_LINUX_DEFAULT="__WSLE_QUIET_PARAMS__/' /mnt/etc/default/grub
fi
if grep -q '^GRUB_TIMEOUT=' /mnt/etc/default/grub; then
    sed -i 's/^GRUB_TIMEOUT=.*/GRUB_TIMEOUT=0/' /mnt/etc/default/grub
else
    echo 'GRUB_TIMEOUT=0' >> /mnt/etc/default/grub
fi
arch-chroot /mnt grub-mkconfig -o /boot/grub/grub.cfg >>"$LOG" 2>&1
systemctl --root=/mnt enable serial-getty@ttyS0.service NetworkManager.service sshd.service >>"$LOG" 2>&1
# Boot speed: mask services that only slow a VM down. ModemManager is
# useless here and dbus-activates on boot; the wait-online units block
# network-online.target (the wsle-shared helper retries its mount);
# pacman-init is an archiso leftover that would rebuild the keyring.
# Mask symlinks are written directly so absent units are fine too.
for unit in ModemManager.service NetworkManager-wait-online.service systemd-networkd-wait-online.service pacman-init.service; do
    ln -sfn /dev/null "/mnt/etc/systemd/system/$unit"
done
log "__M_BOOT_TUNE__"
# vconsole fix: ttyS0 is serial, not a virtual console. Without the mask,
# boot shows "kbd_mode: KDSKBMODE: Inappropriate ioctl for device" +
# "Couldn't open /dev/console". The it_IT locale stays; a console keymap
# is not needed (input = Windows terminal).
systemctl --root=/mnt mask systemd-vconsole-setup.service >>"$LOG" 2>&1 || true
rm -f /mnt/etc/vconsole.conf
__GUEST_LOCALE_SCRIPT__
# Same fix in the initramfs: the keymap/consolefont/sd-vconsole hooks
# run kbd_mode on the serial console before systemd (KDSKBMODE).
if grep -Eq '^HOOKS=.*\b(keymap|consolefont|sd-vconsole)\b' /mnt/etc/mkinitcpio.conf; then
    sed -i -E '/^HOOKS=/ s/\b(keymap|consolefont|sd-vconsole)\b//g; /^HOOKS=/ s/  +/ /g; /^HOOKS=/ s/\( /(/; /^HOOKS=/ s/ \)/)/' /mnt/etc/mkinitcpio.conf
    arch-chroot /mnt mkinitcpio -P >>"$LOG" 2>&1
fi
mkdir -p /mnt/etc/systemd/system/serial-getty@ttyS0.service.d
printf '[Service]\nEnvironment=TERM=xterm-256color\n' > /mnt/etc/systemd/system/serial-getty@ttyS0.service.d/wsle-term.conf
# Serial login: WSL-style autologin by default, so no login prompt can
# get buried under boot messages on ttyS0 (getty started but prompt
# invisible after the graphical target). Opt-out (Config.Autologin
# false) gets a plain, reliable agetty prompt instead. Never --wait-cr:
# it would wait for Enter before showing anything.
if [ "$AUTOLOGIN" = 1 ]; then
    rm -f /mnt/etc/systemd/system/serial-getty@ttyS0.service.d/wsle-login-prompt.conf
    cat > /mnt/etc/systemd/system/serial-getty@ttyS0.service.d/wsle-autologin.conf <<'EOF'
[Unit]
After=systemd-user-sessions.service plymouth-quit-wait.service getty-pre.target
ConditionPathExists=/dev/ttyS0

[Service]
ExecStart=
ExecStart=-/sbin/agetty --autologin __USER__ --noclear -o '-p -f -- \\u' 115200,38400,9600 ttyS0 xterm-256color
Restart=always
EOF
    log "__M_AUTOLOGIN_ON__"
else
    rm -f /mnt/etc/systemd/system/serial-getty@ttyS0.service.d/wsle-autologin.conf
    cat > /mnt/etc/systemd/system/serial-getty@ttyS0.service.d/wsle-login-prompt.conf <<'EOF'
[Unit]
After=systemd-user-sessions.service plymouth-quit-wait.service getty-pre.target
ConditionPathExists=/dev/ttyS0

[Service]
ExecStart=
ExecStart=-/sbin/agetty --noclear -o '-p -- \\u' --keep-baud 115200,38400,9600 ttyS0 xterm-256color
Restart=always
EOF
    log "__M_AUTOLOGIN_OFF__"
fi
mkdir -p /mnt/etc/polkit-1/rules.d
cat > /mnt/etc/polkit-1/rules.d/49-wsle-poweroff.rules <<'RULES'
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
# 9P shared folder (retrying helper unit) + wsle SSH key
__SHARED_SETUP__
__CLIPBOARD_SETUP__
systemctl --root=/mnt enable wsle-shared.service >>"$LOG" 2>&1 || true
if [ -s /tmp/wsle-pubkey.txt ]; then
    install -d -m 700 "/mnt/home/$INSTALL_USER/.ssh"
    cp /tmp/wsle-pubkey.txt "/mnt/home/$INSTALL_USER/.ssh/authorized_keys"
    chmod 600 "/mnt/home/$INSTALL_USER/.ssh/authorized_keys"
    arch-chroot /mnt chown -R "$INSTALL_USER:$INSTALL_USER" "/home/$INSTALL_USER/.ssh" "/home/$INSTALL_USER/shared" >>"$LOG" 2>&1 || true
fi
rm -f /tmp/wsle-pubkey.txt
# Direct kernel boot: pacman hook for future kernel updates, and
# upload the just-installed kernel/initramfs + metadata to wsle.exe
# over the one-time channel, so the first installed boot already
# skips SeaBIOS/GRUB.
__KERNEL_HOOK_SETUP__
KVERSION=$(ls /mnt/usr/lib/modules 2>/dev/null | sort -V | tail -n 1)
ROOTUUID=$(blkid -s UUID -o value /dev/vda2 2>/dev/null || true)
KSHA=$(sha256sum /mnt/boot/vmlinuz-linux | cut -d' ' -f1)
ISHA=$(sha256sum /mnt/boot/initramfs-linux.img | cut -d' ' -f1)
printf '{"kernelVersion":"%s","rootUUID":"%s","rootDevice":"/dev/vda2","kernelSHA256":"%s","initrdSHA256":"%s","source":"install"}\n' \
  "$KVERSION" "$ROOTUUID" "$KSHA" "$ISHA" > /tmp/wsle-bootmeta.json
curl -fsS --max-time 60 -X POST --data-binary @/mnt/boot/vmlinuz-linux "$BASE/kernel" >/dev/null 2>&1 || log "__M_KERNEL_UPLOAD_WARN__"
curl -fsS --max-time 120 -X POST --data-binary @/mnt/boot/initramfs-linux.img "$BASE/initrd" >/dev/null 2>&1 || log "__M_KERNEL_UPLOAD_WARN__"
curl -fsS --max-time 15 -X POST --data-binary @/tmp/wsle-bootmeta.json "$BASE/bootmeta" >/dev/null 2>&1 || log "__M_KERNEL_UPLOAD_WARN__"
log "__M_KERNEL_UPLOADED__ $KVERSION"
grep -q '^ID=arch' /mnt/etc/os-release || fail "__M_VERIFY_OS__"
grep -q 'console=ttyS0' /mnt/boot/grub/grub.cfg || fail "__M_VERIFY_GRUB__"
grep -q "^${INSTALL_USER}:" /mnt/etc/passwd || fail "__M_VERIFY_USER_PRE__ $INSTALL_USER __M_VERIFY_USER_POST__"
log "__M_VERIFY_OK_PRE__ $INSTALL_USER__M_VERIFY_OK_POST__"
sync
umount -R /mnt
post_result ok "__M_DONE_MSG__"
log "__M_DONE_LOG__"
sync
poweroff
`
	s = strings.ReplaceAll(s, "__PORT__", fmt.Sprint(port))
	s = strings.ReplaceAll(s, "__TOKEN__", token)
	s = strings.ReplaceAll(s, "__USER__", user)
	s = strings.ReplaceAll(s, "__SHAREPORT__", fmt.Sprint(sharePort))
	s = strings.ReplaceAll(s, "__SHARED_SETUP__", sharedGuestSetup("/mnt", user, sharePort))
	s = strings.ReplaceAll(s, "__CLIPBOARD_SETUP__", clipboardGuestSetup("/mnt", user))
	s = strings.ReplaceAll(s, "__KERNEL_HOOK_SETUP__", kernelHookGuestSetup("/mnt", distro, user))
	autologinFlag := "0"
	if autologin {
		autologinFlag = "1"
	}
	s = strings.ReplaceAll(s, "__AUTOLOGIN__", autologinFlag)
	gl := currentGuestLocale()
	s = strings.ReplaceAll(s, "__GUEST_LOCALE_SCRIPT__",
		strings.ReplaceAll(guestLocaleScript("/mnt"), "__M_GUEST_LOCALE__", guestLocaleMessage()))
	s = strings.ReplaceAll(s, "__KB_LAYOUT__", gl.KbLayout)
	s = strings.ReplaceAll(s, "__GUEST_LOCALE__", gl.Locale)
	s = strings.ReplaceAll(s, "__GUEST_TZ__", guestTimezone())
	// Guest log/result lines in the interface language.
	s = strings.NewReplacer(
		"__M_ERROR__", L("ERROR", "ERRORE"),
		"__M_FAIL_NOTDONE__", L("Installation NOT completed. The disk is not marked as installed.", "Installazione NON completata. Il disco non è marcato come installato."),
		"__M_STEP_FAILED__", L("installation step failed (line", "passaggio di installazione fallito (riga"),
		"__M_SEE_LOG__", L("See the log above.", "Vedi log qui sopra."),
		"__M_STARTED__", L("Automatic Arch Linux (WSLe) installation started.", "Installazione automatica Arch Linux (WSLe) avviata."),
		"__M_NOTHING_TO_TYPE__", L("Nothing to type in Arch: just watch the progress; when done it powers off and restarts from disk.", "Niente da scrivere in Arch: guarda l'avanzamento, a fine installazione si spegne e riparte dal disco."),
		"__M_WAIT_LIVE__", L("Waiting for the live system to finish booting and the network to be ready...", "Attendo che la live finisca l'avvio e la rete sia pronta..."),
		"__M_CHANNEL__", L("cannot reach the wsle.exe channel (NAT network or local server). Retry wsle --install.", "canale con wsle.exe non raggiungibile (rete NAT o server locale). Riprova wsle --install."),
		"__M_NODISK__", L("disk /dev/vda not found in the live system.", "disco /dev/vda non trovato nella live."),
		"__M_TARGET_DISK__", L("Target disk", "Disco destinazione"),
		"__M_ERASE_SUFFIX__", L(", will be erased and partitioned.", ", verrà cancellato e partizionato."),
		"__M_CREDS__", L("Receiving credentials over the one-time local channel...", "Ricevo le credenziali dal canale locale monouso..."),
		"__M_GENCONFIG__", L("Generating archinstall configuration (ext4, GRUB, "+currentGuestLocale().Locale+", "+guestTimezone()+", NetworkManager)...", "Genero configurazione archinstall (ext4, GRUB, "+currentGuestLocale().Locale+", "+guestTimezone()+", NetworkManager)..."),
		"__M_SMALLDISK__", L("disk too small for WSLe (minimum 8 GiB)", "disco troppo piccolo per WSLe (minimo 8 GiB)"),
		"__M_CONFIG_READY__", L("Configuration ready", "Configurazione pronta"),
		"__M_USER_WORD__", L("user", "utente"),
		"__M_WITH_SUDO__", L("with sudo", "con sudo"),
		"__M_ARCHINSTALL__", L("Installing Arch with archinstall in silent mode (downloading packages: a few minutes)...", "Installo Arch con archinstall in modalità silenziosa (scarica i pacchetti: qualche minuto)..."),
		"__M_ARCHINSTALL_EXIT__", L("archinstall exited with code", "archinstall è uscito con codice"),
		"__M_CHECK_CONN__", L("Check your connection and retry wsle --install.", "Controlla connessione e riprova wsle --install."),
		"__M_POSTINSTALL__", L("Post-install: GRUB serial console, ttyS0 login, network, SSH, shared folder, vconsole fix...", "Post-installazione: console seriale GRUB, login ttyS0, rete, SSH, shared, fix vconsole..."),
		"__M_CONSOLE_PRESENT__", L("console=ttyS0 already present in GRUB.", "console=ttyS0 già presente in GRUB."),
		"__M_AUTOLOGIN_ON__", L("Serial console autologin enabled (WSL-style, no login prompt).", "Autologin console seriale attivo (stile WSL, niente prompt di login)."),
		"__M_AUTOLOGIN_OFF__", L("Serial autologin disabled: login prompt on ttyS0.", "Autologin seriale disattivato: prompt di login su ttyS0."),
		"__WSLE_QUIET_PARAMS__", quietParamsFor(quiet),
		"__M_BOOT_TUNE__", L("Boot tuning: GRUB timeout 0, loglevel=3, ModemManager/wait-online/pacman-init masked.", "Ottimizzazione avvio: timeout GRUB 0, loglevel=3, ModemManager/wait-online/pacman-init mascherati."),
		"__M_VERIFY_OS__", L("final check: /etc/os-release is not Arch.", "verifica finale: /etc/os-release non è Arch."),
		"__M_VERIFY_GRUB__", L("final check: serial console missing from grub.cfg.", "verifica finale: console seriale assente in grub.cfg."),
		"__M_VERIFY_USER_PRE__", L("final check: user", "verifica finale: utente"),
		"__M_VERIFY_USER_POST__", L("was not created.", "non creato."),
		"__M_VERIFY_OK_PRE__", L("Final checks passed: Arch installed, serial GRUB, user", "Verifiche finali superate: Arch installato, GRUB seriale, utente"),
		"__M_VERIFY_OK_POST__", L(", shared folder and vconsole fix ready.", ", shared e fix vconsole pronti."),
		"__M_DONE_MSG__", L("Automatic installation completed on /dev/vda.", "Installazione automatica completata su /dev/vda."),
		"__M_KERNEL_UPLOAD_WARN__", L("WARNING: kernel upload for direct boot failed; first boot uses BIOS/GRUB, wsle --fix extracts it later.", "AVVISO: upload kernel per boot diretto fallito; primo avvio via BIOS/GRUB, wsle --fix lo estrae dopo."),
		"__M_KERNEL_UPLOADED__", L("Kernel uploaded for direct boot:", "Kernel caricato per boot diretto:"),
		"__M_DONE_LOG__", L("Done. Powering off the live system: wsle now boots Arch from the installed disk.", "Fatto. Spengo la live: wsle avvia subito Arch dal disco installato."),
	).Replace(s)
	return s
}

type installServer struct {
	cfg         *Config
	ln          net.Listener
	port        int
	token       string
	credsJSON   string
	credsServed bool
	bootstrap   string
	result      chan []byte
}

func startInstallServer(c *Config, user string, sharePort int, credsJSON string, autologin, quiet bool) (*installServer, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf(L("cannot open the local install channel on 127.0.0.1 (%v). Check firewall/antivirus and retry", "impossibile aprire il canale locale di installazione su 127.0.0.1 (%v). Controlla firewall/antivirus e riprova"), err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	tokBytes := make([]byte, 16)
	rand.Read(tokBytes)
	s := &installServer{
		cfg: c,
		ln:  ln, port: port, token: hex.EncodeToString(tokBytes),
		credsJSON: credsJSON, result: make(chan []byte, 1),
	}
	s.bootstrap = bootstrapScript(port, s.token, user, c.Distro, sharePort, autologin, quiet)
	mux := http.NewServeMux()
	prefix := "/t/" + s.token
	mux.HandleFunc(prefix+"/ping", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	})
	mux.HandleFunc(prefix+"/bootstrap.sh", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		io.WriteString(w, s.bootstrap)
	})
	mux.HandleFunc(prefix+"/creds.json", func(w http.ResponseWriter, r *http.Request) {
		if s.credsServed {
			http.Error(w, "gone", http.StatusGone)
			return
		}
		s.credsServed = true
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		io.WriteString(w, s.credsJSON)
		s.credsJSON = ""
	})
	saveBoot := func(name string, max int64) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(io.LimitReader(r.Body, max))
			if err != nil || len(body) == 0 {
				http.Error(w, "bad", http.StatusBadRequest)
				return
			}
			if err := os.MkdirAll(installedBootDir(s.cfg), 0o755); err != nil {
				http.Error(w, "io", http.StatusInternalServerError)
				return
			}
			tmp := filepath.Join(installedBootDir(s.cfg), name+".tmp")
			if err := os.WriteFile(tmp, body, 0o644); err != nil {
				http.Error(w, "io", http.StatusInternalServerError)
				return
			}
			if err := os.Rename(tmp, filepath.Join(installedBootDir(s.cfg), name)); err != nil {
				http.Error(w, "io", http.StatusInternalServerError)
				return
			}
			io.WriteString(w, "ok")
		}
	}
	mux.HandleFunc(prefix+"/kernel", saveBoot("vmlinuz-linux", 64<<20))
	mux.HandleFunc(prefix+"/initrd", saveBoot("initramfs-linux.img", 256<<20))
	mux.HandleFunc(prefix+"/bootmeta", saveBoot("meta.json", 1<<20))
	mux.HandleFunc(prefix+"/result", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		select {
		case s.result <- body:
		default:
		}
		io.WriteString(w, "ok")
	})
	go http.Serve(ln, mux)
	return s, nil
}

func (s *installServer) guestURL() string {
	return fmt.Sprintf("http://10.0.2.2:%d/t/%s/bootstrap.sh", s.port, s.token)
}

func (s *installServer) close() { s.ln.Close() }

// automaticInstall runs the whole flow. Returns 0 on success (state
// saved), 1 otherwise (state NOT saved as installed).
func automaticInstall(c *Config, qemuPath string) (int, error) {
	if !validUsername(c.User) {
		return 1, fmt.Errorf(L("invalid username: %q (lowercase, digits, - and _; not root)", "nome utente non valido: %q (minuscole, cifre, - e _; non root)"), c.User)
	}
	if vmRunning(c) > 0 {
		return 1, fmt.Errorf(L("Arch is running: first wsle --shutdown", "Arch è in esecuzione: prima wsle --shutdown"))
	}
	fmt.Println(L("WSLe - AUTOMATIC Arch Linux installation (distro: Arch)", "WSLe - installazione AUTOMATICA di Arch Linux (distro: Arch)"))
	fmt.Println()
	fmt.Println(L("No screens to navigate in Arch, no commands to paste:", "Nessuna schermata da navigare in Arch, nessun comando da incollare:"))
	fmt.Println(L("just answer here, then watch the progress.", "rispondi solo qui, poi guarda l'avanzamento."))
	fmt.Printf(L("Will install: full CLI Arch, user '%s' with sudo, hostname wsle,\n", "Verrà installato: Arch completo CLI, utente '%s' con sudo, hostname wsle,\n"), c.User)
	fmt.Println(L(currentGuestLocale().Locale+" locale, "+guestTimezone()+" timezone (follows your system), NetworkManager, packages", "locale "+currentGuestLocale().Locale+", fuso "+guestTimezone()+" (segue il tuo sistema), NetworkManager, pacchetti"))
	fmt.Println(L("openssh sudo vim git curl htop fastfetch networkmanager, serial GRUB,", "openssh sudo vim git curl htop fastfetch networkmanager, GRUB seriale,"))
	fmt.Printf(L("shared folder %s visible in Arch as ~/shared.\n", "cartella shared %s visibile in Arch come ~/shared.\n"), c.SharedDir)
	if c.Autologin {
		fmt.Printf(L("Serial console: autologin as '%s' (WSL-style, no login prompt).\n", "Console seriale: autologin come '%s' (stile WSL, niente prompt di login).\n"), c.User)
	} else {
		fmt.Println(L("Serial console: autologin off, login prompt on ttyS0.", "Console seriale: autologin disattivato, prompt di login su ttyS0."))
	}
	fmt.Println()
	if fileExists(c.DiskPath) {
		fmt.Printf(L("WARNING: the existing virtual disk (%s) will be ERASED entirely.\n", "ATTENZIONE: il disco virtuale esistente (%s) verrà CANCELLATO per intero.\n"), c.DiskPath)
		fmt.Println(L("If it holds an installed Arch or your files, you lose them. The cached ISO stays.", "Se dentro c'è un Arch già installato o file tuoi, li perdi. L'ISO in cache resta."))
	} else {
		fmt.Printf(L("I will create the persistent disk (%s qcow2) and install Arch on it from scratch.\n", "Creo il disco persistente %s (qcow2) e ci installo Arch da zero.\n"), c.DiskSize)
	}
	if !confirmIs(promptLine(fmt.Sprintf(L("Type %s to continue (anything else cancels): ", "Scrivi %s per continuare (qualsiasi altra cosa annulla): "), confirmWord("INSTALL", "INSTALLA"))), "INSTALL", "INSTALLA") {
		fmt.Println(L("Installation cancelled, nothing was touched.", "Installazione annullata, non ho toccato nulla."))
		return 1, nil
	}
	userPw, err := readPasswordConfirmed(fmt.Sprintf(L("Password for user '%s'", "Password per l'utente '%s'"), c.User))
	if err != nil {
		return 1, err
	}
	fmt.Println(L("Now the root password (it can be the same as the user password, if you want).", "Ora la password di root (può essere uguale a quella utente, se vuoi)."))
	rootPw, err := readPasswordConfirmed(L("Password for root", "Password per root"))
	if err != nil {
		return 1, err
	}

	isoPath, err := ensureIso(c, false)
	if err != nil {
		return 1, err
	}
	bf, err := ensureBootFiles(c, isoPath)
	if err != nil {
		return 1, err
	}
	if err := ensureDisk(c, qemuPath); err != nil {
		return 1, err
	}
	pubKey, err := ensureSSHKey(c)
	if err != nil {
		return 1, err
	}
	// The disk is about to be erased: the old state no longer counts.
	// Keep only the saved language / autologin choices across reinstall.
	savedLang := ""
	savedBootMode := c.BootMode
	var savedAutologin *bool
	if st, err := c.readState(); err == nil && st != nil {
		savedLang = st.Lang
		savedAutologin = st.Autologin
		if st.BootMode != "" {
			savedBootMode = st.BootMode
		}
	}
	os.Remove(c.StatePath)
	invalidateInstalledKernel(c) // old kernel belongs to the erased disk

	creds, _ := json.Marshal(map[string]string{
		"username":      c.User,
		"user_password": userPw,
		"root_password": rootPw,
		"ssh_pubkey":    pubKey,
	})
	userPw, rootPw = "", ""

	server, err := startInstallServer(c, c.User, c.SharePort, string(creds), c.Autologin, c.QuietBoot)
	if err != nil {
		return 1, err
	}
	creds = nil
	fmt.Println(L("WSLe: local channel ready, booting the live system and installing automatically...", "WSLe: canale locale pronto, avvio la live e installo in automatico..."))
	fmt.Println(L("Do not type in this window during the installation.", "Durante l'installazione non scrivere in questa finestra."))
	// Save the installed state as soon as the guest reports success,
	// before waiting for the VM to power off. Previously the state was
	// written only after QEMU exited with code 0 AND the result POST
	// had arrived, so a lost POST, a nonzero QEMU exit, or closing
	// wsle during shutdown left a fully installed disk with no state
	// file: the next run looked uninstalled. The guest only reports
	// "ok" after its final checks, so it is authoritative on its own.
	var result struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		LogTail string `json:"log_tail"`
	}
	saved := false
	saveInstalled := func() error {
		if saved {
			return nil
		}
		st := &State{
			Installed: true, User: c.User, SSHPort: c.SSHPort,
			SharedDir: c.SharedDir, Memory: c.Memory, Cpus: c.Cpus,
			DiskSize: c.DiskSize, SharePort: c.SharePort,
			Hostname: "wsle", FixApplied: true, GuestLocale: currentGuestLocale().Locale, GuestTimezone: guestTimezone(),
			Lang: savedLang, Autologin: savedAutologin, BootMode: savedBootMode,
			LastAccel: c.LastAccel, LastAccelNote: c.LastAccelNote,
		}
		if err := c.saveState(st); err != nil {
			return err
		}
		saved = true
		fmt.Println(L("WSLe: guest reported success, installed state saved (installed=true).", "WSLe: il guest ha segnalato successo, stato installato salvato (installed=true)."))
		return nil
	}
	handleResult := func(body []byte) {
		json.Unmarshal(body, &result)
		if result.LogTail != "" {
			c.ensureDirs()
			os.WriteFile(c.InstallLog, []byte(result.LogTail), 0o644)
		}
		if result.Status == "ok" {
			if err := saveInstalled(); err != nil {
				fmt.Printf(L("WSLe: warning: could not save the installed state yet (%v); retrying at the end.\n", "WSLe: avviso: stato installato non ancora salvato (%v); riprovo alla fine.\n"), err)
			}
		}
	}
	type vmOutcome struct {
		code int
		err  error
	}
	vmDone := make(chan vmOutcome, 1)
	go func() {
		code, err := runVMForeground(c, qemuPath, modeInstall, isoPath, bf, server.guestURL())
		vmDone <- vmOutcome{code, err}
	}()
	exitCode := 0
	var vmErr error
	resultReceived := false
	for vmExited := false; !vmExited; {
		select {
		case body := <-server.result:
			resultReceived = true
			server.result = nil // one result only; disable this case
			handleResult(body)
		case out := <-vmDone:
			exitCode, vmErr, vmExited = out.code, out.err, true
		}
	}
	server.close()
	if !resultReceived {
		// VM exited first: give a just-sent result a brief chance.
		select {
		case body := <-server.result:
			handleResult(body)
		case <-time.After(2 * time.Second):
		}
	}
	if vmErr != nil && !saved && result.Status != "ok" {
		return 1, vmErr
	}
	if result.Status == "ok" {
		if err := saveInstalled(); err != nil {
			return 1, err
		}
		if vmErr != nil || exitCode != 0 {
			fmt.Printf(L("WSLe: note: QEMU exited with code %d after the guest reported success; the installation is saved as installed anyway.\n", "WSLe: nota: QEMU è uscito con codice %d dopo il successo segnalato dal guest; l'installazione è salvata come installata comunque.\n"), exitCode)
		}
		fmt.Printf(L("Automatic installation completed: Arch is on the persistent disk, user '%s'.\n", "Installazione automatica completata: Arch è sul disco persistente, utente '%s'.\n"), c.User)
		fmt.Printf(L("Install log: %s\n", "Log installazione: %s\n"), c.InstallLog)
		return 0, nil
	}
	message := L("the live system powered off without reporting the outcome (bootstrap never started or local channel unreachable)", "la live si è spenta senza comunicare l'esito (bootstrap non partito o canale locale irraggiungibile)")
	if result.Message != "" {
		message = result.Message
	} else if exitCode != 0 {
		message = fmt.Sprintf(L("QEMU/live exited with code %d", "QEMU/live usciti con codice %d"), exitCode)
	}
	fmt.Printf(L("Installation NOT completed: %s\n", "Installazione NON completata: %s\n"), message)
	fmt.Printf(L("The disk is NOT marked as installed. Log: %s (and %s for QEMU).\n", "Il disco NON è marcato come installato. Log: %s (e %s per QEMU).\n"), c.InstallLog, c.QemuLog)
	fmt.Println(L("Check your internet connection and free space, then retry:  wsle --install", "Controlla connessione internet e spazio, poi riprova:  wsle --install"))
	_ = filepath.Base
	return 1, nil
}

func validUsername(u string) bool {
	if u == "" || u == "root" {
		return false
	}
	for i, r := range u {
		ok := r >= 'a' && r <= 'z' || r == '_'
		if i > 0 {
			ok = ok || r >= '0' && r <= '9' || r == '-'
		}
		if !ok {
			return false
		}
	}
	return true
}
