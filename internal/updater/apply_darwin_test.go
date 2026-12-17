package updater

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestBundleSwapWaitsForDesktopAndService(t *testing.T) {
	for _, tc := range []struct {
		name                               string
		desktopAlive, busy, stopRuns, swap bool
	}{
		{"desktop timeout", true, false, false, false},
		{"busy service", false, true, false, false},
		{"busy service stop runs", false, true, true, true},
		{"idle service", false, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, "Current.app")
			stage := filepath.Join(root, "stage")
			next := filepath.Join(stage, "Next.app")
			for _, dir := range []string{target, next} {
				if err := os.MkdirAll(filepath.Join(dir, "Contents", "MacOS"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			cli := filepath.Join(target, "Contents", "MacOS", "Cove")
			cliScript := `#!/bin/sh
if [ "$*" = "serve --prepare-update --stop-runs" ]; then
  exit 0
fi
if [ "$*" = "serve --prepare-update" ] && [ "$BUSY" = false ]; then
  exit 0
fi
echo "prepare-update rejected: $*" >&2
exit 1
`
			if err := os.WriteFile(cli, []byte(cliScript), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(next, "new"), nil, 0644); err != nil {
				t.Fatal(err)
			}
			pid := "99999999"
			if tc.desktopAlive {
				pid = strconv.Itoa(os.Getpid())
			}
			stopFlag := "0"
			if tc.stopRuns {
				stopFlag = "1"
			}
			cmd := exec.Command("/bin/sh", "-c", "sleep() { :; }\nopen() { :; }\n"+macOSBundleSwap, "test", pid, next, target, stage, stopFlag)
			cmd.Env = append(os.Environ(), "BUSY="+strconv.FormatBool(tc.busy))
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.swap {
				t.Fatalf("swap success = %v, want %v (%s)", err == nil, tc.swap, out)
			}
			want := cli
			if tc.swap {
				want = filepath.Join(target, "new")
			}
			if _, err := os.Stat(want); err != nil {
				t.Fatal(err)
			}
			// Failed prepare-update must clean up the staging directory and log the error.
			if tc.busy && !tc.stopRuns {
				if _, err := os.Stat(stage); !os.IsNotExist(err) {
					t.Fatalf("expected staging dir %s cleaned up on abort, stat err=%v", stage, err)
				}
				logBytes, err := os.ReadFile(filepath.Join(root, "updater.log"))
				if err != nil || !strings.Contains(string(logBytes), "prepare-update rejected") {
					t.Fatalf("expected updater.log with prepare-update stderr, err=%v log=%q", err, string(logBytes))
				}
			}
		})
	}
}
