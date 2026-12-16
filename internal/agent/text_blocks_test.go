package agent

import "testing"

func TestTextBufferDeltasAndReplaceBlock(t *testing.T) {
	t.Run("plain-deltas", func(t *testing.T) {
		var buf TextBuffer
		if buf.Apply(Event{Kind: EventText}) {
			t.Fatal("empty non-replace delta should not report change")
		}
		if !buf.Apply(Event{Kind: EventText, Text: "Hello"}) {
			t.Fatal("expected change on first delta")
		}
		if !buf.Apply(Event{Kind: EventText, Text: " world"}) {
			t.Fatal("expected change on second delta")
		}
		if got := buf.String(); got != "Hello world" || buf.Len() != len("Hello world") {
			t.Fatalf("got %q (len %d)", got, buf.Len())
		}
		if !buf.Apply(Event{Kind: EventText, Text: "", ReplaceBlock: true}) {
			t.Fatal("unkeyed empty replace should clear buffer")
		}
		if buf.String() != "" {
			t.Fatalf("expected empty buffer after unkeyed clear, got %q", buf.String())
		}
	})

	t.Run("keyed-replace-and-retry-clear", func(t *testing.T) {
		var buf TextBuffer
		buf.Apply(Event{Kind: EventText, BlockID: "b-001", Text: "draft "})
		buf.Apply(Event{Kind: EventText, BlockID: "b-001", Text: "text"})
		if got := buf.String(); got != "draft text" {
			t.Fatalf("after deltas = %q", got)
		}
		// Snapshot correction replaces the block instead of concatenating.
		if !buf.Apply(Event{Kind: EventText, BlockID: "b-001", Text: "final text", ReplaceBlock: true}) {
			t.Fatal("expected snapshot correction to report change")
		}
		if got := buf.String(); got != "final text" {
			t.Fatalf("after snapshot replace = %q", got)
		}
		// Retry clears partial text with ReplaceBlock: true, Text: "".
		if !buf.Apply(Event{Kind: EventText, BlockID: "b-001", Text: "", ReplaceBlock: true}) {
			t.Fatal("expected empty ReplaceBlock to clear text")
		}
		if got := buf.String(); got != "" {
			t.Fatalf("after retry clear = %q, want empty", got)
		}
		// New block after retry plus earlier out-of-order block correction.
		buf.Apply(Event{Kind: EventText, BlockID: "b-003", Text: "Second paragraph."})
		buf.Apply(Event{Kind: EventText, BlockID: "b-002", Text: "First paragraph.", ReplaceBlock: true})
		if got := buf.String(); got != "First paragraph.\n\nSecond paragraph." {
			t.Fatalf("after ordered blocks = %q", got)
		}
	})
}
