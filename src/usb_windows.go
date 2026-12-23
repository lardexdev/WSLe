//go:build windows

package main

// Windows USB enumeration of PRESENT devices only, through SetupAPI
// (SetupDiGetClassDevsW with DIGCF_PRESENT|DIGCF_ALLCLASSES). The
// registry Enum\USB tree alone lists every device ever connected,
// including long-gone ghosts, so it is only used afterwards to read
// FriendlyName/DeviceDesc and the Service value naming the driver
// (which tells us whether WinUSB is already assigned) for each
// present instance. If SetupAPI fails we return an error rather
// than fall back to the ghost list.

import (
	"fmt"
	"sort"
	"strings"
	"syscall"
	"unsafe"
)

var (
	setupapi                         = syscall.NewLazyDLL("setupapi.dll")
	procSetupDiGetClassDevsW         = setupapi.NewProc("SetupDiGetClassDevsW")
	procSetupDiEnumDeviceInfo        = setupapi.NewProc("SetupDiEnumDeviceInfo")
	procSetupDiGetDeviceInstanceIdW  = setupapi.NewProc("SetupDiGetDeviceInstanceIdW")
	procSetupDiDestroyDeviceInfoList = setupapi.NewProc("SetupDiDestroyDeviceInfoList")
)

const (
	digcfPresent    = 0x00000002 // DIGCF_PRESENT: only devices present now
	digcfAllClasses = 0x00000004 // DIGCF_ALLCLASSES
)

// spDevInfoData mirrors SP_DEVINFO_DATA (setupapi.h).
type spDevInfoData struct {
	cbSize    uint32
	classGuid [16]byte
	devInst   uint32
	reserved  uintptr
}

// presentUSBInstanceIDs returns the instance IDs of USB devices
// connected right now, e.g. USB\VID_046D&PID_C52B\6&1234&0&1.
func presentUSBInstanceIDs() ([]string, error) {
	devInfoSet, _, callErr := procSetupDiGetClassDevsW.Call(0, 0, 0,
		uintptr(digcfPresent|digcfAllClasses))
	if devInfoSet == ^uintptr(0) { // INVALID_HANDLE_VALUE
		return nil, fmt.Errorf(L("USB device enumeration failed: %v",
			"enumerazione dispositivi USB fallita: %v"), callErr)
	}
	defer procSetupDiDestroyDeviceInfoList.Call(devInfoSet)
	var ids []string
	for i := 0; ; i++ {
		var data spDevInfoData
		data.cbSize = uint32(unsafe.Sizeof(data))
		r, _, _ := procSetupDiEnumDeviceInfo.Call(devInfoSet, uintptr(i),
			uintptr(unsafe.Pointer(&data)))
		if r == 0 { // ERROR_NO_MORE_ITEMS: done
			break
		}
		buf := make([]uint16, 512)
		var required uint32
		r, _, _ = procSetupDiGetDeviceInstanceIdW.Call(devInfoSet,
			uintptr(unsafe.Pointer(&data)),
			uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)),
			uintptr(unsafe.Pointer(&required)))
		if r == 0 {
			continue
		}
		instanceID := syscall.UTF16ToString(buf)
		if parseUSBInstanceID(instanceID) != "" {
			ids = append(ids, instanceID)
		}
	}
	return ids, nil
}

const usbEnumSubkey = `SYSTEM\CurrentControlSet\Enum`

func regStringValue(root uintptr, subkey, name string) string {
	h, err := openEnvKey(root, subkey, false)
	if err != nil {
		return ""
	}
	defer procRegCloseKey.Call(h)
	n, _ := syscall.UTF16PtrFromString(name)
	var typ, size uint32
	r, _, _ := procRegQueryValueExW.Call(h, uintptr(unsafe.Pointer(n)), 0,
		uintptr(unsafe.Pointer(&typ)), 0, uintptr(unsafe.Pointer(&size)))
	if r != 0 || size == 0 {
		return ""
	}
	buf := make([]uint16, size/2+1)
	r, _, _ = procRegQueryValueExW.Call(h, uintptr(unsafe.Pointer(n)), 0,
		uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)))
	if r != 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

func enumerateUSBDevices() ([]usbDevice, error) {
	instanceIDs, err := presentUSBInstanceIDs()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var devices []usbDevice
	for _, instanceID := range instanceIDs {
		id := parseUSBInstanceID(instanceID)
		sub := usbEnumSubkey + `\` + instanceID
		name := cleanDeviceDesc(regStringValue(hkeyLocalMachine, sub, "FriendlyName"))
		if name == "" {
			name = cleanDeviceDesc(regStringValue(hkeyLocalMachine, sub, "DeviceDesc"))
		}
		if name == "" {
			name = L("(unknown device)", "(dispositivo sconosciuto)")
		}
		service := strings.TrimSpace(regStringValue(hkeyLocalMachine, sub, "Service"))
		dedupe := id + "|" + name + "|" + service
		if seen[dedupe] {
			continue
		}
		seen[dedupe] = true
		devices = append(devices, usbDevice{
			ID:         id,
			InstanceID: instanceID,
			Name:       name,
			Driver:     service,
			WinUSB:     isWinUSBDriver(service),
			Known:      service != "",
		})
	}
	sort.Slice(devices, func(i, j int) bool {
		if devices[i].ID != devices[j].ID {
			return devices[i].ID < devices[j].ID
		}
		return devices[i].Name < devices[j].Name
	})
	return devices, nil
}

// launchElevatedFile starts path elevated via UAC ("runas") and
// waits for it to close, so WSLe can print the next steps after.
func launchElevatedFile(path string) error {
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, _ := syscall.UTF16PtrFromString(path)
	info := shellExecuteInfo{
		fMask: 0x00000040, // SEE_MASK_NOCLOSEPROCESS
		verb:  verb,
		file:  file,
		show:  1, // SW_SHOWNORMAL
	}
	info.cbSize = uint32(unsafe.Sizeof(info))
	r, _, callErr := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		return fmt.Errorf(L("UAC elevation failed: %v", "elevazione UAC fallita: %v"), callErr)
	}
	if info.process != 0 {
		defer syscall.CloseHandle(syscall.Handle(info.process))
		procWaitForSingle.Call(info.process, 0xFFFFFFFF)
	}
	return nil
}

// usbRestoreInstances returns every present instance of one VID:PID
// (no dedupe: restore must remove each WinUSB instance by ID).
func usbRestoreInstances(id string) ([]usbDevice, error) {
	instanceIDs, err := presentUSBInstanceIDs()
	if err != nil {
		return nil, err
	}
	var out []usbDevice
	for _, instanceID := range instanceIDs {
		if parseUSBInstanceID(instanceID) != id {
			continue
		}
		sub := usbEnumSubkey + `\` + instanceID
		name := cleanDeviceDesc(regStringValue(hkeyLocalMachine, sub, "FriendlyName"))
		if name == "" {
			name = cleanDeviceDesc(regStringValue(hkeyLocalMachine, sub, "DeviceDesc"))
		}
		if name == "" {
			name = L("(unknown device)", "(dispositivo sconosciuto)")
		}
		service := strings.TrimSpace(regStringValue(hkeyLocalMachine, sub, "Service"))
		out = append(out, usbDevice{
			ID:         id,
			InstanceID: instanceID,
			Name:       name,
			Driver:     service,
			WinUSB:     isWinUSBDriver(service),
			Known:      service != "",
		})
	}
	return out, nil
}
