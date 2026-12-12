# Changelog

All notable changes to Cove are documented in this file.

Each release across all tracks (`v*.*.*`, `ios-v*.*.*`, `android-v*.*.*`, and `mobile-v*.*.*`) prepends its entry here in a dedicated `chore(release): <tag>` commit before tagging.

## v0.26.0 (2026-12-12)

Changes since `v0.25.0`.

- fix(sidebar): remember visibility and collapsed groups across restarts (#150)
- feat(agent): support the legacy Cursor Agent CLI over ACP (#149)
- feat(desktop): add per-chat speed controls for Codex, Claude and Hermes (#148)
- fix(ui): prevent model picker flicker when switching agents (#147)

## android-v0.6.0 (2026-12-12)

Changes since `android-v0.5.0`.

- fix(mobile): prevent duplicate pairings and revoke stale credentials (#144)
- fix(mobile): render Markdown images in chat paragraphs (#145)
- feat(desktop): monitor and stop Codex and Claude background tasks (#140)
- feat(chat): track agent questions across desktop and mobile (#137)
- feat(chat): group subagent activity under its parent tool (#139)
- fix(ui,mobile): refine unread lifecycle, sidebar menus, and mobile sync (#135)
- fix(agent): handle interactive questions across ACP and Pi (#133)
- feat(desktop): track GitHub PRs by worktree and CI results by chat (#129)
- feat(agent): use native session titles across Cove (#128)
- feat(desktop): add a setting for background chat tasks (#111)
- fix(codex): preserve Markdown lists in chat (#114)
- fix(remote): keep non-Git workspaces compatible with older iOS (#112)
- feat(agent): support all agent CLIs in WSL (#109)
- feat(remote): support custom external URL and port forwarding in Remote & Mobile settings (#102)
- feat(desktop): keep macOS agent chats running after quit (#105)
- feat(agent): add Oh My Pi and CodeBuddy support (#92)
- feat(agent): add Factory Droid (droid) support (#98)
- feat(remote): add self-hosted relay server, reverse tunnel, and Remote & Mobile settings (#93)
- feat(ui,git,core): support non-Git and multi-repo workspace folders (#94)

## ios-v0.6.0 (2026-12-12)

Changes since `ios-v0.5.0`.

- fix(mobile): prevent duplicate pairings and revoke stale credentials (#144)
- fix(mobile): render Markdown images in chat paragraphs (#145)
- feat(desktop): monitor and stop Codex and Claude background tasks (#140)
- feat(chat): track agent questions across desktop and mobile (#137)
- feat(chat): group subagent activity under its parent tool (#139)
- fix(ui,mobile): refine unread lifecycle, sidebar menus, and mobile sync (#135)
- fix(agent): handle interactive questions across ACP and Pi (#133)
- feat(desktop): track GitHub PRs by worktree and CI results by chat (#129)
- feat(agent): use native session titles across Cove (#128)
- fix(ios): keep Live Activities in sync and recover after dismissal (#123)
- feat(desktop): add a setting for background chat tasks (#111)
- fix(codex): preserve Markdown lists in chat (#114)
- fix(remote): keep non-Git workspaces compatible with older iOS (#112)
- feat(agent): support all agent CLIs in WSL (#109)
- feat(remote): support custom external URL and port forwarding in Remote & Mobile settings (#102)
- feat(desktop): keep macOS agent chats running after quit (#105)
- feat(agent): add Oh My Pi and CodeBuddy support (#92)
- feat(agent): add Factory Droid (droid) support (#98)
- feat(remote): add self-hosted relay server, reverse tunnel, and Remote & Mobile settings (#93)
- feat(ui,git,core): support non-Git and multi-repo workspace folders (#94)

## v0.25.0 (2026-12-12)

Changes since `v0.24.0`.

- fix(mobile): prevent duplicate pairings and revoke stale credentials (#144)
- feat(release): require changelog commit before tagging releases (#136)
- fix(mobile): render Markdown images in chat paragraphs (#145)
- fix(agent,ui): merge ACP free-form companion fields and collapse answered question cards (#142)
- feat(ui): add a searchable agent picker for new workspace chats (#143)
- feat(desktop): monitor and stop Codex and Claude background tasks (#140)
- feat(chat): track agent questions across desktop and mobile (#137)
- feat(chat): group subagent activity under its parent tool (#139)
- feat(chat): show tool outcomes, retries and expandable command output (#138)
- feat(chat): edit and resend the last user message (#141)
- fix(ui,mobile): refine unread lifecycle, sidebar menus, and mobile sync (#135)
- feat(desktop): add cross-agent handoff, review and verification (#134)
- fix(agent): handle interactive questions across ACP and Pi (#133)
