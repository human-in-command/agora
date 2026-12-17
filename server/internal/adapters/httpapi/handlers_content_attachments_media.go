package httpapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	"io"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/domain"

	_ "golang.org/x/image/webp"
)

func probePDFMetadata(ctx context.Context, rc io.Reader) pdfProbeResult {
	tmpFile, err := os.CreateTemp("", "odea-pdf-*")
	if err != nil {
		raw, _ := io.ReadAll(io.LimitReader(rc, 10<<20))
		return pdfProbeResult{Pages: estimatePDFPages(raw)}
	}
	tmpPath := tmpFile.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	written, copyErr := io.Copy(tmpFile, io.LimitReader(rc, maxMediaProbeBytes))
	_ = tmpFile.Close()
	if copyErr != nil || written == 0 {
		return pdfProbeResult{Pages: 1}
	}

	if pdfinfoBin, lookErr := exec.LookPath("pdfinfo"); lookErr == nil {
		tctx, cancel := context.WithTimeout(ctx, mediaToolTimeout)
		defer cancel()
		cmd := exec.CommandContext(tctx, pdfinfoBin, tmpPath)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		runErr := cmd.Run()
		if strings.Contains(stderr.String(), "Incorrect password") {
			return pdfProbeResult{Protected: true}
		}
		if runErr == nil {
			res := parsePDFInfoOutput(stdout.String())
			if res.Pages > 0 {
				return res
			}
		}
	}

	raw, _ := os.ReadFile(tmpPath)
	return pdfProbeResult{Pages: estimatePDFPages(raw)}
}

func parsePDFInfoOutput(output string) pdfProbeResult {
	var res pdfProbeResult
	for _, line := range strings.Split(output, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		words := strings.Fields(val)
		switch strings.TrimSpace(key) {
		case "Pages":
			if len(words) > 0 {
				if n, err := strconv.Atoi(words[0]); err == nil && n > 0 {
					res.Pages = n
				}
			}
		case "Page size":
			if len(words) >= 3 && words[1] == "x" {
				w, errW := strconv.ParseFloat(words[0], 64)
				h, errH := strconv.ParseFloat(words[2], 64)
				if errW == nil && errH == nil && w > 0 && h > 0 {
					res.FormatPt = [2]int{int(math.Round(w)), int(math.Round(h))}
					res.HasFormat = true
				}
			}
		}
	}
	return res
}

func probeVideoMetadata(ctx context.Context, rc io.Reader) (videoProbeResult, bool) {
	ffprobeBin, err := exec.LookPath("ffprobe")
	if err != nil {
		return videoProbeResult{}, false
	}
	tmpFile, err := os.CreateTemp("", "odea-vid-*")
	if err != nil {
		return videoProbeResult{}, false
	}
	tmpPath := tmpFile.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if written, copyErr := io.Copy(tmpFile, io.LimitReader(rc, maxMediaProbeBytes)); copyErr != nil || written == 0 {
		_ = tmpFile.Close()
		return videoProbeResult{}, false
	}
	_ = tmpFile.Close()

	tctx, cancel := context.WithTimeout(ctx, mediaToolTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, ffprobeBin,
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=width,height:format=duration",
		"-of", "json",
		tmpPath,
	)
	out, err := cmd.Output()
	if err != nil {
		return videoProbeResult{}, false
	}
	var parsed struct {
		Streams []struct {
			Width  int `json:"width"`
			Height int `json:"height"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil || len(parsed.Streams) == 0 {
		return videoProbeResult{}, false
	}
	w, h := parsed.Streams[0].Width, parsed.Streams[0].Height
	if w <= 0 || h <= 0 {
		return videoProbeResult{}, false
	}
	dur, _ := strconv.ParseFloat(strings.TrimSpace(parsed.Format.Duration), 64)
	if dur < 0 {
		dur = 0
	}
	return videoProbeResult{Width: w, Height: h, DurationS: math.Round(dur*100) / 100}, true
}

func renderPDFThumbnail(ctx context.Context, rc io.Reader, maxSide, page int) (cachedThumbnail, error) {
	pdftoppmBin, err := exec.LookPath("pdftoppm")
	if err != nil {
		return cachedThumbnail{}, nonCacheableThumbError{
			err: domain.NotFound("thumbnail_unavailable", "PDF thumbnail rendering is unavailable on this server.", "Download the PDF directly."),
		}
	}
	tmpDir, err := os.MkdirTemp("", "odea-pdf-thumb-*")
	if err != nil {
		return cachedThumbnail{}, fmt.Errorf("create temp dir for pdf thumbnail: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	inPath := filepath.Join(tmpDir, "input.pdf")
	inFile, err := os.OpenFile(inPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return cachedThumbnail{}, fmt.Errorf("create temp pdf: %w", err)
	}
	if _, err := io.Copy(inFile, io.LimitReader(rc, maxMediaProbeBytes)); err != nil {
		_ = inFile.Close()
		return cachedThumbnail{}, fmt.Errorf("write temp pdf: %w", err)
	}
	_ = inFile.Close()

	outPrefix := filepath.Join(tmpDir, "page")
	tctx, cancel := context.WithTimeout(ctx, mediaToolTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, pdftoppmBin,
		"-jpeg",
		"-singlefile",
		"-scale-to", strconv.Itoa(maxSide),
		"-f", strconv.Itoa(page),
		"-l", strconv.Itoa(page),
		inPath,
		outPrefix,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if tctx.Err() != nil {
			return cachedThumbnail{}, nonCacheableThumbError{
				err: domain.NotFound("thumbnail_unavailable", "PDF thumbnail rendering timed out.", "Download the PDF directly."),
			}
		}
		if strings.Contains(stderr.String(), "Incorrect password") {
			return cachedThumbnail{}, domain.NotFound("pdf_protege", "Password-protected PDFs cannot be rendered.", "Download the PDF directly.")
		}
		return cachedThumbnail{}, domain.NotFound("thumbnail_unavailable", "Unable to render PDF page thumbnail.", "Download the PDF directly.")
	}
	jpgBytes, err := os.ReadFile(outPrefix + ".jpg")
	if err != nil || len(jpgBytes) == 0 {
		return cachedThumbnail{}, domain.NotFound("thumbnail_unavailable", "PDF page thumbnail was not produced.", "Download the PDF directly.")
	}
	return cachedThumbnail{contentType: "image/jpeg", data: jpgBytes}, nil
}

func renderVideoThumbnail(ctx context.Context, rc io.Reader, maxSide int) (cachedThumbnail, error) {
	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return cachedThumbnail{}, nonCacheableThumbError{
			err: domain.NotFound("thumbnail_unavailable", "Video thumbnail rendering is unavailable on this server.", "Download the video directly."),
		}
	}
	tmpDir, err := os.MkdirTemp("", "odea-vid-thumb-*")
	if err != nil {
		return cachedThumbnail{}, fmt.Errorf("create temp dir for video thumbnail: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	inPath := filepath.Join(tmpDir, "input.vid")
	inFile, err := os.OpenFile(inPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return cachedThumbnail{}, fmt.Errorf("create temp video: %w", err)
	}
	if _, err := io.Copy(inFile, io.LimitReader(rc, maxMediaProbeBytes)); err != nil {
		_ = inFile.Close()
		return cachedThumbnail{}, fmt.Errorf("write temp video: %w", err)
	}
	_ = inFile.Close()

	outPath := filepath.Join(tmpDir, "poster.jpg")
	scaleFilter := fmt.Sprintf("scale='min(%d,iw)':'min(%d,ih)':force_original_aspect_ratio=decrease", maxSide, maxSide)
	for _, seek := range []string{"1", "0"} {
		_ = os.Remove(outPath)
		tctx, cancel := context.WithTimeout(ctx, mediaToolTimeout)
		cmd := exec.CommandContext(tctx, ffmpegBin,
			"-y",
			"-v", "error",
			"-ss", seek,
			"-i", inPath,
			"-frames:v", "1",
			"-vf", scaleFilter,
			"-f", "image2",
			"-vcodec", "mjpeg",
			outPath,
		)
		runErr := cmd.Run()
		cancel()
		if runErr == nil {
			if jpgBytes, rerr := os.ReadFile(outPath); rerr == nil && len(jpgBytes) > 0 {
				return cachedThumbnail{contentType: "image/jpeg", data: jpgBytes}, nil
			}
		}
		if ctx.Err() != nil {
			return cachedThumbnail{}, nonCacheableThumbError{
				err: domain.NotFound("thumbnail_unavailable", "Video thumbnail rendering timed out.", "Download the video directly."),
			}
		}
	}
	return cachedThumbnail{}, domain.NotFound("thumbnail_unavailable", "Unable to extract video poster thumbnail.", "Download the video directly.")
}

func imageHasAlpha(img image.Image) bool {
	if op, ok := img.(interface{ Opaque() bool }); ok {
		return !op.Opaque()
	}
	return false
}

func estimatePDFPages(raw []byte) int {
	if len(raw) == 0 {
		return 1
	}
	best := 0
	for _, m := range pdfPagesCountRe.FindAllSubmatch(raw, 16) {
		if len(m) >= 2 {
			if n, err := strconv.Atoi(string(m[1])); err == nil && n > best {
				best = n
			}
		}
	}
	if best > 0 {
		return best
	}
	if n := len(pdfPageObjRe.FindAllIndex(raw, 500)); n > 0 {
		return n
	}
	return 1
}

func isOfficeArchiveName(name string) bool {
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(strings.TrimSpace(name))), ".")
	switch ext {
	case "docx", "docm", "dotx", "dotm", "xlsx", "xlsm", "xlsb", "xltx", "xltm",
		"pptx", "pptm", "potx", "potm", "ppsx", "ppsm", "odt", "ods", "odp", "odg":
		return true
	default:
		return false
	}
}

func probeImageHeader(contentType string, raw []byte) (width, height int, animated bool, format string, ok bool) {
	if contentType == "image/webp" || (len(raw) >= 16 && string(raw[0:4]) == "RIFF" && string(raw[8:12]) == "WEBP") {
		if w, h, anim, parsed := probeWebPHeader(raw); parsed {
			return w, h, anim, "webp", true
		}
	}
	cfg, fmtName, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, false, "", false
	}
	anim := false
	switch fmtName {
	case "gif":
		anim = bytes.Contains(raw, []byte("NETSCAPE2.0"))
	case "png":
		actl := bytes.Index(raw, []byte("acTL"))
		idat := bytes.Index(raw, []byte("IDAT"))
		anim = actl != -1 && (idat == -1 || actl < idat)
	}
	return cfg.Width, cfg.Height, anim, fmtName, true
}

func probeWebPHeader(raw []byte) (width, height int, animated bool, ok bool) {
	if len(raw) < 30 || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WEBP" {
		return 0, 0, false, false
	}
	chunk := string(raw[12:16])
	switch chunk {
	case "VP8 ":
		if raw[23] != 0x9d || raw[24] != 0x01 || raw[25] != 0x2a {
			return 0, 0, false, false
		}
		w := int(binary.LittleEndian.Uint16(raw[26:28])) & 0x3FFF
		h := int(binary.LittleEndian.Uint16(raw[28:30])) & 0x3FFF
		return w, h, false, w > 0 && h > 0
	case "VP8L":
		if raw[20] != 0x2f {
			return 0, 0, false, false
		}
		v := binary.LittleEndian.Uint32(raw[21:25])
		w := int(v&0x3FFF) + 1
		h := int((v>>14)&0x3FFF) + 1
		return w, h, false, w > 0 && h > 0
	case "VP8X":
		flags := raw[20]
		w := int(uint32(raw[24])|uint32(raw[25])<<8|uint32(raw[26])<<16) + 1
		h := int(uint32(raw[27])|uint32(raw[28])<<8|uint32(raw[29])<<16) + 1
		return w, h, (flags & 0x02) != 0, w > 0 && h > 0
	default:
		return 0, 0, false, false
	}
}

type pdfProbeResult struct {
	Pages     int
	FormatPt  [2]int
	HasFormat bool
	Protected bool
}

type videoProbeResult struct {
	Width     int
	Height    int
	DurationS float64
}

const (
	maxPDFPreviewPages = 200
	maxMediaProbeBytes = 50 << 20
	mediaToolTimeout   = 15 * time.Second
)

var (
	pdfPagesCountRe = regexp.MustCompile(`/Type\s*/Pages\b[^>]{0,200}/Count\s+(\d+)`)
	pdfPageObjRe    = regexp.MustCompile(`/Type\s*/Page\b[^s]`)
)
