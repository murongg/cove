package coveui

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestComposerLastLineDescendersNotClipped verifies that descenders (g, y, p, q, j)
// and CJK glyph bottoms on the last line of the chat composer are never sliced off
// by the TextArea clip rect (issue #339), across Light/Dark themes, 2-line, 5-line,
// and scrolled 6-line inputs, both active-thread and blank-tab composers, and system fonts.
func TestComposerLastLineDescendersNotClipped(t *testing.T) {
	cases := []struct {
		name        string
		text        string
		scale       float32
		fontSize    int
		dark        bool
		uiFont      string
		blankTab    bool
		focusAndEnd bool
	}{
		{"2lines_2x_sz14_light", "hello\ngyqpj 中文测试 gy", 2, 14, false, "", false, false},
		{"2lines_2x_sz14_dark", "hello\ngyqpj 中文测试 gy", 2, 14, true, "", false, false},
		{"2lines_1x_sz14", "hello\ngyqpj 中文测试 gy", 1, 14, false, "", false, false},
		{"5lines_2x_sz14", "1\n2\n3\n4\ngyqpj 中文测试 gy", 2, 14, false, "", false, false},
		{"6lines_scrolled_2x_sz14", "1\n2\n3\n4\n5\ngyqpj 中文测试 gy", 2, 14, false, "", false, true},
		{"6lines_top_zh_2x_sz14", "第一行\n第二行\n第三行\n第四行\n第五行\n第六行中文", 2, 14, false, "", false, false},
		{"2lines_2x_sz16", "hello\ngyqpj 中文测试 gy", 2, 16, false, "", false, false},
		{"2lines_sysui_2x_sz14", "hello\ngyqpj 中文测试 gy", 2, 14, false, "system-ui", false, false},
		{"blank_tab_2lines_2x_sz14", "hello\ngyqpj 中文测试 gy", 2, 14, false, "", true, false},
	}

	shotDir := os.Getenv("COVE_SCREENSHOT_DIR")

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, "zh-Hans")
			app.FontSize = tc.fontSize
			app.CompactDensity = true
			if tc.uiFont != "" {
				app.UIFont = tc.uiFont
			}
			if tc.blankTab {
				app.NewTab()
			}
			app.Sync()
			tester.SetScale(tc.scale)
			tester.Frame()

			tab := app.focusedPane().currentTab()
			var label string
			if tc.blankTab {
				tab.ensureNewPromptSig().Set(tc.text)
				label = app.t("blank.placeholder")
			} else {
				tab.ensureComposerSig().Set(tc.text)
				label = app.t("chat.composerPlaceholder")
			}
			app.Sync()
			tester.Frame()
			if tc.focusAndEnd {
				if err := tester.Focus(label); err != nil {
					t.Fatalf("focus composer: %v", err)
				}
				tester.Key(ui.Cmd, ui.KeyDown)
				tester.Frame()
			}

			rect, ok := tester.Find(label)
			if !ok {
				t.Fatalf("composer not found for label %q", label)
			}
			img := tester.Image()

			x0 := int(math.Floor(float64(rect.X * tc.scale)))
			x1 := int(math.Ceil(float64((rect.X + rect.W) * tc.scale)))
			y0 := int(math.Floor(float64(rect.Y * tc.scale)))
			// Last pixel row inside the TextArea's clip rect.
			yBottom := int(math.Floor(float64((rect.Y+rect.H)*tc.scale))) - 1
			if yBottom < 0 || yBottom >= img.Bounds().Dy() {
				t.Fatalf("invalid composer rect bottom %d (img height %d)", yBottom, img.Bounds().Dy())
			}

			if shotDir != "" {
				crop := img.SubImage(image.Rect(
					max(x0-16, 0),
					max(y0-16, 0),
					min(x0+560, img.Bounds().Dx()),
					min(yBottom+24, img.Bounds().Dy()),
				))
				savePNG(t, filepath.Join(shotDir, "composer-crop-"+tc.name+".png"), crop)
			}

			// Sample clean surface background immediately left of the TextArea inside ComposerSurface.
			bg := img.RGBAAt(max(x0-2, 0), max(y0-2, 0))

			// If descenders are clipped by the TextArea's clip boundary, glyph ink hits
			// yBottom (the very last row inside the clip rect).
			inkAtBottom := 0
			maxDiffAtBottom := 0
			for px := max(x0, 0); px < min(x1, img.Bounds().Dx()); px++ {
				d := composerColorDist(img.RGBAAt(px, yBottom), bg)
				if d > 20 {
					inkAtBottom++
				}
				if d > maxDiffAtBottom {
					maxDiffAtBottom = d
				}
			}

			// Allow at most 4 pixels on yBottom when focused (for a vertical caret stroke),
			// and 0 when unfocused.
			maxAllowed := 0
			if tc.focusAndEnd {
				maxAllowed = 4
			}
			if inkAtBottom > maxAllowed {
				t.Fatalf("composer last-line glyphs touch/clip bottom edge of TextArea (y=%.2f h=%.2f): %d ink pixels at bottom row %d (maxDiff=%d)",
					rect.Y, rect.H, inkAtBottom, yBottom, maxDiffAtBottom)
			}
		})
	}
}

func composerColorDist(a, b color.RGBA) int {
	dr := int(a.R) - int(b.R)
	dg := int(a.G) - int(b.G)
	db := int(a.B) - int(b.B)
	if dr < 0 {
		dr = -dr
	}
	if dg < 0 {
		dg = -dg
	}
	if db < 0 {
		db = -db
	}
	return max(dr, max(dg, db))
}
