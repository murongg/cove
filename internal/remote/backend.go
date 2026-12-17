package remote

import (
	"context"
	"path/filepath"

	"cove/internal/config"
	"cove/internal/core"
)

// WorkspaceBackend is the minimal interface required by remote.Server.
// Both headless *core.Engine (`cove serve`) and desktop Cove's live in-process
// bridge implement this interface so mobile clients can sync directly with
// whichever host runtime is active.
type WorkspaceBackend interface {
	Bus() *core.EventBus
	Snapshot() core.Snapshot
	RefreshAllThreadDiffs(ctx context.Context)
	ListDirectory(dir string) (core.DirListing, error)
	RegisterRepo(ctx context.Context, path string) (core.Repo, error)
	CreateThread(ctx context.Context, in core.CreateThreadInput) (core.Thread, error)
	UpdateThread(ctx context.Context, id string, in core.UpdateThreadInput) (core.Thread, error)
	DeleteThread(ctx context.Context, id string, removeWorktree, discardIgnored bool) error
	ThreadByID(id string) (core.Thread, error)
	RefreshThreadDiffs(ctx context.Context, id string) ([]core.DiffFile, error)
	ThreadFileDiff(ctx context.Context, id, file string) (core.DiffFile, error)
	SendMessage(ctx context.Context, threadID string, in core.SendMessageInput) (core.Message, error)
	CancelThread(id string) error
	AnswerQuestion(ctx context.Context, threadID, questionID string, in core.AnswerQuestionInput) error
	ResolveApproval(id, decision string) (core.Approval, error)
	CommitAndPush(ctx context.Context, threadID, message string) (string, error)
	CreatePR(ctx context.Context, threadID, title, body string) (core.PRResult, error)
}

// Desktop hosts support editing the queue shared with the local workspace.
type queueBackend interface {
	UpdateQueue(ctx context.Context, threadID, messageID, action string) (bool, error)
}

// botApprovalBackend is implemented by the attached desktop workspace so the
// resident can unblock desktop-owned Bot tool approvals resolved remotely.
type botApprovalBackend interface {
	ResolveBotApproval(ctx context.Context, botID, itemID, hookApprovalID string, allow bool) bool
}

var _ WorkspaceBackend = (*core.Engine)(nil)

// DefaultAuthPath returns the shared paired-devices store path used by both
// desktop Cove and headless `cove serve` so paired phones stay authenticated.
func DefaultAuthPath() (string, error) {
	prefsPath, err := config.DefaultPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(prefsPath), "remote-devices.json"), nil
}
