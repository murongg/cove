package coveui

import (
	"slices"

	"cove/internal/bots"
	"cove/internal/chatquote"
)

type botMessageEdit struct {
	key, targetID, tailID string
	previous              *botDraft
	queueKey              string
	queueIndex            int
	queued                QueuedMessage
}

func (a *App) editableBotChat(b *bots.Bot) (*bots.BotChat, int) {
	st := a.bots
	if b == nil || st.viewKind != botViewChat || st.activeBotID != b.ID {
		return nil, -1
	}
	key := a.botRunKey(botViewChat, b.ID+":"+st.activeChat)
	if a.isBotRunActive(key) || len(a.botQueue(key)) != 0 {
		return nil, -1
	}
	for i := range b.Chats {
		chat := &b.Chats[i]
		if chat.ID == st.activeChat {
			return chat, chat.EditableMessageIndex()
		}
	}
	return nil, -1
}

func (a *App) beginBotEdit(msgID string) bool {
	st := a.bots
	chat, i := a.editableBotChat(a.activeBot())
	if st.edit != nil || i < 0 {
		return false
	}
	m := chat.Messages[i]
	if msgID != "" && m.ID != msgID {
		return false
	}
	a.startBotEdit(&botMessageEdit{
		key: st.currentComposerKey(), targetID: m.ID, tailID: chat.Messages[len(chat.Messages)-1].ID,
	}, m.Text, botAttachmentsFromPaths(m.Attachments))
	return true
}

func (a *App) startBotEdit(edit *botMessageEdit, text string, attachments []Attachment) {
	st := a.bots
	edit.previous = st.saveDraft()
	quotes, body := chatquote.Split(text)
	st.loadDraft(&botDraft{text: body, quoted: quotes, composerAttachments: attachments, edit: edit})
	a.markBots()
	area := st.quote.area
	a.uiCtx.Post(func() {
		if st.edit == edit && area != nil && area.Valid() {
			area.Focus()
			end := len([]rune(body))
			area.SetTextSelection(end, end)
		}
	})
}

func (st *botsUIState) cancelEdit() {
	if e := st.edit; e != nil && e.queueKey != "" {
		q := st.queues[e.queueKey]
		st.queues[e.queueKey] = slices.Insert(q, min(len(q), e.queueIndex), e.queued)
	}
	st.finishEdit()
}

func (st *botsUIState) finishEdit() {
	if st.edit != nil {
		st.loadDraft(st.edit.previous)
	}
}

func (a *App) retryBotReply(replyID string) {
	st := a.bots
	chat, i := a.editableBotChat(a.activeBot())
	if st.edit != nil || i < 0 || i+1 >= len(chat.Messages) || chat.Messages[i+1].ID != replyID {
		return
	}
	m := chat.Messages[i]
	a.sendBotEdit(st.activeBotID, chat.ID, &botMessageEdit{key: st.currentComposerKey(), targetID: m.ID, tailID: replyID}, m.Text, botAttachmentsFromPaths(m.Attachments))
}

func (a *App) sendBotEdit(botID, chatID string, edit *botMessageEdit, text string, atts []Attachment) {
	st, mgr := a.bots, a.ensureBotsManager()
	chat, i := a.editableBotChat(mgr.BotByID(botID))
	if i < 0 || edit.key != "chat:"+botID+":"+chatID || chat.ID != chatID || chat.Messages[i].ID != edit.targetID {
		a.showToast(a.t("chat.editUnavailable"))
		return
	}
	// Resume would replay the obsolete turn. Only carry over local conversation since the last reset.
	var history Thread
	for _, m := range chat.Messages[:i] {
		switch {
		case m.Kind == bots.MessageKindContextReset || m.Kind == "origin" || (m.Kind == "user" && !m.IsLocalRequest()):
			history.Messages = nil
		case m.Kind == "user" || (m.Kind == "assistant" && len(history.Messages) > 0 && m.TriggerKind == ""):
			history.Messages = append(history.Messages, &Message{Text: m.Text, IsUser: m.Kind == "user"})
		}
	}
	if err := mgr.EditLastChatMessage(botID, chatID, edit.targetID, edit.tailID, text, botAttachmentPaths(atts)); err != nil {
		a.showToast(a.t("chat.editUnavailable"))
		return
	}
	st.finishEdit()
	a.markBots()
	a.requestBotScrollBottom(edit.key)
	a.runBotChatReply(mgr.BotByID(botID), chatID, text, atts, handoffExcerpt(&history, handoffBudget))
}
