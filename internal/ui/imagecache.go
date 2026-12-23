package coveui

import (
	"bytes"
	"crypto/sha256"
	"image"
	"image/color"
	"os"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/egoist/mygo/ui"
)

const (
	imagePreviewSide  = 1280
	imageCacheBytes   = 32 << 20
	imageCacheEntries = 256
)

type imageResult struct {
	src       ui.ImageSource
	download  []byte  // Original HTTP response for copying without a second request.
	w, h      float32 // original dimensions, including JPEG orientation
	hasAlpha  bool    // true when decoded image contains non-opaque pixels (or vector SVG)
	err       error
	modTime   time.Time
	size      int64
	unchanged bool
	cost      int64
}

type cachedImage struct {
	mu sync.Mutex
	imageResult
	done, loading bool
	lastChecked   time.Time
	usedInSidebar bool
	usedInBots    bool
	lastUsed      uint64
	evicted       weak.Pointer[ui.Bitmap]
}

// Cache membership and recency are owned by the UI thread. Workers only
// produce imageResults, so a late completion cannot replace a newer entry.
type imageCache struct {
	entries map[string]*cachedImage
	clock   uint64
	bytes   int64
}

func imageCacheKey(target string) string {
	if len(target) <= 1024 {
		return target
	}
	// Data URIs can be larger than the previews they produce.
	sum := sha256.Sum256([]byte(target))
	return string(sum[:])
}

func (c *imageCache) Load(target string) (any, bool) {
	entry := c.entries[imageCacheKey(target)]
	if entry == nil || entry.evicted != (weak.Pointer[ui.Bitmap]{}) {
		return nil, false
	}
	return entry, true
}

func (c *imageCache) get(key string) *cachedImage {
	if c.entries == nil {
		c.entries = make(map[string]*cachedImage)
	}
	entry := c.entries[key]
	if entry == nil {
		entry = &cachedImage{}
		c.entries[strings.Clone(key)] = entry
	} else if entry.evicted != (weak.Pointer[ui.Bitmap]{}) {
		// A mounted gallery may exceed the budget. Reuse pixels still held by
		// its widgets so that each completion doesn't trigger another decode.
		if bitmap := entry.evicted.Value(); bitmap != nil {
			entry.src = bitmap
			c.bytes += entry.cost
		} else {
			entry.done = false
			entry.cost = 0
		}
		entry.evicted = weak.Pointer[ui.Bitmap]{}
	}
	c.clock++
	entry.lastUsed = c.clock
	c.trim()
	return entry
}

func (c *imageCache) replace(entry *cachedImage, result imageResult) {
	if entry.src != nil {
		c.bytes -= entry.cost
	}
	entry.evicted = weak.Pointer[ui.Bitmap]{}
	entry.imageResult = result
	c.bytes += result.cost
	c.trim()
}

func (c *imageCache) trim() {
	for len(c.entries) > imageCacheEntries || c.bytes > imageCacheBytes {
		overCount := len(c.entries) > imageCacheEntries
		var oldest *cachedImage
		var key string
		for k, candidate := range c.entries {
			if !overCount && (candidate.src == nil || candidate.cost == 0) {
				continue
			}
			if oldest == nil || candidate.lastUsed < oldest.lastUsed {
				oldest, key = candidate, k
			}
		}
		if oldest.src != nil {
			c.bytes -= oldest.cost
		}
		if bitmap, ok := oldest.src.(*ui.Bitmap); ok && !overCount {
			oldest.evicted = weak.Make(bitmap)
			oldest.src = nil
			oldest.cost -= int64(len(oldest.download))
			oldest.download = nil
		} else {
			delete(c.entries, key)
		}
	}
}

// imageDataHasTransparency reports whether a raster image payload actually
// contains at least one non-opaque pixel. Formats and color models without an
// alpha channel return false without full pixel decoding.
func imageDataHasTransparency(data []byte, format string, cm color.Model) bool {
	switch format {
	case "jpeg", "jpg":
		return false
	}
	switch cm {
	case color.YCbCrModel, color.GrayModel, color.Gray16Model, color.CMYKModel, color.NYCbCrAModel:
		if cm != color.NYCbCrAModel {
			return false
		}
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil || img == nil {
		return false
	}
	switch m := img.(type) {
	case *image.NRGBA:
		b := m.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			off := m.PixOffset(b.Min.X, y)
			for x := b.Min.X; x < b.Max.X; x++ {
				if m.Pix[off+3] < 255 {
					return true
				}
				off += 4
			}
		}
		return false
	case *image.RGBA:
		b := m.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			off := m.PixOffset(b.Min.X, y)
			for x := b.Min.X; x < b.Max.X; x++ {
				if m.Pix[off+3] < 255 {
					return true
				}
				off += 4
			}
		}
		return false
	case *image.Paletted:
		hasTransparentIdx := false
		for _, c := range m.Palette {
			if _, _, _, a := c.RGBA(); a < 0xffff {
				hasTransparentIdx = true
				break
			}
		}
		if !hasTransparentIdx {
			return false
		}
		b := m.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			off := m.PixOffset(b.Min.X, y)
			for x := b.Min.X; x < b.Max.X; x++ {
				if _, _, _, a := m.Palette[m.Pix[off]].RGBA(); a < 0xffff {
					return true
				}
				off++
			}
		}
		return false
	case *image.YCbCr, *image.Gray, *image.Gray16, *image.CMYK:
		return false
	default:
		b := img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if _, _, _, a := img.At(x, y).RGBA(); a < 0xffff {
					return true
				}
			}
		}
		return false
	}
}

func decodeImage(data []byte, maxSide int) imageResult {
	cfg, format, cfgErr := image.DecodeConfig(bytes.NewReader(data))
	if maxSide > 0 && cfgErr == nil {
		bitmap, err := ui.DecodeBitmapScaled(data, maxSide)
		if err != nil {
			return imageResult{err: err}
		}
		w, h := bitmap.Size()
		// MyGo rotates JPEGs from EXIF after DecodeConfig reads the header.
		if (w > h && cfg.Width < cfg.Height) || (h > w && cfg.Height < cfg.Width) {
			cfg.Width, cfg.Height = cfg.Height, cfg.Width
		}
		hasAlpha := imageDataHasTransparency(data, format, cfg.ColorModel)
		return imageResult{src: bitmap, w: float32(cfg.Width), h: float32(cfg.Height), hasAlpha: hasAlpha, cost: int64(w*h) * 4}
	}
	// SVGs stay vector images. The lightbox also uses this full-size path.
	src, err := ui.DecodeImage(data)
	w, h := ui.ImageSize(src)
	hasAlpha := false
	if src != nil {
		if cfgErr == nil {
			hasAlpha = imageDataHasTransparency(data, format, cfg.ColorModel)
		} else {
			// Vector SVGs generally have transparent backgrounds.
			hasAlpha = true
		}
	}
	// Vector dimensions do not describe an allocated pixel buffer. Charge
	// the source length as an estimate of the retained drawing commands.
	var cost int64
	if src != nil {
		cost = int64(len(data))
	}
	return imageResult{src: src, w: w, h: h, hasAlpha: hasAlpha, err: err, cost: cost}
}

func readLocalImage(path string, maxSide int, previousMod time.Time, previousSize int64) imageResult {
	mod, size, err := statLocalImageFile(path)
	if err != nil {
		return imageResult{err: err, modTime: mod, size: size}
	}
	if mod.Equal(previousMod) && size == previousSize {
		return imageResult{unchanged: true}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return imageResult{err: err, modTime: mod, size: size}
	}
	result := decodeImage(data, maxSide)
	result.modTime, result.size = mod, size
	return result
}

func (a *App) invalidateLocalImageChecks() {
	for _, entry := range a.imageCache.entries {
		entry.lastChecked = time.Time{}
	}
	if a.lightboxImage != nil && !isRemoteOrDataImageURL(a.LightboxImagePath) {
		a.lightboxImage.lastChecked = time.Time{}
	}
}

func (a *App) loadCachedImage(path string) *cachedImage {
	return a.loadLocalImage(path, false)
}

func (a *App) loadLocalImage(path string, inSidebar bool) *cachedImage {
	return a.loadImage(path, &a.imageCache, false, inSidebar)
}

func (a *App) loadCachedRemoteImage(rawURL string) *cachedImage {
	return a.loadRemoteImage(rawURL, false)
}

func (a *App) loadRemoteImage(rawURL string, inSidebar bool) *cachedImage {
	return a.loadImage(rawURL, &a.remoteImageCache, true, inSidebar)
}

func (a *App) loadLightboxImage(target string, remote bool) *cachedImage {
	if remote && a.lightboxImage == nil {
		// Avoid a second HTTP request when the preview is already full size.
		preview := a.remoteImageCache.entries[imageCacheKey(target)]
		if preview != nil && preview.src != nil {
			if w, h := ui.ImageSize(preview.src); w == preview.w && h == preview.h {
				a.lightboxImage = &cachedImage{imageResult: preview.imageResult, done: true}
			}
		}
	}
	return a.loadImage(target, nil, remote, false)
}

// A nil cache confines the original to the currently open lightbox.
func (a *App) loadImage(target string, cache *imageCache, remote, inSidebar bool) *cachedImage {
	var entry *cachedImage
	var key string
	maxSide := imagePreviewSide
	if cache != nil {
		key = imageCacheKey(target)
		entry = cache.get(key)
	} else {
		maxSide = 0
		if a.lightboxImage == nil {
			a.lightboxImage = &cachedImage{}
		}
		entry = a.lightboxImage
	}
	entry.usedInSidebar = entry.usedInSidebar || inSidebar
	entry.usedInBots = entry.usedInBots || a.activePage == "bots"
	now := time.Now()
	due := !remote && (a.Win == nil || now.Sub(entry.lastChecked) >= imageStatInterval)
	retry := remote && inSidebar && entry.err != nil && now.Sub(entry.lastChecked) >= avatarRetryInterval
	if entry.loading || (entry.done && !due && !retry) {
		return entry
	}
	entry.loading, entry.lastChecked = true, now
	var previousMod time.Time
	var previousSize int64
	if entry.src != nil {
		previousMod, previousSize = entry.modTime, entry.size
	}
	load := func() imageResult {
		if !remote {
			return readLocalImage(target, maxSide, previousMod, previousSize)
		}
		data, err := a.readRemoteImage(target)
		if err != nil {
			return imageResult{err: err}
		}
		result := decodeImage(data, maxSide)
		scheme, _, _ := strings.Cut(target, ":")
		if _, ok := result.src.(*ui.Bitmap); ok && !strings.EqualFold(scheme, "data") {
			result.download = data
			if maxSide > 0 {
				result.cost += int64(len(data))
			}
		}
		return result
	}
	apply := func(result imageResult) {
		a.applyCachedImageResult(target, key, cache, entry, remote, result, a.Win != nil)
	}
	if win := a.Win; win != nil {
		go func() {
			result := load()
			win.Update(func() { apply(result) })
		}()
	} else {
		apply(load())
	}
	return entry
}

func (a *App) applyCachedImageResult(target, key string, cache *imageCache, entry *cachedImage, remote bool, result imageResult, notify bool) {
	if cache == nil && a.lightboxImage != entry || cache != nil && cache.entries[key] != entry {
		return
	}
	entry.loading = false
	if result.unchanged {
		return
	}
	changed := !entry.done || entry.err == nil || result.err == nil
	entry.done = true
	if cache == nil {
		entry.imageResult = result
	} else {
		cache.replace(entry, result)
	}
	if !notify || !changed {
		return
	}
	if cache == nil {
		a.markOverlays()
		return
	}
	a.markChat()
	// Bot chats subscribe to botsRev (not just chatRev); notify them when an
	// async decode finishes so persisted attachment thumbnails swap in promptly.
	if a.activePage == "bots" || entry.usedInBots {
		a.markBots()
	}
	if entry.usedInSidebar {
		a.markSidebar()
	}
	if !remote && a.LightboxImagePath == target {
		// The active original has its own lifetime, but a file rewrite
		// invalidates both the preview and the lightbox.
		if a.lightboxImage != nil {
			a.lightboxImage.lastChecked = time.Time{}
		}
		a.markOverlays()
	}
}
