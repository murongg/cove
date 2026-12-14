package config

// WorkspaceUpdate contains the complete index but only changed transcripts.
type WorkspaceUpdate struct {
	Prune    bool
	Index    Preferences
	Messages map[string][]SavedMessage
}

func (u WorkspaceUpdate) Save(path string) error {
	// Never replace inline history or prune files before every dirty transcript
	// and its referencing index have been committed.
	for id, msgs := range u.Messages {
		if err := SaveThreadMessages(path, id, msgs); err != nil {
			return err
		}
	}
	if err := SaveIndex(path, u.Index); err != nil {
		return err
	}
	if !u.Prune {
		return nil
	}
	active := make(map[string]bool, len(u.Index.Threads))
	for _, th := range u.Index.Threads {
		active[th.ID] = true
	}
	return PruneOrphanThreadFiles(path, active)
}

// SavedPrompt references staged files, never the upload bytes or UI thumbnails.
type SavedPrompt struct {
	ID              string            `json:"id"`
	Text            string            `json:"text"`
	QuotedFiles     []string          `json:"quoted_files,omitempty"`
	AttachedSummary string            `json:"attached_summary,omitempty"`
	PermissionMode  string            `json:"permission_mode,omitempty"`
	Attachments     []SavedAttachment `json:"attachments,omitempty"`
}

type SavedAttachment struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Size    int64  `json:"size,omitempty"`
	IsImage bool   `json:"is_image,omitempty"`
	IsDir   bool   `json:"is_dir,omitempty"`
}
