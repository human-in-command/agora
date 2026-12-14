package httpapi

import (
	"container/list"
	"context"
	"errors"
	"image"
	"image/color"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agora/server/internal/domain"
)

const (
	defaultThumbCacheMaxBytes   int64 = 64 << 20 // 64 MiB
	defaultThumbCacheMaxEntries       = 512
	maxCacheableThumbBytes      int64 = 4 << 20 // 4 MiB per thumbnail
	defaultThumbNegCacheTTL           = 5 * time.Minute
	defaultThumbNegMaxEntries         = 1024
)

type negThumbEntry struct {
	err       error
	expiresAt time.Time
}

type nonCacheableThumbError struct {
	err error
}

func (e nonCacheableThumbError) Error() string { return e.err.Error() }
func (e nonCacheableThumbError) Unwrap() error { return e.err }

func isCacheableThumbFailure(err error) bool {
	if err == nil {
		return false
	}
	var nonCacheable nonCacheableThumbError
	if errors.As(err, &nonCacheable) {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errMediaDecodeBusy) {
		return false
	}
	var ref *domain.Refusal
	if errors.As(err, &ref) {
		switch ref.Status {
		case http.StatusNotFound, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
			return true
		default:
			return false
		}
	}
	return false
}

type cachedThumbnail struct {
	contentType string
	data        []byte
}

type thumbCacheEntry struct {
	key   string
	value cachedThumbnail
	size  int64
}

type thumbInflight struct {
	done   chan struct{}
	value  cachedThumbnail
	err    error
	purged bool
}

// thumbnailCache is a bounded content-addressed LRU cache for rendered media
// thumbnails with per-key in-flight request deduplication, short-TTL negative
// caching for permanent decoding failures, and optional on-disk persistence.
type thumbnailCache struct {
	mu            sync.Mutex
	maxBytes      int64
	maxEntries    int
	curBytes      int64
	lru           *list.List
	items         map[string]*list.Element
	inflight      map[string]*thumbInflight
	negItems      map[string]negThumbEntry
	negTTL        time.Duration
	negMaxEntries int
	diskDir       string
	nowFn         func() time.Time
}

func newThumbnailCache(maxBytes int64, maxEntries int) *thumbnailCache {
	if maxBytes <= 0 {
		maxBytes = defaultThumbCacheMaxBytes
	}
	if maxEntries <= 0 {
		maxEntries = defaultThumbCacheMaxEntries
	}
	return &thumbnailCache{
		maxBytes:      maxBytes,
		maxEntries:    maxEntries,
		lru:           list.New(),
		items:         make(map[string]*list.Element),
		inflight:      make(map[string]*thumbInflight),
		negItems:      make(map[string]negThumbEntry),
		negTTL:        defaultThumbNegCacheTTL,
		negMaxEntries: defaultThumbNegMaxEntries,
		nowFn:         time.Now,
	}
}

// SetDiskDir configures an optional on-disk cache directory for rendered thumbnails.
func (c *thumbnailCache) SetDiskDir(dir string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.diskDir = strings.TrimSpace(dir)
	c.mu.Unlock()
}

func (c *thumbnailCache) now() time.Time {
	if c != nil && c.nowFn != nil {
		return c.nowFn()
	}
	return time.Now()
}

func sanitizeThumbDiskKey(key string) string {
	var b strings.Builder
	b.Grow(len(key))
	for i := 0; i < len(key); i++ {
		ch := key[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' || ch == '.' {
			b.WriteByte(ch)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), ".")
	if out == "" {
		return ""
	}
	return out
}

func thumbExtForContentType(ct string) string {
	switch ct {
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	default:
		return ".jpg"
	}
}

func (c *thumbnailCache) getDisk(diskDir, key string) (cachedThumbnail, bool) {
	if diskDir == "" {
		return cachedThumbnail{}, false
	}
	safe := sanitizeThumbDiskKey(key)
	if safe == "" {
		return cachedThumbnail{}, false
	}
	for _, candidate := range []struct {
		ext string
		ct  string
	}{
		{".jpg", "image/jpeg"},
		{".png", "image/png"},
		{".webp", "image/webp"},
	} {
		p := filepath.Join(diskDir, safe+candidate.ext)
		raw, err := os.ReadFile(p)
		if err == nil && len(raw) > 0 && int64(len(raw)) <= maxCacheableThumbBytes {
			return cachedThumbnail{contentType: candidate.ct, data: raw}, true
		}
	}
	return cachedThumbnail{}, false
}

func (c *thumbnailCache) putDisk(diskDir, key string, val cachedThumbnail) {
	if diskDir == "" || len(val.data) == 0 || int64(len(val.data)) > maxCacheableThumbBytes {
		return
	}
	safe := sanitizeThumbDiskKey(key)
	if safe == "" {
		return
	}
	if err := os.MkdirAll(diskDir, 0o700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(diskDir, ".thumb-*")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(val.data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	_ = os.Chmod(tmpPath, 0o600)
	finalPath := filepath.Join(diskDir, safe+thumbExtForContentType(val.contentType))
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
	}
}

func (c *thumbnailCache) Get(key string) (cachedThumbnail, bool) {
	if c == nil || key == "" {
		return cachedThumbnail{}, false
	}
	c.mu.Lock()
	if el, ok := c.items[key]; ok {
		c.lru.MoveToFront(el)
		val := el.Value.(*thumbCacheEntry).value
		c.mu.Unlock()
		return val, true
	}
	diskDir := c.diskDir
	c.mu.Unlock()

	if val, ok := c.getDisk(diskDir, key); ok {
		c.Put(key, val)
		return val, true
	}
	return cachedThumbnail{}, false
}

func (c *thumbnailCache) Put(key string, val cachedThumbnail) {
	if c == nil || key == "" || len(val.data) == 0 {
		return
	}
	size := int64(len(val.data))
	if size > maxCacheableThumbBytes || size > c.maxBytes {
		return
	}
	c.mu.Lock()
	delete(c.negItems, key)
	if el, ok := c.items[key]; ok {
		entry := el.Value.(*thumbCacheEntry)
		c.curBytes -= entry.size
		entry.value = val
		entry.size = size
		c.curBytes += size
		c.lru.MoveToFront(el)
	} else {
		entry := &thumbCacheEntry{key: key, value: val, size: size}
		el := c.lru.PushFront(entry)
		c.items[key] = el
		c.curBytes += size
	}
	for (c.curBytes > c.maxBytes || c.lru.Len() > c.maxEntries) && c.lru.Len() > 0 {
		back := c.lru.Back()
		if back == nil {
			break
		}
		c.lru.Remove(back)
		entry := back.Value.(*thumbCacheEntry)
		delete(c.items, entry.key)
		c.curBytes -= entry.size
	}
	diskDir := c.diskDir
	c.mu.Unlock()

	c.putDisk(diskDir, key, val)
}

func (c *thumbnailCache) putNegative(key string, err error) {
	if c == nil || key == "" || !isCacheableThumbFailure(err) {
		return
	}
	now := c.now()
	ttl := c.negTTL
	if ttl <= 0 {
		ttl = defaultThumbNegCacheTTL
	}
	maxNeg := c.negMaxEntries
	if maxNeg <= 0 {
		maxNeg = defaultThumbNegMaxEntries
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.negItems == nil {
		c.negItems = make(map[string]negThumbEntry)
	}
	if len(c.negItems) >= maxNeg {
		for k, v := range c.negItems {
			if !now.Before(v.expiresAt) {
				delete(c.negItems, k)
			}
		}
		if len(c.negItems) >= maxNeg {
			for k := range c.negItems {
				delete(c.negItems, k)
				if len(c.negItems) < maxNeg {
					break
				}
			}
		}
	}
	c.negItems[key] = negThumbEntry{err: err, expiresAt: now.Add(ttl)}
}

// PurgePrefix evicts every cached thumbnail (memory, negative, and disk) whose
// key starts with prefix and prevents any matching in-flight build from
// repopulating the cache.
func (c *thumbnailCache) PurgePrefix(prefix string) int {
	if c == nil || prefix == "" {
		return 0
	}
	c.mu.Lock()
	removed := 0
	for key, el := range c.items {
		if strings.HasPrefix(key, prefix) {
			c.lru.Remove(el)
			entry := el.Value.(*thumbCacheEntry)
			delete(c.items, key)
			c.curBytes -= entry.size
			removed++
		}
	}
	if c.curBytes < 0 {
		c.curBytes = 0
	}
	for key := range c.negItems {
		if strings.HasPrefix(key, prefix) {
			delete(c.negItems, key)
			removed++
		}
	}
	for key, call := range c.inflight {
		if strings.HasPrefix(key, prefix) {
			call.purged = true
		}
	}
	diskDir := c.diskDir
	c.mu.Unlock()

	if diskDir != "" {
		if safePrefix := sanitizeThumbDiskKey(prefix); safePrefix != "" {
			if entries, err := os.ReadDir(diskDir); err == nil {
				for _, e := range entries {
					if !e.IsDir() && strings.HasPrefix(e.Name(), safePrefix) {
						if os.Remove(filepath.Join(diskDir, e.Name())) == nil {
							removed++
						}
					}
				}
			}
		}
	}
	return removed
}

// GetOrBuild returns a cached thumbnail or coalesces concurrent builds for the
// same content-addressed key so burst requests decode and encode only once.
func (c *thumbnailCache) GetOrBuild(key string, build func() (cachedThumbnail, error)) (cachedThumbnail, error) {
	if c == nil || key == "" {
		return build()
	}
	now := c.now()
	c.mu.Lock()
	if el, ok := c.items[key]; ok {
		c.lru.MoveToFront(el)
		val := el.Value.(*thumbCacheEntry).value
		c.mu.Unlock()
		return val, nil
	}
	if neg, ok := c.negItems[key]; ok {
		if now.Before(neg.expiresAt) {
			c.mu.Unlock()
			return cachedThumbnail{}, neg.err
		}
		delete(c.negItems, key)
	}
	diskDir := c.diskDir
	c.mu.Unlock()

	if val, ok := c.getDisk(diskDir, key); ok {
		c.Put(key, val)
		return val, nil
	}

	c.mu.Lock()
	if el, ok := c.items[key]; ok {
		c.lru.MoveToFront(el)
		val := el.Value.(*thumbCacheEntry).value
		c.mu.Unlock()
		return val, nil
	}
	if neg, ok := c.negItems[key]; ok {
		if c.now().Before(neg.expiresAt) {
			c.mu.Unlock()
			return cachedThumbnail{}, neg.err
		}
		delete(c.negItems, key)
	}
	if call, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		<-call.done
		return call.value, call.err
	}
	call := &thumbInflight{done: make(chan struct{})}
	c.inflight[key] = call
	c.mu.Unlock()

	val, err := build()
	call.value = val
	call.err = err

	c.mu.Lock()
	delete(c.inflight, key)
	wasPurged := call.purged
	c.mu.Unlock()
	close(call.done)

	if err == nil && !wasPurged {
		c.Put(key, val)
	} else if err != nil && !wasPurged {
		c.putNegative(key, err)
	}
	return val, err
}

func resizeImageMaxSide(src image.Image, maxSide int) image.Image {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 || (sw <= maxSide && sh <= maxSide) {
		return src
	}
	var dw, dh int
	if sw >= sh {
		dw = maxSide
		dh = max(1, sh*maxSide/sw)
	} else {
		dh = maxSide
		dw = max(1, sw*maxSide/sh)
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))

	switch s := src.(type) {
	case *image.NRGBA:
		for y := 0; y < dh; y++ {
			sy := b.Min.Y + y*sh/dh
			sRow := (sy - s.Rect.Min.Y) * s.Stride
			dRow := y * dst.Stride
			for x := 0; x < dw; x++ {
				sx := b.Min.X + x*sw/dw
				si := sRow + (sx-s.Rect.Min.X)*4
				di := dRow + x*4
				copy(dst.Pix[di:di+4], s.Pix[si:si+4])
			}
		}
		return dst
	case *image.RGBA:
		for y := 0; y < dh; y++ {
			sy := b.Min.Y + y*sh/dh
			sRow := (sy - s.Rect.Min.Y) * s.Stride
			dRow := y * dst.Stride
			for x := 0; x < dw; x++ {
				sx := b.Min.X + x*sw/dw
				si := sRow + (sx-s.Rect.Min.X)*4
				di := dRow + x*4
				a := s.Pix[si+3]
				if a == 0xff {
					dst.Pix[di] = s.Pix[si]
					dst.Pix[di+1] = s.Pix[si+1]
					dst.Pix[di+2] = s.Pix[si+2]
					dst.Pix[di+3] = 0xff
				} else if a == 0 {
					dst.Pix[di] = 0
					dst.Pix[di+1] = 0
					dst.Pix[di+2] = 0
					dst.Pix[di+3] = 0
				} else {
					dst.Pix[di] = uint8(uint16(s.Pix[si]) * 0xff / uint16(a))
					dst.Pix[di+1] = uint8(uint16(s.Pix[si+1]) * 0xff / uint16(a))
					dst.Pix[di+2] = uint8(uint16(s.Pix[si+2]) * 0xff / uint16(a))
					dst.Pix[di+3] = a
				}
			}
		}
		return dst
	case *image.YCbCr:
		for y := 0; y < dh; y++ {
			sy := b.Min.Y + y*sh/dh
			dRow := y * dst.Stride
			for x := 0; x < dw; x++ {
				sx := b.Min.X + x*sw/dw
				yi := s.YOffset(sx, sy)
				ci := s.COffset(sx, sy)
				r, g, bl := color.YCbCrToRGB(s.Y[yi], s.Cb[ci], s.Cr[ci])
				di := dRow + x*4
				dst.Pix[di] = r
				dst.Pix[di+1] = g
				dst.Pix[di+2] = bl
				dst.Pix[di+3] = 0xff
			}
		}
		return dst
	default:
		for y := 0; y < dh; y++ {
			sy := b.Min.Y + y*sh/dh
			for x := 0; x < dw; x++ {
				sx := b.Min.X + x*sw/dw
				dst.Set(x, y, src.At(sx, sy))
			}
		}
		return dst
	}
}

// Bounds for server-side media decoding. They keep one request from pinning an
// unbounded amount of memory or CPU: decodes share a small global pool, images
// are checked by header before any pixel is decoded, and archive previews only
// read the central directory of a bounded archive.
const (
	mediaDecodeConcurrency = 2
	mediaDecodeWait        = 10 * time.Second

	// maxThumbnailSourceBytes caps the encoded source read for a thumbnail.
	maxThumbnailSourceBytes int64 = 25 << 20
	// maxWebPThumbnailBytes caps a WebP served as its own thumbnail: no WebP
	// decoder is available, so the original is returned only when it is small.
	maxWebPThumbnailBytes int64 = 4 << 20

	maxZipPreviewArchiveBytes int64  = 25 << 20
	maxZipPreviewEntries             = 10000
	maxZipPreviewUncompressed uint64 = 1 << 30
)

var mediaDecodeSem = make(chan struct{}, mediaDecodeConcurrency)

// acquireMediaDecode reserves one slot of the global decoding pool. The returned
// function releases it. It fails when the context ends or the wait is too long.
func acquireMediaDecode(ctx context.Context) (func(), error) {
	timer := time.NewTimer(mediaDecodeWait)
	defer timer.Stop()
	select {
	case mediaDecodeSem <- struct{}{}:
		return func() { <-mediaDecodeSem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, errMediaDecodeBusy
	}
}

var errMediaDecodeBusy = errors.New("media decoding is busy")
