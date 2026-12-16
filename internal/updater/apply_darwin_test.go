package updater

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

func TestBundleSwapWaitsForDesktopAndService(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		desktopAlive, busy, swap bool
	}{
		{"desktop timeout", true, false, false},
		{"busy service", false, true, false},
		{"idle service", false, false, true},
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
			if err := os.WriteFile(cli, []byte("#!/bin/sh\n[ \"$*\" = 'serve --prepare-update' ] && [ \"$BUSY\" = false ]\n"), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(next, "new"), nil, 0644); err != nil {
				t.Fatal(err)
			}
			pid := "99999999"
			if tc.desktopAlive {
				pid = strconv.Itoa(os.Getpid())
			}
			cmd := exec.Command("/bin/sh", "-c", "sleep() { :; }\nopen() { :; }\n"+macOSBundleSwap, "test", pid, next, target, stage)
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
		})
	}
}
