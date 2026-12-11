package agent

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"cove/internal/process"
)

type wslCLI struct {
	launcher string
	distro   string
	pathEnv  string
}

const wslProbe = `PATH="$PATH:$HOME/.local/bin:$HOME/.codex/packages/standalone/current/bin"
printf "cove-wsl\000%s\000%s\000%s\000%s\000" "$WSL_DISTRO_NAME" "$PATH" "$(command -v codex)" "$(command -v claude)"`

func detectWSLCLIs(ctx context.Context) map[Provider]CLIStatus {
	if runtime.GOOS != "windows" {
		return nil
	}
	launcher, err := exec.LookPath("wsl.exe")
	if err != nil {
		return nil
	}
	return probeWSLCLIs(ctx, launcher)
}

func probeWSLCLIs(ctx context.Context, launcher string) map[Provider]CLIStatus {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	// Read the same shell initialization as an interactive WSL session so npm
	// shims and their Node runtime (e.g. nvm) are both on PATH. The inner sh
	// keeps the probe compatible with shells that use different syntax.
	cmd := exec.CommandContext(ctx, launcher, "--cd", "~", "--exec", "/bin/sh", "-c",
		`"${SHELL:-/bin/sh}" -lic "$1" || exec /bin/sh -c "$2"`, "cove", `exec /bin/sh -c '`+wslProbe+`'`, wslProbe)
	process.HideConsoleWindow(cmd)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return parseWSLCLIs(launcher, string(out))
}

func parseWSLCLIs(launcher, output string) map[Provider]CLIStatus {
	_, payload, found := strings.Cut(output, "cove-wsl\x00")
	if !found {
		return nil
	}
	fields := strings.SplitN(payload, "\x00", 5)
	if len(fields) != 5 || fields[0] == "" || strings.ContainsAny(fields[0], `/\`) {
		return nil
	}
	// Relative PATH entries from the login shell would resolve against the
	// worktree at launch time and could pick up a different executable.
	var dirs []string
	for _, dir := range strings.Split(fields[1], ":") {
		if strings.HasPrefix(dir, "/") {
			dirs = append(dirs, dir)
		}
	}
	wsl := &wslCLI{launcher: launcher, distro: fields[0], pathEnv: strings.Join(dirs, ":")}
	statuses := make(map[Provider]CLIStatus, 2)
	for i, p := range []Provider{ProviderCodex, ProviderClaude} {
		path := fields[i+2]
		if strings.HasPrefix(path, "/") {
			statuses[p] = CLIStatus{Provider: p, Binary: BinaryName(p), Installed: true, Path: path, wsl: wsl}
		}
	}
	return statuses
}

func (w *wslCLI) command(dir, binary string, args ...string) []string {
	if dir == "" {
		dir = "~"
	}
	return append([]string{w.launcher, "--distribution", w.distro, "--cd", dir, "--exec", "/usr/bin/env", "PATH=" + w.pathEnv, binary}, args...)
}

func (w *wslCLI) workDir(hostPath string) (string, error) {
	path := strings.ReplaceAll(hostPath, `\`, "/")
	server, rest, _ := strings.Cut(strings.TrimPrefix(path, "//"), "/")
	if strings.HasPrefix(path, "//") && (strings.EqualFold(server, "wsl.localhost") || strings.EqualFold(server, "wsl$")) {
		distro, path, _ := strings.Cut(rest, "/")
		if !strings.EqualFold(distro, w.distro) {
			return "", fmt.Errorf("WSL path %q is outside the %s distribution", hostPath, w.distro)
		}
		return "/" + path, nil
	}
	return hostPath, nil
}

func (w *wslCLI) linuxPaths(ctx context.Context, paths []string) ([]string, error) {
	converted := make([]string, len(paths))
	var windowsPaths []string
	var indices []int
	for i, path := range paths {
		dir, err := w.workDir(path)
		if err != nil {
			return nil, err
		}
		if dir == "" || (strings.HasPrefix(dir, "/") && !strings.HasPrefix(dir, "//")) {
			converted[i] = dir
			continue
		}
		windowsPaths = append(windowsPaths, dir)
		indices = append(indices, i)
	}
	if len(windowsPaths) == 0 {
		return converted, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// WSL may mount drives outside /mnt. Ask the selected distribution and
	// keep paths separate from the shell script, even if they contain spaces.
	argv := w.command("", "/bin/sh", "-c", `for file do path=$(wslpath -a -u "$file") || exit; printf "%s\000" "$path"; done`, "cove")
	cmd := exec.CommandContext(ctx, argv[0], append(argv[1:], windowsPaths...)...)
	process.HideConsoleWindow(cmd)
	cmd.WaitDelay = time.Second
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("convert Windows paths for WSL: %w", err)
	}
	translated := strings.Split(string(output), "\x00")
	if len(translated) != len(indices)+1 || translated[len(translated)-1] != "" {
		return nil, fmt.Errorf("WSL returned incomplete path translations")
	}
	for i, at := range indices {
		if !strings.HasPrefix(translated[i], "/") {
			return nil, fmt.Errorf("WSL could not translate path %q", windowsPaths[i])
		}
		converted[at] = translated[i]
	}
	return converted, nil
}

func (w *wslCLI) linuxRequest(ctx context.Context, req RunRequest) (RunRequest, error) {
	paths := []string{req.WorktreePath}
	paths = append(paths, req.AddDirs...)
	paths = append(paths, req.Images...)
	paths = append(paths, req.Files...)
	converted, err := w.linuxPaths(ctx, paths)
	if err != nil {
		return RunRequest{}, err
	}
	startImages := 1 + len(req.AddDirs)
	startFiles := startImages + len(req.Images)
	req.WorktreePath = converted[0]
	req.AddDirs = converted[1:startImages]
	for i, path := range req.Images {
		req.Prompt = strings.ReplaceAll(req.Prompt, "[Attached image: "+path+"]", "[Attached image: "+converted[startImages+i]+"]")
	}
	for i, path := range req.Files {
		req.Prompt = strings.ReplaceAll(req.Prompt, "[Attached file: "+path+"]", "[Attached file: "+converted[startFiles+i]+"]")
	}
	// Claude reads and encodes images on the Windows side before sending JSON.
	if req.Provider == ProviderCodex {
		req.Images = converted[startImages:startFiles]
	}
	return req, nil
}

func (s CLIStatus) startWSL(ctx context.Context, req RunRequest, onEvent func(Event)) (*RunHandle, error) {
	linux, err := s.wsl.linuxRequest(ctx, req)
	if err != nil {
		return nil, err
	}
	if req.Provider == ProviderCodex {
		argv := s.wsl.command(linux.WorktreePath, s.Path, buildCodexAppServerArgs(linux)...)
		return startCodexAppServerCommand(ctx, exec.Command(argv[0], argv[1:]...), req.WorktreePath, linux, s.wsl, onEvent)
	}
	argv := s.wsl.command(linux.WorktreePath, s.Path, buildClaudeStreamArgs(linux)...)
	// The protocol speaks Linux paths, but Cove still validates the original
	// Windows worktree and loads local Claude image attachments on the host.
	linux.WorktreePath = req.WorktreePath
	return startClaudeStreamCommand(ctx, exec.Command(argv[0], argv[1:]...), linux, onEvent)
}
