# Privacy and data flow

English | [简体中文](../zh-CN/privacy.md)

## On your Cove host

Cove keeps settings and workspace metadata in `preferences.json` and conversation history in `threads/` in the Cove configuration directory. By default that directory is `~/Library/Application Support/cove` on macOS, `${XDG_CONFIG_HOME:-$HOME/.config}/cove` on Linux, and `%AppData%\cove` on Windows. Chat history can include prompts, replies, and tool output. Cove can save copies of attachments and generated images locally. Cove computes diffs from the Git repositories and worktrees on the host.

## When data leaves the host

- **Agent CLI.** Cove passes prompts and selected attachments to the installed CLI. The CLI and its configured provider determine what is sent to the model, including any repository context or tool output the agent collects. The CLI may also keep its own session history.
- **Mobile sync.** A paired phone connects to your Cove host over LAN or Tailscale. It can receive workspace metadata, chats, tool output, approval requests, and requested diffs. Mobile credentials are stored in the iOS Keychain or encrypted using the Android Keystore. The host keeps pairing records in `remote-devices.json` and stores the bearer token as a hash. The phone sends a client ID so the host can replace the previous authorization when you pair again. This ID survives disconnection. iOS saves the vendor ID or a generated UUID in a separate device-only Keychain entry. Android keeps an existing UUID or, on new installations, uses a Cove-specific SHA-256 digest of the Android ID when available. The raw Android ID stays on the phone.
- **iOS push and Live Activities.** If you configure APNs on the host and the phone registers a push token, Apple receives the token and notification payload. Depending on the event, the payload can contain command text, repository and branch names, session snippets, or activity status.
- **Git and updates.** Pushes and pull requests use your configured Git remote and `gh`. Update checks contact release sources such as GitHub. CLI updates use the CLI's configured distribution channel.

## Optional desktop usage statistics

Desktop releases enable usage statistics by default solely to measure app traffic and feature use. Reporting starts after initial setup. You can turn it off during setup or under **Settings → General → Share usage statistics**. Cove remembers your choice across restarts. Development builds, the standalone service, and the mobile apps do not send these statistics.

The desktop app sends batches to `https://analytics.trackdock.dev/track` when you launch Cove or enable statistics, finish setup, add a project, create a worktree, open the terminal or Changes panel, pair a device, or start or finish a chat turn. Events include the time, Cove version, operating system, CPU architecture, and interface language. Chat turns also report the agent type, outcome, and duration. Trackdock sees the connection's IP address and may use it to estimate daily visitors, approximate location, and network provider.

At the start of a turn, Cove classifies it locally as the first turn of a new chat, the first turn of an existing chat that day, or a follow-up that day. New chats also report the mode (quick chat, main directory, or worktree). To avoid counting a chat twice after a restart, Cove keeps only the last local calendar date counted for that chat on your device. Opening an empty tab or restoring history does not count. The first two categories add up to daily active chats. Dividing all classified turns that day by daily active chats gives the average turns per active chat. These estimates exclude events lost during delivery failures.

Statistics exclude chat IDs and their hashes, titles, conversation content, code, paths, repository and branch names, commands, raw errors, account details, pairing credentials, installation IDs, and device identifiers. Turning the switch off stops reporting and discards pending events. It does not delete events already sent.

## Manage and share data

Delete a session in Cove to remove its local conversation history. Agent CLI histories and Git worktrees have separate controls. To invalidate a phone's pairing credentials, revoke it from the paired-device list in the mobile app's host settings or follow the [host-side removal steps](tailscale-setup.md#6-optional-harden-access). Turning off mobile sync stops new connections. To close any active connections, quit Cove or stop `cove serve` on the host.

Public issue reports can be read by anyone. Share only the relevant parts of logs or screenshots after removing tokens, pairing URLs, private paths, and repository contents. For private questions about this policy, email [hi@mrong.me](mailto:hi@mrong.me?subject=Cove%20privacy%20question).
