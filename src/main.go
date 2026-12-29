package main

// WSLe (WSL Enhanced) - Arch Linux for Windows with wsl.exe-style
// commands, a hidden QEMU engine, and a qcow2 disk.

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func printHelp(c *Config) {
	fmt.Printf(L(`WSLe %s (WSL Enhanced) - Arch Linux for Windows

Usage: wsle [options] [-- command...]

  wsle                          Start Arch in this same window, like wsl.exe;
                                screen/scrollback untouched, exit returns here
  wsle -- uname -a              Run a command in Arch and return (exit code propagated)
  wsle uname -a                 Same as above (WSL style)
  wsle --install                AUTOMATIC Arch installation (asks for confirmation and passwords here)
  wsle --list --verbose         List distros and their state (Arch Running/Stopped)
  wsle --status                 State, paths, configuration
  wsle --start                  Start Arch in the background (like the WSL service)
  wsle --gui [app...]           WSLEG: Wayland GUI window (cage + XWayland in Arch,
                                default app foot, virgl host GL on); --config gui=on keeps it
  wsle --gui --psp [app...]     PSP mode: exactly 480x272@60Hz (also --psp alone)
  wsle --shutdown               Shut Arch down cleanly (poweroff via SSH)
  wsle --terminate Arch         Stop Arch forcibly (like pulling the plug)
  wsle --unregister Arch        Delete disk/installation, keep cached ISO (confirmation)
  wsle --shared                 Pick the shared folder with the Windows dialog
  wsle --clipboard push|pull    Clipboard bridge fallback (normal copy/paste is native, see below)
  wsle --shared C:\path         Set the shared folder (in Arch: ~/shared)
  wsle --fix                    Apply fixes to an existing Arch (vconsole/KDSKBMODE,
                                shared folder, SSH key) without pasting commands
  wsle --doctor                 Pre-flight check of this PC (does not start Arch)
  wsle --install-qemu           Install QEMU from the official site (SHA512-verified installer)
  wsle --update                 Download/verify the latest official Arch ISO
  wsle --live                   Start the official Arch live system (not persistent)
  wsle --snapshot create <name> [description]   Native qcow2 snapshot (impossible in WSL)
  wsle --snapshot list|restore <name>|delete <name>
  wsle --rollback               Restore the latest snapshot (with a safety snapshot)
  wsle --clone Arch Arch2       Clone a distro (its own qcow2 and ports)
  wsle --export Arch file.tar   Export a distro (tar or qcow2)
  wsle --import Name folder file.tar|qcow2
  wsle --resize Arch 64G        Grow the disk + guest partition/filesystem
  wsle --backup                 Snapshot + export into the shared/backups folder
  wsle --forward add 8080:80    Persistent host:guest port-forward (list/remove)
  wsle --usb list                 USB devices and WinUSB state
  wsle --usb setup [VID:PID]      Assign WinUSB to a device (guided Zadig, admin)
  wsle --usb attach VID:PID|detach VID:PID   USB passthrough to Arch
  wsle --usb restore VID:PID      Give a WinUSB device back to Windows (admin)
  wsle --boot-iso rescue.iso    Boot a custom ISO with the Arch disk attached
  wsle --kernel vmlinuz [--initrd initrd] [--append "..."]  Custom kernel
  wsle --nested                 Expose vmx/svm to the guest (nested virtualization)
  wsle --uninstall-windows      Remove the Windows component (administrator;
                                distro data and cached ISO kept by default)
  wsle --clean-cache            Delete the cached Arch ISO (asks for confirmation;
                                the only command that removes it)
  wsle --setup-path             Add wsle.exe to the Windows user PATH
  wsle --config                 Show saved configuration (memory/cpus/cpu/machine/accel)
  wsle --config cpu=host machine=q35 memory=8G cpus=4
                                Save configuration (per-run flags override it)
  wsle --remove-path            Remove wsle.exe from the user PATH
  wsle --lang en|it             Set the interface language (saved; see Language below)
  wsle --autologin              Console autologin as the Arch user (default ON, WSL-style)
  wsle --no-autologin           Require the Arch login on the console
  wsle --version                WSLe version
  wsle --help                   This help

Options:
  -d, --distribution Arch       Distro (the only one: Arch)
  -u, --user antonio            Arch user
      --cd /path                Working directory in Arch for the command/session
  -e, --exec command...         Run a command without a login shell
      --memory 4G               VM RAM (default 4G)
      --cpus 4                  Virtual CPUs (default: half the cores, max 4;
                                more vCPUs usually slow WHPX down, not up)
      --disk-size 32G           Disk size at creation (qcow2)
      --ssh-port 2222           Windows port forwarded to Arch port 22
      --shared-port 5640        Loopback port of the 9P shared server
      --keep-running            With -- command: leave Arch running after the command
      --tcg                     Force software emulation (no WHPX)
      --cpu host|max            CPU model for this run (default: host with WHPX, max with TCG)
      --machine q35|pc          Machine type for this run (default: q35 on Windows)
      --accel auto|whpx|tcg     Accelerator for this run (whpx = never fall back to TCG)
      --boot kernel|bios        Installed boot for this run (default kernel: direct
                                kernel boot skipping SeaBIOS/GRUB, BIOS fallback)
      --quiet / --no-quiet      Quieter guest boot for this run
      --dry-run                 Show the QEMU command without starting anything
      --force                   With --install: reinstall even if already installed
      --lang en|it              Interface language; alone it sets it and exits,
                                combined with a command it applies first, then runs it

Language:
  WSLe adapts to your system: the language defaults to your Windows
  locale (Italian locale -> Italian, anything else -> English), and
  the Arch guest follows it (it_IT.UTF-8 / en_US.UTF-8 locale,
  matching keymap, timezone from Windows). wsle --lang en or
  wsle --lang it saves an override for both sides; WSLE_LANG
  overrides it for a single session. Changing language applies to a
  running Arch immediately, otherwise at the next wsle --fix.

Autologin:
  Like WSL, wsle logs you in on the Arch console automatically as
  your Arch user: no login prompt to get stuck on. It is ON by
  default; wsle --no-autologin turns it off and wsle --autologin
  turns it back on. The choice is saved and applied by wsle --fix
  to an existing Arch, and at install time to a new one. Security
  note: anyone who can open a console on this Windows PC enters
  Arch as your user without a password; sudo inside Arch still
  asks for your Arch password.

Windows component / administrator:
  There is no install command: right-click wsle.exe and choose
  Run as administrator (no arguments). WSLe then offers to install
  itself as a Windows component: copy to C:\Windows\System32 (next
  to wsl.exe), registration in Settings > Apps, Windows Terminal
  profile when present. System32 is already on the PATH for every
  user. It then shows status and never starts Arch as
  administrator. Update the same way from a newer wsle.exe. Remove
  the component with wsle --uninstall-windows (or Settings >
  Apps): distro, data and the cached ISO are kept unless you
  explicitly delete them (--purge-iso deletes the ISO too);
  wsle --unregister Arch removes only the distro and always keeps
  the cached ISO. For a
  per-user PATH without installing, use wsle --setup-path. Open a
  new terminal afterwards: already-open terminals keep the old PATH.

Copy & paste (native, no commands):
  Windows -> Arch: copy on Windows, then Ctrl+V in the WSLe
  terminal (Ctrl+Shift+V / right-click also paste; long pastes
  arrive intact). Arch -> Windows: select text with the mouse;
  it is copied automatically, then Ctrl+V in any Windows app.
  In vim/tmux/htop hold Shift while dragging to select.
  Installing as a Windows component enables this in Windows
  Terminal (copyOnSelect + Ctrl+V binding; Ctrl+C still
  interrupts). wsle-copy / --clipboard are fallback only.

Inside Arch:
  ~/shared                      Shared Windows folder (picked with wsle --shared)
  exit                          Return to the Windows prompt (Arch stays running)
  wsle --shutdown               Shut Arch down (from Windows)
  Ctrl+C                        Goes to Arch, like in a real shell

Data in %s.
`, `WSLe %s (WSL Enhanced) - Arch Linux per Windows

Uso: wsle [opzioni] [-- comando...]

  wsle                          Avvia Arch (shell nella console corrente);
                                se la VM è già accesa in background, sessione SSH
  wsle -- uname -a              Esegue un comando in Arch e ritorna (exit code propagato)
  wsle uname -a                 Come sopra (stile WSL)
  wsle --install                Installazione AUTOMATICA di Arch (chiede conferma e password qui)
  wsle --list --verbose         Elenca le distro e lo stato (Arch Running/Stopped)
  wsle --status                 Stato, percorsi, configurazione
  wsle --start                  Accende Arch in background (come il servizio WSL)
  wsle --gui [app...]           WSLEG: finestra GUI Wayland (cage + XWayland in Arch,
                                app predefinita foot, GL host virgl attivo); --config gui=on la mantiene
  wsle --gui --psp [app...]     Modalità PSP: esattamente 480x272@60Hz (anche --psp da solo)
  wsle --shutdown               Spegne Arch pulito (poweroff via SSH)
  wsle --terminate Arch         Ferma Arch forzato (come staccare la spina)
  wsle --unregister Arch        Cancella disco/installazione, conserva ISO (conferma)
  wsle --shared                 Sceglie la cartella shared con il dialog di Windows
  wsle --shared C:\percorso     Imposta la cartella shared (in Arch: ~/shared)
  wsle --fix                    Applica fix a un Arch esistente (vconsole/KDSKBMODE,
                                cartella shared, chiave SSH) senza incollare comandi
  wsle --doctor                 Controllo pre-volo del PC (non avvia Arch)
  wsle --install-qemu           Installa QEMU dal sito ufficiale (installer verificato SHA512)
  wsle --update                 Scarica/verifica l'ultima ISO ufficiale Arch
  wsle --live                   Avvia la live ufficiale Arch (non persistente)
  wsle --snapshot create <nome> [descrizione]   Snapshot nativo qcow2 (impossibile in WSL)
  wsle --snapshot list|restore <nome>|delete <nome>
  wsle --rollback               Ripristina l'ultimo snapshot (con snapshot di sicurezza)
  wsle --clone Arch Arch2       Clona una distro (qcow2 + porte proprie)
  wsle --export Arch file.tar   Export distro (tar o qcow2)
  wsle --import Nome cartella file.tar|qcow2
  wsle --resize Arch 64G        Espande disco + partizione/filesystem guest
  wsle --backup                 Snapshot + export nella cartella shared/backups
  wsle --forward add 8080:80    Port-forward persistente host:guest (list/remove)
  wsle --usb list                 Dispositivi USB e stato WinUSB
  wsle --usb setup [VID:PID]      Assegna WinUSB a un dispositivo (Zadig guidato, admin)
  wsle --usb attach VID:PID|detach VID:PID   USB passthrough verso Arch
  wsle --usb restore VID:PID      Restituisci un dispositivo WinUSB a Windows (admin)
  wsle --boot-iso rescue.iso    Boot ISO custom con disco Arch attaccato
  wsle --kernel vmlinuz [--initrd initrd] [--append "..."]  Kernel custom
  wsle --nested                 Esponi vmx/svm al guest (nested virtualization)
  wsle --uninstall-windows      Rimuove il componente Windows (amministratore;
                                dati distro e ISO in cache conservati di default)
  wsle --clean-cache            Elimina la ISO Arch in cache (chiede conferma;
                                unico comando che la rimuove)
  wsle --setup-path             Aggiunge wsle.exe al PATH utente Windows
  wsle --config                 Mostra la configurazione salvata (memory/cpus/cpu/machine/accel)
  wsle --config cpu=host machine=q35 memory=8G cpus=4
                                Salva la configurazione (le opzioni per-run la sovrascrivono)
  wsle --remove-path            Rimuove wsle.exe dal PATH utente
  wsle --lang en|it             Imposta la lingua interfaccia (salvata; vedi Lingua sotto)
  wsle --autologin              Autologin console come utente Arch (default ON, stile WSL)
  wsle --no-autologin           Richiede il login Arch sulla console
  wsle --version                Versione WSLe
  wsle --help                   Questo aiuto

Opzioni:
  -d, --distribution Arch       Distro (l'unica: Arch)
  -u, --user antonio            Utente Arch
      --cd /percorso            Directory di lavoro in Arch per il comando/sessione
  -e, --exec comando...         Esegue comando senza shell di login
      --memory 4G               RAM della VM (default 4G)
      --cpus 4                  CPU virtuali (default: metà dei core, max 4;
                                più vCPU di solito rallentano WHPX, non lo velocizzano)
      --disk-size 32G           Dimensione disco alla creazione (qcow2)
      --ssh-port 2222           Porta Windows inoltrata alla 22 di Arch
      --shared-port 5640        Porta loopback del server shared 9P
      --keep-running            Con -- comando: lascia Arch acceso dopo il comando
      --tcg                     Forza emulazione software (niente WHPX)
      --cpu host|max            Modello CPU per questa esecuzione (default: host con WHPX, max con TCG)
      --machine q35|pc          Tipo macchina per questa esecuzione (default: q35 su Windows)
      --accel auto|whpx|tcg     Acceleratore per questa esecuzione (whpx = mai fallback TCG)
      --boot kernel|bios        Avvio installato per questa esecuzione (default kernel:
                                boot diretto da kernel saltando SeaBIOS/GRUB, fallback BIOS)
      --quiet / --no-quiet      Avvio guest più silenzioso per questa esecuzione
      --dry-run                 Mostra il comando QEMU senza avviare nulla
      --force                   Con --install: reinstalla anche se già installato
      --lang en|it              Lingua interfaccia; da sola la imposta ed esce,
                                con un comando la applica prima, poi lo esegue

Lingua:
  WSLe si adatta al sistema: la lingua segue di default la locale
  di Windows (italiana -> italiano, tutto il resto -> inglese) e il
  guest Arch la segue (locale it_IT.UTF-8 / en_US.UTF-8, keymap
  corrispondente, fuso orario da Windows). wsle --lang en o
  wsle --lang it salva una scelta per entrambi i lati; WSLE_LANG la
  sovrascrive per una sessione. Il cambio lingua si applica subito
  ad Arch se in esecuzione, altrimenti al prossimo wsle --fix.

Autologin:
  Come WSL, wsle ti fa entrare automaticamente nella console Arch
  come il tuo utente Arch: nessun prompt di login su cui restare
  bloccati. È attivo di default; wsle --no-autologin lo disattiva
  e wsle --autologin lo riattiva. La scelta viene salvata e
  applicata da wsle --fix a un Arch esistente, e in fase di
  installazione a uno nuovo. Nota di sicurezza: chiunque possa
  aprire una console su questo PC Windows entra in Arch come il
  tuo utente senza password; sudo dentro Arch chiede comunque la
  tua password Arch.

Componente Windows / amministratore:
  Non c'è un comando di installazione: tasto destro su wsle.exe >
  Esegui come amministratore (senza argomenti). WSLe propone di
  installarsi come componente Windows: copia in
  C:\Windows\System32 (accanto a wsl.exe), registrazione in
  Impostazioni > App, profilo Windows Terminal se presente.
  System32 è già nel PATH per ogni utente. Poi mostra lo stato e
  non avvia mai Arch come amministratore. Aggiorna allo stesso modo
  da un wsle.exe più nuovo. Rimuovi il componente con
  wsle --uninstall-windows (o Impostazioni > App): distro, dati e
  ISO in cache restano salvo eliminazione esplicita (--purge-iso
  elimina anche la ISO); wsle --unregister Arch rimuove solo la
  distro e conserva sempre la ISO in cache. Per il PATH del singolo utente senza
  installare usa wsle --setup-path. Poi apri un nuovo terminale:
  quelli già aperti conservano il vecchio PATH.

Copia e incolla (nativo, senza comandi):
  Windows -> Arch: copia su Windows, poi Ctrl+V nel terminale
  WSLe (anche Ctrl+Shift+V / tasto destro; incolli lunghi
  intatti). Arch -> Windows: seleziona il testo col mouse; viene
  copiato automaticamente, poi Ctrl+V in qualsiasi app Windows.
  In vim/tmux/htop tieni premuto Shift mentre selezioni.
  L'installazione come componente Windows lo abilita in Windows
  Terminal (copyOnSelect + Ctrl+V; Ctrl+C interrompe ancora).
  wsle-copy / --clipboard sono solo di riserva.

Dentro Arch:
  ~/shared                      Cartella Windows condivisa (scelta con wsle --shared)
  exit                          Torna al prompt Windows (Arch resta acceso)
  wsle --shutdown               Spegne Arch (da Windows)
  Ctrl+C                        Va ad Arch, come in una shell vera

Dati in %s.
`), wsleVersion, c.DataDir)
}

type options struct {
	command     []string
	action      string
	verbose     bool
	keepRunning bool
	force       bool
	sharedArg   string
	hasShared   bool
	cd          string
	execMode    bool
	distro      string
	lang        string
	autologin   *bool
	subArgs     []string
	quiet       bool
	purgeIso    bool
}

func parseArgs(c *Config, args []string) (*options, error) {
	o := &options{}
	i := 0
	for i < len(args) {
		a := args[i]
		next := func() (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf(L("option %s requires a value", "opzione %s senza valore"), a)
			}
			i++
			return args[i], nil
		}
		switch {
		case a == "--":
			o.command = append(o.command, args[i+1:]...)
			i = len(args)
		case a == "--help" || a == "-h" || a == "/?":
			o.action = "help"
			i++
		case a == "--version" || a == "-v":
			o.action = "version"
			i++
		case a == "--lang":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.lang = v
			if o.action == "" {
				o.action = "lang"
			}
			i++
		case strings.HasPrefix(a, "--lang="):
			o.lang = strings.TrimPrefix(a, "--lang=")
			if o.action == "" {
				o.action = "lang"
			}
			i++
		case a == "--autologin" || a == "--no-autologin":
			v := a == "--autologin"
			o.autologin = &v
			if o.action == "" {
				o.action = "autologin"
			}
			i++
		case a == "--install":
			o.action = "install"
			i++
			// wsle --install Arch / -d Arch, WSL style
			if i < len(args) && !strings.HasPrefix(args[i], "-") {
				if args[i] != distroName {
					return nil, fmt.Errorf(L("distro %q not available: WSLe installs only Arch", "distro %q non disponibile: WSLe installa solo Arch"), args[i])
				}
				i++
			}
		case a == "--list" || a == "-l":
			o.action = "list"
			i++
		case a == "--verbose" || a == "-v":
			o.verbose = true
			i++
		case a == "--running":
			o.action = "list"
			o.verbose = true
			i++
		case a == "--status":
			o.action = "status"
			i++
		case a == "--start":
			o.action = "start"
			i++
		case a == "--shutdown":
			o.action = "shutdown"
			i++
		case a == "--terminate" || a == "-t":
			o.action = "terminate"
			i++
			if i < len(args) && !strings.HasPrefix(args[i], "-") {
				if args[i] != distroName {
					return nil, fmt.Errorf(L("unknown distro %q: only Arch exists", "distro %q sconosciuta: esiste solo Arch"), args[i])
				}
				i++
			}
		case a == "--unregister":
			o.action = "unregister"
			i++
			if i < len(args) && !strings.HasPrefix(args[i], "-") {
				if args[i] != distroName {
					return nil, fmt.Errorf(L("unknown distro %q: only Arch exists", "distro %q sconosciuta: esiste solo Arch"), args[i])
				}
				i++
			}
		case a == "--shared":
			o.action = "shared"
			o.hasShared = true
			i++
			if i < len(args) && !strings.HasPrefix(args[i], "-") {
				o.sharedArg = args[i]
				i++
			}
		case a == "--clipboard":
			o.action = "clipboard"
			i++
			if i < len(args) && !strings.HasPrefix(args[i], "-") {
				o.sharedArg = args[i]
				i++
			}
		case a == "--gui" || a == "--psp":
			o.action = "gui"
			if a == "--psp" {
				c.GuiPSP = true
			}
			for _, rest := range args[i+1:] {
				switch rest {
				case "--dry-run":
					c.DryRun = true
				case "--psp":
					c.GuiPSP = true
				default:
					o.subArgs = append(o.subArgs, rest)
				}
			}
			i = len(args)
		case a == "--fix":
			o.action = "fix"
			i++
		case a == "--doctor":
			o.action = "doctor"
			i++
		case a == "--install-qemu":
			o.action = "install-qemu"
			i++
		case a == "--update":
			o.action = "update"
			i++
		case a == "--live":
			o.action = "live"
			i++
		case a == "--dry-run":
			c.DryRun = true
			i++
		case a == "--tcg":
			c.ForceTCG = true
			i++
		case a == "--config":
			o.action = "config"
			o.subArgs = append(o.subArgs, args[i+1:]...)
			i = len(args)
		case a == "--cpu":
			v, err := next()
			if err != nil {
				return nil, err
			}
			if v != "host" && v != "max" {
				return nil, fmt.Errorf(L("invalid --cpu: %q (host|max)", "--cpu non valido: %q (host|max)"), v)
			}
			c.CpuModel = v
			i++
		case a == "--machine":
			v, err := next()
			if err != nil {
				return nil, err
			}
			if v != "q35" && v != "pc" {
				return nil, fmt.Errorf(L("invalid --machine: %q (q35|pc)", "--machine non valida: %q (q35|pc)"), v)
			}
			c.Machine = v
			i++
		case a == "--accel":
			v, err := next()
			if err != nil {
				return nil, err
			}
			if v != "auto" && v != "whpx" && v != "tcg" {
				return nil, fmt.Errorf(L("invalid --accel: %q (auto|whpx|tcg)", "--accel non valido: %q (auto|whpx|tcg)"), v)
			}
			c.Accel = v
			i++
		case a == "--boot":
			v, err := next()
			if err != nil {
				return nil, err
			}
			if v != "kernel" && v != "bios" {
				return nil, fmt.Errorf(L("invalid --boot: %q (kernel|bios)", "--boot non valido: %q (kernel|bios)"), v)
			}
			c.BootMode = v
			i++
		case strings.HasPrefix(a, "--boot="):
			v := strings.TrimPrefix(a, "--boot=")
			if v != "kernel" && v != "bios" {
				return nil, fmt.Errorf(L("invalid --boot: %q (kernel|bios)", "--boot non valido: %q (kernel|bios)"), v)
			}
			c.BootMode = v
			i++
		case a == "--quiet":
			c.QuietBoot = true
			o.quiet = true
			i++
		case a == "--no-quiet":
			c.QuietBoot = false
			i++
		case a == "--keep-running":
			o.keepRunning = true
			i++
		case a == "--force":
			o.force = true
			i++
		case a == "-d" || a == "--distribution":
			v, err := next()
			if err != nil {
				return nil, err
			}
			if !validDistroName(v) {
				return nil, fmt.Errorf(L("invalid distro name: %q", "nome distro non valido: %q"), v)
			}
			o.distro = v
			i++
		case a == "-u" || a == "--user":
			v, err := next()
			if err != nil {
				return nil, err
			}
			c.User = v
			i++
		case a == "--cd":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.cd = v
			i++
		case a == "-e" || a == "--exec":
			o.execMode = true
			o.command = append(o.command, args[i+1:]...)
			i = len(args)
		case a == "--memory":
			v, err := next()
			if err != nil {
				return nil, err
			}
			c.Memory = v
			i++
		case a == "--cpus":
			v, err := next()
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return nil, fmt.Errorf(L("invalid --cpus: %q", "--cpus non valido: %q"), v)
			}
			c.Cpus = n
			i++
		case a == "--disk-size":
			v, err := next()
			if err != nil {
				return nil, err
			}
			c.DiskSize = v
			i++
		case a == "--ssh-port":
			v, err := next()
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 65535 {
				return nil, fmt.Errorf(L("invalid --ssh-port: %q", "--ssh-port non valida: %q"), v)
			}
			c.SSHPort = n
			i++
		case a == "--shared-port":
			v, err := next()
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 65535 {
				return nil, fmt.Errorf(L("invalid --shared-port: %q", "--shared-port non valida: %q"), v)
			}
			c.SharePort = n
			i++
		case a == "--snapshot":
			o.action = "snapshot"
			o.subArgs = append(o.subArgs, args[i+1:]...)
			i = len(args)
		case a == "--rollback":
			o.action = "rollback"
			i++
		case a == "--clone":
			o.action = "clone"
			o.subArgs = append(o.subArgs, args[i+1:]...)
			i = len(args)
		case a == "--export":
			o.action = "export"
			o.subArgs = append(o.subArgs, args[i+1:]...)
			i = len(args)
		case a == "--import":
			o.action = "import"
			o.subArgs = append(o.subArgs, args[i+1:]...)
			i = len(args)
		case a == "--resize":
			o.action = "resize"
			o.subArgs = append(o.subArgs, args[i+1:]...)
			i = len(args)
		case a == "--backup":
			o.action = "backup"
			i++
		case a == "--forward":
			o.action = "forward"
			o.subArgs = append(o.subArgs, args[i+1:]...)
			i = len(args)
		case a == "--usb":
			o.action = "usb"
			o.subArgs = append(o.subArgs, args[i+1:]...)
			i = len(args)
		case a == "--purge-iso":
			o.purgeIso = true
			i++
		case a == "--clean-cache":
			o.action = "clean-cache"
			i++
		case a == "--uninstall-windows":
			o.action = "uninstall-windows"
			i++
		case a == "--setup-path":
			o.action = "setup-path"
			i++
		case a == "--remove-path":
			o.action = "remove-path"
			i++
		case a == "--nested":
			c.Nested = true
			i++
		case a == "--boot-iso":
			v, err := next()
			if err != nil {
				return nil, err
			}
			c.BootIso = v
			o.action = "boot-custom"
			i++
		case a == "--kernel":
			v, err := next()
			if err != nil {
				return nil, err
			}
			c.CustomKernel = v
			o.action = "boot-custom"
			i++
		case a == "--initrd":
			v, err := next()
			if err != nil {
				return nil, err
			}
			c.CustomInitrd = v
			i++
		case a == "--append":
			v, err := next()
			if err != nil {
				return nil, err
			}
			c.CustomAppend = v
			i++
		case strings.HasPrefix(a, "-") && a != "-":
			return nil, fmt.Errorf(L("unknown option: %s (wsle --help)", "opzione sconosciuta: %s (wsle --help)"), a)
		default:
			// WSL style: free arguments = command in Arch.
			o.command = append(o.command, args[i:]...)
			i = len(args)
		}
	}
	return o, nil
}

// cleanStalePids removes pid files whose process is dead (or whose
// content is not a pid), so a crashed QEMU/daemon does not leave
// --status claiming the VM is running.
func cleanStalePids(c *Config) {
	for _, p := range []string{c.PidPath, c.DaemonPid} {
		pid := readPidFile(p)
		if pid > 0 && processAlive(pid) {
			continue
		}
		if fileExists(p) {
			os.Remove(p)
		}
	}
}

func vmState(c *Config) string {
	cleanStalePids(c)
	if vmRunning(c) > 0 {
		return "Running"
	}
	return "Stopped"
}

// detectionLabel renders an installDetection source for humans.
func detectionLabel(source string) string {
	switch source {
	case "state":
		return L("state file (installed=true)", "file di stato (installed=true)")
	case "adopted-by-size":
		return L("adopted by disk size (disk >= 256 MiB contains Arch)", "adottato per dimensione disco (disco >= 256 MiB contiene Arch)")
	default:
		return L("none (not installed)", "nessuna (non installato)")
	}
}

// missingInstallPieces lists, localized, what is missing for a normal
// installed Arch; empty when nothing is missing.
func missingInstallPieces(c *Config) []string {
	source, statePresent, stateInstalled, diskSize := installDetection(c)
	var missing []string
	if !statePresent {
		missing = append(missing, L("state file", "file di stato"))
	} else if !stateInstalled && source != "adopted-by-size" {
		missing = append(missing, L("installed=true in the state file", "installed=true nel file di stato"))
	}
	if diskSize == 0 {
		missing = append(missing, L("qcow2 disk", "disco qcow2"))
	} else if source == "none" {
		missing = append(missing, L("an installed system on the disk (disk is only "+humanGB(diskSize)+")", "un sistema installato sul disco (il disco è solo "+humanGB(diskSize)+")"))
	}
	return missing
}

func autologinLabel(c *Config) string {
	if c.Autologin {
		return L("on (default; wsle --no-autologin to require the Arch login)", "attivo (default; wsle --no-autologin per richiedere il login Arch)")
	}
	return L("off (wsle --autologin to enable)", "disattivo (wsle --autologin per attivarlo)")
}

// accelConfigured describes the accelerator the next boot will try.
func accelConfigured(c *Config) string {
	if c.ForceTCG {
		return L("TCG software emulation (forced by --tcg: slow)", "emulazione software TCG (forzata da --tcg: lenta)")
	}
	return L("WHPX if available, TCG fallback otherwise", "WHPX se disponibile, fallback TCG altrimenti")
}

// lastAccelLabel describes the accelerator the last boot actually
// used, as recorded in state by the QEMU launch path.
func lastAccelLabel(c *Config) string {
	accel, note := c.LastAccel, c.LastAccelNote
	if st, err := c.readState(); err == nil && st != nil && st.LastAccel != "" {
		accel, note = st.LastAccel, st.LastAccelNote
	}
	if accel == "" {
		return L("not recorded yet (boot Arch once, then check again)", "non ancora registrato (avvia Arch una volta, poi ricontrolla)")
	}
	s := accel
	if note != "" {
		s += " (" + note + ")"
	}
	return s
}

// cmdAutologin persists the console-autologin choice. It is applied
// to the guest by wsle --fix (existing Arch) or at install time; the
// saved choice is what those read (State.Autologin, nil = on).
func cmdAutologin(c *Config, on bool) int {
	st, err := c.readState()
	if err != nil || st == nil {
		st = &State{User: c.User, SSHPort: c.SSHPort}
	}
	st.Autologin = &on
	if err := c.saveState(st); err != nil {
		fmt.Fprintln(os.Stderr, L("WSLe: saving the state failed:", "WSLe: salvataggio stato fallito:"), err)
		return 1
	}
	c.Autologin = on
	if on {
		fmt.Println(L("Console autologin: ON (saved). The Arch console logs in as "+c.User+" automatically, like WSL.",
			"Autologin console: ATTIVO (salvato). La console Arch entra automaticamente come "+c.User+", come WSL."))
		fmt.Println(L("Security note: anyone at this Windows console enters Arch as "+c.User+"; sudo still asks for the Arch password.",
			"Nota di sicurezza: chiunque a questa console Windows entra in Arch come "+c.User+"; sudo chiede comunque la password Arch."))
	} else {
		fmt.Println(L("Console autologin: OFF (saved). The Arch console will ask for the login.",
			"Autologin console: DISATTIVO (salvato). La console Arch chiederà il login."))
	}
	if c.installed() {
		fmt.Println(L("Apply it to the installed Arch with: wsle --fix (then restart Arch).",
			"Applicalo all'Arch installato con: wsle --fix (poi riavvia Arch)."))
	} else {
		fmt.Println(L("It will be applied when Arch is installed (wsle --install).",
			"Verrà applicato quando Arch sarà installato (wsle --install)."))
	}
	return 0
}

func cmdList(c *Config, verbose bool) int {
	names := listDistroNames(c)
	anyInstalled := false
	for _, n := range names {
		cfg, err := configForDistro(c, n)
		if err == nil && (cfg.installed() || fileExists(cfg.DiskPath)) {
			anyInstalled = true
		}
	}
	if !anyInstalled {
		fmt.Println(L("No distribution installed. Install Arch with: wsle --install", "Nessuna distribuzione installata. Installa Arch con: wsle --install"))
		return 0
	}
	if verbose {
		fmt.Printf("  %-16s %-12s %s\n", "NAME", "STATE", "VERSION")
		for _, n := range names {
			cfg, err := configForDistro(c, n)
			if err != nil {
				continue
			}
			marker := " "
			if n == distroName {
				marker = "*"
			}
			fmt.Printf("%s %-16s %-12s %s\n", marker, n, vmState(cfg), "WSLe "+wsleVersion+" (QEMU/qcow2)")
		}
	} else {
		fmt.Println(L("WSLe distributions:", "Distribuzioni WSLe:"))
		for _, n := range names {
			if n == distroName {
				fmt.Println(L("* Arch (default)", "* Arch (predefinita)"))
			} else {
				fmt.Println("  " + n)
			}
		}
	}
	return 0
}

func cmdStatus(c *Config, needsFix bool) int {
	cleanStalePids(c)
	fmt.Println(L("Default distribution: Arch", "Distribuzione predefinita: Arch"))
	fmt.Printf(L("Default version: WSLe %s\n", "Versione predefinita: WSLe %s\n"), wsleVersion)
	fmt.Printf(L("State: %s\n", "Stato: %s\n"), vmState(c))
	if pid := vmRunning(c); pid > 0 {
		fmt.Printf("PID QEMU: %d\n", pid)
	}
	q := findQemu()
	if q == "" {
		q = L("NOT found (wsle --install-qemu)", "NON trovato (wsle --install-qemu)")
	}
	fmt.Println("QEMU:", q)
	if iso := cachedIso(c); iso != "" {
		fmt.Println("ISO Arch:", iso)
	} else {
		fmt.Println(L("Arch ISO: not downloaded (first start or wsle --update)", "ISO Arch: non scaricata (primo avvio o wsle --update)"))
	}
	source, statePresent, stateInstalled, diskSize := installDetection(c)
	if diskSize > 0 {
		fmt.Printf(L("Disk: %s (%s, %d bytes, qcow2)\n", "Disco: %s (%s, %d byte, qcow2)\n"), c.DiskPath, humanGB(diskSize), diskSize)
	} else {
		fmt.Printf(L("Disk: %s (not created; wsle --install)\n", "Disco: %s (non creato; wsle --install)\n"), c.DiskPath)
	}
	fmt.Printf(L("Installed: %s\n", "Installato: %s\n"), map[bool]string{true: L("yes", "sì"), false: "no"}[c.installed()])
	if statePresent {
		fmt.Printf(L("State file: %s (present, installed=%v)\n", "File di stato: %s (presente, installed=%v)\n"), c.StatePath, stateInstalled)
	} else {
		fmt.Printf(L("State file: %s (missing)\n", "File di stato: %s (mancante)\n"), c.StatePath)
	}
	fmt.Printf(L("Install detection: %s\n", "Rilevamento installazione: %s\n"), detectionLabel(source))
	fmt.Printf(L("Console autologin: %s\n", "Autologin console: %s\n"), autologinLabel(c))
	fmt.Printf(L("Boot mode: %s\n", "Modalità avvio: %s\n"), bootModeLabel(c))
	fmt.Printf(L("GUI (WSLEG): %s\n", "Interfaccia grafica (WSLEG): %s\n"), guiLabel(c))
	if missing := missingInstallPieces(c); len(missing) > 0 {
		fmt.Printf(L("Missing: %s\n", "Manca: %s\n"), strings.Join(missing, ", "))
	}
	fmt.Printf(L("User: %s   RAM/CPU: %s/%d   SSH: 127.0.0.1:%d\n", "Utente: %s   RAM/CPU: %s/%d   SSH: 127.0.0.1:%d\n"), c.User, c.Memory, c.cpus(), c.SSHPort)
	fmt.Printf(L("Shared folder: %s (in Arch: ~/shared, 9P server 127.0.0.1:%d)\n", "Cartella shared: %s (in Arch: ~/shared, server 9P 127.0.0.1:%d)\n"), c.SharedDir, c.SharePort)
	if vmRunning(c) > 0 {
		switch guestSharedState(c) {
		case "mounted":
			fmt.Println(L("Shared mount in Arch: mounted (~/shared).", "Mount shared in Arch: montata (~/shared)."))
		case "not-mounted":
			fmt.Println(L("Shared mount in Arch: NOT mounted yet. The wsle-shared service retries by itself; check with: wsle -- systemctl status wsle-shared", "Mount shared in Arch: NON ancora montata. Il servizio wsle-shared riprova da solo; controlla con: wsle -- systemctl status wsle-shared"))
		default:
			fmt.Println(L("Shared mount in Arch: unknown (SSH not answering yet).", "Mount shared in Arch: sconosciuto (SSH non risponde ancora)."))
		}
	}
	fmt.Println(L("Data:", "Dati:"), c.DataDir)
	fmt.Printf(L("Data location: %s (%s)\n", "Posizione dati: %s (%s)\n"), c.DataDir, c.dataLocationLabel())
	if c.OtherDataDir != "" {
		fmt.Println(L("Note: another Arch disk exists at "+c.OtherDataDir+" (not in use).", "Nota: esiste un altro disco Arch in "+c.OtherDataDir+" (non in uso)."))
	}
	fmt.Printf(L("Language: %s (source: %s); guest locale %s, timezone %s\n", "Lingua: %s (sorgente: %s); locale guest %s, fuso %s\n"), currentLang, langSourceLabel(), currentGuestLocale().Locale, guestTimezone())
	fmt.Printf(L("Acceleration: %s; last boot used: %s\n", "Accelerazione: %s; ultimo boot: %s\n"), accelConfigured(c), lastAccelLabel(c))
	if needsFix {
		fmt.Println(L("Note: existing Arch installation detected. Run once: wsle --fix", "Nota: installazione Arch esistente rilevata. Applica una volta: wsle --fix"))
		fmt.Println(L("      (masks systemd-vconsole-setup: no more KDSKBMODE boot error; enables ~/shared, the SSH key and console autologin)", "      (maschera systemd-vconsole-setup: via l'errore KDSKBMODE al boot; attiva ~/shared, chiave SSH e autologin console)"))
	}
	return 0
}

// ensureRunning starts the VM in the background if it is off; it
// returns true if it started it (to decide shutdown after a command).
func ensureRunning(c *Config) (bool, error) {
	if vmRunning(c) > 0 {
		return false, nil
	}
	if !c.installed() {
		return false, fmt.Errorf(L("Arch is not installed. First: wsle --install", "Arch non installato. Prima: wsle --install"))
	}
	if _, err := requireQemu(c); err != nil {
		return false, err
	}
	// Silent like wsl.exe: no "starting in the background" message.
	if err := startDaemonDetached(c); err != nil {
		return false, err
	}
	return true, nil
}

func cmdShutdown(c *Config) int {
	pid := vmRunning(c)
	if pid == 0 {
		fmt.Println(L("Arch is already shut down.", "Arch è già spento."))
		return 0
	}
	// Re-sync the guest kernel for direct boot while SSH is up, so a
	// kernel updated in this session boots directly next time.
	if err := syncKernelFromGuest(c, "ssh"); err != nil {
		fmt.Println(L("WSLe: kernel sync before shutdown skipped:", "WSLe: sync kernel prima dello spegnimento saltata:"), err)
	}
	fmt.Println(L("WSLe: shutting Arch down cleanly (poweroff via SSH)...", "WSLe: spegnimento pulito di Arch (poweroff via SSH)..."))
	// poweroff by a wheel user is allowed by the installed polkit
	// rule; if SSH/key are missing, fall back to terminate.
	done := make(chan struct{})
	go func() {
		sshExec(c, []string{"poweroff"}, false)
		close(done)
	}()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if vmRunning(c) == 0 {
			fmt.Println(L("Arch shut down.", "Arch spento."))
			return 0
		}
		time.Sleep(500 * time.Millisecond)
	}
	fmt.Println(L("Clean shutdown did not finish within 60s (SSH/key missing? wsle --fix sets them up).", "Spegnimento pulito non riuscito entro 60s (SSH/chiave mancanti? wsle --fix li sistema)."))
	fmt.Println(L("Forcing stop. Next time use poweroff in Arch, or run wsle --fix first.", "Fermo forzato. La prossima volta usa poweroff in Arch o wsle --fix prima."))
	return cmdTerminate(c)
}

func cmdTerminate(c *Config) int {
	pid := vmRunning(c)
	if pid == 0 {
		fmt.Println(L("Arch does not appear to be running.", "Arch non risulta in esecuzione."))
		os.Remove(c.PidPath)
		return 0
	}
	if err := killProcess(pid); err != nil {
		fmt.Fprintln(os.Stderr, L("WSLe: could not stop QEMU:", "WSLe: impossibile fermare QEMU:"), err)
		return 1
	}
	for i := 0; i < 50 && processAlive(pid); i++ {
		time.Sleep(200 * time.Millisecond)
	}
	os.Remove(c.PidPath)
	if dpid := readPidFile(c.DaemonPid); dpid > 0 && processAlive(dpid) {
		// The daemon exits on its own when QEMU dies; give it a moment.
		for i := 0; i < 25 && processAlive(dpid); i++ {
			time.Sleep(200 * time.Millisecond)
		}
	}
	fmt.Println(L("Arch stopped. (Forced stop: next time use poweroff in Arch or wsle --shutdown.)", "Arch fermato. (Stop forzato: la prossima volta usa poweroff in Arch o wsle --shutdown.)"))
	return 0
}

func cmdUnregister(c *Config, purgeIso bool) int {
	if vmRunning(c) > 0 {
		fmt.Println(L("Arch is running: first wsle --shutdown", "Arch è in esecuzione: prima wsle --shutdown"))
		return 1
	}
	fmt.Println(L("WARNING: this deletes the WSLe persistent disk and Arch installation.", "ATTENZIONE: cancello disco persistente e installazione Arch di WSLe."))
	fmt.Printf(L("Will be removed: %s, snapshots and the state. The cached Arch ISO always stays (reinstall without re-downloading) and so does the shared folder.\n", "Verranno rimossi: %s, snapshot e stato. La ISO Arch in cache resta sempre (reinstallazione senza re-download), come la cartella shared.\n"), c.DiskPath)
	if !confirmIs(promptLine(L("Type ", "Scrivi ")+confirmWord("DELETE", "ELIMINA")+L(" to confirm: ", " per confermare: ")), "DELETE", "ELIMINA") {
		fmt.Println(L("Cancelled.", "Annullato."))
		return 1
	}
	for _, p := range []string{c.DiskPath, c.StatePath, c.PidPath, c.DaemonPid} {
		os.Remove(p)
	}
	invalidateInstalledKernel(c)
	fmt.Println(L("Arch removed. The cached ISO was kept: wsle --install to start over without re-downloading.", "Arch rimosso. ISO in cache conservata: wsle --install per ripartire senza re-download."))
	if purgeIso {
		return cmdCleanCache(c)
	}
	return 0
}

func cmdShared(c *Config, o *options) int {
	chosen := o.sharedArg
	if chosen == "" {
		// Native Windows folder-picker dialog.
		var err error
		chosen, err = chooseFolderDialog(c.SharedDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		if chosen == "" {
			fmt.Println(L("Selection cancelled. Current shared folder:", "Scelta annullata. Cartella shared attuale:"), c.SharedDir)
			return 0
		}
	}
	abs, err := filepath.Abs(chosen)
	if err != nil {
		abs = chosen
	}
	if err := validateSharedDir(abs); err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		return 1
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, L("WSLe: could not create the shared folder:", "WSLe: cartella shared non creabile:"), err)
		return 1
	}
	c.SharedDir = abs
	// Save to the state (creating it if needed, without touching installed).
	st, err := c.readState()
	if err != nil || st == nil {
		st = &State{User: c.User, SSHPort: c.SSHPort}
	}
	st.SharedDir = abs
	st.SharePort = c.SharePort
	if err := c.saveState(st); err != nil {
		fmt.Fprintln(os.Stderr, L("WSLe: saving the state failed:", "WSLe: salvataggio stato fallito:"), err)
		return 1
	}
	fmt.Println(L("Shared folder:", "Cartella shared:"), abs)
	fmt.Println(L("In Arch you will find it as ~/shared (and /mnt/shared) when the VM is started by wsle.", "In Arch la trovi come ~/shared (e /mnt/shared) quando la VM è accesa da wsle."))
	if vmRunning(c) > 0 {
		fmt.Println(L("Note: Arch is already running with the old folder: wsle --shutdown and restart to apply the new one.", "Nota: Arch è già acceso con la vecchia cartella: wsle --shutdown e riavvia per applicarla."))
	}
	return 0
}

func cmdFix(c *Config) (int, error) {
	if !c.installed() {
		return 1, fmt.Errorf(L("Arch is not installed: wsle --install installs it already with the fixes, shared folder and SSH key", "Arch non installato: wsle --install lo installa già con fix, shared e chiave SSH"))
	}
	pubKey, err := ensureSSHKey(c)
	if err != nil {
		return 1, err
	}
	started, err := ensureRunning(c)
	if err != nil {
		return 1, err
	}
	fmt.Println(L("WSLe: waiting for SSH in Arch...", "WSLe: attendo SSH in Arch..."))
	if err := waitSSH(c, 180*time.Second); err != nil {
		return 1, err
	}
	fmt.Println(L("Applying the fix inside Arch (it may ask for the SSH and sudo passwords: they are your Arch ones).", "Applico il fix dentro Arch (può chiedere la password SSH e quella sudo: sono le tue di Arch)."))
	fmt.Println(L("No commands to paste: the script travels over SSH.", "Nessun comando da incollare: lo script viaggia via SSH."))
	code, err := sshRunScript(c, guestFixScript(c, pubKey))
	if err != nil {
		return 1, err
	}
	if code != 0 {
		return code, fmt.Errorf(L("fix did not complete (code %d): check the passwords and retry wsle --fix", "fix non completato (codice %d): controlla password e riprova wsle --fix"), code)
	}
	// Extract the guest kernel for direct boot (skipping SeaBIOS/GRUB):
	// the fix script copied it to the shared folder as root; import
	// that verified copy first, SSH extraction as the fallback.
	importSharedKernel(c)
	if err := syncKernelFromGuest(c, "fix"); err != nil {
		fmt.Println(L("WSLe: warning: kernel extraction for direct boot failed:", "WSLe: avviso: estrazione kernel per boot diretto fallita:"), err)
		fmt.Println(L("      Arch will boot via BIOS/GRUB until the next successful wsle --fix.", "      Arch partirà via BIOS/GRUB fino al prossimo wsle --fix riuscito."))
	}
	if st, err := c.readState(); err == nil && st != nil {
		st.FixApplied = true
		st.GuestLocale = currentGuestLocale().Locale
		st.GuestTimezone = guestTimezone()
		st.SharedDir = c.SharedDir
		st.SharePort = c.SharePort
		c.saveState(st)
	}
	fmt.Println(L("Fix complete. At the next boot, no more \"KDSKBMODE: Inappropriate ioctl\" / \"Couldn't open /dev/console\",", "Fix completato. Al prossimo boot niente più \"KDSKBMODE: Inappropriate ioctl\" / \"Couldn't open /dev/console\","))
	fmt.Printf(L("and ~/shared points to %s\n", "e ~/shared punta a %s\n"), c.SharedDir)
	if started {
		fmt.Println(L("Leaving Arch running: try it now with  wsle -- ls ~/shared  or shut it down with wsle --shutdown", "Lascio Arch acceso: prova subito con  wsle -- ls ~/shared  oppure spegni con wsle --shutdown"))
	}
	return 0, nil
}

func cmdDoctor(c *Config, needsFix bool) int {
	cleanStalePids(c)
	ok, warn, fail := 0, 0, 0
	line := func(level, text string) {
		switch level {
		case "OK":
			ok++
			fmt.Println("  [OK]  ", text)
		case "WARN":
			warn++
			fmt.Println("  [!]   ", text)
		default:
			fail++
			fmt.Println("  [X]   ", text)
		}
	}
	fmt.Printf(L("WSLe %s - pre-flight check (Doctor)\n", "WSLe %s - controllo pre-volo (Doctor)\n"), wsleVersion)
	fmt.Println(L("No start, no download, no changes: checks only.", "Nessun avvio, nessun download, nessuna modifica: solo controlli."))
	fmt.Println()
	if runtime.GOOS == "windows" {
		if runtime.GOARCH == "amd64" {
			line("OK", L("System: Windows 64 bit", "Sistema: Windows 64 bit"))
		} else {
			line("FAIL", L("WSLe requires 64-bit Windows (amd64).", "WSLe richiede Windows 64 bit (amd64)."))
		}
	} else {
		line("FAIL", L("This is not Windows: wsle.exe is made for Windows (the WHPX/dialog checks do not apply here).", "Questo non è Windows: wsle.exe è pensato per Windows (qui i controlli WHPX/dialog non valgono)."))
	}
	q := findQemu()
	if q != "" {
		ver := ""
		if out, err := runCapture(q, "--version"); err == nil {
			ver = strings.Split(strings.TrimSpace(out), "\n")[0]
		}
		line("OK", fmt.Sprintf(L("QEMU found: %s (%s)", "QEMU trovato: %s (%s)"), q, ver))
		if img := findQemuImg(q); img != "" {
			line("OK", L("qemu-img found: ", "qemu-img trovato: ")+img)
		} else {
			line("FAIL", L("qemu-img missing next to QEMU: reinstall QEMU (wsle --install-qemu).", "qemu-img mancante accanto a QEMU: reinstalla QEMU (wsle --install-qemu)."))
		}
		if runtime.GOOS == "windows" && !c.ForceTCG {
			if out, err := runCapture(q, "-accel", "help"); err == nil {
				if strings.Contains(out, "whpx") {
					line("OK", L("QEMU binary includes WHPX (available in QEMU is not proof it is used: see Performance below).", "Il binario QEMU include WHPX (disponibile in QEMU non prova che venga usato: vedi Prestazioni sotto)."))
				} else {
					line("WARN", L("QEMU does not list WHPX: Arch will run in TCG (slow).", "QEMU non elenca WHPX: Arch partirà in TCG (lento)."))
				}
			}
		}
	} else {
		line("FAIL", L("QEMU not found. Install it with: wsle --install-qemu", "QEMU non trovato. Installalo con: wsle --install-qemu"))
	}
	if c.ForceTCG {
		line("WARN", L("You passed --tcg: forced software emulation, no WHPX.", "Hai passato --tcg: emulazione software forzata, niente WHPX."))
	}
	logical := runtime.NumCPU()
	half := logical / 2
	if half < 1 {
		half = 1
	}
	if c.cpus() > 4 || c.cpus() > half {
		line("WARN", fmt.Sprintf(L("CPU: %d logical on this PC, %d vCPUs assigned to Arch: oversubscription. More vCPUs than half the cores (or than 4) usually make WHPX slower, because every vCPU thread competes with Windows for scheduling. Try --cpus 4 (or fewer).", "CPU: %d logiche sul PC, %d vCPU assegnate ad Arch: sovrasottoscrizione. Più vCPU di metà dei core (o di 4) di solito rallentano WHPX, perché ogni thread vCPU compete con Windows per lo scheduling. Prova --cpus 4 (o meno)."), logical, c.cpus()))
	} else {
		line("OK", fmt.Sprintf(L("CPU: %d logical on this PC, %d vCPUs assigned to Arch (default: half the cores, max 4).", "CPU: %d logiche sul PC, %d vCPU assegnate ad Arch (default: metà dei core, max 4)."), logical, c.cpus()))
	}
	memBytes := parseSize(c.Memory)
	if memBytes == 0 {
		line("FAIL", fmt.Sprintf(L("Invalid RAM: --memory %q (use e.g. 2G, 4G, 8192M).", "RAM non valida: --memory %q (usa es. 2G, 4G, 8192M)."), c.Memory))
	} else if total := totalRAM(); total > 0 && memBytes > total*3/4 {
		line("WARN", fmt.Sprintf(L("RAM: you assign %s of %s total: Windows may start swapping.", "RAM: assegni %s su %s totali: Windows potrebbe andare in swap."), humanGB(memBytes), humanGB(total)))
	} else {
		line("OK", fmt.Sprintf(L("RAM: %s assigned to Arch.", "RAM: %s assegnati ad Arch."), humanGB(memBytes)))
	}
	if free := freeSpace(c.DataDir); free > 0 {
		if free < 3*1024*1024*1024 {
			line("FAIL", fmt.Sprintf(L("Free space: %s. You need ~1.2 GB for the ISO + the qcow2 disk.", "Spazio libero: %s. Servono ~1,2 GB ISO + disco qcow2."), humanGB(free)))
		} else {
			line("OK", fmt.Sprintf(L("Free space: %s (ISO ~1.2 GB, qcow2 disk up to %s).", "Spazio libero: %s (ISO ~1,2 GB, disco qcow2 fino a %s)."), humanGB(free), c.DiskSize))
		}
	}
	// Is the SSH port free, or held by our own VM?
	if vmRunning(c) > 0 {
		line("OK", fmt.Sprintf(L("Arch running (PID %d), SSH 127.0.0.1:%d.", "Arch in esecuzione (PID %d), SSH 127.0.0.1:%d."), vmRunning(c), c.SSHPort))
	} else if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", c.SSHPort)); err == nil {
		ln.Close()
		line("OK", fmt.Sprintf(L("SSH port 127.0.0.1:%d is free.", "Porta SSH 127.0.0.1:%d libera."), c.SSHPort))
	} else {
		line("WARN", fmt.Sprintf(L("Port 127.0.0.1:%d is busy: use --ssh-port 2223 or close whatever holds it.", "Porta 127.0.0.1:%d occupata: usa --ssh-port 2223 o chiudi chi la occupa."), c.SSHPort))
	}
	if _, err := findSSH(); err == nil {
		line("OK", L("SSH client present (for wsle -- command and --fix).", "Client SSH presente (per wsle -- comando e --fix)."))
	} else {
		line("WARN", L("SSH client missing: install the OpenSSH Client from Windows optional features.", "Client SSH mancante: installa Client OpenSSH dalle funzionalità facoltative Windows."))
	}
	if iso := cachedIso(c); iso != "" {
		line("OK", L("Arch ISO cached: ", "ISO Arch in cache: ")+filepath.Base(iso))
	} else {
		fmt.Println(L("  [info] Arch ISO not downloaded yet: the first start downloads it (~1.2 GB) and verifies its SHA256.", "  [info] ISO Arch non ancora scaricata: il primo avvio la scarica (~1,2 GB) e ne verifica la SHA256."))
	}
	source, statePresent, stateInstalled, diskSize := installDetection(c)
	if statePresent {
		line("OK", fmt.Sprintf(L("State file: %s (installed=%v).", "File di stato: %s (installed=%v)."), c.StatePath, stateInstalled))
	} else {
		fmt.Println(L("  [info] State file missing: "+c.StatePath, "  [info] File di stato mancante: "+c.StatePath))
	}
	switch source {
	case "state":
		line("OK", fmt.Sprintf(L("Arch installed (detected from the state file; disk %s, %d bytes): wsle starts it directly.", "Arch installato (rilevato dal file di stato; disco %s, %d byte): wsle lo avvia diretto."), humanGB(diskSize), diskSize))
	case "adopted-by-size":
		line("OK", fmt.Sprintf(L("Arch installed (adopted by disk size: %s, %d bytes): wsle starts it directly; do not reinstall over it.", "Arch installato (adottato per dimensione disco: %s, %d byte): wsle lo avvia diretto; non reinstallarci sopra."), humanGB(diskSize), diskSize))
	default:
		if diskSize > 0 {
			fmt.Println(L("  [info] Disk present ("+humanGB(diskSize)+") but no installed system detected: wsle --install to install.", "  [info] Disco presente ("+humanGB(diskSize)+") ma nessun sistema installato rilevato: wsle --install per installare."))
		} else {
			fmt.Println(L("  [info] No disk: wsle boots the live system, wsle --install installs.", "  [info] Nessun disco: wsle parte live, wsle --install installa."))
		}
	}
	if missing := missingInstallPieces(c); len(missing) > 0 {
		line("WARN", L("Missing for an installed Arch: ", "Manca per un Arch installato: ")+strings.Join(missing, ", ")+".")
	}
	line("OK", L("Console autologin: ", "Autologin console: ")+autologinLabel(c)+L(" (applied by wsle --fix / at install).", " (applicato da wsle --fix / all'installazione)."))
	fmt.Println(L("  [info] GUI (WSLEG): ", "  [info] Interfaccia grafica (WSLEG): ") + guiLabel(c) + L(". Guest packages (cage, xorg-xwayland, foot, mesa, seatd) are installed on the first wsle --gui run.", ". I pacchetti guest (cage, xorg-xwayland, foot, mesa, seatd) si installano alla prima esecuzione di wsle --gui."))
	if c.installed() {
		if c.bootModeEffective() == "bios" {
			fmt.Println(L("  [info] Boot mode: bios (SeaBIOS + GRUB). Direct kernel boot: wsle --config boot=kernel", "  [info] Modalità avvio: bios (SeaBIOS + GRUB). Boot diretto da kernel: wsle --config boot=kernel"))
		} else if _, meta, reason := verifyInstalledKernel(c); reason == "" {
			line("OK", fmt.Sprintf(L("Boot mode: kernel direct (%s, root UUID %s), skipping SeaBIOS/GRUB.", "Modalità avvio: kernel diretto (%s, UUID root %s), salto SeaBIOS/GRUB."), meta.KernelVersion, meta.RootUUID))
		} else {
			line("WARN", L("Boot mode: kernel direct configured but BIOS fallback will be used: ", "Modalità avvio: kernel diretto configurato ma verrà usato il fallback BIOS: ")+reason)
		}
	}
	if err := os.MkdirAll(c.SharedDir, 0o755); err == nil {
		line("OK", fmt.Sprintf(L("Shared folder: %s (in Arch ~/shared via 9P 127.0.0.1:%d).", "Cartella shared: %s (in Arch ~/shared via 9P 127.0.0.1:%d)."), c.SharedDir, c.SharePort))
		if vmRunning(c) > 0 {
			if sharedServerReachable(c) {
				line("OK", L("Shared 9P server listening on loopback while the VM runs.", "Server shared 9P in ascolto su loopback mentre la VM gira."))
			} else {
				line("WARN", fmt.Sprintf(L("Shared 9P server NOT listening on 127.0.0.1:%d while the VM runs: ~/shared cannot mount. Restart the VM (wsle --shutdown, then wsle) or change port with --shared-port.", "Server shared 9P NON in ascolto su 127.0.0.1:%d mentre la VM gira: ~/shared non può montarsi. Riavvia la VM (wsle --shutdown, poi wsle) o cambia porta con --shared-port."), c.SharePort))
			}
			switch guestSharedState(c) {
			case "mounted":
				line("OK", L("Shared mount in Arch: ~/shared mounted.", "Mount shared in Arch: ~/shared montata."))
			case "not-mounted":
				line("WARN", L("Shared mount in Arch: NOT mounted. wsle-shared retries by itself; inspect with: wsle -- systemctl status wsle-shared  and  wsle -- journalctl -u wsle-shared -n 20. If it persists: wsle --fix.", "Mount shared in Arch: NON montata. wsle-shared riprova da solo; ispeziona con: wsle -- systemctl status wsle-shared  e  wsle -- journalctl -u wsle-shared -n 20. Se persiste: wsle --fix."))
			default:
				fmt.Println(L("  [info] Shared mount in Arch: unknown (SSH not answering yet).", "  [info] Mount shared in Arch: sconosciuto (SSH non risponde ancora)."))
			}
		} else if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", c.SharePort)); err == nil {
			ln.Close()
			line("OK", fmt.Sprintf(L("Shared port 127.0.0.1:%d free for the next start.", "Porta shared 127.0.0.1:%d libera per il prossimo avvio."), c.SharePort))
		} else {
			line("WARN", fmt.Sprintf(L("Shared port 127.0.0.1:%d is in use by another program: ~/shared will fail to mount. Close it or use --shared-port with a free port.", "Porta shared 127.0.0.1:%d occupata da un altro programma: ~/shared non si monterà. Chiudilo o usa --shared-port con una porta libera."), c.SharePort))
		}
	} else {
		line("WARN", L("Shared folder cannot be created: ", "Cartella shared non creabile: ")+c.SharedDir+L(" (change it with wsle --shared)", " (cambiala con wsle --shared)"))
	}
	if w, h := consoleSize(); w > 0 && (w < 100 || h < 30) {
		line("WARN", fmt.Sprintf(L("Console window %dx%d: for Arch, enlarge it to at least 100x30.", "Finestra console %dx%d: per Arch ingrandiscila ad almeno 100x30."), w, h))
	} else if w > 0 {
		line("OK", fmt.Sprintf(L("Console window %dx%d.", "Finestra console %dx%d."), w, h))
	}
	if needsFix {
		line("WARN", L("Guest fix due: run wsle --fix once (vconsole KDSKBMODE, ~/shared, SSH key, console autologin).", "Fix guest da applicare: esegui una volta wsle --fix (vconsole KDSKBMODE, ~/shared, chiave SSH, autologin console)."))
	}
	line("OK", fmt.Sprintf(L("Language: %s (source: %s); guest follows with %s, timezone %s.", "Lingua: %s (sorgente: %s); il guest segue con %s, fuso %s."), currentLang, langSourceLabel(), currentGuestLocale().Locale, guestTimezone()))
	if st, err := c.readState(); err == nil && st != nil && c.installed() && st.GuestLocale != "" && st.GuestLocale != currentGuestLocale().Locale {
		line("WARN", fmt.Sprintf(L("Guest locale is still %s: run wsle --fix to switch Arch to %s.", "La locale guest è ancora %s: esegui wsle --fix per passare Arch a %s."), st.GuestLocale, currentGuestLocale().Locale))
	}

	// Clipboard proxy diagnosis: native copy/paste must never eat
	// Enter or Ctrl+C. Report the proxy log and any Windows
	// Terminal Ctrl+C binding that would steal the interrupt.
	if ev := lastClipboardProxyEvent(c); ev != "" {
		fmt.Println(L("  [info] Clipboard proxy log: "+clipboardProxyLogPath(c)+" (last: "+ev+")",
			"  [info] Log proxy clipboard: "+clipboardProxyLogPath(c)+" (ultimo: "+ev+")"))
	} else {
		fmt.Println(L("  [info] Clipboard proxy log: "+clipboardProxyLogPath(c)+" (no paste events yet)",
			"  [info] Log proxy clipboard: "+clipboardProxyLogPath(c)+" (nessun evento paste ancora)"))
	}
	if runtime.GOOS == "windows" {
		checked := false
		for _, path := range terminalSettingsCandidates(os.Getenv("LOCALAPPDATA")) {
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			checked = true
			copySel, pasteV, ctrlC, derr := terminalClipboardDiagnosis(data)
			if derr != nil {
				line("WARN", L("Windows Terminal settings unreadable ("+path+"): copy/paste bindings not verified.",
					"Impostazioni Windows Terminal illeggibili ("+path+"): binding copia/incolla non verificati."))
				continue
			}
			if ctrlC {
				line("WARN", L("Windows Terminal binds Ctrl+C ("+path+"): it will copy instead of interrupting Arch. Re-run WSLeSetup.exe (or wsle.exe as administrator) to remove that binding; copy is selection or Ctrl+Shift+C.",
					"Windows Terminal ha un binding su Ctrl+C ("+path+"): copierà invece di interrompere Arch. Riesegui WSLeSetup.exe (o wsle.exe come amministratore) per rimuoverlo; si copia con la selezione o Ctrl+Shift+C."))
			} else if copySel && pasteV {
				line("OK", L("Windows Terminal copy/paste: copyOnSelect on, Ctrl+V pastes, Ctrl+C interrupts (no Ctrl+C binding).",
					"Copia/incolla Windows Terminal: copyOnSelect attivo, Ctrl+V incolla, Ctrl+C interrompe (nessun binding Ctrl+C)."))
			} else {
				line("WARN", L("Windows Terminal copy/paste not fully set (copyOnSelect/Ctrl+V): re-run WSLeSetup.exe to apply native copy/paste.",
					"Copia/incolla Windows Terminal non completo (copyOnSelect/Ctrl+V): riesegui WSLeSetup.exe per applicare copia/incolla nativi."))
			}
		}
		if !checked {
			fmt.Println(L("  [info] Windows Terminal settings.json not found: native copy/paste bindings not verified (WSLeSetup.exe applies them).",
				"  [info] settings.json di Windows Terminal non trovato: binding copia/incolla nativi non verificati (li applica WSLeSetup.exe)."))
		}
	}
	// Performance section: acceleration truth + concrete suggestions.
	fmt.Println()
	fmt.Println(L("Performance:", "Prestazioni:"))
	if c.ForceTCG {
		line("WARN", L("Acceleration: TCG software emulation forced by --tcg (slow). Remove --tcg to use WHPX.", "Accelerazione: emulazione software TCG forzata da --tcg (lenta). Togli --tcg per usare WHPX."))
	} else if runtime.GOOS == "windows" {
		if q != "" {
			if out, err := runCapture(q, "-accel", "help"); err == nil {
				if strings.Contains(out, "whpx") {
					line("OK", L("Acceleration: WHPX is available in the QEMU binary.", "Accelerazione: WHPX è disponibile nel binario QEMU."))
				} else {
					line("WARN", L("Acceleration: this QEMU build has no WHPX, so Arch falls back to TCG (slow). Reinstall QEMU with wsle --install-qemu.", "Accelerazione: questa build QEMU non ha WHPX, quindi Arch ripiega su TCG (lento). Reinstalla QEMU con wsle --install-qemu."))
				}
			}
		}
		if hypervisorPlatformDLL() {
			line("OK", L("Windows Hypervisor Platform: WinHvPlatform.dll present (feature likely enabled; the exact feature state needs admin to query).", "Windows Hypervisor Platform: WinHvPlatform.dll presente (funzionalità probabilmente attiva; lo stato esatto richiede admin per essere letto)."))
		} else {
			line("WARN", L("Windows Hypervisor Platform: WinHvPlatform.dll NOT found, so the feature is likely disabled and WHPX cannot run (TCG fallback, slow). Enable \"Windows Hypervisor Platform\" in Windows features (optionalfeatures) and reboot.", "Windows Hypervisor Platform: WinHvPlatform.dll NON trovata, quindi la funzionalità è probabilmente disattiva e WHPX non può partire (fallback TCG, lento). Abilita \"Windows Hypervisor Platform\" nelle funzionalità Windows (optionalfeatures) e riavvia."))
		}
	} else {
		fmt.Println(L("  [info] Acceleration: WHPX is Windows-only; on this system Arch would use KVM/TCG.", "  [info] Accelerazione: WHPX è solo Windows; su questo sistema Arch userebbe KVM/TCG."))
	}
	lastAccel := lastAccelLabel(c)
	if strings.HasPrefix(lastAccel, "tcg") {
		line("WARN", L("Last boot actually used: ", "Ultimo boot effettivo: ")+lastAccel+L(". That is the slow path: see the WHPX checks above.", ". È il percorso lento: vedi i controlli WHPX qui sopra."))
	} else {
		fmt.Println(L("  [info] Last boot actually used: ", "  [info] Ultimo boot effettivo: ") + lastAccel + ".")
	}
	if total := totalRAM(); total > 0 && memBytes > 0 {
		fmt.Println(L("  [info] RAM: ", "  [info] RAM: ") + fmt.Sprintf(L("%s assigned to Arch of %s on this PC. Leaving Windows at least half is usually fastest.", "%s assegnati ad Arch su %s di questo PC. Lasciare a Windows almeno metà è di solito la scelta più veloce."), humanGB(memBytes), humanGB(total)))
	}
	fmt.Println(L("  [info] Disk: keep the qcow2 on an SSD if you can (WSLe cannot tell SSD from HDD here). As a suggestion only, excluding the data folder from antivirus realtime scanning can help a lot: "+c.DataDir,
		"  [info] Disco: tieni il qcow2 su un SSD se puoi (WSLe qui non distingue SSD da HDD). Come semplice suggerimento, escludere la cartella dati dalla scansione realtime dell'antivirus può aiutare molto: "+c.DataDir))
	fmt.Println(L("  [info] Shared folder: ~/shared goes over 9P on loopback, slower than the Arch disk for many small files: build inside Arch (~/), not in ~/shared.",
		"  [info] Cartella shared: ~/shared passa via 9P su loopback, più lenta del disco Arch per tanti file piccoli: compila dentro Arch (~/), non in ~/shared."))
	fmt.Println()
	fmt.Printf(L("Result: %d OK, %d warnings, %d blockers.\n", "Esito: %d OK, %d avvisi, %d blocchi.\n"), ok, warn, fail)
	if fail > 0 {
		fmt.Println(L("Fix the [X] blockers, then run wsle --doctor again", "Risolvi i blocchi [X], poi rilancia wsle --doctor"))
		return 1
	}
	fmt.Println(L("You can start: wsle  (Arch shell)  or  wsle --install  (if not installed).", "Puoi partire: wsle  (shell Arch)  oppure  wsle --install  (se non installato)."))
	return 0
}

func runCapture(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	out, err := cmd.Output()
	return string(out), err
}
func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	c := loadConfig()
	applyDaemonEnv(c)
	if len(args) > 0 && args[0] == "__daemon" {
		return runDaemon(c)
	}
	initLang(c)
	// Internal: WSLeSetup.exe extracts the payload and calls this
	// (already elevated via its UAC manifest, already confirmed in
	// Setup) to install/update the Windows component.
	if len(args) == 1 && args[0] == "--setup-install" {
		return installWindowsComponent(c)
	}
	needsFix := c.migrate()
	o, err := parseArgs(c, args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		return 1
	}
	// --lang: set and persist first (confirmation in the new
	// language). Alone it exits; combined with another action or a
	// command, execution continues in the new language.
	if o.lang != "" {
		if code, err := setLang(c, o.lang); err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			if code == 0 {
				code = 1
			}
			return code
		}
	}
	// Elevated launch: make sure the wsle.exe folder is in the
	// system PATH. With no arguments (e.g. double-clicked as
	// administrator) do not boot Arch by surprise: set up the PATH,
	// show status, and keep the window readable.
	if isElevated() && len(args) == 0 {
		// Elevated double-click / no arguments: offer installing
		// WSLe as a Windows component (System32) when it is not
		// there yet, then show status. Never boot Arch as admin,
		// and never add a Downloads folder to the system PATH.
		offerComponentInstall(c)
		fmt.Println(L("Running as administrator: WSLe does not start Arch. Run wsle without administrator rights to start Arch, or wsle --help for all commands.", "Esecuzione come amministratore: WSLe non avvia Arch. Esegui wsle senza diritti di amministratore per avviare Arch, oppure wsle --help per tutti i comandi."))
		fmt.Println()
		cmdStatus(c, needsFix)
		if isTerminal(os.Stdin) {
			promptLine(L("Press Enter to close...", "Premi Invio per chiudere..."))
		}
		return 0
	}
	if o.action == "lang" && len(o.command) == 0 {
		return 0
	}
	if o.distro != "" && o.distro != distroName {
		// Save explicit CLI overrides before applying the distro.
		mem, cpus, sshP, shareP := c.Memory, c.Cpus, c.SSHPort, c.SharePort
		if err := applyDistro(c, o.distro); err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		_ = mem
		_ = cpus
		_ = sshP
		_ = shareP
	} else {
		c.Distro = distroName
	}
	if o.distro != "" && o.distro != distroName {
		// Adoption/BOM repair for the selected distro's own paths.
		if c.migrate() {
			needsFix = true
		}
	}
	cleanStalePids(c)
	// --autologin/--no-autologin: persist first; alone it exits,
	// combined with another action or a command, execution continues.
	if o.autologin != nil {
		if code := cmdAutologin(c, *o.autologin); code != 0 {
			return code
		}
		if o.action == "autologin" && len(o.command) == 0 {
			return 0
		}
	}

	switch o.action {
	case "help":
		printHelp(c)
		return 0
	case "version":
		fmt.Printf(L("WSLe %s (WSL Enhanced)\n", "WSLe %s (WSL Enhanced)\n"), wsleVersion)
		return 0
	case "list":
		return cmdList(c, o.verbose)
	case "status":
		return cmdStatus(c, needsFix)
	case "doctor":
		return cmdDoctor(c, needsFix)
	case "install-qemu":
		code, err := installQemu(c)
		if err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		return code
	case "shared":
		return cmdShared(c, o)
	case "clipboard":
		code, err := cmdClipboard(c, o.sharedArg)
		if err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		return code
	case "shutdown":
		return cmdShutdown(c)
	case "terminate":
		return cmdTerminate(c)
	case "unregister":
		return cmdUnregister(c, o.purgeIso)
	case "update":
		if _, err := ensureIso(c, true); err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		return 0
	case "fix":
		code, err := cmdFix(c)
		if err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			if code == 0 {
				code = 1
			}
			return code
		}
		return code
	case "gui":
		return cmdGui(c, o.subArgs)
	case "start":
		if vmRunning(c) > 0 {
			fmt.Println(L("Arch is already running.", "Arch è già in esecuzione."))
			return 0
		}
		if _, err := ensureRunning(c); err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		if err := waitSSH(c, 180*time.Second); err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		return 0
	case "install":
		if c.installed() && o.force {
			fmt.Println(L("WARNING: --force reinstalls from scratch and DELETES the current disk, which contains an installed Arch ("+humanGB(diskRealSize(c))+"): "+c.DiskPath,
				"ATTENZIONE: --force reinstalla da zero e CANCELLA il disco attuale, che contiene un Arch installato ("+humanGB(diskRealSize(c))+"): "+c.DiskPath))
			fmt.Println(L("If Arch only seemed missing, cancel and check wsle --status / wsle --doctor instead.", "Se Arch sembrava solo mancante, annulla e controlla invece wsle --status / wsle --doctor."))
		}
		if c.installed() && !o.force {
			fmt.Println(L("Arch is already installed (disk:", "Arch è già installato (disco:"), c.DiskPath+").")
			if source, _, _, _ := installDetection(c); source == "adopted-by-size" {
				fmt.Println(L("It was adopted from the existing disk (state repaired): no reinstall needed, and reinstalling would delete it.", "È stato adottato dal disco esistente (stato riparato): nessuna reinstallazione serve, e reinstallare lo cancellerebbe."))
			}
			fmt.Println(L("Start it with wsle, or reinstall from scratch with wsle --install --force (deletes the disk).", "Avvialo con wsle, oppure reinstalla da zero con wsle --install --force (cancella il disco)."))
			if needsFix {
				fmt.Println(L("Note: existing Arch installation: run wsle --fix once.", "Nota: installazione Arch esistente: esegui una volta wsle --fix."))
			}
			return 0
		}
		qemuPath, err := requireQemu(c)
		if err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		if c.DryRun {
			iso := cachedIso(c)
			if iso == "" {
				iso = filepath.Join(c.IsoDir, "archlinux-2026.12.01-x86_64.iso")
			}
			bf := &bootFiles{Kernel: filepath.Join(c.BootDir, "vmlinuz-linux"), Initrd: filepath.Join(c.BootDir, "initramfs-linux.img")}
			fmt.Println(L("WSLe dry-run (install): no questions, no server, no start.", "WSLe dry-run (install): nessuna domanda, nessun server, nessun avvio."))
			code, err := runVMForeground(c, qemuPath, modeInstall, iso, bf, "http://10.0.2.2:PORT/t/TOKEN/bootstrap.sh")
			if err != nil {
				fmt.Fprintln(os.Stderr, "WSLe:", err)
				return 1
			}
			return code
		}
		code, err := automaticInstall(c, qemuPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		if code != 0 {
			return code
		}
		fmt.Printf(L("Starting Arch right away from the installed disk: log in as '%s' with the password you just chose.\n", "Avvio subito Arch dal disco installato: login '%s' con la password appena scelta.\n"), c.User)
		fmt.Println(L("Inside Arch, poweroff to exit. ~/shared is the shared Windows folder.", "Dentro Arch, poweroff per uscire. ~/shared è la cartella Windows condivisa."))
		fmt.Println(L("Tip: wsle --setup-path to use wsle from any new terminal.", "Consiglio: wsle --setup-path per usare wsle da qualsiasi nuovo terminale."))
		code, err = runVMForeground(c, qemuPath, modeInstalled, "", nil, "")
		if err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		return code

	case "snapshot":
		return cmdSnapshot(c, o)
	case "rollback":
		code, err := snapshotRollback(c)
		return reportCode(code, err)
	case "clone":
		if len(o.subArgs) != 2 {
			fmt.Fprintln(os.Stderr, L("Usage: wsle --clone Arch Arch2", "Uso: wsle --clone Arch Arch2"))
			return 1
		}
		code, err := cloneDistro(c, o.subArgs[0], o.subArgs[1])
		return reportCode(code, err)
	case "export":
		if len(o.subArgs) != 2 {
			fmt.Fprintln(os.Stderr, L("Usage: wsle --export Arch file.qcow2|file.tar", "Uso: wsle --export Arch file.qcow2|file.tar"))
			return 1
		}
		code, err := exportDistro(c, o.subArgs[0], o.subArgs[1])
		return reportCode(code, err)
	case "import":
		if len(o.subArgs) != 3 {
			fmt.Fprintln(os.Stderr, L("Usage: wsle --import Name folder file.qcow2|file.tar", "Uso: wsle --import Nome cartella file.qcow2|file.tar"))
			return 1
		}
		code, err := importDistro(c, o.subArgs[0], o.subArgs[1], o.subArgs[2])
		return reportCode(code, err)
	case "resize":
		if len(o.subArgs) != 2 {
			fmt.Fprintln(os.Stderr, L("Usage: wsle --resize Arch 64G", "Uso: wsle --resize Arch 64G"))
			return 1
		}
		code, err := resizeDistro(c, o.subArgs[0], o.subArgs[1])
		return reportCode(code, err)
	case "backup":
		code, err := backupDistro(c)
		return reportCode(code, err)
	case "forward":
		return cmdForward(c, o)
	case "usb":
		return cmdUSB(c, o)
	case "config":
		code, err := cmdConfig(c, o.subArgs)
		return reportCode(code, err)
	case "clean-cache":
		return cmdCleanCache(c)
	case "uninstall-windows":
		return cmdUninstallWindows(c, o.quiet, o.purgeIso)
	case "setup-path":
		code, err := setupPath()
		return reportCode(code, err)
	case "remove-path":
		code, err := removePath()
		return reportCode(code, err)
	case "boot-custom":
		qemuPath, err := requireQemu(c)
		if err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		if c.BootIso != "" && !fileExists(c.BootIso) {
			fmt.Fprintln(os.Stderr, L("WSLe: ISO not found:", "WSLe: ISO non trovata:"), c.BootIso)
			return 1
		}
		if c.CustomKernel != "" && !fileExists(c.CustomKernel) {
			fmt.Fprintln(os.Stderr, L("WSLe: kernel not found:", "WSLe: kernel non trovato:"), c.CustomKernel)
			return 1
		}
		code, err := runVMForeground(c, qemuPath, modeInstalled, "", nil, "")
		return reportCode(code, err)
	case "live":
		qemuPath, err := requireQemu(c)
		if err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		iso, bf, err := liveBootFiles(c)
		if err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		code, err := runVMForeground(c, qemuPath, modeLive, iso, bf, "")
		if err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		return code
	}

	// Single WSL-style command: wsle -- uname -a
	if len(o.command) > 0 {
		return runGuestCommand(c, o)
	}

	// Interactive shell, exactly like wsl.exe: same terminal window,
	// screen and scrollback untouched, Windows prompt stays above.
	// VM off: start it in the background, wait, open the shell here.
	// VM already running (any window): reuse it, shell here, no
	// second boot and no new window. exit returns to the Windows
	// prompt in this window; Arch stays running until wsle --shutdown.
	if c.installed() && !c.DryRun {
		if _, err := ensureRunning(c); err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		if err := waitSSH(c, 180*time.Second); err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		if o.cd != "" {
			code, err := sshExec(c, []string{"bash", "-lc", "cd " + shellQuote(o.cd) + " && exec bash -l"}, true)
			if err != nil {
				fmt.Fprintln(os.Stderr, "WSLe:", err)
				return 1
			}
			return code
		}
		code, err := sshInteractive(c)
		if err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		return code
	}
	qemuPath, err := requireQemu(c)
	if err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		return 1
	}
	if c.DryRun {
		iso, bf, err := liveBootFiles(c)
		if err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		code, err := runVMForeground(c, qemuPath, modeLive, iso, bf, "")
		if err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		return code
	}
	fmt.Println(L("Arch is not installed yet: starting the official live system (not persistent).", "Arch non è ancora installato: avvio la live ufficiale (non persistente)."))
	fmt.Println(L("To install it automatically on the qcow2 disk: wsle --install", "Per installarlo in automatico sul disco qcow2: wsle --install"))
	iso, bf, err := liveBootFiles(c)
	if err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		return 1
	}
	code, err := runVMForeground(c, qemuPath, modeLive, iso, bf, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		return 1
	}
	return code
}

func liveBootFiles(c *Config) (string, *bootFiles, error) {
	if c.DryRun {
		iso := cachedIso(c)
		if iso == "" {
			iso = filepath.Join(c.IsoDir, "archlinux-2026.12.01-x86_64.iso")
		}
		return iso, &bootFiles{
			Kernel: filepath.Join(c.BootDir, "vmlinuz-linux"),
			Initrd: filepath.Join(c.BootDir, "initramfs-linux.img"),
		}, nil
	}
	iso, err := ensureIso(c, false)
	if err != nil {
		return "", nil, err
	}
	bf, err := ensureBootFiles(c, iso)
	return iso, bf, err
}

func runGuestCommand(c *Config, o *options) int {
	if c.DryRun {
		fmt.Println(L("WSLe dry-run (command): would start Arch in the background if off, then via SSH:", "WSLe dry-run (comando): avvierei Arch in background se spento, poi via SSH:"))
		fmt.Printf("  ssh -p %d %s@127.0.0.1 %s\n", c.SSHPort, c.User, strings.Join(o.command, " "))
		return 0
	}
	started, err := ensureRunning(c)
	if err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		return 1
	}
	if err := waitSSH(c, 240*time.Second); err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		if started {
			cmdTerminate(c)
		}
		return 1
	}
	command := o.command
	if o.cd != "" {
		parts := make([]string, len(command))
		for i, a := range command {
			parts[i] = shellQuote(a)
		}
		command = []string{"bash", "-lc", "cd " + shellQuote(o.cd) + " && " + strings.Join(parts, " ")}
	} else if !o.execMode {
		// Like WSL without -e: login shell.
		parts := make([]string, len(command))
		for i, a := range command {
			parts[i] = shellQuote(a)
		}
		command = []string{"bash", "-lc", strings.Join(parts, " ")}
	}
	tty := isTerminal(os.Stdin) && isTerminal(os.Stdout)
	code, err := sshExec(c, command, tty)
	if err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		if started && !o.keepRunning {
			cmdShutdown(c)
		}
		return 1
	}
	if started && !o.keepRunning {
		// As documented: command on a stopped VM -> start, run, shut
		// down. --keep-running leaves it running (like WSL).
		cmdShutdown(c)
	}
	return code
}
