package coveui

import (
	"slices"
	"strings"

	"cove/internal/bots"
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type botQueueDragPayload struct {
	QueueKey string
	FromIdx  int
}

func (a *App) botQueue(key string) []QueuedMessage {
	if a.bots == nil || a.bots.queues == nil {
		return nil
	}
	return a.bots.queues[key]
}

func (a *App) enqueueBotMessage(key string, msg QueuedMessage) int {
	st := a.ensureBotsState()
	if st.queues == nil {
		st.queues = make(map[string][]QueuedMessage)
	}
	if msg.ID == "" {
		msg.ID = a.nextID("bqm")
	}
	st.queues[key] = append(st.queues[key], msg)
	pos := len(st.queues[key])
	a.markBots()
	a.showToast(a.tf("toast.queuedMessage", map[string]any{"pos": pos}))
	return pos
}

func (a *App) popBotQueuedMessage(key string) (QueuedMessage, bool) {
	st := a.ensureBotsState()
	q := st.queues[key]
	if len(q) == 0 {
		return QueuedMessage{}, false
	}
	next := q[0]
	if len(q) == 1 {
		delete(st.queues, key)
	} else {
		st.queues[key] = q[1:]
	}
	a.markBots()
	return next, true
}

func (a *App) moveBotQueuedMessage(key string, from, to int) {
	st := a.ensureBotsState()
	q := st.queues[key]
	if from < 0 || from >= len(q) || to < 0 || to >= len(q) || from == to {
		return
	}
	qm := q[from]
	if from < to {
		copy(q[from:to], q[from+1:to+1])
	} else {
		copy(q[to+1:from+1], q[to:from])
	}
	q[to] = qm
	st.queues[key] = q
	a.markBots()
}

func (a *App) editBotQueuedMessage(key string, idx int, restoreAttachments bool) {
	st := a.ensureBotsState()
	q := st.queues[key]
	if st.edit != nil || idx < 0 || idx >= len(q) {
		return
	}
	qm := q[idx]
	a.removeBotQueuedMessage(key, idx)
	var atts []Attachment
	if restoreAttachments {
		atts = cloneAttachments(qm.Attachments)
	}
	a.startBotEdit(&botMessageEdit{queueKey: key, queueIndex: idx, queued: qm}, qm.Text, atts)
}

func (a *App) removeBotQueuedMessage(key string, idx int) {
	st := a.ensureBotsState()
	q := st.queues[key]
	if idx < 0 || idx >= len(q) {
		return
	}
	q = slices.Delete(q, idx, idx+1)
	if len(q) == 0 {
		delete(st.queues, key)
	} else {
		st.queues[key] = q
	}
	a.markBots()
}

func (a *App) clearBotQueue(key string) {
	if a.bots == nil || a.bots.queues == nil {
		return
	}
	if _, ok := a.bots.queues[key]; !ok {
		return
	}
	delete(a.bots.queues, key)
	a.markBots()
}

func (a *App) clearBotQueuesMatching(substr string) {
	if a.bots == nil || a.bots.queues == nil || substr == "" {
		return
	}
	changed := false
	for k := range a.bots.queues {
		if strings.Contains(k, substr) {
			delete(a.bots.queues, k)
			changed = true
		}
	}
	if changed {
		a.markBots()
	}
}

func (a *App) isBotGroupActive(g *bots.BotGroup) bool {
	if g == nil {
		return false
	}
	for _, mid := range g.MemberBotIDs {
		if a.isBotRunActive(a.botRunKey(botViewGroup, g.ID+":"+mid)) {
			return true
		}
	}
	return false
}

func (a *App) cancelBotGroupRuns(g *bots.BotGroup) bool {
	if g == nil {
		return false
	}
	cancelled := false
	for _, mid := range g.MemberBotIDs {
		key := a.botRunKey(botViewGroup, g.ID+":"+mid)
		if a.bots != nil && a.bots.runs.cancel(key) {
			cancelled = true
		} else if a.isResidentBotRunActive(key) {
			a.cancelBotRun(key)
			cancelled = true
		}
	}
	if cancelled {
		a.markBots()
	}
	return cancelled
}

func (a *App) steerBotChatPrompt(botID, chatID string) {
	st := a.ensureBotsState()
	if st.edit != nil && st.edit.queueKey == "" {
		a.sendBotChatPrompt(botID, chatID)
		return
	}
	mgr := a.ensureBotsManager()
	if mgr == nil {
		return
	}
	txt := strings.TrimSpace(st.composerDraft.Peek())
	atts := cloneAttachments(st.composerAttachments)
	if txt == "" && len(atts) == 0 {
		return
	}
	txt = st.quote.take(txt)
	st.clearComposerDraft("chat:" + botID + ":" + chatID)
	b := mgr.BotByID(botID)
	if b == nil {
		return
	}
	if strings.HasPrefix(strings.ToLower(txt), "/worker ") {
		task := strings.TrimSpace(txt[len("/worker "):])
		if task != "" {
			a.dispatchBotWorker(b, chatID, task)
			return
		}
	}
	runKey := a.botRunKey(botViewChat, botID+":"+chatID)
	if a.isBotRunActive(runKey) {
		a.cancelBotRun(runKey)
		a.showToast(a.t("toast.steeredMessage"))
	}
	a.requestBotScrollBottom("chat:" + botID + ":" + chatID)
	a.startBotChatTurnWithAttachments(b, chatID, txt, atts)
}

func (a *App) steerBotChatQueuedMessage(botID, chatID string, idx int) {
	st := a.ensureBotsState()
	mgr := a.ensureBotsManager()
	if mgr == nil {
		return
	}
	runKey := a.botRunKey(botViewChat, botID+":"+chatID)
	q := st.queues[runKey]
	if idx < 0 || idx >= len(q) {
		return
	}
	b := mgr.BotByID(botID)
	if b == nil {
		return
	}
	qm := q[idx]
	a.removeBotQueuedMessage(runKey, idx)
	if a.isBotRunActive(runKey) {
		a.cancelBotRun(runKey)
		a.showToast(a.t("toast.steeredMessage"))
	}
	a.requestBotScrollBottom("chat:" + botID + ":" + chatID)
	a.startBotChatTurnWithAttachments(b, chatID, qm.Text, qm.Attachments)
}

func (a *App) drainBotChatQueue(botID, chatID string) {
	mgr := a.ensureBotsManager()
	if mgr == nil {
		return
	}
	runKey := a.botRunKey(botViewChat, botID+":"+chatID)
	if a.isBotRunActive(runKey) {
		return
	}
	b := mgr.BotByID(botID)
	if b == nil || b.Paused {
		return
	}
	chatExists := false
	for _, ch := range b.Chats {
		if ch.ID == chatID {
			chatExists = true
			break
		}
	}
	if !chatExists {
		a.clearBotQueue(runKey)
		return
	}
	next, ok := a.popBotQueuedMessage(runKey)
	if !ok {
		return
	}
	a.requestBotScrollBottom("chat:" + botID + ":" + chatID)
	a.startBotChatTurnWithAttachments(b, chatID, next.Text, next.Attachments)
}

func (a *App) steerBotWorkerPrompt(botID, workerID string) {
	st := a.ensureBotsState()
	mgr := a.ensureBotsManager()
	if mgr == nil {
		return
	}
	txt := strings.TrimSpace(st.composerDraft.Peek())
	atts := cloneAttachments(st.composerAttachments)
	if txt == "" && len(atts) == 0 {
		return
	}
	txt = st.quote.take(txt)
	st.clearComposerDraft("wk:" + botID + ":" + workerID)
	b := mgr.BotByID(botID)
	if b == nil {
		return
	}
	runKey := a.botRunKey(botViewWorker, workerID)
	if a.isBotRunActive(runKey) {
		a.cancelBotRun(runKey)
		a.showToast(a.t("toast.steeredMessage"))
	}
	a.requestBotScrollBottom("wk:" + botID + ":" + workerID)
	a.startBotWorkerTurnWithAttachments(b, workerID, txt, atts)
}

func (a *App) steerBotWorkerQueuedMessage(botID, workerID string, idx int) {
	st := a.ensureBotsState()
	mgr := a.ensureBotsManager()
	if mgr == nil {
		return
	}
	runKey := a.botRunKey(botViewWorker, workerID)
	q := st.queues[runKey]
	if idx < 0 || idx >= len(q) {
		return
	}
	b := mgr.BotByID(botID)
	if b == nil {
		return
	}
	qm := q[idx]
	a.removeBotQueuedMessage(runKey, idx)
	if a.isBotRunActive(runKey) {
		a.cancelBotRun(runKey)
		a.showToast(a.t("toast.steeredMessage"))
	}
	a.requestBotScrollBottom("wk:" + botID + ":" + workerID)
	a.startBotWorkerTurnWithAttachments(b, workerID, qm.Text, qm.Attachments)
}

func (a *App) drainBotWorkerQueue(botID, workerID string) {
	mgr := a.ensureBotsManager()
	if mgr == nil {
		return
	}
	runKey := a.botRunKey(botViewWorker, workerID)
	if a.isBotRunActive(runKey) {
		return
	}
	b := mgr.BotByID(botID)
	if b == nil || b.Paused {
		return
	}
	workerExists := false
	for _, w := range b.Workers {
		if w.ID == workerID {
			workerExists = true
			break
		}
	}
	if !workerExists {
		a.clearBotQueue(runKey)
		return
	}
	next, ok := a.popBotQueuedMessage(runKey)
	if !ok {
		return
	}
	a.requestBotScrollBottom("wk:" + botID + ":" + workerID)
	a.startBotWorkerTurnWithAttachments(b, workerID, next.Text, next.Attachments)
}

func (a *App) steerBotGroupPrompt(groupID string) {
	st := a.ensureBotsState()
	mgr := a.ensureBotsManager()
	if mgr == nil {
		return
	}
	txt := strings.TrimSpace(st.composerDraft.Peek())
	atts := cloneAttachments(st.composerAttachments)
	if txt == "" && len(atts) == 0 {
		return
	}
	txt = st.quote.take(txt)
	st.clearComposerDraft("grp:" + groupID)
	g := mgr.GroupByID(groupID)
	if g == nil {
		return
	}
	if a.cancelBotGroupRuns(g) {
		a.showToast(a.t("toast.steeredMessage"))
	}
	a.requestBotScrollBottom("grp:" + groupID)
	a.startBotGroupTurnWithAttachments(groupID, txt, atts)
}

func (a *App) steerBotGroupQueuedMessage(groupID string, idx int) {
	st := a.ensureBotsState()
	mgr := a.ensureBotsManager()
	if mgr == nil {
		return
	}
	queueKey := a.botRunKey(botViewGroup, groupID)
	q := st.queues[queueKey]
	if idx < 0 || idx >= len(q) {
		return
	}
	g := mgr.GroupByID(groupID)
	if g == nil {
		return
	}
	qm := q[idx]
	a.removeBotQueuedMessage(queueKey, idx)
	if a.cancelBotGroupRuns(g) {
		a.showToast(a.t("toast.steeredMessage"))
	}
	a.requestBotScrollBottom("grp:" + groupID)
	a.startBotGroupTurnWithAttachments(groupID, qm.Text, qm.Attachments)
}

func (a *App) drainBotGroupQueue(groupID string) {
	mgr := a.ensureBotsManager()
	if mgr == nil {
		return
	}
	queueKey := a.botRunKey(botViewGroup, groupID)
	g := mgr.GroupByID(groupID)
	if g == nil {
		a.clearBotQueue(queueKey)
		return
	}
	if a.isBotGroupActive(g) {
		return
	}
	next, ok := a.popBotQueuedMessage(queueKey)
	if !ok {
		return
	}
	a.requestBotScrollBottom("grp:" + groupID)
	a.startBotGroupTurnWithAttachments(groupID, next.Text, next.Attachments)
}

func (a *App) renderBotComposerCTA(
	pal components.Palette,
	keyPrefix string,
	isRunning bool,
	hasDraft bool,
	onSend func(),
	onSteer func(),
	onStop func(),
) {
	ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
		if isRunning && hasDraft {
			components.GhostButton(pal, a.t("chat.steer"), icons.arrowUp, pal.Warning, false).
				Key(keyPrefix + "-steer").
				OnClick(onSteer)
			components.PrimaryButton(pal, a.t("chat.queue"), icons.send).
				Key(keyPrefix + "-queue").
				OnClick(onSend)
			components.IconButton(pal, a.t("chat.stop"), icons.stopSquare, false).
				Key(keyPrefix + "-stop-icon").
				Tooltip(a.t("chat.stop")).
				OnClick(onStop)
			return
		}
		if isRunning {
			components.PrimaryButton(pal, a.t("chat.stop"), icons.stopSquare).
				Key(keyPrefix + "-stop").
				OnClick(onStop)
			return
		}
		components.Keycap(pal, "↵", false)
		components.PrimaryButton(pal, a.t("chat.send"), icons.send).
			Key(keyPrefix + "-send").
			OnClick(onSend)
	})
}

func (a *App) renderBotQueueStrip(
	pal components.Palette,
	queueKey string,
	isRunning bool,
	onSteer func(idx int),
	onEdit func(idx int),
	onRemove func(idx int),
	onClear func(),
	onMove func(from, to int),
) {
	if edit := a.bots.edit; edit != nil {
		onEdit = nil
		if edit.queueKey == queueKey {
			a.renderMessageEditBanner(pal, queueKey, a.t("chat.queueEdit"), func() { a.bots.cancelEdit(); a.markBots() })
		}
	}
	queue := a.botQueue(queueKey)
	if len(queue) == 0 {
		return
	}
	a.renderGenericQueueStrip(pal, "bot", queueKey, queue, isRunning, onSteer, onEdit, onRemove, onClear, onMove)
}

func (a *App) renderGenericQueueStrip(
	pal components.Palette,
	keyPrefix string,
	queueKey string,
	queue []QueuedMessage,
	isRunning bool,
	onSteer func(idx int),
	onEdit func(idx int),
	onRemove func(idx int),
	onClear func(),
	onMove func(from, to int),
) {
	if len(queue) == 0 {
		return
	}
	components.Card(pal).Key(keyPrefix+"-queue-strip-"+queueKey).Style(s.Padding(8, 12), s.Gap(5)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Icon(icons.listChecks).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.NoShrink(true))
				ui.Text(a.tf("chat.queueHeader", map[string]any{"count": len(queue)})).
					Style(s.FontSize(11.5), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted), s.SingleLine(true))
			})
			if len(queue) > 1 && onClear != nil {
				components.GhostButton(pal, a.t("chat.queueClear"), nil, pal.TextMuted, false).
					Key(keyPrefix + "-qm-clear-" + queueKey).
					OnClick(onClear)
			}
		})

		ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
			for i, qm := range queue {
				idx := i
				preview := strings.TrimSpace(qm.Text)
				if preview == "" && len(qm.Attachments) > 0 {
					preview = qm.Attachments[0].Name
				}
				preview = strings.ReplaceAll(preview, "\n", " ")

				overSig := ui.NewSignal(false)
				draggingSig := ui.NewSignal(false)

				row := ui.Row().Key(keyPrefix+"-qm-row-"+qm.ID).
					Style(
						s.Width(s.Fill),
						s.Padding(4, 6),
						s.Radius(7),
						s.Background(pal.SurfaceMuted),
						s.BorderWidth(1),
						s.BorderColor(s.Transparent),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Gap(8),
						s.Dynamic(func() s.Attr {
							if overSig.Get() {
								return s.Of(s.BorderColor(pal.PrimaryBg), s.Background(pal.SurfaceHover))
							}
							return s.Attr{}
						}),
					).
					OnDragOver(func(payload botQueueDragPayload, over bool) {
						overSig.Set(over && payload.QueueKey == keyPrefix+":"+queueKey && payload.FromIdx != idx)
					}).
					OnDrop(func(payload botQueueDragPayload, _ ui.Point) {
						overSig.Set(false)
						if onMove != nil && payload.QueueKey == keyPrefix+":"+queueKey && payload.FromIdx != idx {
							onMove(payload.FromIdx, idx)
						}
					})

				row.Children(func() {
					dragZone := ui.Row().Key(keyPrefix+"-qm-drag-"+qm.ID).
						Group().
						Style(
							s.Gap(7),
							s.Align(s.Center),
							s.Grow(1),
							s.MinWidth(0),
							s.Cursor(s.CursorGrab),
							s.Dynamic(func() s.Attr {
								if draggingSig.Get() {
									return s.Of(s.Cursor(s.CursorGrabbing), s.Opacity(0.45))
								}
								return s.Attr{}
							}),
						).
						Drag(botQueueDragPayload{QueueKey: keyPrefix + ":" + queueKey, FromIdx: idx}).
						OnDragging(func(d bool) {
							draggingSig.Set(d)
						})

					dragZone.Children(func() {
						ui.Icon(icons.gripVertical).Style(
							s.FontSize(12),
							s.TextColor(pal.TextMuted),
							s.GroupHover(s.TextColor(pal.TextSecondary)),
							s.NoShrink(true),
						)
						ui.Textf("%d", idx+1).
							Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.TextColor(pal.TextMuted), s.SingleLine(true), s.NoShrink(true))
						ui.Text(preview).
							Style(s.FontSize(12), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						if len(qm.Attachments) > 0 {
							ui.Row().Style(s.Gap(3), s.Align(s.Center), s.NoShrink(true)).Children(func() {
								ui.Icon(icons.paperclip).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
								ui.Textf("%d", len(qm.Attachments)).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(10.5), s.TextColor(pal.TextMuted), s.SingleLine(true))
							})
						}
					})

					ui.Row().Style(s.Gap(3), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						if onSteer != nil {
							steerLbl := a.t("chat.queueSendNow")
							steerCol := pal.TextSecondary
							if isRunning {
								steerLbl = a.t("chat.queueSteerNow")
								steerCol = pal.Warning
							}
							steerBtn := ui.ButtonBase().Key(keyPrefix+"-qm-steer-"+qm.ID).
								Style(
									s.Width(24),
									s.Height(24),
									s.Radius(6),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(pal.SurfaceHover)),
									components.HoverTransition,
									components.PressScale(0.92),
								).
								Label(steerLbl)
							steerBtn.Children(func() {
								ui.Icon(icons.arrowUp).Style(s.FontSize(12), s.TextColor(steerCol))
							})
							steerBtn.OnClick(func() {
								onSteer(idx)
							})
						}
						if onEdit != nil {
							components.IconButton(pal, a.t("chat.queueEdit"), icons.edit, false).
								Key(keyPrefix + "-qm-edit-" + qm.ID).
								OnClick(func() {
									onEdit(idx)
								})
						}
						if onRemove != nil {
							components.IconButton(pal, a.t("chat.queueRemove"), icons.closeX, false).
								Key(keyPrefix + "-qm-rm-" + qm.ID).
								OnClick(func() {
									onRemove(idx)
								})
						}
					})
				})
			}
		})
	})
}
