#!/usr/bin/env sh
# One-click installer & service setup for `cove serve` (Linux & macOS).
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/murongg/cove/main/scripts/install-serve.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/murongg/cove/main/scripts/install-serve.sh | sh -s -- --repo ~/code/my-project
#
# Run with --help for all options.

set -eu

TMP_DIR=""
cleanup() {
  if [ -n "${TMP_DIR:-}" ] && [ -d "$TMP_DIR" ]; then
    rm -rf "$TMP_DIR"
  fi
}
trap cleanup EXIT INT TERM

# --- Logging helpers ---

USE_COLOR=0
if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
  USE_COLOR=1
fi

info() {
  if [ "$USE_COLOR" -eq 1 ]; then
    printf '\033[1;34m==>\033[0m %s\n' "$*"
  else
    printf '==> %s\n' "$*"
  fi
}

ok() {
  if [ "$USE_COLOR" -eq 1 ]; then
    printf '\033[1;32m  ✓\033[0m %s\n' "$*"
  else
    printf '  [ok] %s\n' "$*"
  fi
}

warn() {
  if [ "$USE_COLOR" -eq 1 ]; then
    printf '\033[1;33mWarning:\033[0m %s\n' "$*" >&2
  else
    printf 'Warning: %s\n' "$*" >&2
  fi
}

die() {
  if [ "$USE_COLOR" -eq 1 ]; then
    printf '\033[1;31mError:\033[0m %s\n' "$*" >&2
  else
    printf 'Error: %s\n' "$*" >&2
  fi
  exit 1
}

usage() {
  cat <<'EOF'
Cove Serve One-Click Installer (Linux & macOS)

Usage:
  install-serve.sh [options]

Options:
  --version <tag>       Install a specific release version (e.g. v0.17.0; default: latest)
  --bin-dir <dir>       Directory for the `cove` CLI binary
                        (default: ~/.local/bin for non-root, /usr/local/bin for root)
  --app-dir <dir>       macOS only: parent directory for Cove.app (default: ~/.local/share/cove)
  --addr <host:port>    Listen address for `cove serve` (default: 0.0.0.0:8420)
  --host-name <name>    Display name shown in Cove Mobile
  --public-host <host>  Explicit host or URL advertised to mobile clients
  --hook-port <port>    Loopback HookServer port
  --repo <path>         Register a local Git repository path (repeatable)
  --no-tailscale        Do not auto-advertise Tailscale in the pairing QR (LAN only)
  --no-service          Install the `cove` binary only; skip systemd / launchd setup
  --no-start            Write the service configuration without starting it
  --reconfigure         Overwrite an existing service configuration on upgrade
  --uninstall           Stop and remove the `cove serve` service and installed binary
  -h, --help            Show this help message

Environment overrides:
  COVE_VERSION          Same as --version
  COVE_BIN_DIR          Same as --bin-dir
  COVE_APP_DIR          Same as --app-dir
  COVE_REPO             GitHub repository (default: murongg/cove)
  COVE_RELEASE_BASE_URL Override release download base URL (mirrors / testing)
  COVE_API_URL          Override GitHub API base URL (fallback version lookup)

Examples:
  curl -fsSL https://raw.githubusercontent.com/murongg/cove/main/scripts/install-serve.sh | sh
  curl -fsSL https://raw.githubusercontent.com/murongg/cove/main/scripts/install-serve.sh | sh -s -- --addr 0.0.0.0:8420 --repo ~/code/app
  curl -fsSL https://raw.githubusercontent.com/murongg/cove/main/scripts/install-serve.sh | sh -s -- --uninstall
EOF
}

# --- String & path helpers ---

has_cmd() {
  command -v "$1" >/dev/null 2>&1
}

is_root() {
  [ "$(id -u)" -eq 0 ]
}

# Escape a single argument for a systemd unit file (ExecStart / Environment).
# Uses ENVIRON and a character loop so escaping is identical across BSD awk, gawk, and mawk.
systemd_format_arg() {
  S="$1" awk 'BEGIN {
    s = ENVIRON["S"]
    n = length(s)
    needs_quote = (n == 0)
    out = ""
    for (i = 1; i <= n; i++) {
      c = substr(s, i, 1)
      if (c == " " || c == "\t" || c == "\047") {
        needs_quote = 1
        out = out c
      } else if (c == "\\") {
        needs_quote = 1
        out = out "\\\\"
      } else if (c == "\"") {
        needs_quote = 1
        out = out "\\\""
      } else if (c == "%") {
        needs_quote = 1
        out = out "%%"
      } else {
        out = out c
      }
    }
    if (needs_quote) {
      printf "\"%s\"", out
    } else {
      printf "%s", out
    }
  }'
}

# XML-escape a string for macOS launchd plist files.
# Uses ENVIRON and a character loop so escaping is identical across BSD awk, gawk, and mawk.
xml_escape() {
  S="$1" awk 'BEGIN {
    s = ENVIRON["S"]
    n = length(s)
    out = ""
    for (i = 1; i <= n; i++) {
      c = substr(s, i, 1)
      if (c == "&") {
        out = out "&amp;"
      } else if (c == "<") {
        out = out "&lt;"
      } else if (c == ">") {
        out = out "&gt;"
      } else if (c == "\"") {
        out = out "&quot;"
      } else if (c == "\047") {
        out = out "&apos;"
      } else {
        out = out c
      }
    }
    printf "%s", out
  }'
}

resolve_abs_dir() {
  raw_path="$1"
  if [ ! -d "$raw_path" ]; then
    die "Repository directory does not exist: $raw_path"
  fi
  (cd "$raw_path" && pwd)
}

ensure_abs_writable_dir() {
  raw_path="$1"
  mkdir -p "$raw_path" 2>/dev/null || die "Cannot create directory: ${raw_path} (check permissions or pass --bin-dir)"
  abs_path="$(cd "$raw_path" && pwd)"
  if [ ! -w "$abs_path" ]; then
    die "Directory is not writable: ${abs_path} (run with sudo or pass a writable --bin-dir)"
  fi
  printf '%s' "$abs_path"
}

build_service_path() {
  bin_dir="$1"
  result=""
  # Capture the caller's PATH plus standard locations so background daemons
  # can locate git, tailscale, and local coding agent CLIs.
  candidates="${bin_dir}:${PATH:-}:/opt/homebrew/bin:/usr/local/bin:${HOME}/.local/bin:${HOME}/.npm-global/bin:${HOME}/.cargo/bin:${HOME}/go/bin:/usr/bin:/bin:/usr/sbin:/sbin"
  old_ifs="$IFS"
  IFS=":"
  for entry in $candidates; do
    [ -n "$entry" ] || continue
    case ":$result:" in
      *":$entry:"*) ;;
      *)
        if [ -z "$result" ]; then
          result="$entry"
        else
          result="${result}:${entry}"
        fi
        ;;
    esac
  done
  IFS="$old_ifs"
  printf '%s' "$result"
}

# --- Platform detection ---

detect_os() {
  raw="${COVE_OS:-$(uname -s)}"
  case "$raw" in
    Linux|linux)   printf 'linux' ;;
    Darwin|darwin) printf 'darwin' ;;
    MINGW*|MSYS*|CYGWIN*|Windows*)
      die "Windows detected. Run the PowerShell installer instead: irm https://raw.githubusercontent.com/${REPO}/main/scripts/install-serve.ps1 | iex"
      ;;
    *)
      die "Unsupported operating system: $raw"
      ;;
  esac
}

detect_arch() {
  os_name="$1"
  raw="${COVE_ARCH:-$(uname -m)}"
  # Under Rosetta 2 on Apple Silicon, prefer the native arm64 build unless COVE_ARCH was forced.
  if [ -z "${COVE_ARCH:-}" ] && [ "$os_name" = "darwin" ] && [ "$raw" = "x86_64" ]; then
    if has_cmd sysctl && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || printf '0')" = "1" ]; then
      raw="arm64"
    fi
  fi
  case "$raw" in
    x86_64|amd64)  printf 'amd64' ;;
    aarch64|arm64) printf 'arm64' ;;
    *)
      die "Unsupported CPU architecture: $raw (supported: amd64, arm64)"
      ;;
  esac
}

# --- HTTP & checksum helpers ---

fetch_file() {
  url="$1"
  dest="$2"
  if has_cmd curl; then
    curl -fsSL --retry 3 --retry-delay 1 -o "$dest" "$url"
  elif has_cmd wget; then
    wget -q -O "$dest" "$url"
  else
    die "Neither curl nor wget is installed. Please install curl and try again."
  fi
}

resolve_latest_version() {
  release_base="$1"
  api_base="$2"
  repo="$3"
  resolved=""

  # Prefer the /releases/latest HTTP redirect to avoid GitHub's 60 req/hr unauthenticated API rate limit.
  if has_cmd curl; then
    final_url="$(curl -fsSL -o /dev/null -w '%{url_effective}' "${release_base}/latest" 2>/dev/null || true)"
    case "$final_url" in
      */tag/*)
        resolved="${final_url##*/tag/}"
        resolved="${resolved%%\?*}"
        resolved="${resolved%%#*}"
        resolved="${resolved%%/}"
        ;;
    esac
  elif has_cmd wget; then
    location_line="$(wget --max-redirect=10 --spider -S "${release_base}/latest" 2>&1 | awk '/^[[:space:]]*[Ll]ocation:/ { print $2 }' | tail -n 1 | tr -d '\r' || true)"
    case "$location_line" in
      */tag/*)
        resolved="${location_line##*/tag/}"
        resolved="${resolved%%\?*}"
        resolved="${resolved%%#*}"
        resolved="${resolved%%/}"
        ;;
    esac
  fi

  if [ -z "$resolved" ]; then
    api_tmp="${TMP_DIR}/latest.json"
    if fetch_file "${api_base}/repos/${repo}/releases/latest" "$api_tmp" 2>/dev/null; then
      resolved="$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$api_tmp" | head -n 1)"
    fi
  fi

  if [ -z "$resolved" ]; then
    die "Could not resolve the latest Cove release version. Pass --version vX.Y.Z explicitly."
  fi
  printf '%s' "$resolved"
}

validate_version() {
  v="$1"
  case "$v" in
    v*) ;;
    *) v="v${v}" ;;
  esac
  if ! printf '%s' "$v" | grep -Eq '^v[0-9A-Za-z._-]+$'; then
    die "Invalid version tag: $v"
  fi
  case "$v" in
    *..*|*/*) die "Invalid version tag: $v" ;;
  esac
  printf '%s' "$v"
}

compute_sha256() {
  file="$1"
  if has_cmd sha256sum; then
    sha256sum "$file" | awk '{print tolower($1)}'
  elif has_cmd shasum; then
    shasum -a 256 "$file" | awk '{print tolower($1)}'
  elif has_cmd openssl; then
    openssl dgst -sha256 "$file" | awk '{print tolower($NF)}'
  else
    die "No SHA-256 tool found (need sha256sum, shasum, or openssl)."
  fi
}

lookup_checksum() {
  asset_name="$1"
  sums_path="$2"
  awk -v target="$asset_name" '
    /^[[:space:]]*#/ || NF < 2 { next }
    {
      sum = tolower($1)
      name = $2
      sub(/^\*/, "", name)
      sub(/^.*\//, "", name)
      if (name == target) {
        print sum
        exit
      }
    }
  ' "$sums_path"
}

verify_checksum() {
  archive_path="$1"
  asset_name="$2"
  sums_path="$3"

  expected="$(lookup_checksum "$asset_name" "$sums_path")"

  if [ -z "$expected" ] || ! printf '%s' "$expected" | grep -Eq '^[0-9a-f]{64}$'; then
    die "SHA-256 checksum entry for ${asset_name} not found in SHA256SUMS.txt."
  fi

  actual="$(compute_sha256 "$archive_path")"
  if [ "$actual" != "$expected" ]; then
    die "SHA-256 checksum mismatch for ${asset_name} (expected ${expected}, got ${actual})."
  fi
  ok "Verified SHA-256 checksum (${asset_name})"
}

# --- Installation helpers ---

install_standalone_binary() {
  archive_path="$1"
  bin_dir="$2"
  bin_name="$3"
  extract_dir="${TMP_DIR}/extract"
  rm -rf "$extract_dir"
  mkdir -p "$extract_dir" "$bin_dir"

  tar -xzf "$archive_path" -C "$extract_dir"
  if [ ! -f "${extract_dir}/${bin_name}" ]; then
    die "Release archive did not contain the expected '${bin_name}' binary."
  fi

  # Stage in the target directory and mv atomically so upgrades succeed even while
  # an existing daemon process is running (avoids ETXTBSY on Linux).
  staged="${bin_dir}/.${bin_name}.new.$$"
  cp "${extract_dir}/${bin_name}" "$staged"
  chmod 0755 "$staged"
  mv -f "$staged" "${bin_dir}/${bin_name}"
  ok "Installed binary to ${bin_dir}/${bin_name}"
}

install_macos_bundle() {
  archive_path="$1"
  app_dir="$2"
  bin_dir="$3"
  extract_dir="${TMP_DIR}/extract"
  mkdir -p "$extract_dir" "$app_dir" "$bin_dir"

  if has_cmd ditto; then
    ditto -x -k "$archive_path" "$extract_dir"
  elif has_cmd unzip; then
    unzip -q "$archive_path" -d "$extract_dir"
  else
    die "Neither ditto nor unzip is available to extract ${archive_path}."
  fi

  extracted_app="${extract_dir}/Cove.app"
  if [ ! -f "${extracted_app}/Contents/MacOS/Cove" ]; then
    die "Release archive did not contain Cove.app/Contents/MacOS/Cove."
  fi

  chmod 0755 "${extracted_app}/Contents/MacOS/Cove"

  target_app="${app_dir}/Cove.app"
  staged_app="${app_dir}/.Cove.app.new.$$"
  backup_app="${app_dir}/.Cove.app.old.$$"
  rm -rf "$staged_app" "$backup_app"

  # Preserve the full .app bundle so Apple codesigning / notarization seals remain intact.
  mv "$extracted_app" "$staged_app"
  if [ -d "$target_app" ]; then
    mv "$target_app" "$backup_app"
  fi
  if ! mv "$staged_app" "$target_app"; then
    if [ -d "$backup_app" ]; then
      mv "$backup_app" "$target_app" || true
    fi
    die "Failed to move Cove.app into ${app_dir}"
  fi
  rm -rf "$backup_app"

  if has_cmd xattr && [ "$(uname -s)" = "Darwin" ]; then
    xattr -dr com.apple.quarantine "$target_app" 2>/dev/null || true
  fi

  tmp_link="${bin_dir}/.cove.link.$$"
  rm -f "$tmp_link"
  ln -s "${target_app}/Contents/MacOS/Cove" "$tmp_link"
  mv -f "$tmp_link" "${bin_dir}/cove"

  ok "Installed Cove.app to ${target_app}"
  ok "Linked CLI command at ${bin_dir}/cove"
}

# --- Service configuration ---

systemd_unit_path() {
  if is_root; then
    printf '/etc/systemd/system/cove-serve.service'
  else
    printf '%s/systemd/user/cove-serve.service' "${XDG_CONFIG_HOME:-$HOME/.config}"
  fi
}

launchd_plist_path() {
  printf '%s/Library/LaunchAgents/dev.cove.serve.plist' "$HOME"
}

write_systemd_unit() {
  unit_path="$1"
  service_bin="$2"
  service_path="$3"
  use_subcommand="$4"

  mkdir -p "$(dirname "$unit_path")"

  if [ "$use_subcommand" -eq 1 ]; then
    exec_cmd="$(systemd_format_arg "$service_bin") serve --addr $(systemd_format_arg "$SERVE_ADDR")"
  else
    exec_cmd="$(systemd_format_arg "$service_bin") --addr $(systemd_format_arg "$SERVE_ADDR")"
  fi
  if [ -n "$SERVE_HOST_NAME" ]; then
    exec_cmd="${exec_cmd} --host-name $(systemd_format_arg "$SERVE_HOST_NAME")"
  fi
  if [ -n "$SERVE_PUBLIC_HOST" ]; then
    exec_cmd="${exec_cmd} --public-host $(systemd_format_arg "$SERVE_PUBLIC_HOST")"
  fi
  if [ -n "$SERVE_HOOK_PORT" ]; then
    exec_cmd="${exec_cmd} --hook-port $(systemd_format_arg "$SERVE_HOOK_PORT")"
  fi
  if [ "$SERVE_NO_TAILSCALE" -eq 1 ]; then
    exec_cmd="${exec_cmd} --no-tailscale"
  fi
  if [ -n "$SERVE_REPOS" ]; then
    repo_args="$(printf '%s\n' "$SERVE_REPOS" | while IFS= read -r repo; do
      [ -n "$repo" ] || continue
      printf ' --repo %s' "$(systemd_format_arg "$repo")"
    done)"
    exec_cmd="${exec_cmd}${repo_args}"
  fi

  env_path_arg="$(systemd_format_arg "PATH=${service_path}")"
  if is_root; then
    wanted_by="multi-user.target"
  else
    wanted_by="default.target"
  fi

  cat > "$unit_path" <<EOF
[Unit]
Description=Cove Headless Daemon (cove serve)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
Environment=${env_path_arg}
ExecStart=${exec_cmd}
Restart=on-failure
RestartSec=5

[Install]
WantedBy=${wanted_by}
EOF
  ok "Wrote systemd service unit to ${unit_path}"
}

write_launchd_plist() {
  plist_path="$1"
  service_bin="$2"
  service_path="$3"
  use_subcommand="$4"
  log_dir="${HOME}/Library/Logs/cove"

  mkdir -p "$(dirname "$plist_path")" "$log_dir"

  out_log="${log_dir}/cove-serve.out.log"
  err_log="${log_dir}/cove-serve.err.log"

  {
    cat <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>dev.cove.serve</string>
  <key>ProgramArguments</key>
  <array>
    <string>$(xml_escape "$service_bin")</string>
EOF
    if [ "$use_subcommand" -eq 1 ]; then
      printf '    <string>serve</string>\n'
    fi
    cat <<EOF
    <string>--addr</string>
    <string>$(xml_escape "$SERVE_ADDR")</string>
EOF
    if [ -n "$SERVE_HOST_NAME" ]; then
      printf '    <string>--host-name</string>\n    <string>%s</string>\n' "$(xml_escape "$SERVE_HOST_NAME")"
    fi
    if [ -n "$SERVE_PUBLIC_HOST" ]; then
      printf '    <string>--public-host</string>\n    <string>%s</string>\n' "$(xml_escape "$SERVE_PUBLIC_HOST")"
    fi
    if [ -n "$SERVE_HOOK_PORT" ]; then
      printf '    <string>--hook-port</string>\n    <string>%s</string>\n' "$(xml_escape "$SERVE_HOOK_PORT")"
    fi
    if [ "$SERVE_NO_TAILSCALE" -eq 1 ]; then
      printf '    <string>--no-tailscale</string>\n'
    fi
    if [ -n "$SERVE_REPOS" ]; then
      printf '%s\n' "$SERVE_REPOS" | while IFS= read -r repo; do
        [ -n "$repo" ] || continue
        printf '    <string>--repo</string>\n    <string>%s</string>\n' "$(xml_escape "$repo")"
      done
    fi
    cat <<EOF
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key>
    <string>$(xml_escape "$service_path")</string>
  </dict>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>$(xml_escape "$out_log")</string>
  <key>StandardErrorPath</key>
  <string>$(xml_escape "$err_log")</string>
</dict>
</plist>
EOF
  } > "$plist_path"
  ok "Wrote macOS LaunchAgent plist to ${plist_path}"
}

start_systemd_service() {
  if ! has_cmd systemctl; then
    warn "systemctl not found; skipping service activation. Run 'cove serve' manually."
    return 1
  fi

  since_ts="$(date '+%Y-%m-%d %H:%M:%S' 2>/dev/null || true)"
  if is_root; then
    if [ ! -d /run/systemd/system ]; then
      warn "systemd does not appear to be active on this host; skipping service start."
      return 1
    fi
    systemctl daemon-reload
    systemctl enable cove-serve.service >/dev/null 2>&1 || systemctl enable cove-serve.service
    systemctl restart cove-serve.service
    ok "Started systemd service: cove-serve.service"
    show_systemd_pairing_info "" "$since_ts"
  else
    if ! systemctl --user show-environment >/dev/null 2>&1; then
      warn "systemd user session is not active (common in containers or non-login shells). Run 'cove serve' manually or start the unit from a login session."
      return 1
    fi
    systemctl --user daemon-reload
    systemctl --user enable cove-serve.service >/dev/null 2>&1 || systemctl --user enable cove-serve.service
    systemctl --user restart cove-serve.service
    ok "Started systemd user service: cove-serve.service"

    if has_cmd loginctl && [ -n "${USER:-}" ]; then
      linger="$(loginctl show-user "$USER" -p Linger 2>/dev/null || true)"
      if [ "$linger" != "Linger=yes" ]; then
        if loginctl enable-linger "$USER" >/dev/null 2>&1; then
          ok "Enabled systemd user lingering for ${USER} (service persists after logout)"
        else
          warn "To keep cove serve running after SSH logout, run: sudo loginctl enable-linger ${USER}"
        fi
      fi
    fi

    show_systemd_pairing_info "--user" "$since_ts"
  fi
  return 0
}

show_systemd_pairing_info() {
  user_flag="$1"
  since_ts="$2"
  has_cmd journalctl || return 0

  i=0
  logs=""
  while [ "$i" -lt 10 ]; do
    if [ -n "$user_flag" ]; then
      logs="$(journalctl --user -u cove-serve.service --since "${since_ts:-1 minute ago}" --no-pager -o cat 2>/dev/null || true)"
    else
      logs="$(journalctl -u cove-serve.service --since "${since_ts:-1 minute ago}" --no-pager -o cat 2>/dev/null || true)"
    fi
    case "$logs" in
      *"Pairing URI:"*)
        printf '\n%s\n' "$logs"
        return 0
        ;;
    esac
    sleep 1
    i=$((i + 1))
  done
  return 0
}

start_launchd_service() {
  plist_path="$1"
  out_log="${HOME}/Library/Logs/cove/cove-serve.out.log"

  if [ "$(uname -s)" != "Darwin" ] || ! has_cmd launchctl; then
    warn "launchctl not available; skipping service start."
    return 1
  fi

  prev_lines=0
  if [ -f "$out_log" ]; then
    prev_lines="$(wc -l < "$out_log" | tr -d ' ')"
  fi

  uid="$(id -u)"
  launchctl bootout "gui/${uid}" "$plist_path" >/dev/null 2>&1 || launchctl unload "$plist_path" >/dev/null 2>&1 || true

  if launchctl bootstrap "gui/${uid}" "$plist_path" >/dev/null 2>&1; then
    launchctl kickstart -k "gui/${uid}/dev.cove.serve" >/dev/null 2>&1 || true
  elif ! launchctl load -w "$plist_path" >/dev/null 2>&1; then
    warn "Could not load LaunchAgent into launchd (macOS requires an active user GUI session)."
    warn "Load it from a local terminal with: launchctl bootstrap gui/\$(id -u) ${plist_path}"
    return 1
  fi

  ok "Started macOS LaunchAgent: dev.cove.serve"

  i=0
  while [ "$i" -lt 10 ]; do
    if [ -f "$out_log" ]; then
      new_logs="$(tail -n +"$((prev_lines + 1))" "$out_log" 2>/dev/null || true)"
      case "$new_logs" in
        *"Pairing URI:"*)
          printf '\n%s\n' "$new_logs"
          return 0
          ;;
      esac
    fi
    sleep 1
    i=$((i + 1))
  done
  return 0
}

# --- Uninstall ---

do_uninstall() {
  os_name="$1"
  bin_dir="$2"
  app_dir="$3"

  info "Uninstalling cove serve (${os_name})"

  if [ "$os_name" = "linux" ]; then
    unit_path="$(systemd_unit_path)"
    if [ "$(uname -s)" = "Linux" ] && has_cmd systemctl; then
      if is_root; then
        systemctl disable --now cove-serve.service >/dev/null 2>&1 || true
      else
        systemctl --user disable --now cove-serve.service >/dev/null 2>&1 || true
      fi
    fi
    if [ -f "$unit_path" ]; then
      rm -f "$unit_path"
      ok "Removed ${unit_path}"
      if [ "$(uname -s)" = "Linux" ] && has_cmd systemctl; then
        if is_root; then
          systemctl daemon-reload >/dev/null 2>&1 || true
        else
          systemctl --user daemon-reload >/dev/null 2>&1 || true
        fi
      fi
    fi
    if [ -e "${bin_dir}/cove-serve" ] || [ -L "${bin_dir}/cove-serve" ]; then
      rm -f "${bin_dir}/cove-serve"
      ok "Removed ${bin_dir}/cove-serve"
    fi
    if [ -e "${bin_dir}/cove" ] || [ -L "${bin_dir}/cove" ]; then
      rm -f "${bin_dir}/cove"
      ok "Removed ${bin_dir}/cove"
    fi
    info "Uninstall complete. User preferences and paired devices were preserved at: ${XDG_CONFIG_HOME:-$HOME/.config}/cove"
  else
    plist_path="$(launchd_plist_path)"
    if [ "$(uname -s)" = "Darwin" ] && has_cmd launchctl && [ -f "$plist_path" ]; then
      uid="$(id -u)"
      launchctl bootout "gui/${uid}" "$plist_path" >/dev/null 2>&1 || launchctl unload "$plist_path" >/dev/null 2>&1 || true
    fi
    if [ -f "$plist_path" ]; then
      rm -f "$plist_path"
      ok "Removed ${plist_path}"
    fi
    if [ -e "${bin_dir}/cove-serve" ] || [ -L "${bin_dir}/cove-serve" ]; then
      rm -f "${bin_dir}/cove-serve"
      ok "Removed ${bin_dir}/cove-serve"
    fi
    if [ -L "${bin_dir}/cove" ] && [ -d "${app_dir}/Cove.app" ]; then
      rm -f "${bin_dir}/cove"
      ok "Removed ${bin_dir}/cove"
    fi
    if [ -d "${app_dir}/Cove.app" ]; then
      rm -rf "${app_dir}/Cove.app"
      ok "Removed ${app_dir}/Cove.app"
    fi
    info "Uninstall complete. User preferences and paired devices were preserved at: ${HOME}/Library/Application Support/cove"
  fi
}

# --- Environment diagnostics ---

print_environment_hints() {
  os_name="$1"
  bin_dir="$2"
  service_enabled="$3"
  cli_bin="$4"
  use_subcommand="$5"

  case ":${PATH:-}:" in
    *":${bin_dir}:"*) ;;
    *)
      warn "${bin_dir} is not in your PATH. Add this to your shell profile:"
      printf '  export PATH="%s:$PATH"\n' "$bin_dir"
      ;;
  esac

  if ! has_cmd git; then
    warn "'git' was not found on PATH. Install git so Cove can manage worktrees and diffs."
  fi

  found_agents=""
  for cli in claude codex agy opencode hermes zcode pi grok; do
    if has_cmd "$cli"; then
      if [ -z "$found_agents" ]; then
        found_agents="$cli"
      else
        found_agents="${found_agents}, ${cli}"
      fi
    fi
  done
  if [ -n "$found_agents" ]; then
    ok "Detected local coding agent CLIs: ${found_agents}"
  else
    warn "No supported coding agent CLI detected on PATH (claude, codex, agy, opencode, hermes, zcode, pi, grok)."
  fi

  if [ "$service_enabled" -eq 1 ]; then
    printf '\nUseful commands:\n'
    if [ "$os_name" = "linux" ]; then
      if is_root; then
        printf '  Status:   systemctl status cove-serve.service\n'
        printf '  Logs:     journalctl -u cove-serve.service -f\n'
        printf '  Restart:  systemctl restart cove-serve.service   # generates a fresh pairing code\n'
      else
        printf '  Status:   systemctl --user status cove-serve.service\n'
        printf '  Logs:     journalctl --user -u cove-serve.service -f\n'
        printf '  Restart:  systemctl --user restart cove-serve.service   # generates a fresh pairing code\n'
      fi
    else
      printf '  Logs:     tail -f "%s/Library/Logs/cove/cove-serve.out.log"\n' "$HOME"
      printf '  Restart:  launchctl kickstart -k gui/%s/dev.cove.serve   # generates a fresh pairing code\n' "$(id -u)"
    fi
  else
    printf '\nStart Cove headless daemon:\n'
    if [ "$use_subcommand" -eq 1 ]; then
      printf '  %s serve --addr %s\n' "$cli_bin" "$SERVE_ADDR"
    else
      printf '  %s --addr %s\n' "$cli_bin" "$SERVE_ADDR"
    fi
  fi
}

# --- Main entrypoint ---

main() {
  REPO="${COVE_REPO:-murongg/cove}"
  RELEASE_BASE_URL="${COVE_RELEASE_BASE_URL:-https://github.com/${REPO}/releases}"
  API_URL="${COVE_API_URL:-https://api.github.com}"

  VERSION="${COVE_VERSION:-}"
  BIN_DIR="${COVE_BIN_DIR:-}"
  APP_DIR="${COVE_APP_DIR:-${HOME}/.local/share/cove}"

  SERVE_ADDR="0.0.0.0:8420"
  SERVE_HOST_NAME=""
  SERVE_PUBLIC_HOST=""
  SERVE_HOOK_PORT=""
  SERVE_NO_TAILSCALE=0
  SERVE_REPOS=""

  INSTALL_SERVICE=1
  NO_START=0
  RECONFIGURE=0
  UNINSTALL=0
  HAS_SERVE_FLAGS=0

  while [ $# -gt 0 ]; do
    case "$1" in
      --version)
        [ $# -ge 2 ] || die "--version requires a value"
        VERSION="$2"
        shift 2
        ;;
      --version=*)
        VERSION="${1#*=}"
        shift
        ;;
      --bin-dir)
        [ $# -ge 2 ] || die "--bin-dir requires a value"
        BIN_DIR="$2"
        shift 2
        ;;
      --bin-dir=*)
        BIN_DIR="${1#*=}"
        shift
        ;;
      --app-dir)
        [ $# -ge 2 ] || die "--app-dir requires a value"
        APP_DIR="$2"
        shift 2
        ;;
      --app-dir=*)
        APP_DIR="${1#*=}"
        shift
        ;;
      --addr)
        [ $# -ge 2 ] || die "--addr requires a value"
        SERVE_ADDR="$2"
        HAS_SERVE_FLAGS=1
        shift 2
        ;;
      --addr=*)
        SERVE_ADDR="${1#*=}"
        HAS_SERVE_FLAGS=1
        shift
        ;;
      --host-name)
        [ $# -ge 2 ] || die "--host-name requires a value"
        SERVE_HOST_NAME="$2"
        HAS_SERVE_FLAGS=1
        shift 2
        ;;
      --host-name=*)
        SERVE_HOST_NAME="${1#*=}"
        HAS_SERVE_FLAGS=1
        shift
        ;;
      --public-host)
        [ $# -ge 2 ] || die "--public-host requires a value"
        SERVE_PUBLIC_HOST="$2"
        HAS_SERVE_FLAGS=1
        shift 2
        ;;
      --public-host=*)
        SERVE_PUBLIC_HOST="${1#*=}"
        HAS_SERVE_FLAGS=1
        shift
        ;;
      --hook-port)
        [ $# -ge 2 ] || die "--hook-port requires a value"
        SERVE_HOOK_PORT="$2"
        HAS_SERVE_FLAGS=1
        shift 2
        ;;
      --hook-port=*)
        SERVE_HOOK_PORT="${1#*=}"
        HAS_SERVE_FLAGS=1
        shift
        ;;
      --repo)
        [ $# -ge 2 ] || die "--repo requires a value"
        abs_repo="$(resolve_abs_dir "$2")"
        if [ -z "$SERVE_REPOS" ]; then
          SERVE_REPOS="$abs_repo"
        else
          SERVE_REPOS="${SERVE_REPOS}
${abs_repo}"
        fi
        HAS_SERVE_FLAGS=1
        shift 2
        ;;
      --repo=*)
        abs_repo="$(resolve_abs_dir "${1#*=}")"
        if [ -z "$SERVE_REPOS" ]; then
          SERVE_REPOS="$abs_repo"
        else
          SERVE_REPOS="${SERVE_REPOS}
${abs_repo}"
        fi
        HAS_SERVE_FLAGS=1
        shift
        ;;
      --no-tailscale)
        SERVE_NO_TAILSCALE=1
        HAS_SERVE_FLAGS=1
        shift
        ;;
      --no-service)
        INSTALL_SERVICE=0
        shift
        ;;
      --no-start)
        NO_START=1
        shift
        ;;
      --reconfigure)
        RECONFIGURE=1
        shift
        ;;
      --uninstall)
        UNINSTALL=1
        shift
        ;;
      -h|--help)
        usage
        exit 0
        ;;
      *)
        die "Unknown option: $1 (run with --help for usage)"
        ;;
    esac
  done

  OS="$(detect_os)"
  ARCH="$(detect_arch "$OS")"

  if [ -z "$BIN_DIR" ]; then
    if is_root; then
      BIN_DIR="/usr/local/bin"
    else
      BIN_DIR="${HOME}/.local/bin"
    fi
  fi

  if [ "$UNINSTALL" -eq 1 ]; then
    if [ -d "$BIN_DIR" ]; then
      BIN_DIR="$(cd "$BIN_DIR" && pwd)"
    fi
    if [ -d "$APP_DIR" ]; then
      APP_DIR="$(cd "$APP_DIR" && pwd)"
    fi
    do_uninstall "$OS" "$BIN_DIR" "$APP_DIR"
    exit 0
  fi

  BIN_DIR="$(ensure_abs_writable_dir "$BIN_DIR")"

  TMP_DIR="$(mktemp -d)"

  if [ -z "$VERSION" ] || [ "$VERSION" = "latest" ]; then
    info "Resolving latest Cove release from ${REPO}"
    VERSION="$(resolve_latest_version "$RELEASE_BASE_URL" "$API_URL" "$REPO")"
  fi
  VERSION="$(validate_version "$VERSION")"

  SUMS_URL="${RELEASE_BASE_URL}/download/${VERSION}/SHA256SUMS.txt"
  SUMS_PATH="${TMP_DIR}/SHA256SUMS.txt"
  fetch_file "$SUMS_URL" "$SUMS_PATH" || die "Failed to download ${SUMS_URL}"

  if [ "$OS" = "darwin" ]; then
    HEADLESS_ASSET="cove-serve-${VERSION}-macos-${ARCH}.tar.gz"
    FALLBACK_ASSET="Cove-${VERSION}-macos-${ARCH}.zip"
  else
    HEADLESS_ASSET="cove-serve-${VERSION}-linux-${ARCH}.tar.gz"
    FALLBACK_ASSET="Cove-${VERSION}-linux-${ARCH}.tar.gz"
  fi

  # Prefer the lightweight headless cove-serve package when published in this release;
  # fall back to the full desktop archive on older releases (e.g. <= v0.18.0).
  USE_HEADLESS=0
  if [ -n "$(lookup_checksum "$HEADLESS_ASSET" "$SUMS_PATH")" ]; then
    USE_HEADLESS=1
    ASSET_NAME="$HEADLESS_ASSET"
  else
    ASSET_NAME="$FALLBACK_ASSET"
    info "Headless cove-serve package not in ${VERSION}; falling back to full ${ASSET_NAME}"
  fi

  ARCHIVE_URL="${RELEASE_BASE_URL}/download/${VERSION}/${ASSET_NAME}"
  ARCHIVE_PATH="${TMP_DIR}/${ASSET_NAME}"

  info "Downloading ${ASSET_NAME} (${OS}/${ARCH})"
  fetch_file "$ARCHIVE_URL" "$ARCHIVE_PATH" || die "Failed to download ${ARCHIVE_URL}"

  verify_checksum "$ARCHIVE_PATH" "$ASSET_NAME" "$SUMS_PATH"

  info "Installing Cove Serve ${VERSION}"
  USE_SERVE_SUBCOMMAND=0
  if [ "$USE_HEADLESS" -eq 1 ]; then
    install_standalone_binary "$ARCHIVE_PATH" "$BIN_DIR" "cove-serve"
    CLI_BIN="${BIN_DIR}/cove-serve"
    SERVICE_BIN="${BIN_DIR}/cove-serve"
  elif [ "$OS" = "darwin" ]; then
    APP_DIR="$(ensure_abs_writable_dir "$APP_DIR")"
    install_macos_bundle "$ARCHIVE_PATH" "$APP_DIR" "$BIN_DIR"
    CLI_BIN="${BIN_DIR}/cove"
    SERVICE_BIN="${APP_DIR}/Cove.app/Contents/MacOS/Cove"
    USE_SERVE_SUBCOMMAND=1
  else
    install_standalone_binary "$ARCHIVE_PATH" "$BIN_DIR" "cove"
    CLI_BIN="${BIN_DIR}/cove"
    SERVICE_BIN="${BIN_DIR}/cove"
    USE_SERVE_SUBCOMMAND=1
  fi

  installed_ver="$("${CLI_BIN}" --version 2>&1 || true)"
  if [ -n "$installed_ver" ]; then
    ok "Verified executable: ${installed_ver}"
  fi

  service_active=0
  if [ "$INSTALL_SERVICE" -eq 1 ]; then
    service_path="$(build_service_path "$BIN_DIR")"
    if [ "$OS" = "linux" ]; then
      unit_path="$(systemd_unit_path)"
      if [ -f "$unit_path" ] && [ "$HAS_SERVE_FLAGS" -eq 0 ] && [ "$RECONFIGURE" -eq 0 ] && grep -Fq "$SERVICE_BIN" "$unit_path"; then
        ok "Preserved existing systemd unit at ${unit_path} (pass --reconfigure to overwrite)"
      else
        write_systemd_unit "$unit_path" "$SERVICE_BIN" "$service_path" "$USE_SERVE_SUBCOMMAND"
      fi
      if [ "$NO_START" -eq 0 ]; then
        if start_systemd_service; then
          service_active=1
        fi
      else
        ok "Skipped starting service (--no-start)"
        service_active=1
      fi
    else
      plist_path="$(launchd_plist_path)"
      if [ -f "$plist_path" ] && [ "$HAS_SERVE_FLAGS" -eq 0 ] && [ "$RECONFIGURE" -eq 0 ] && grep -Fq "$SERVICE_BIN" "$plist_path"; then
        ok "Preserved existing LaunchAgent at ${plist_path} (pass --reconfigure to overwrite)"
      else
        write_launchd_plist "$plist_path" "$SERVICE_BIN" "$service_path" "$USE_SERVE_SUBCOMMAND"
      fi
      if [ "$NO_START" -eq 0 ]; then
        if start_launchd_service "$plist_path"; then
          service_active=1
        fi
      else
        ok "Skipped starting service (--no-start)"
        service_active=1
      fi
    fi
  fi

  print_environment_hints "$OS" "$BIN_DIR" "$service_active" "$CLI_BIN" "$USE_SERVE_SUBCOMMAND"
}

main "$@"
