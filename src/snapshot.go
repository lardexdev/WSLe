package main

// Native qcow2 snapshots, clone, export/import, resize, backup:
// native qcow2 snapshots and distro management.
// stopped; if the VM is running, ask for confirmation and shut it down
// cleanly first (a RAM checkpoint via the monitor is declared roadmap,
// not passed off as done).

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type snapshotMeta struct {
	Name        string `json:"name"`
	Created     string `json:"created"`
	Description string `json:"description,omitempty"`
	Distro      string `json:"distro"`
}

func snapshotMetaPath(c *Config) string {
	return filepath.Join(filepath.Dir(c.DiskPath), "snapshots.json")
}

func loadSnapshotMeta(c *Config) []snapshotMeta {
	var out []snapshotMeta
	if b, err := os.ReadFile(snapshotMetaPath(c)); err == nil {
		// Strip a UTF-8 BOM (PowerShell Set-Content -Encoding UTF8
		// writes one; json.Unmarshal rejects it) and leading space.
		b = bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(b), []byte{0xEF, 0xBB, 0xBF}))
		json.Unmarshal(b, &out)
	}
	return out
}

func saveSnapshotMeta(c *Config, metas []snapshotMeta) {
	b, _ := json.MarshalIndent(metas, "", "  ")
	os.WriteFile(snapshotMetaPath(c), append(b, '\n'), 0o644)
}

func qemuImgCmd(c *Config, args ...string) (string, error) {
	img := findQemuImg(findQemu())
	if img == "" {
		return "", fmt.Errorf("%s", L("qemu-img not found: install QEMU with wsle --install-qemu", "qemu-img non trovato: installa QEMU con wsle --install-qemu"))
	}
	cmd := exec.Command(img, args...)
	hiddenChildAttrs(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf(L("qemu-img %s failed: %s", "qemu-img %s fallito: %s"), strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

var snapshotNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ensureStoppedForDiskOp: qcow2 operations require a stopped VM.
// If it is running, ask for confirmation and shut it down cleanly.
func ensureStoppedForDiskOp(c *Config, op string) error {
	if vmRunning(c) == 0 {
		return nil
	}
	fmt.Printf(L("Arch (%s) is running: %s requires the VM to be stopped for disk consistency.\n", "Arch (%s) è in esecuzione: %s richiede la VM spenta per coerenza del disco.\n"), c.Distro, op)
	if !promptYes(L("Shut down cleanly now and continue? [y/N]: ", "Spegno pulito ora e continuo? [s/N]: ")) {
		return fmt.Errorf("%s", L("cancelled: shut down with wsle --shutdown and retry", "annullato: spegni con wsle --shutdown e riprova"))
	}
	if code := cmdShutdown(c); code != 0 {
		return fmt.Errorf("%s", L("shutdown failed", "spegnimento non riuscito"))
	}
	return nil
}

func snapshotCreate(c *Config, name, description string) (int, error) {
	if !snapshotNameRe.MatchString(name) {
		return 1, fmt.Errorf(L("invalid snapshot name %q (letters, digits, . _ -, max 64)", "nome snapshot non valido %q (lettere, cifre, . _ -, max 64)"), name)
	}
	if !fileExists(c.DiskPath) {
		return 1, fmt.Errorf(L("disk not found: %s (run wsle --install first)", "disco non trovato: %s (wsle --install prima)"), c.DiskPath)
	}
	if err := ensureStoppedForDiskOp(c, L("the snapshot", "lo snapshot")); err != nil {
		return 1, err
	}
	if _, err := qemuImgCmd(c, "snapshot", "-c", name, c.DiskPath); err != nil {
		return 1, err
	}
	metas := loadSnapshotMeta(c)
	metas = append(metas, snapshotMeta{
		Name: name, Created: time.Now().Format(time.RFC3339),
		Description: description, Distro: c.Distro,
	})
	saveSnapshotMeta(c, metas)
	fmt.Printf(L("Snapshot '%s' created on %s (distro %s).\n", "Snapshot '%s' creato su %s (distro %s).\n"), name, filepath.Base(c.DiskPath), c.Distro)
	fmt.Println(L("Restore with: wsle --snapshot restore ", "Ripristina con: wsle --snapshot restore ") + name + L("   (or wsle --rollback for the latest)", "   (o wsle --rollback per l'ultimo)"))
	return 0, nil
}

func snapshotList(c *Config) (int, error) {
	if !fileExists(c.DiskPath) {
		fmt.Println(L("No disk: no snapshots.", "Nessun disco: nessuno snapshot."))
		return 0, nil
	}
	if vmRunning(c) > 0 {
		// qemu-img cannot open the disk while QEMU is using it (lock):
		// show the WSLe metadata instead.
		fmt.Printf(L("Snapshots of %s (VM running: list from WSLe metadata):\n", "Snapshot di %s (VM accesa: elenco da metadati WSLe):\n"), c.Distro)
		metas := loadSnapshotMeta(c)
		if len(metas) == 0 {
			fmt.Println(L("  (none recorded)", "  (nessuno registrato)"))
		}
		for _, m := range metas {
			fmt.Printf("  %-28s %s  %s\n", m.Name, m.Created, m.Description)
		}
		return 0, nil
	}
	out, err := qemuImgCmd(c, "snapshot", "-l", c.DiskPath)
	if err != nil {
		return 1, err
	}
	metas := map[string]snapshotMeta{}
	for _, m := range loadSnapshotMeta(c) {
		metas[m.Name] = m
	}
	fmt.Printf(L("Snapshots of %s (disk %s):\n", "Snapshot di %s (disco %s):\n"), c.Distro, c.DiskPath)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	found := false
	for _, l := range lines {
		fields := strings.Fields(l)
		if len(fields) < 4 || fields[0] == "ID" || strings.HasPrefix(l, "Snapshot list") {
			continue
		}
		found = true
		name := fields[1]
		extra := ""
		if m, ok := metas[name]; ok && m.Description != "" {
			extra = "  - " + m.Description
		}
		fmt.Printf("  %-28s %s %s%s\n", name, fields[2], fields[3], extra)
	}
	if !found {
		fmt.Println(L("  (none) Create one: wsle --snapshot create before-upgrading", "  (nessuno) Creane uno: wsle --snapshot create prima-di-aggiornare"))
	}
	return 0, nil
}

func snapshotRestore(c *Config, name string) (int, error) {
	if !fileExists(c.DiskPath) {
		return 1, fmt.Errorf(L("disk not found: %s", "disco non trovato: %s"), c.DiskPath)
	}
	if err := ensureStoppedForDiskOp(c, L("the restore", "il restore")); err != nil {
		return 1, err
	}
	fmt.Printf(L("WARNING: restoring snapshot '%s' on %s: the disk goes back to that state,\n", "ATTENZIONE: ripristino snapshot '%s' su %s: il disco torna a quello stato,\n"), name, c.Distro)
	fmt.Println(L("changes made after the snapshot will be lost.", "le modifiche successive allo snapshot vengono perse."))
	if !confirmIs(promptLine(fmt.Sprintf(L("Type %s to continue: ", "Scrivi %s per continuare: "), confirmWord("RESTORE", "RIPRISTINA"))), "RESTORE", "RIPRISTINA") {
		fmt.Println(L("Cancelled, nothing was touched.", "Annullato, non ho toccato nulla."))
		return 1, nil
	}
	// Automatic pre-restore safety snapshot.
	safety := "pre-restore-" + time.Now().Format("20060102-150405")
	if _, err := qemuImgCmd(c, "snapshot", "-c", safety, c.DiskPath); err != nil {
		return 1, fmt.Errorf(L("safety snapshot failed, restore cancelled: %w", "snapshot di sicurezza fallito, restore annullato: %w"), err)
	}
	fmt.Printf(L("Safety snapshot created: %s\n", "Snapshot di sicurezza creato: %s\n"), safety)
	if _, err := qemuImgCmd(c, "snapshot", "-a", name, c.DiskPath); err != nil {
		return 1, err
	}
	metas := loadSnapshotMeta(c)
	metas = append(metas, snapshotMeta{Name: safety, Created: time.Now().Format(time.RFC3339),
		Description: L("automatic pre-restore of ", "automatico pre-restore di ") + name, Distro: c.Distro})
	saveSnapshotMeta(c, metas)
	invalidateInstalledKernel(c) // disk changed: re-extract before direct boot
	fmt.Printf(L("Snapshot '%s' restored. Start with wsle; to go back: wsle --snapshot restore %s\n", "Snapshot '%s' ripristinato. Avvia con wsle; per tornare indietro: wsle --snapshot restore %s\n"), name, safety)
	return 0, nil
}

func snapshotDelete(c *Config, name string) (int, error) {
	if err := ensureStoppedForDiskOp(c, L("the snapshot deletion", "la cancellazione snapshot")); err != nil {
		return 1, err
	}
	if _, err := qemuImgCmd(c, "snapshot", "-d", name, c.DiskPath); err != nil {
		return 1, err
	}
	metas := loadSnapshotMeta(c)
	out := metas[:0]
	for _, m := range metas {
		if m.Name != name {
			out = append(out, m)
		}
	}
	saveSnapshotMeta(c, out)
	fmt.Printf(L("Snapshot '%s' deleted.\n", "Snapshot '%s' cancellato.\n"), name)
	return 0, nil
}

func snapshotRollback(c *Config) (int, error) {
	metas := loadSnapshotMeta(c)
	// Latest non-safety snapshot, otherwise the latest overall.
	name := ""
	for i := len(metas) - 1; i >= 0; i-- {
		if !strings.HasPrefix(metas[i].Name, "pre-restore-") {
			name = metas[i].Name
			break
		}
	}
	if name == "" && len(metas) > 0 {
		name = metas[len(metas)-1].Name
	}
	if name == "" {
		// Fallback: latest from the qemu-img list.
		out, err := qemuImgCmd(c, "snapshot", "-l", c.DiskPath)
		if err != nil {
			return 1, err
		}
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			f := strings.Fields(l)
			if len(f) >= 4 && f[0] != "ID" {
				name = f[1]
			}
		}
	}
	if name == "" {
		return 1, fmt.Errorf("%s", L("no snapshot to restore: create one with wsle --snapshot create <name>", "nessuno snapshot da ripristinare: creane uno con wsle --snapshot create <nome>"))
	}
	fmt.Printf(L("Rolling back to the latest snapshot: %s\n", "Rollback all'ultimo snapshot: %s\n"), name)
	return snapshotRestore(c, name)
}

// ---------------------------------------------------------------- clone

func cloneDistro(c *Config, srcName, dstName string) (int, error) {
	if !validDistroName(dstName) || dstName == distroName {
		return 1, fmt.Errorf(L("invalid new distro name %q", "nome nuova distro non valido %q"), dstName)
	}
	r := loadRegistry(c)
	if _, exists := r.Distros[dstName]; exists {
		return 1, fmt.Errorf(L("distro %q already exists", "distro %q esiste già"), dstName)
	}
	src, err := configForDistro(c, srcName)
	if err != nil {
		return 1, err
	}
	if !fileExists(src.DiskPath) {
		return 1, fmt.Errorf(L("source disk not found: %s", "disco sorgente non trovato: %s"), src.DiskPath)
	}
	if err := ensureStoppedForDiskOp(src, L("the clone", "il clone")); err != nil {
		return 1, err
	}
	dstDir := filepath.Join(c.DataDir, "distros", dstName)
	if err := os.MkdirAll(filepath.Join(dstDir, "logs"), 0o755); err != nil {
		return 1, err
	}
	dstDisk := filepath.Join(dstDir, "disk.qcow2")
	fmt.Printf(L("Cloning %s -> %s (qcow2 copy, may take minutes)...\n", "Clono %s -> %s (copia qcow2, può richiedere minuti)...\n"), srcName, dstName)
	if _, err := qemuImgCmd(c, "convert", "-O", "qcow2", src.DiskPath, dstDisk); err != nil {
		return 1, err
	}
	sshPort, sharePort := freeDistroPorts(c)
	srcEntry := distroEntryFor(src, srcName)
	entry := &DistroEntry{
		Disk: dstDisk, User: src.User, SSHPort: sshPort, SharePort: sharePort,
		Memory: src.Memory, Cpus: src.Cpus, SharedDir: src.SharedDir,
		Hostname: strings.ToLower(dstName),
	}
	if srcEntry != nil {
		entry.Forwards = srcEntry.Forwards
	}
	r.Distros[dstName] = entry
	if err := saveRegistry(c, r); err != nil {
		return 1, err
	}
	st := &State{Installed: true, User: src.User, SSHPort: sshPort, SharedDir: src.SharedDir,
		SharePort: sharePort, Hostname: entry.Hostname, FixApplied: true}
	dstCfg, _ := configForDistro(c, dstName)
	dstCfg.saveState(st)
	invalidateInstalledKernel(dstCfg) // clone re-extracts its own kernel
	fmt.Printf(L("Distro %s created: disk %s, SSH 127.0.0.1:%d, shared 9P 127.0.0.1:%d.\n", "Distro %s creata: disco %s, SSH 127.0.0.1:%d, shared 9P 127.0.0.1:%d.\n"), dstName, dstDisk, sshPort, sharePort)
	fmt.Printf(L("Start it with: wsle -d %s    (it can run alongside Arch: different ports)\n", "Avviala con: wsle -d %s    (può girare insieme ad Arch: porte diverse)\n"), dstName)
	fmt.Println(L("Note: the internal hostname stays the clone's until you change it in Arch (hostnamectl).", "Nota: hostname interno resta quello del clone finché non lo cambi in Arch (hostnamectl)."))
	return 0, nil
}

// ---------------------------------------------------------- export/import

func exportDistro(c *Config, name, dest string) (int, error) {
	src, err := configForDistro(c, name)
	if err != nil {
		return 1, err
	}
	if !fileExists(src.DiskPath) {
		return 1, fmt.Errorf(L("disk not found: %s", "disco non trovato: %s"), src.DiskPath)
	}
	if err := ensureStoppedForDiskOp(src, L("the export", "l'export")); err != nil {
		return 1, err
	}
	if strings.HasSuffix(strings.ToLower(dest), ".tar") {
		f, err := os.Create(dest)
		if err != nil {
			return 1, err
		}
		defer f.Close()
		tw := tar.NewWriter(f)
		meta, _ := json.MarshalIndent(distroEntryFor(src, name), "", "  ")
		tw.WriteHeader(&tar.Header{Name: "distro.json", Mode: 0o644, Size: int64(len(meta))})
		tw.Write(meta)
		disk, err := os.Open(src.DiskPath)
		if err != nil {
			return 1, err
		}
		defer disk.Close()
		fi, _ := disk.Stat()
		tw.WriteHeader(&tar.Header{Name: "disk.qcow2", Mode: 0o644, Size: fi.Size()})
		if _, err := io.Copy(tw, disk); err != nil {
			return 1, err
		}
		if err := tw.Close(); err != nil {
			return 1, err
		}
		fmt.Printf(L("Export complete: %s (tar with disk.qcow2 + distro.json)\n", "Export completato: %s (tar con disk.qcow2 + distro.json)\n"), dest)
		return 0, nil
	}
	// Default: clean qcow2 (internal snapshots removed by the conversion).
	fmt.Printf(L("Export %s -> %s (qcow2)...\n", "Esporto %s -> %s (qcow2)...\n"), name, dest)
	if _, err := qemuImgCmd(c, "convert", "-O", "qcow2", src.DiskPath, dest); err != nil {
		return 1, err
	}
	fmt.Println(L("Export complete:", "Export completato:"), dest)
	return 0, nil
}

func importDistro(c *Config, name, dir, file string) (int, error) {
	if !validDistroName(name) {
		return 1, fmt.Errorf(L("invalid distro name %q", "nome distro non valido %q"), name)
	}
	if !fileExists(file) {
		return 1, fmt.Errorf(L("file to import not found: %s", "file da importare non trovato: %s"), file)
	}
	r := loadRegistry(c)
	if name != distroName {
		if _, exists := r.Distros[name]; exists {
			return 1, fmt.Errorf(L("distro %q already exists (wsle --unregister %s first, or use another name)", "distro %q esiste già (wsle --unregister %s prima, o altro nome)"), name, name)
		}
	}
	dstDir := dir
	if dstDir == "" {
		dstDir = filepath.Join(c.DataDir, "distros", name)
	}
	if err := os.MkdirAll(filepath.Join(dstDir, "logs"), 0o755); err != nil {
		return 1, err
	}
	dstDisk := filepath.Join(dstDir, "disk.qcow2")
	if name == distroName {
		dstDisk = c.DiskPath
		if fileExists(dstDisk) {
			return 1, fmt.Errorf(L("Arch already exists in %s: import cancelled to avoid overwriting", "Arch esiste già in %s: import annullato per non sovrascrivere"), dstDisk)
		}
	}
	var metaEntry *DistroEntry
	if strings.HasSuffix(strings.ToLower(file), ".tar") {
		f, err := os.Open(file)
		if err != nil {
			return 1, err
		}
		defer f.Close()
		tr := tar.NewReader(f)
		found := false
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return 1, err
			}
			switch filepath.Base(hdr.Name) {
			case "disk.qcow2":
				out, err := os.Create(dstDisk)
				if err != nil {
					return 1, err
				}
				if _, err := io.Copy(out, tr); err != nil {
					out.Close()
					return 1, err
				}
				out.Close()
				found = true
			case "distro.json":
				b, _ := io.ReadAll(tr)
				var e DistroEntry
				// Same BOM tolerance as the on-disk JSON files.
				b = bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(b), []byte{0xEF, 0xBB, 0xBF}))
				if json.Unmarshal(b, &e) == nil {
					metaEntry = &e
				}
			}
		}
		if !found {
			return 1, fmt.Errorf("%s", L("tar without disk.qcow2: not a WSLe export", "tar senza disk.qcow2: non è un export WSLe"))
		}
	} else {
		fmt.Printf(L("Import %s -> %s (qcow2)...\n", "Importo %s -> %s (qcow2)...\n"), file, dstDisk)
		if _, err := qemuImgCmd(c, "convert", "-O", "qcow2", file, dstDisk); err != nil {
			return 1, err
		}
	}
	sshPort, sharePort := freeDistroPorts(c)
	entry := &DistroEntry{Disk: dstDisk, User: c.User, SSHPort: sshPort, SharePort: sharePort,
		Memory: c.Memory, Cpus: c.Cpus, SharedDir: c.SharedDir, Hostname: strings.ToLower(name)}
	if metaEntry != nil {
		if metaEntry.User != "" {
			entry.User = metaEntry.User
		}
		entry.Forwards = metaEntry.Forwards
		if metaEntry.Memory != "" {
			entry.Memory = metaEntry.Memory
		}
	}
	if name == distroName {
		st := &State{Installed: true, User: entry.User, SSHPort: c.SSHPort, SharedDir: c.SharedDir,
			SharePort: c.SharePort, Hostname: "wsle", FixApplied: true}
		c.saveState(st)
		invalidateInstalledKernel(c)
		fmt.Println(L("Arch imported into the original paths:", "Arch importato nei percorsi originali:"), dstDisk)
		return 0, nil
	}
	r.Distros[name] = entry
	if err := saveRegistry(c, r); err != nil {
		return 1, err
	}
	dstCfg, _ := configForDistro(c, name)
	dstCfg.saveState(&State{Installed: true, User: entry.User, SSHPort: sshPort,
		SharedDir: entry.SharedDir, SharePort: sharePort, Hostname: entry.Hostname, FixApplied: true})
	invalidateInstalledKernel(dstCfg)
	fmt.Printf(L("Distro %s imported: %s, SSH 127.0.0.1:%d. Start: wsle -d %s\n", "Distro %s importata: %s, SSH 127.0.0.1:%d. Avvia: wsle -d %s\n"), name, dstDisk, sshPort, name)
	return 0, nil
}

// ---------------------------------------------------------------- resize

func diskVirtualSize(c *Config) int64 {
	out, err := qemuImgCmd(c, "info", "--output=json", c.DiskPath)
	if err != nil {
		return 0
	}
	var info struct {
		VirtualSize int64 `json:"virtual-size"`
	}
	json.Unmarshal([]byte(out), &info)
	return info.VirtualSize
}

func resizeDistro(c *Config, name, size string) (int, error) {
	cfg, err := configForDistro(c, name)
	if err != nil {
		return 1, err
	}
	newBytes := parseSize(size)
	if newBytes == 0 {
		return 1, fmt.Errorf(L("invalid size %q (e.g. 64G)", "dimensione non valida %q (es. 64G)"), size)
	}
	cur := diskVirtualSize(cfg)
	if cur > 0 && newBytes <= cur {
		return 1, fmt.Errorf(L("the disk is already %s: WSLe only supports growing (no shrink, too risky)", "il disco è già %s: WSLe supporta solo espansione (niente shrink, troppo rischioso)"), humanGB(cur))
	}
	if err := ensureStoppedForDiskOp(cfg, L("the resize", "il resize")); err != nil {
		return 1, err
	}
	fmt.Printf(L("Growing disk %s: %s -> %s (qcow2)...\n", "Espando disco %s: %s -> %s (qcow2)...\n"), name, humanGB(cur), size)
	if _, err := qemuImgCmd(cfg, "resize", cfg.DiskPath, size); err != nil {
		return 1, err
	}
	fmt.Println(L("Disk grown. Now starting Arch to grow the partition and filesystem (via SSH, sudo may ask for a password)...", "Disco espanso. Ora accendo Arch e allargo partizione e filesystem (via SSH, sudo può chiedere password)..."))
	started, err := ensureRunning(cfg)
	if err != nil {
		fmt.Println(L("VM not started:", "VM non avviata:"), err)
		fmt.Println(L("Grow it manually in Arch: sudo sfdisk -N 2 /dev/vda <<< ', +' && sudo resize2fs /dev/vda2", "Allarga a mano in Arch: sudo sfdisk -N 2 /dev/vda <<< ', +' && sudo resize2fs /dev/vda2"))
		return 0, nil
	}
	if err := waitSSH(cfg, 240*time.Second); err != nil {
		return 1, err
	}
	grow := L(`#!/bin/bash
set -e
echo "[WSLe] Growing partition /dev/vda2 and the ext4 filesystem..."
echo ", +" | sfdisk -N 2 /dev/vda || true
partprobe /dev/vda || true
resize2fs /dev/vda2
df -h /
echo "[WSLe] Guest resize complete."
`, `#!/bin/bash
set -e
echo "[WSLe] Allargo partizione /dev/vda2 e filesystem ext4..."
echo ", +" | sfdisk -N 2 /dev/vda || true
partprobe /dev/vda || true
resize2fs /dev/vda2
df -h /
echo "[WSLe] Resize guest completato."
`)
	pubKey, _ := ensureSSHKey(cfg)
	_ = pubKey
	code, err := sshRunScript(cfg, grow)
	if err != nil || code != 0 {
		fmt.Println(L("Guest grow not completed: retry in Arch with sudo resize2fs /dev/vda2", "Allargamento guest non completato: riprova in Arch con sudo resize2fs /dev/vda2"))
		return 1, nil
	}
	if started {
		fmt.Println(L("Leaving Arch running with the grown disk. Shut down with wsle --shutdown", "Lascio Arch acceso con il disco allargato. Spegni con wsle --shutdown"))
	}
	return 0, nil
}

// ---------------------------------------------------------------- backup

func backupDistro(c *Config) (int, error) {
	ts := time.Now().Format("20060102-150405")
	name := "backup-" + ts
	if code, err := snapshotCreate(c, name, L("automatic backup", "backup automatico")); err != nil || code != 0 {
		return code, err
	}
	backupDir := filepath.Join(c.SharedDir, "backups")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return 1, err
	}
	dest := filepath.Join(backupDir, c.Distro+"-"+ts+".qcow2")
	if code, err := exportDistro(c, c.Distro, dest); err != nil || code != 0 {
		return code, err
	}
	fmt.Printf(L("Backup complete: snapshot '%s' + export %s\n", "Backup completo: snapshot '%s' + export %s\n"), name, dest)
	fmt.Println(L("Quick restore: wsle --rollback   |   From file: wsle --import Arch2 folder ", "Ripristino rapido: wsle --rollback   |   Da file: wsle --import Arch2 cartella ") + dest)
	return 0, nil
}
