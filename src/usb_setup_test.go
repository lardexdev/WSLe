package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func TestDownloadZadigVerified(t *testing.T) {
	payload := []byte("fake-zadig-binary")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(payload)
	}))
	defer srv.Close()
	dir := t.TempDir()
	path, err := downloadZadig(dir, srv.URL+"/zadig-2.9.exe", sha256Hex(payload))
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("downloaded content mismatch: %q %v", got, err)
	}
	// Cached copy that verifies is reused without hitting the server.
	srv.Close()
	path2, err := downloadZadig(dir, srv.URL+"/zadig-2.9.exe", sha256Hex(payload))
	if err != nil || path2 != path {
		t.Fatalf("cache reuse failed: %s %v", path2, err)
	}
}

func TestDownloadZadigHashMismatchRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("tampered"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	if _, err := downloadZadig(dir, srv.URL, sha256Hex([]byte("expected"))); err == nil {
		t.Fatal("hash mismatch must be rejected")
	}
	if _, err := os.Stat(filepath.Join(dir, zadigFileName)); !os.IsNotExist(err) {
		t.Fatal("tampered file must not be left in place")
	}
	if _, err := os.Stat(filepath.Join(dir, zadigFileName+".part")); !os.IsNotExist(err) {
		t.Fatal("partial file must be removed")
	}
}

func TestDownloadZadigHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	if _, err := downloadZadig(t.TempDir(), srv.URL, zadigSHA256); err == nil {
		t.Fatal("HTTP 404 must fail")
	}
}

func TestZadigPinning(t *testing.T) {
	if zadigURL != "https://github.com/pbatard/libwdi/releases/download/v1.5.1/zadig-2.9.exe" {
		t.Fatalf("unexpected Zadig URL: %s", zadigURL)
	}
	if len(zadigSHA256) != 64 {
		t.Fatalf("pinned SHA256 must be 64 hex chars: %s", zadigSHA256)
	}
}

func TestParseVIDPID(t *testing.T) {
	cases := map[string]string{
		`VID_046D&PID_C52B`:           "046d:c52b",
		`USB\VID_0BDA&PID_2838\12345`: "0bda:2838",
		`VID_046D&PID_C52B&MI_00`:     "046d:c52b",
		`ROOT_HUB30`:                  "",
		`VID_046D`:                    "",
	}
	for in, want := range cases {
		if got := parseVIDPID(in); got != want {
			t.Errorf("parseVIDPID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseUSBInstanceID(t *testing.T) {
	cases := map[string]string{
		`USB\VID_046D&PID_C52B\6&1234&0&1`:          "046d:c52b",
		`USB\VID_1532&PID_0098&MI_00\7&abcd&0&0000`: "1532:0098",
		`usb\vid_0408&pid_403a\12345`:               "0408:403a",
		`USB\ROOT_HUB30\4&1234&0&0`:                 "",
		`USB\VID_046D\12345`:                        "",
		`PCI\VEN_8086&DEV_1234\3&1234&0&00`:         "",
		`HID\VID_046D&PID_C52B\8&1234&0&0000`:       "",
		`ACPI\PNP0A08\0`:                            "",
		``:                                          "",
	}
	for in, want := range cases {
		if got := parseUSBInstanceID(in); got != want {
			t.Errorf("parseUSBInstanceID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanDeviceDescAndDriver(t *testing.T) {
	if got := cleanDeviceDesc("@oem12.inf,%dev%;USB Serial Device"); got != "USB Serial Device" {
		t.Fatalf("cleanDeviceDesc: %q", got)
	}
	if got := cleanDeviceDesc("  Plain Name "); got != "Plain Name" {
		t.Fatalf("cleanDeviceDesc plain: %q", got)
	}
	for _, s := range []string{"WINUSB", "WinUSB", "libusb0", "libusbK"} {
		if !isWinUSBDriver(s) {
			t.Errorf("%s should count as WinUSB-family", s)
		}
	}
	for _, s := range []string{"USBSTOR", "usbser", "HidUsb", ""} {
		if isWinUSBDriver(s) {
			t.Errorf("%s should not count as WinUSB-family", s)
		}
	}
}

func TestUSBSetupRejectsBadID(t *testing.T) {
	c := &Config{DataDir: t.TempDir(), Distro: "Arch"}
	o := &options{subArgs: []string{"setup", "not-an-id"}}
	if code := cmdUSB(c, o); code != 1 {
		t.Fatalf("bad VID:PID must fail, got %d", code)
	}
}
