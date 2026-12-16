package coveui

import (
	"strings"

	"cove/internal/agent"
	"cove/internal/bots"
)

// botPermissionLabel translates canonical persisted permission mode keys into the active locale.
func (a *App) botPermissionLabel(mode string) string {
	if prefix, id, ok := strings.Cut(mode, ":"); ok && agent.UsesWorkspaceModes(agent.Provider(prefix)) {
		return id
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "build", "plan":
		return a.t("perm.opencode." + mode)
	case "accept edits":
		return a.t("bots.perm.acceptEdits")
	case "approve for me":
		return a.t("bots.perm.auto")
	case "full access":
		return a.t("bots.perm.full")
	default:
		return a.t("bots.perm.ask")
	}
}

func (a *App) botItemKindLabel(kind bots.ItemKind) string {
	if kind == bots.ItemKindDecision {
		return a.t("bots.kind.decision")
	}
	return a.t("bots.kind.approval")
}

func (a *App) botChatOriginLabel(origin string) string {
	if strings.EqualFold(strings.TrimSpace(origin), "home") {
		return a.t("bots.originHome")
	}
	return origin
}

func (a *App) botChatTitleLabel(title string) string {
	if strings.EqualFold(strings.TrimSpace(title), "home chat") {
		return a.t("bots.homeChatTitle")
	}
	return title
}

func (a *App) botSenderLabel(sender string) string {
	switch strings.ToLower(strings.TrimSpace(sender)) {
	case "owner · cove":
		return a.t("bots.senderOwnerCove")
	case "owner · step in":
		return a.t("bots.senderOwnerStepIn")
	case "owner":
		return a.t("bots.roleOwner")
	default:
		return sender
	}
}

func (a *App) botRoleLabel(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "owner":
		return a.t("bots.roleOwner")
	case "member":
		return a.t("bots.roleMember")
	default:
		return role
	}
}

func (a *App) botConnectorName(kind bots.ConnectorKind) string {
	key := "bots.conn." + string(kind) + ".name"
	if v := a.t(key); v != key {
		return v
	}
	return string(kind)
}

func (a *App) botConnectorDesc(kind bots.ConnectorKind, fallback string) string {
	key := "bots.conn." + string(kind) + ".desc"
	if v := a.t(key); v != key {
		return v
	}
	return fallback
}

func (a *App) botConnectorTransport(kind bots.ConnectorKind, fallback string) string {
	key := "bots.conn." + string(kind) + ".transport"
	if v := a.t(key); v != key {
		return v
	}
	return fallback
}

func (a *App) botConnectorHowToAsk(kind bots.ConnectorKind, fallback string) string {
	key := "bots.conn." + string(kind) + ".how"
	if v := a.t(key); v != key {
		return v
	}
	return fallback
}

// localizedBotTemplate returns a copy of tpl whose user-facing fields are translated
// into the current UI locale (falling back to the template's English defaults if absent).
func (a *App) localizedBotTemplate(tpl bots.BotTemplate) bots.BotTemplate {
	prefix := "bots.tpl.item." + tpl.ID + "."
	get := func(suffix, fallback string) string {
		k := prefix + suffix
		if v := a.t(k); v != k && strings.TrimSpace(v) != "" {
			return v
		}
		return fallback
	}
	out := tpl
	out.Name = get("name", tpl.Name)
	out.Desc = get("desc", tpl.Desc)
	out.SampleOutput = get("sample", tpl.SampleOutput)
	out.FirstSteps = get("firstSteps", tpl.FirstSteps)
	out.SkillTitle = get("skillTitle", tpl.SkillTitle)
	out.SkillDesc = get("skillDesc", tpl.SkillDesc)
	out.TriggerTitle = get("triggerTitle", tpl.TriggerTitle)
	out.TriggerDesc = get("triggerDesc", tpl.TriggerDesc)
	out.TriggerMode = get("triggerMode", tpl.TriggerMode)
	return out
}
