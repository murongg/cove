package process

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLocalListeners(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("synthetic lsof script")
	}
	dir := t.TempDir()
	script := `#!/bin/sh
case "$*" in
  *LISTEN*) printf 'p12\0\nn127.0.0.1:5173\0\nn[::1]:5173\0\np18\0\nn*:3000\0\np20\0\nn192.0.2.1:9000\0\n' ;;
  *cwd*) printf 'p12\0\nn/work/a b\0\np18\0\nn/work/two\0\n' ;;
  *) exit 2 ;;
esac`
	if err := os.WriteFile(filepath.Join(dir, "lsof"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	listeners, err := LocalListeners(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(listeners) != 2 || listeners[5173] != "/work/a b" || listeners[3000] != "/work/two" {
		t.Fatalf("listeners %v", listeners)
	}
}

func TestNetstatListeners(t *testing.T) {
	ports := netstatListeners("TCP    0.0.0.0:3000    0.0.0.0:0    LISTENING    16\r\nTCP  [::1]:5173 [::]:0 LISTENING 17\r\nTCP 127.0.0.1:8888 127.0.0.1:5500 ESTABLISHED 22")
	if _, ok := ports[3000]; !ok || len(ports) != 2 {
		t.Fatalf("listeners %v", ports)
	}
	if _, ok := ports[5173]; !ok {
		t.Fatal("missed IPv6")
	}
}
