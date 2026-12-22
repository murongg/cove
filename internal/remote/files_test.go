package remote

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cove/internal/core"
)

func TestThreadMessageFilesDiscoverySecurityAndStreaming(t *testing.T) {
	dir := t.TempDir()
	outsideDir := t.TempDir()

	pdfBytes := []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF\n")
	quoteSubdir := filepath.Join(dir, "output")
	if err := os.MkdirAll(quoteSubdir, 0o700); err != nil {
		t.Fatal(err)
	}
	quotePath := filepath.Join(quoteSubdir, "报价单 2026.pdf")
	if err := os.WriteFile(quotePath, pdfBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	codePath := filepath.Join(dir, "main.go")
	codeBytes := []byte("package main\nfunc main() {}\n")
	if err := os.WriteFile(codePath, codeBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	htmlPath := filepath.Join(dir, "report.html")
	htmlBytes := []byte("<!doctype html><html><body>ok</body></html>")
	if err := os.WriteFile(htmlPath, htmlBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	userAttachPath := filepath.Join(outsideDir, "spec.csv")
	userAttachBytes := []byte("item,price\nwidget,10\n")
	if err := os.WriteFile(userAttachPath, userAttachBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	outsideSecret := filepath.Join(outsideDir, "secret.pdf")
	if err := os.WriteFile(outsideSecret, pdfBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	symlinkPath := filepath.Join(dir, "escape.pdf")
	symlinkCreated := os.Symlink(outsideSecret, symlinkPath) == nil

	quoteFileURL := (&url.URL{
		Scheme: "file",
		Path:   "/" + strings.TrimPrefix(filepath.ToSlash(quotePath), "/"),
	}).String()

	auth, err := NewAuthStore(filepath.Join(dir, "devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := auth.ExchangePairingCode(auth.CreatePairingCode(time.Minute), "Test Device")
	if err != nil {
		t.Fatal(err)
	}

	server := NewServer(imageThreadBackend{thread: core.Thread{
		ID:           "thread",
		WorktreePath: dir,
		Messages: []core.Message{
			{
				ID:   "m-link",
				Role: "assistant",
				Text: "已生成 [报价单](" + quoteFileURL + ") 与 [代码](main.go#L2) 以及 [Web](https://example.test/doc.pdf)",
			},
			{
				ID:   "m-bare-and-code",
				Role: "assistant",
				Text: "直接打开 " + quoteFileURL + " 或者检查 `report.html` 和 `missing.pdf`",
			},
			{
				ID:              "m-user",
				Role:            "user",
				Text:            "请分析附件",
				AttachmentFiles: []string{userAttachPath},
			},
			{
				ID:   "m-outside",
				Role: "assistant",
				Text: "[Outside](<" + filepath.ToSlash(outsideSecret) + ">) [Traversal](../secret.pdf) [Dir](output)",
			},
			{
				ID:   "m-symlink",
				Role: "assistant",
				Text: "[Escape](escape.pdf)",
			},
			{
				ID: "m-citations", Role: "assistant",
				Text: `:codex-file-citation{path="output/报价单 2026.pdf"} :codex-file-citation{path="` + outsideSecret + `"} :codex-file-citation{path="escape.pdf"}`,
			},
		},
	}}, auth)

	doGet := func(path, authToken, ifNoneMatch string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if authToken != "" {
			req.Header.Set("Authorization", "Bearer "+authToken)
		}
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		return rec
	}

	detail := doGet("/api/v1/threads/thread", token, "")
	if detail.Code != http.StatusOK {
		t.Fatalf("thread detail status = %d: %s", detail.Code, detail.Body.String())
	}
	var thread core.Thread
	if err := json.Unmarshal(detail.Body.Bytes(), &thread); err != nil {
		t.Fatal(err)
	}

	citations := thread.Messages[5]
	if strings.Contains(citations.Text, ":codex-") || len(citations.Files) != 1 || citations.Files[0].Name != "报价单 2026.pdf" {
		t.Fatalf("expected only the in-worktree citation: %+v", citations)
	}
	if rec := doGet("/api/v1/threads/thread/messages/m-citations/files/"+citations.Files[0].ID, token, ""); rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), pdfBytes) {
		t.Fatalf("cited file download: %d %q", rec.Code, rec.Body.String())
	}
	// 1. m-link: should discover quote PDF and main.go, ignore https:// link.
	mLink := thread.Messages[0]
	if len(mLink.Files) != 2 {
		t.Fatalf("m-link files = %+v", mLink.Files)
	}
	pdfFile := mLink.Files[0]
	if pdfFile.Name != "报价单 2026.pdf" || pdfFile.Path != "output/报价单 2026.pdf" || pdfFile.Size != int64(len(pdfBytes)) || pdfFile.MIMEType != "application/pdf" || pdfFile.Version == "" {
		t.Fatalf("unexpected pdf metadata: %+v", pdfFile)
	}
	// Overwriting the file with a newer mtime must bump Version even when byte size is unchanged.
	nextTime := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(quotePath, nextTime, nextTime); err != nil {
		t.Fatal(err)
	}
	detailAfter := doGet("/api/v1/threads/thread", token, "")
	var threadAfter core.Thread
	if err := json.Unmarshal(detailAfter.Body.Bytes(), &threadAfter); err != nil {
		t.Fatal(err)
	}
	if threadAfter.Messages[0].Files[0].Version == pdfFile.Version {
		t.Fatalf("expected Version to change after mtime update, still %q", pdfFile.Version)
	}
	if len(pdfFile.Links) != 1 || pdfFile.Links[0] != quoteFileURL {
		t.Fatalf("unexpected pdf links: %+v", pdfFile.Links)
	}
	goFile := mLink.Files[1]
	if goFile.Name != "main.go" || len(goFile.Links) != 1 || goFile.Links[0] != "main.go#L2" {
		t.Fatalf("unexpected code file metadata: %+v", goFile)
	}

	// Unauthenticated download must fail with 401.
	pdfEndpoint := "/api/v1/threads/thread/messages/m-link/files/" + pdfFile.ID
	if got := doGet(pdfEndpoint, "", ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d", got.Code)
	}

	// Inline download with ETag caching.
	got := doGet(pdfEndpoint, token, "")
	if got.Code != http.StatusOK {
		t.Fatalf("pdf status = %d", got.Code)
	}
	if got.Header().Get("Content-Type") != "application/pdf" {
		t.Fatalf("Content-Type = %q", got.Header().Get("Content-Type"))
	}
	if got.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}
	if !strings.HasPrefix(got.Header().Get("Content-Disposition"), "inline") {
		t.Fatalf("Content-Disposition = %q", got.Header().Get("Content-Disposition"))
	}
	if !bytes.Equal(got.Body.Bytes(), pdfBytes) {
		t.Fatalf("pdf body mismatch")
	}
	etag := got.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("missing ETag header")
	}
	if cached := doGet(pdfEndpoint, token, etag); cached.Code != http.StatusNotModified {
		t.Fatalf("conditional ETag status = %d, want 304", cached.Code)
	}

	// ?download=1 forces Content-Disposition: attachment.
	dl := doGet(pdfEndpoint+"?download=1", token, "")
	if dl.Code != http.StatusOK || !strings.HasPrefix(dl.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("download disposition = %q (status %d)", dl.Header().Get("Content-Disposition"), dl.Code)
	}

	// 2. m-bare-and-code: bare file:// URL and existing backtick file; missing.pdf filtered out.
	mBare := thread.Messages[1]
	if len(mBare.Files) != 2 {
		t.Fatalf("m-bare-and-code files = %+v", mBare.Files)
	}
	htmlFile := mBare.Files[1]
	if htmlFile.Name != "report.html" {
		t.Fatalf("expected report.html, got %+v", htmlFile)
	}
	// Active HTML files always force attachment disposition even without ?download=1.
	htmlResp := doGet("/api/v1/threads/thread/messages/m-bare-and-code/files/"+htmlFile.ID, token, "")
	if htmlResp.Code != http.StatusOK || !strings.HasPrefix(htmlResp.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("html response status=%d disp=%q", htmlResp.Code, htmlResp.Header().Get("Content-Disposition"))
	}
	if !bytes.Equal(htmlResp.Body.Bytes(), htmlBytes) {
		t.Fatalf("html body mismatch")
	}

	// 3. m-user: user-attached non-image file outside worktree is accessible and marked Attached.
	mUser := thread.Messages[2]
	if len(mUser.Files) != 1 || !mUser.Files[0].Attached || mUser.Files[0].Name != "spec.csv" {
		t.Fatalf("m-user files = %+v", mUser.Files)
	}
	userResp := doGet("/api/v1/threads/thread/messages/m-user/files/"+mUser.Files[0].ID, token, "")
	if userResp.Code != http.StatusOK || !bytes.Equal(userResp.Body.Bytes(), userAttachBytes) {
		t.Fatalf("user attachment status=%d body=%q", userResp.Code, userResp.Body.String())
	}

	// 4. m-outside: outside absolute paths, ../ traversal, and directories must not be exposed.
	if len(thread.Messages[3].Files) != 0 {
		t.Fatalf("outside/traversal/dir must not be exposed: %+v", thread.Messages[3].Files)
	}

	// 5. m-symlink: symlink escaping root must not be exposed or served.
	if symlinkCreated && len(thread.Messages[4].Files) != 0 {
		t.Fatalf("symlink escape must not be exposed: %+v", thread.Messages[4].Files)
	}

	// 6. Unknown file ID -> 404.
	if got := doGet("/api/v1/threads/thread/messages/m-link/files/nonexistent", token, ""); got.Code != http.StatusNotFound {
		t.Fatalf("unknown file status = %d", got.Code)
	}

	// 7. Go remote.Host.DownloadMessageFile streams over live httptest server.
	ts := httptest.NewServer(server)
	defer ts.Close()
	host := Host{URL: ts.URL, Token: token}
	var buf bytes.Buffer
	n, err := host.DownloadMessageFile(t.Context(), "thread", "m-link", pdfFile.ID, &buf)
	if err != nil {
		t.Fatalf("Host.DownloadMessageFile failed: %v", err)
	}
	if n != int64(len(pdfBytes)) || !bytes.Equal(buf.Bytes(), pdfBytes) {
		t.Fatalf("downloaded %d bytes, body=%q", n, buf.String())
	}
}
