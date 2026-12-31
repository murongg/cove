package coveui

import (
	"strconv"
	"strings"
	"time"

	"cove/internal/bots"
)

// Snapshot keys for ui.DynamicOn regions on the Bots pages (local and remote).
//
// Streaming bot deltas bump botsRev / rb.rev on every thinking, tool-call, and
// text chunk. Subtrees that contain interactive controls (sidebar rows with
// HoverTransition, header/subheader actions, composer toolbars, queue strips,
// and the Send/Queue/Stop CTA) must be keyed on the exact structural and state
// fields they render rather than raw botsRev; otherwise each streaming delta
// destroys and recreates their ui.ButtonBase elements, causing hover highlights
// to flicker and dropping clicks whose mouse-down/mouse-up span a delta.

type botsFooterKey struct {
	locale          string
	residentEnabled bool
	connCount       int
}

type botsHeaderTitleKey struct {
	locale string
	title  string
}

type botsHeaderActionsKey struct {
	locale        string
	show          bool
	inspectorOpen bool
}

type botComposerCTAKey struct {
	locale    string
	isRunning bool
	hasDraft  bool
}

type botEditBannerKey struct {
	locale string
	show   bool
}

type botDistillStripKey struct {
	state      bots.DistillState
	chatID     string
	provider   string
	model      string
	startedAt  int64
	finishedAt int64
	added      int
	forgotten  int
	errText    string
	dismissed  int64
}

func makeBotDistillStripKey(st bots.DistillStatus, dismissedAt time.Time) botDistillStripKey {
	return botDistillStripKey{
		state:      st.State,
		chatID:     st.ChatID,
		provider:   st.Provider,
		model:      st.Model,
		startedAt:  st.StartedAt.UnixNano(),
		finishedAt: st.FinishedAt.UnixNano(),
		added:      st.Added,
		forgotten:  st.Forgotten,
		errText:    st.Error,
		dismissed:  dismissedAt.UnixNano(),
	}
}

type botChatSubheaderKey struct {
	locale         string
	present        bool
	botID          string
	name           string
	avatar         string
	provider       string
	model          string
	effort         string
	permissionMode string
	paused         bool
	chatID         string
	chatTitle      string
	chatOrigin     string
	canDeleteChat  bool
	distill        botDistillStripKey
}

type botChatToolbarKey struct {
	locale         string
	present        bool
	botID          string
	provider       string
	model          string
	effort         string
	modelActive    bool
	permissionMode string
	permActive     bool
	editing        bool
}

type botWorkerSubheaderKey struct {
	locale         string
	present        bool
	ownerChatTitle string
	title          string
	repoName       string
	branch         string
}

type botWorkerBannerKey struct {
	locale     string
	present    bool
	botName    string
	branch     string
	agentLabel string
	summary    string
}

type botWorkerToolbarKey struct {
	locale         string
	present        bool
	repoName       string
	branch         string
	permissionMode string
}

type botGroupSubheaderKey struct {
	locale      string
	present     bool
	groupID     string
	name        string
	memberCount int
	replyMode   string
}

type botInspUpkeepKey struct {
	locale       string
	present      bool
	botID        string
	tidyUp       bool
	lookAround   bool
	autoMemory   bool
	autoReset    string
	distillProv  string
	distillModel string
	distill      botDistillStripKey
	tidyBusy     bool
}

type navHistoryButtonsKey struct {
	locale          string
	backDisabled    bool
	forwardDisabled bool
}

type remoteBotsTopBarKey struct {
	locale    string
	hostLabel string
	title     string
}

type remoteBotChatSubheaderKey struct {
	locale         string
	present        bool
	botID          string
	name           string
	avatar         string
	provider       string
	model          string
	effort         string
	permissionMode string
	paused         bool
	chatID         string
	chatTitle      string
	chatOrigin     string
	canDeleteChat  bool
	modelActive    bool
	distill        botDistillStripKey
}

type remoteBotChatToolbarKey struct {
	locale         string
	present        bool
	botID          string
	provider       string
	model          string
	effort         string
	modelActive    bool
	permissionMode string
	permActive     bool
	autoResetMode  string
	hostLabel      string
	attCount       int
}

type remoteBotWorkerSubheaderKey struct {
	locale   string
	present  bool
	repoName string
	branch   string
}

func (a *App) botsSidebarTreeKey(mgr *bots.Manager, locale, q string, filter int) string {
	var sb strings.Builder
	sb.Grow(256)
	sb.WriteString(locale)
	sb.WriteByte('\x00')
	sb.WriteString(q)
	sb.WriteByte('\x00')
	sb.WriteString(strconv.Itoa(filter))
	sb.WriteByte('\x00')
	if mgr == nil {
		sb.WriteString("nil")
		return sb.String()
	}

	st := a.ensureBotsState()
	sb.WriteString(strconv.Itoa(int(st.viewKind)))
	sb.WriteByte('\x1f')
	sb.WriteString(st.activeBotID)
	sb.WriteByte('\x1f')
	sb.WriteString(st.activeChat)
	sb.WriteByte('\x1f')
	sb.WriteString(st.activeWkID)
	sb.WriteByte('\x1f')
	sb.WriteString(st.activeGrpID)
	sb.WriteByte('\x00')

	groups := mgr.Groups()
	sb.WriteString(strconv.Itoa(len(groups)))
	for _, g := range groups {
		sb.WriteByte('\x1e')
		sb.WriteString(g.ID)
		sb.WriteByte('\x1f')
		sb.WriteString(g.Name)
		sb.WriteByte('\x1f')
		sb.WriteString(strconv.Itoa(len(g.MemberBotIDs)))
	}
	sb.WriteByte('\x00')

	botsList := mgr.Bots()
	sb.WriteString(strconv.Itoa(len(botsList)))
	for _, b := range botsList {
		needs := botNeedsCount(b)
		activeConns := 0
		if !b.Paused {
			for _, c := range b.Connectors {
				if mgr.Connectors().ConnectedConfig(b, c) {
					activeConns++
				}
			}
		}
		sb.WriteByte('\x1e')
		sb.WriteString(b.ID)
		sb.WriteByte('\x1f')
		sb.WriteString(b.Name)
		sb.WriteByte('\x1f')
		sb.WriteString(b.Slug)
		sb.WriteByte('\x1f')
		sb.WriteString(b.Provider)
		sb.WriteByte('\x1f')
		sb.WriteString(b.Avatar)
		sb.WriteByte('\x1f')
		if b.Paused {
			sb.WriteByte('1')
		} else {
			sb.WriteByte('0')
		}
		sb.WriteByte('\x1f')
		sb.WriteString(strconv.Itoa(needs))
		sb.WriteByte('\x1f')
		sb.WriteString(strconv.Itoa(activeConns))
		// hasRunning only affects row visibility under the Running filter;
		// omit it in other filters so starting/stopping a run in All/Needs
		// never rebuilds unrelated hovered sidebar rows.
		if filter == 2 {
			hasRunning := false
			for _, w := range b.Workers {
				if w.Status == "running" || a.isBotRunActive(a.botRunKey(botViewWorker, w.ID)) {
					hasRunning = true
					break
				}
			}
			if !hasRunning {
				for _, ch := range b.Chats {
					if a.isBotRunActive(a.botRunKey(botViewChat, b.ID+":"+ch.ID)) {
						hasRunning = true
						break
					}
				}
			}
			sb.WriteByte('\x1f')
			if hasRunning {
				sb.WriteByte('1')
			} else {
				sb.WriteByte('0')
			}
		}
		sb.WriteByte('\x1d')
		sb.WriteString(strconv.Itoa(len(b.Chats)))
		for _, ch := range b.Chats {
			sb.WriteByte('\x1c')
			sb.WriteString(ch.ID)
			sb.WriteByte('\x1f')
			sb.WriteString(ch.Title)
			sb.WriteByte('\x1f')
			sb.WriteString(ch.Origin)
			sb.WriteByte('\x1f')
			sb.WriteString(strconv.Itoa(st.unreadChats[b.ID+":"+ch.ID]))
		}
		sb.WriteByte('\x1d')
		sb.WriteString(strconv.Itoa(len(b.Workers)))
		for _, w := range b.Workers {
			sb.WriteByte('\x1c')
			sb.WriteString(w.ID)
			sb.WriteByte('\x1f')
			sb.WriteString(w.ChatID)
			sb.WriteByte('\x1f')
			sb.WriteString(w.Branch)
			sb.WriteByte('\x1f')
			sb.WriteString(w.RepoName)
			sb.WriteByte('\x1f')
			sb.WriteString(w.Status)
			sb.WriteByte('\x1f')
			sb.WriteString(strconv.Itoa(w.Added))
		}
	}
	return sb.String()
}

func (a *App) snapshotBotChatSubheader(mgr *bots.Manager, botID, chatID, locale string) botChatSubheaderKey {
	key := botChatSubheaderKey{locale: locale}
	if mgr == nil {
		return key
	}
	curBot := mgr.BotByID(botID)
	if curBot == nil {
		return key
	}
	st := a.ensureBotsState()
	key.present = true
	key.botID = curBot.ID
	key.name = curBot.Name
	key.avatar = curBot.Avatar
	key.provider = curBot.Provider
	key.model = curBot.Model
	key.effort = curBot.Effort
	key.permissionMode = curBot.PermissionMode
	key.paused = curBot.Paused
	for i := range curBot.Chats {
		if curBot.Chats[i].ID == chatID {
			ch := &curBot.Chats[i]
			key.chatID = ch.ID
			key.chatTitle = ch.Title
			key.chatOrigin = ch.Origin
			key.canDeleteChat = len(curBot.Chats) > 1 && ch.ID != curBot.Chats[0].ID
			break
		}
	}
	var dismissedAt time.Time
	if st.distillDismissed != nil {
		dismissedAt = st.distillDismissed[curBot.ID]
	}
	key.distill = makeBotDistillStripKey(mgr.DistillStatus(curBot.ID), dismissedAt)
	return key
}

func (a *App) snapshotBotChatToolbar(mgr *bots.Manager, botID, locale string) botChatToolbarKey {
	key := botChatToolbarKey{locale: locale}
	if mgr == nil {
		return key
	}
	curBot := mgr.BotByID(botID)
	if curBot == nil {
		return key
	}
	st := a.ensureBotsState()
	key.present = true
	key.botID = curBot.ID
	key.provider = curBot.Provider
	key.model = curBot.Model
	key.effort = curBot.Effort
	key.modelActive = a.ModelPicker.Open && a.ModelPicker.ForBots && a.ModelPicker.BotTarget == "bot" && a.ModelPicker.BotID == curBot.ID
	key.permissionMode = curBot.PermissionMode
	key.permActive = st.permPickerOpen && !st.permPickerForSettings && st.permPickerBotID == curBot.ID
	key.editing = st.edit != nil
	return key
}

func (a *App) snapshotBotComposerCTA(locale string, isRunning, rawHasDraft bool) botComposerCTAKey {
	// When idle, renderBotComposerCTA always renders the Send button regardless
	// of draft text, so normalizing hasDraft prevents typing from rebuilding it.
	return botComposerCTAKey{
		locale:    locale,
		isRunning: isRunning,
		hasDraft:  isRunning && rawHasDraft,
	}
}

func (a *App) botQueueStripKey(locale, queueKey string, isRunning bool) string {
	st := a.ensureBotsState()
	editKey := ""
	editing := false
	if st.edit != nil {
		editing = true
		editKey = st.edit.queueKey
	}
	return encodeBotQueueStripKey(locale, queueKey, isRunning, editing, editKey, a.botQueue(queueKey))
}

func encodeBotQueueStripKey(locale, queueKey string, isRunning, editing bool, editQueueKey string, queue []QueuedMessage) string {
	var sb strings.Builder
	sb.Grow(96)
	sb.WriteString(locale)
	sb.WriteByte('\x00')
	sb.WriteString(queueKey)
	sb.WriteByte('\x00')
	if isRunning {
		sb.WriteByte('1')
	} else {
		sb.WriteByte('0')
	}
	if editing {
		sb.WriteByte('1')
	} else {
		sb.WriteByte('0')
	}
	sb.WriteString(editQueueKey)
	sb.WriteByte('\x00')
	sb.WriteString(strconv.Itoa(len(queue)))
	for _, qm := range queue {
		sb.WriteByte('\x1e')
		sb.WriteString(qm.ID)
		sb.WriteByte('\x1f')
		sb.WriteString(qm.Text)
		sb.WriteByte('\x1f')
		sb.WriteString(strconv.Itoa(len(qm.Attachments)))
		if len(qm.Attachments) > 0 {
			sb.WriteByte('\x1f')
			sb.WriteString(qm.Attachments[0].Name)
		}
	}
	return sb.String()
}

func (a *App) botAttachmentStripKey(locale string) string {
	st := a.ensureBotsState()
	if len(st.composerAttachments) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.Grow(64)
	sb.WriteString(locale)
	for _, att := range st.composerAttachments {
		sb.WriteByte('\x1e')
		sb.WriteString(att.ID)
		sb.WriteByte('\x1f')
		sb.WriteString(att.Name)
		sb.WriteByte('\x1f')
		sb.WriteString(att.Path)
		sb.WriteByte('\x1f')
		if att.IsImage {
			sb.WriteByte('1')
		} else {
			sb.WriteByte('0')
		}
		if att.IsDir {
			sb.WriteByte('1')
		} else {
			sb.WriteByte('0')
		}
		if att.Thumb != nil {
			sb.WriteByte('1')
		} else {
			sb.WriteByte('0')
		}
		sb.WriteByte('\x1f')
		sb.WriteString(strconv.FormatInt(att.Size, 10))
	}
	return sb.String()
}

func (a *App) botGroupToolbarKey(mgr *bots.Manager, locale, groupID, draft string) string {
	if mgr == nil {
		return ""
	}
	curGrp := mgr.GroupByID(groupID)
	if curGrp == nil {
		return ""
	}
	st := a.ensureBotsState()
	var mems []*bots.Bot
	for _, mid := range curGrp.MemberBotIDs {
		if mb := mgr.BotByID(mid); mb != nil {
			mems = append(mems, mb)
		}
	}
	mentioned, isAll := bots.ExtractMentionedBots(mems, draft)
	var sb strings.Builder
	sb.Grow(64)
	sb.WriteString(locale)
	sb.WriteByte('\x00')
	sb.WriteString(curGrp.ID)
	sb.WriteByte('\x00')
	if st.mentionForceOpen {
		sb.WriteByte('1')
	} else {
		sb.WriteByte('0')
	}
	if isAll {
		sb.WriteByte('1')
	} else {
		sb.WriteByte('0')
	}
	for _, mb := range mentioned {
		sb.WriteByte('\x1e')
		sb.WriteString(mb.ID)
		sb.WriteByte('\x1f')
		sb.WriteString(mb.Name)
		sb.WriteByte('\x1f')
		sb.WriteString(mb.Slug)
		sb.WriteByte('\x1f')
		sb.WriteString(mb.Avatar)
	}
	return sb.String()
}

func (r *remoteWorkspace) remoteBotsSidebarKey(rb *remoteBotsState, locale, q string, filter int) string {
	var sb strings.Builder
	sb.Grow(256)
	sb.WriteString(locale)
	sb.WriteByte('\x00')
	sb.WriteString(q)
	sb.WriteByte('\x00')
	sb.WriteString(strconv.Itoa(filter))
	sb.WriteByte('\x00')
	sb.WriteString(r.hostLabel())
	sb.WriteByte('\x00')
	sb.WriteString(strconv.Itoa(int(rb.viewKind)))
	sb.WriteByte('\x1f')
	sb.WriteString(rb.activeBotID)
	sb.WriteByte('\x1f')
	sb.WriteString(rb.activeChat)
	sb.WriteByte('\x1f')
	sb.WriteString(rb.activeWkID)
	sb.WriteByte('\x1f')
	sb.WriteString(rb.activeGrpID)
	sb.WriteByte('\x00')

	sb.WriteString(strconv.Itoa(len(rb.snap.Groups)))
	for _, g := range rb.snap.Groups {
		sb.WriteByte('\x1e')
		sb.WriteString(g.ID)
		sb.WriteByte('\x1f')
		sb.WriteString(g.Name)
	}
	sb.WriteByte('\x00')

	sb.WriteString(strconv.Itoa(len(rb.snap.Bots)))
	for _, b := range rb.snap.Bots {
		needs := botNeedsCount(b)
		sb.WriteByte('\x1e')
		sb.WriteString(b.ID)
		sb.WriteByte('\x1f')
		sb.WriteString(b.Name)
		sb.WriteByte('\x1f')
		sb.WriteString(b.Slug)
		sb.WriteByte('\x1f')
		sb.WriteString(b.Provider)
		sb.WriteByte('\x1f')
		sb.WriteString(b.Avatar)
		sb.WriteByte('\x1f')
		if b.Paused {
			sb.WriteByte('1')
		} else {
			sb.WriteByte('0')
		}
		sb.WriteByte('\x1f')
		sb.WriteString(strconv.Itoa(needs))
		if filter == 2 {
			hasRun := false
			for _, w := range b.Workers {
				if w.Status == "running" {
					hasRun = true
					break
				}
			}
			sb.WriteByte('\x1f')
			if hasRun {
				sb.WriteByte('1')
			} else {
				sb.WriteByte('0')
			}
		}
		sb.WriteByte('\x1d')
		sb.WriteString(strconv.Itoa(len(b.Chats)))
		for _, ch := range b.Chats {
			sb.WriteByte('\x1c')
			sb.WriteString(ch.ID)
			sb.WriteByte('\x1f')
			sb.WriteString(ch.Title)
			sb.WriteByte('\x1f')
			sb.WriteString(ch.Origin)
		}
		sb.WriteByte('\x1d')
		sb.WriteString(strconv.Itoa(len(b.Workers)))
		for _, w := range b.Workers {
			sb.WriteByte('\x1c')
			sb.WriteString(w.ID)
			sb.WriteByte('\x1f')
			sb.WriteString(w.ChatID)
			sb.WriteByte('\x1f')
			sb.WriteString(w.Branch)
			sb.WriteByte('\x1f')
			sb.WriteString(w.Status)
		}
	}
	return sb.String()
}

func (r *remoteWorkspace) remoteBotChatSubheaderKey(rb *remoteBotsState, botID, chatID, locale string) remoteBotChatSubheaderKey {
	key := remoteBotChatSubheaderKey{locale: locale}
	b := rb.botByID(botID)
	if b == nil {
		return key
	}
	a := r.app
	key.present = true
	key.botID = b.ID
	key.name = b.Name
	key.avatar = b.Avatar
	key.provider = b.Provider
	key.model = b.Model
	key.effort = b.Effort
	key.permissionMode = b.PermissionMode
	key.paused = b.Paused
	key.modelActive = a.ModelPicker.Open && a.ModelPicker.ForBots && a.ModelPicker.BotTarget == "remote-bot" && a.ModelPicker.BotID == b.ID && a.ModelPicker.RemoteHostURL == r.host.URL
	var ch *bots.BotChat
	for i := range b.Chats {
		if b.Chats[i].ID == chatID {
			ch = &b.Chats[i]
			break
		}
	}
	if ch == nil && len(b.Chats) > 0 {
		ch = &b.Chats[0]
	}
	if ch != nil {
		key.chatID = ch.ID
		key.chatTitle = ch.Title
		key.chatOrigin = ch.Origin
		key.canDeleteChat = len(b.Chats) > 1 && ch.ID != b.Chats[0].ID
	}
	var dismissedAt time.Time
	if rb.distillDismissed != nil {
		dismissedAt = rb.distillDismissed[b.ID]
	}
	key.distill = makeBotDistillStripKey(rb.snap.DistillStatus[b.ID], dismissedAt)
	return key
}

func (r *remoteWorkspace) remoteBotChatToolbarKey(rb *remoteBotsState, botID, scrollKey, locale string) remoteBotChatToolbarKey {
	key := remoteBotChatToolbarKey{locale: locale, hostLabel: r.hostLabel()}
	b := rb.botByID(botID)
	if b == nil {
		return key
	}
	a := r.app
	key.present = true
	key.botID = b.ID
	key.provider = b.Provider
	key.model = b.Model
	key.effort = b.Effort
	key.modelActive = a.ModelPicker.Open && a.ModelPicker.ForBots && a.ModelPicker.BotTarget == "remote-bot" && a.ModelPicker.BotID == b.ID && a.ModelPicker.RemoteHostURL == r.host.URL
	key.permissionMode = b.PermissionMode
	key.permActive = rb.permPickBotID == b.ID
	key.autoResetMode = b.AutoResetMode
	key.attCount = len(rb.composerAttachments[scrollKey])
	return key
}

func (r *remoteWorkspace) remoteBotQueueStripKey(rb *remoteBotsState, locale, queueKey string, isRunning bool) string {
	return encodeBotQueueStripKey(locale, queueKey, isRunning, false, "", rb.queueFor(queueKey))
}
