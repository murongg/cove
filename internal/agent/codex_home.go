package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func codexHomeRoot() string {
	return RunRequest{}.codexHome()
}

func (req RunRequest) codexHome() string {
	root := strings.TrimSpace(req.getenv("CODEX_HOME"))
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return ""
		}
		root = filepath.Join(home, ".codex")
	}
	if req.CodexPrivate {
		return filepath.Join(root, "cove")
	}
	return root
}

func (req SessionHistoryRequest) codexHome() string {
	root := RunRequest{CodexPrivate: req.CodexPrivate}.codexHome()
	if req.CLI.InWSL() {
		root = req.CLI.wsl.hostPath(req.CLI.wsl.home + "/.codex")
		if root != "" && req.CodexPrivate {
			root = filepath.Join(root, "cove")
		}
	}
	return root
}

// Link only user configuration and credentials. Session files, indexes and
// SQLite databases must stay private even when CODEX_SQLITE_HOME is inherited.
func (req RunRequest) codexEnv() ([]string, error) {
	home := req.codexHome()
	if !filepath.IsAbs(home) {
		return nil, fmt.Errorf("invalid isolated CODEX_HOME %q", home)
	}
	if err := os.MkdirAll(home, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(home)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("invalid isolated CODEX_HOME %q", home)
	}
	for _, name := range strings.Fields(codexSharedFiles) {
		source, dest := filepath.Join(filepath.Dir(home), name), filepath.Join(home, name)
		if _, err := os.Stat(source); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		if err := os.Symlink(source, dest); err != nil {
			if !os.IsExist(err) {
				return nil, err
			}
			// Never overwrite a file created by Codex, e.g. during credential refresh.
			if target, err := os.Readlink(dest); err == nil && target != source {
				return nil, fmt.Errorf("unexpected Codex link %q", dest)
			}
		}
	}
	return []string{"CODEX_HOME=" + home, "CODEX_SQLITE_HOME=" + home}, nil
}

const codexSharedFiles = "auth.json config.toml AGENTS.md AGENTS.override.md skills rules hooks.json hooks plugins prompts themes"

// Create Linux symlinks inside the distribution. The executable and user
// arguments are positional parameters, never interpolated into the script.
const codexWSLLaunch = `root=${CODEX_HOME:-"$HOME/.codex"}
home=$root/cove
test ! -L "$home"
mkdir -p -m 700 "$home"
for file in ` + codexSharedFiles + `; do
 if [ -e "$root/$file" ] && [ ! -e "$home/$file" ]; then
  ln -sT "$root/$file" "$home/$file" || test -e "$home/$file"
 fi
done
export CODEX_HOME=$home CODEX_SQLITE_HOME=$home
bin=$1
shift
exec "$bin" -c "sqlite_home=\"$home\"" "$@"`
