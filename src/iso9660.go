package main

// Minimal ISO9660 + Joliet reader in pure Go: extracts
// arch/boot/x86_64/vmlinuz-linux and initramfs-linux.img from the Arch
// ISO without Mount-DiskImage, PowerShell, 7-Zip, or admin rights.
// Handles single-extent files (true for the archiso kernel/initramfs).

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"strings"
)

const isoSector = 2048

type isoEntry struct {
	name   string
	extent uint32
	size   uint32
	isDir  bool
}

func readSector(f *os.File, sector uint32) ([]byte, error) {
	buf := make([]byte, isoSector)
	_, err := f.ReadAt(buf, int64(sector)*isoSector)
	return buf, err
}

// parseDirRecords reads the records of an ISO9660 directory.
func parseDirRecords(data []byte, joliet bool) []isoEntry {
	var out []isoEntry
	for off := 0; off < len(data); {
		recLen := int(data[off])
		if recLen == 0 {
			// Padding up to the next sector.
			off = (off/isoSector + 1) * isoSector
			continue
		}
		if off+recLen > len(data) || recLen < 34 {
			break
		}
		rec := data[off : off+recLen]
		extent := binary.LittleEndian.Uint32(rec[2:6])
		size := binary.LittleEndian.Uint32(rec[10:14])
		flags := rec[25]
		nameLen := int(rec[32])
		if 33+nameLen > len(rec) {
			break
		}
		rawName := rec[33 : 33+nameLen]
		var name string
		if nameLen == 1 && rawName[0] == 0 {
			name = "."
		} else if nameLen == 1 && rawName[0] == 1 {
			name = ".."
		} else if joliet {
			// UCS-2BE
			runes := make([]rune, 0, nameLen/2)
			for i := 0; i+1 < nameLen; i += 2 {
				runes = append(runes, rune(binary.BigEndian.Uint16(rawName[i:i+2])))
			}
			name = string(runes)
		} else {
			name = string(rawName)
		}
		out = append(out, isoEntry{name: name, extent: extent, size: size, isDir: flags&2 != 0})
		off += recLen
	}
	return out
}

func readDir(f *os.File, e isoEntry, joliet bool) ([]isoEntry, error) {
	data := make([]byte, e.size)
	if _, err := f.ReadAt(data, int64(e.extent)*isoSector); err != nil {
		return nil, err
	}
	return parseDirRecords(data, joliet), nil
}

func findEntry(entries []isoEntry, want string) (isoEntry, bool) {
	for _, e := range entries {
		if strings.EqualFold(e.name, want) {
			return e, true
		}
	}
	// ISO9660 8.3 name fallback: VMLINUZ.;1 / truncated INITRAMFS...
	upper := strings.ToUpper(want)
	for _, e := range entries {
		n := strings.ToUpper(e.name)
		n = strings.TrimSuffix(n, ";1")
		n = strings.TrimSuffix(n, ".")
		if n == upper || strings.HasPrefix(upper, n) && len(n) >= 8 {
			return e, true
		}
	}
	return isoEntry{}, false
}

// extractIsoFile extracts a file (/ path) from the ISO into dest.
func extractIsoFile(isoPath, innerPath, dest string) error {
	f, err := os.Open(isoPath)
	if err != nil {
		return err
	}
	defer f.Close()

	// Volume descriptors: primary (type 1) and Joliet supplementary
	// (type 2, escape %/@, %/C or %/E). Prefer Joliet for long names.
	var rootRec []byte
	joliet := false
	for sector := uint32(16); sector < 32; sector++ {
		data, err := readSector(f, sector)
		if err != nil {
			return fmt.Errorf(L("ISO not readable: %w", "ISO non leggibile: %w"), err)
		}
		if string(data[1:6]) != "CD001" {
			break
		}
		typ := data[0]
		if typ == 255 {
			break
		}
		if typ == 1 && rootRec == nil {
			rootRec = data[156 : 156+34]
		}
		if typ == 2 {
			esc := string(data[88:91])
			if esc == "%/@" || esc == "%/C" || esc == "%/E" {
				rootRec = data[156 : 156+34]
				joliet = true
				break
			}
		}
	}
	if rootRec == nil {
		return fmt.Errorf(L("no ISO9660 volume found in %s", "nessun volume ISO9660 trovato in %s"), isoPath)
	}
	root := isoEntry{
		extent: binary.LittleEndian.Uint32(rootRec[2:6]),
		size:   binary.LittleEndian.Uint32(rootRec[10:14]),
		isDir:  true,
	}
	parts := strings.Split(strings.Trim(innerPath, "/"), "/")
	cur := root
	for i, part := range parts {
		entries, err := readDir(f, cur, joliet)
		if err != nil {
			return err
		}
		e, ok := findEntry(entries, part)
		if !ok {
			names := []string{}
			for _, x := range entries {
				names = append(names, x.name)
			}
			return fmt.Errorf(L("%s not found in the ISO (%s contains: %s)", "%s non trovato nell'ISO (in %s ci sono: %s)"),
				innerPath, strings.Join(parts[:i], "/"), strings.Join(names, ", "))
		}
		cur = e
	}
	if cur.isDir {
		return fmt.Errorf(L("%s is a directory in the ISO", "%s è una directory nell'ISO"), innerPath)
	}
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := f.Seek(int64(cur.extent)*isoSector, io.SeekStart); err != nil {
		return err
	}
	if _, err := io.CopyN(out, f, int64(cur.size)); err != nil {
		return err
	}
	return out.Close()
}
