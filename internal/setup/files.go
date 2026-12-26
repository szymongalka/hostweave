// SPDX-License-Identifier: AGPL-3.0-or-later

package setup

import (
	"net"
	"os"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/system"
)

const netUnit = `[Unit]
Description=hostweave: network interfaces (before Incus and BIRD)
Wants=network-online.target
After=network-online.target
Before=incus.service incus-startup.service bird.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=` + system.Root + `/bin/hostweave net-up

[Install]
WantedBy=multi-user.target
`

const agentUnit = `[Unit]
Description=hostweave: agent
After=hostweave-net.service incus.service bird.service
Wants=hostweave-net.service

[Service]
ExecStart=` + system.Root + `/bin/hostweave agent
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
`

// Incus does not start when it cannot listen on the mesh address. A Hostweave failure must not stop instances.
const sysctlConf = "net.ipv4.ip_nonlocal_bind = 1\n"

// installFiles copies the running program into place and creates the directories. BIRD reads them without root.
func installFiles() error {
	for _, d := range []string{system.Root, system.Root + "/bin", system.Root + "/etc", system.Root + "/systemd"} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
		if err := os.Chmod(d, 0o755); err != nil {
			return err
		}
	}
	bin := system.Root + "/bin/hostweave"
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe != bin {
		data, err := os.ReadFile(exe)
		if err != nil {
			return err
		}
		if err := system.WriteFile(bin, data, 0o755); err != nil {
			return err
		}
	}
	return system.Link(bin, "/usr/local/bin/hostweave")
}

func installServices() error {
	if err := installFiles(); err != nil {
		return err
	}
	for _, f := range []struct{ file, link, body string }{
		{"/systemd/hostweave-net.service", "/etc/systemd/system/hostweave-net.service", netUnit},
		{"/systemd/hostweave.service", "/etc/systemd/system/hostweave.service", agentUnit},
		{"/etc/sysctl.conf", "/etc/sysctl.d/99-hostweave.conf", sysctlConf},
	} {
		if err := system.WriteFile(system.Root+f.file, []byte(f.body), 0o644); err != nil {
			return err
		}
		if err := system.Link(system.Root+f.file, f.link); err != nil {
			return err
		}
	}
	if err := system.Sysctl("net.ipv4.ip_nonlocal_bind", "1"); err != nil {
		return err
	}
	if _, err := system.Run("sync"); err != nil { // the links must survive a power loss too
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "hostweave-net", "hostweave", "bird"}, {"stop", "hostweave"}, {"restart", "hostweave-net"}, {"start", "bird"}, {"restart", "hostweave"}} {
		if _, err := system.RunIn(time.Minute, "", "systemctl", args...); err != nil {
			return err
		}
	}
	return waitForAgent()
}

// waitForAgent makes commands run right after the installation work.
func waitForAgent() error {
	var err error
	for range 50 {
		var c net.Conn
		if c, err = net.Dial("unix", api.SocketPath); err == nil {
			return c.Close()
		}
		time.Sleep(200 * time.Millisecond)
	}
	return err
}
