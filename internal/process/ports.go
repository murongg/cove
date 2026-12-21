package process

import (
	"context"
	"net"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

// LocalListeners maps loopback-accessible TCP ports to the owning process's
// working directory when the platform exposes it. No connections are made.
func LocalListeners(ctx context.Context) (map[int]string, error) {
	if runtime.GOOS == "windows" {
		cmd := exec.CommandContext(ctx, "netstat.exe", "-ano", "-p", "TCP")
		HideConsoleWindow(cmd)
		out, err := cmd.Output()
		if err != nil {
			return nil, err
		}
		return netstatListeners(string(out)), nil
	}

	bin, err := exec.LookPath("lsof")
	if err != nil {
		if runtime.GOOS != "darwin" {
			return nil, err
		}
		bin = "/usr/sbin/lsof"
	}
	out, err := exec.CommandContext(ctx, bin, "-nP", "-iTCP", "-sTCP:LISTEN", "-F0pn").Output()
	if err != nil {
		// lsof also returns status 1 for an empty set.
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 || len(exit.Stderr) != 0 {
			return nil, err
		}
	}
	ports := make(map[int]string)
	owners := make(map[int]string)
	dirs := make(map[string]string)
	var pids []string
	parseLsof(string(out), func(pid, addr string) {
		if port := localPort(addr); port != 0 {
			owners[port] = pid
			if _, seen := dirs[pid]; !seen {
				dirs[pid] = ""
				pids = append(pids, pid)
			}
		}
	})
	if len(pids) == 0 {
		return ports, nil
	}
	// Query cwd only for listener PIDs. A process may exit between snapshots.
	out, err = exec.CommandContext(ctx, bin, "-nP", "-a", "-p", strings.Join(pids, ","), "-d", "cwd", "-F0pn").Output()
	if err != nil && len(out) == 0 {
		return nil, err
	}
	parseLsof(string(out), func(pid, dir string) { dirs[pid] = dir })
	for port, pid := range owners {
		ports[port] = dirs[pid]
	}
	return ports, nil
}

func parseLsof(out string, visit func(string, string)) {
	var pid string
	for f := range strings.SplitSeq(out, "\x00") {
		f = strings.TrimPrefix(f, "\n")
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case 'p':
			pid = f[1:]
		case 'n':
			if pid != "" {
				visit(pid, f[1:])
			}
		}
	}
}

func localPort(address string) int {
	host, port, err := net.SplitHostPort(address)
	if err != nil || (host != "*" && host != "0.0.0.0" && host != "::" && host != "127.0.0.1" && host != "::1") {
		return 0
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return 0
	}
	return int(n)
}

func netstatListeners(out string) map[int]string {
	ports := make(map[int]string)
	for line := range strings.SplitSeq(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 5 && fields[0] == "TCP" && fields[3] == "LISTENING" {
			if port := localPort(fields[1]); port != 0 {
				ports[port] = ""
			}
		}
	}
	return ports
}
