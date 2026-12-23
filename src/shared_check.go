package main

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"time"
)

// guestSharedState reports whether ~/shared is mounted in the running
// guest: "mounted", "not-mounted" or "unknown" (VM off / SSH not
// answering yet). Read-only, short timeout, key-only (BatchMode) so
// status/doctor never hang on a password prompt.
func guestSharedState(c *Config) string {
	if vmRunning(c) == 0 {
		return "unknown"
	}
	ssh, err := findSSH()
	if err != nil {
		return "unknown"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	base := sshArgs(c, false)
	args := append(base[:len(base)-1],
		"-o", "BatchMode=yes", "-o", "ConnectTimeout=3", base[len(base)-1],
		"mountpoint -q ~/shared && echo MOUNTED || echo NOTMOUNTED")
	out, err := exec.CommandContext(ctx, ssh, args...).Output()
	if err != nil {
		return "unknown"
	}
	switch strings.TrimSpace(string(out)) {
	case "MOUNTED":
		return "mounted"
	case "NOTMOUNTED":
		return "not-mounted"
	}
	return "unknown"
}

// sharedServerReachable checks the host side: while the VM runs, the
// 9P server inside wsle.exe must listen on the loopback share port.
func sharedServerReachable(c *Config) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", c.SharePort), 2*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}
