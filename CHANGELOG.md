# Changelog

All notable changes to Cove are documented in this file.

Each release across all tracks (`v*.*.*`, `ios-v*.*.*`, `android-v*.*.*`, and `mobile-v*.*.*`) prepends its entry here in a dedicated `chore(release): <tag>` commit before tagging.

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
