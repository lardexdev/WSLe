package main

import "fmt"

// sharedGuestSetup returns the bash block that installs the guest side
// of the shared folder under root ("" for a running guest, "/mnt" in
// the installer): config, mount helper and systemd unit.
//
// Why a helper instead of a plain mount oneshot: the old unit was
// Type=oneshot + Restart=on-failure, but systemd does not restart
// oneshot services, and with the wait-online units masked the mount
// raced DHCP - one failed attempt meant a red [FAILED] at boot and no
// ~/shared. The helper retries with backoff until the 9P server in
// wsle.exe answers (network up, server up), so boot never fails over
// the shared folder and the mount appears as soon as it can. Without
// /etc/wsle/shared.conf the unit is skipped cleanly (ConditionPathExists).
func sharedGuestSetup(root, user string, sharePort int) string {
	desc := L("WSLe Windows shared folder (9P via wsle.exe)",
		"WSLe cartella shared Windows (9P via wsle.exe)")
	return fmt.Sprintf(`mkdir -p %[1]s/etc/wsle %[1]s/etc/systemd/system %[1]s/usr/local/lib/wsle %[1]s/home/%[2]s/shared %[1]s/mnt
ln -sfn /home/%[2]s/shared %[1]s/mnt/shared
cat > %[1]s/etc/wsle/shared.conf <<CONF
WSLE_SHARED_USER=%[2]s
WSLE_SHARED_PORT=%[3]d
CONF
cat > %[1]s/usr/local/lib/wsle/wsle-shared-mount <<'HELPER'
#!/bin/bash
# WSLe shared folder: mount ~/shared via 9P/TCP from wsle.exe
# (10.0.2.2 is the host in QEMU user networking). Retries with
# backoff until the server answers: boot must never fail over this.
set -u
. /etc/wsle/shared.conf
target="/home/$WSLE_SHARED_USER/shared"
mkdir -p "$target"
delay=1
attempt=0
while true; do
  if mountpoint -q "$target"; then
    sleep 5
    continue
  fi
  attempt=$((attempt + 1))
  if mount -t 9p -o "trans=tcp,port=$WSLE_SHARED_PORT,version=9p2000,msize=65536,uname=$WSLE_SHARED_USER,dfltuid=1000,dfltgid=1000,cache=none,access=any" 10.0.2.2 "$target" 2>/dev/null; then
    echo "WSLe shared folder mounted on $target (9P 10.0.2.2:$WSLE_SHARED_PORT)"
    delay=1
    continue
  fi
  if [ "$attempt" = 1 ] || [ $((attempt %% 10)) = 0 ]; then
    echo "WSLe shared folder not reachable yet (9P 10.0.2.2:$WSLE_SHARED_PORT, attempt $attempt): retrying, is wsle.exe running the VM?"
  fi
  sleep "$delay"
  if [ "$delay" -lt 10 ]; then delay=$((delay + 1)); fi
done
HELPER
chmod 755 %[1]s/usr/local/lib/wsle/wsle-shared-mount
cat > %[1]s/etc/systemd/system/wsle-shared.service <<UNIT
[Unit]
Description=%[4]s
After=NetworkManager.service network.target
Wants=NetworkManager.service
ConditionPathExists=/etc/wsle/shared.conf

[Service]
Type=simple
ExecStart=/usr/local/lib/wsle/wsle-shared-mount
ExecStop=-/usr/bin/umount /home/%[2]s/shared
Restart=on-failure
RestartSec=3
TimeoutStartSec=infinity

[Install]
WantedBy=multi-user.target
UNIT
`, root, user, sharePort, desc)
}
