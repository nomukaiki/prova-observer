package mcpserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"time"

	_ "image/gif" // decode GIF screenshots

	"connectrpc.com/connect"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
)

// view_evidence returns screenshots (and, where the MCP server has ffmpeg, video frames) as
// images the agent looks at itself, instead of a link it may not be able to open (ADR 0042).

const (
	// maxEdge is the longest side of an image part; vision models downscale larger ones.
	maxEdge = 1568
	// maxParts is how many parts a tall screenshot is cut into before it is scaled down.
	maxParts = 4
	// maxImageBytes is the most view_evidence downloads.
	maxImageBytes = 40 << 20
	// maxPartBytes keeps each returned image well under clients' limits (about 5 MB).
	maxPartBytes = 3 << 20
)

type fetchOptions struct {
	apiURL string
	origin string
	http   *http.Client
	// ffmpeg is the ffmpeg binary for video frames; empty when not installed.
	ffmpeg string
}

type RegionIn struct {
	X      float64 `json:"x" jsonschema:"left edge, as a fraction of the image width (0 to 1)"`
	Y      float64 `json:"y" jsonschema:"top edge, as a fraction of the image height (0 to 1)"`
	Width  float64 `json:"width" jsonschema:"fraction of the image width (0 to 1)"`
	Height float64 `json:"height" jsonschema:"fraction of the image height (0 to 1)"`
}

type ViewEvidenceIn struct {
	EvidenceID string    `json:"evidence_id" jsonschema:"a screenshot or video of the proof (from get_proof)"`
	Region     *RegionIn `json:"region,omitempty" jsonschema:"zoom into this part of the screenshot or frame; leave out for the whole image"`
	AtSeconds  *float64  `json:"at_seconds,omitempty" jsonschema:"videos: the moment to show, in seconds; leave out for one frame at each step marker (at most 6)"`
}

type partView struct {
	// What part of the original this image shows, as fractions of its size.
	Region RegionIn `json:"region"`
	Width  int      `json:"width"`
	Height int      `json:"height"`
	// At is the video time of a frame.
	At string `json:"at,omitempty"`
}

type ViewEvidenceOut struct {
	EvidenceID string     `json:"evidence_id"`
	Kind       string     `json:"kind"`
	Title      string     `json:"title,omitempty"`
	Step       int        `json:"step,omitempty"`
	Width      int        `json:"width,omitempty"`
	Height     int        `json:"height,omitempty"`
	Parts      []partView `json:"parts"`
	Note       string     `json:"note,omitempty"`
}

func addViewEvidence(srv *mcp.Server, c *apiClient, o fetchOptions) {
	mcp.AddTool(srv, &mcp.Tool{Name: "view_evidence", Title: "View evidence",
		Description: "Look at a proof's screenshot or video frames yourself: returns them as images. A tall screenshot comes in up to 4 parts, top to bottom; give region (fractions of the image) to zoom into a part, for example to read small text or check alignment. For a video, give at_seconds for one frame, or leave it out for a frame at each step marker. Each part says which region of the original it shows, so you can pin items with x and y.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ViewEvidenceIn) (*mcp.CallToolResult, ViewEvidenceOut, error) {
		res, err := c.evidence.GetEvidence(ctx, connect.NewRequest(&provav1.GetEvidenceRequest{Id: in.EvidenceID}))
		if err != nil {
			return nil, ViewEvidenceOut{}, apiErr(err)
		}
		e := res.Msg.GetEvidence()
		out := ViewEvidenceOut{EvidenceID: e.GetId(), Kind: enumName(e.GetKind().String(), "EVIDENCE_KIND_"), Title: e.GetTitle(), Step: int(e.GetStep()), Parts: []partView{}}
		if e.GetState() != provav1.EvidenceState_EVIDENCE_STATE_READY || e.GetUrl() == "" {
			return nil, out, errors.New("this evidence is not ready yet (its upload has not finished)")
		}
		region, err := checkRegion(in.Region)
		if err != nil {
			return nil, out, err
		}
		var frames []frame
		switch e.GetKind() {
		case provav1.EvidenceKind_EVIDENCE_KIND_SCREENSHOT:
			raw, err := o.fetch(ctx, e.GetUrl())
			if err != nil {
				return nil, out, err
			}
			img, _, err := image.Decode(bytes.NewReader(raw))
			if err != nil {
				return nil, out, fmt.Errorf("this screenshot is not a PNG, JPEG or GIF image Prova can read (%v); open its url instead", err)
			}
			frames = []frame{{img: img}}
		case provav1.EvidenceKind_EVIDENCE_KIND_VIDEO:
			if o.ffmpeg == "" {
				out.Note = videoWithoutFFmpeg(e, in.AtSeconds)
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: out.Note}}}, out, nil
			}
			times := frameTimes(e, in.AtSeconds)
			for _, ms := range times {
				img, err := o.videoFrame(ctx, e.GetUrl(), ms)
				if err != nil {
					return nil, out, err
				}
				frames = append(frames, frame{img: img, at: clock(ms)})
			}
		default:
			return nil, out, fmt.Errorf("view_evidence shows screenshots and videos; this evidence is a %s (get_proof has its text or url)", out.Kind)
		}
		result := &mcp.CallToolResult{}
		for _, f := range frames {
			b := f.img.Bounds()
			out.Width, out.Height = b.Dx(), b.Dy()
			parts := cut(f.img, region, len(frames) == 1)
			for _, pt := range parts {
				data, mime, err := encode(pt.img)
				if err != nil {
					return nil, out, err
				}
				pb := pt.img.Bounds()
				out.Parts = append(out.Parts, partView{Region: pt.region, Width: pb.Dx(), Height: pb.Dy(), At: f.at})
				result.Content = append(result.Content, &mcp.ImageContent{Data: data, MIMEType: mime})
			}
		}
		if len(out.Parts) > 1 && len(frames) == 1 {
			out.Note = fmt.Sprintf("The screenshot is %d×%d px, shown in %d parts from top to bottom; give region to zoom in.", out.Width, out.Height, len(out.Parts))
		}
		summary := fmt.Sprintf("%s %q: %d image(s).", out.Kind, out.Title, len(out.Parts))
		if out.Note != "" {
			summary += " " + out.Note
		}
		result.Content = append([]mcp.Content{&mcp.TextContent{Text: summary}}, result.Content...)
		return result, out, nil
	})
}

type frame struct {
	img image.Image
	at  string
}

type part struct {
	img    image.Image
	region RegionIn
}

func checkRegion(r *RegionIn) (RegionIn, error) {
	if r == nil {
		return RegionIn{Width: 1, Height: 1}, nil
	}
	if r.X < 0 || r.Y < 0 || r.Width <= 0 || r.Height <= 0 || r.X+r.Width > 1.0001 || r.Y+r.Height > 1.0001 {
		return RegionIn{}, errors.New("region is fractions of the image: x and y from 0, width and height above 0, and x+width, y+height at most 1")
	}
	return *r, nil
}

// cut crops img to region and returns parts no longer than maxEdge on either side: a tall
// image (when split is true) in up to maxParts slices top to bottom, otherwise scaled down.
func cut(img image.Image, region RegionIn, split bool) []part {
	b := img.Bounds()
	crop := image.Rect(
		b.Min.X+int(region.X*float64(b.Dx())), b.Min.Y+int(region.Y*float64(b.Dy())),
		b.Min.X+int((region.X+region.Width)*float64(b.Dx())+0.5), b.Min.Y+int((region.Y+region.Height)*float64(b.Dy())+0.5),
	).Intersect(b)
	if crop.Empty() {
		crop = b
	}
	w, h := crop.Dx(), crop.Dy()
	scale := min(1, float64(maxEdge)/float64(w))
	n := 1
	if split {
		// Slices about as tall as they are wide (after fitting the width).
		sliceH := int(float64(maxEdge) / scale)
		n = min(maxParts, (h+sliceH-1)/sliceH)
	}
	var out []part
	for i := range n {
		y0 := crop.Min.Y + h*i/n
		y1 := crop.Min.Y + h*(i+1)/n
		r := image.Rect(crop.Min.X, y0, crop.Max.X, y1)
		out = append(out, part{
			img: fit(img, r, maxEdge),
			region: RegionIn{
				X: round4(float64(r.Min.X-b.Min.X) / float64(b.Dx())), Y: round4(float64(r.Min.Y-b.Min.Y) / float64(b.Dy())),
				Width: round4(float64(r.Dx()) / float64(b.Dx())), Height: round4(float64(r.Dy()) / float64(b.Dy())),
			},
		})
	}
	return out
}

// fit copies r out of img, scaled down (averaging pixels) so neither side exceeds edge.
func fit(img image.Image, r image.Rectangle, edge int) image.Image {
	w, h := r.Dx(), r.Dy()
	scale := min(1, float64(edge)/float64(w), float64(edge)/float64(h))
	dw, dh := max(1, int(float64(w)*scale+0.5)), max(1, int(float64(h)*scale+0.5))
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		sy0, sy1 := r.Min.Y+y*h/dh, r.Min.Y+(y+1)*h/dh
		sy1 = max(sy1, sy0+1)
		for x := range dw {
			sx0, sx1 := r.Min.X+x*w/dw, r.Min.X+(x+1)*w/dw
			sx1 = max(sx1, sx0+1)
			var rs, gs, bs, as, n uint64
			for sy := sy0; sy < sy1; sy++ {
				for sx := sx0; sx < sx1; sx++ {
					cr, cg, cb, ca := img.At(sx, sy).RGBA()
					rs, gs, bs, as, n = rs+uint64(cr), gs+uint64(cg), bs+uint64(cb), as+uint64(ca), n+1
				}
			}
			dst.Set(x, y, color.RGBA64{R: uint16(rs / n), G: uint16(gs / n), B: uint16(bs / n), A: uint16(as / n)})
		}
	}
	return dst
}

// encode writes PNG (sharp text) unless it is too large, then JPEG.
func encode(img image.Image) ([]byte, string, error) {
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
		return nil, "", err
	}
	if buf.Len() <= maxPartBytes {
		return buf.Bytes(), "image/png", nil
	}
	buf.Reset()
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 88}); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), "image/jpeg", nil
}

// internalURL fetches a blob link of this origin from the API directly.
func (o fetchOptions) internalURL(u string) (string, string) {
	if o.origin != "" && strings.HasPrefix(u, o.origin+"/") {
		return o.apiURL + strings.TrimPrefix(u, o.origin), hostOf(o.origin)
	}
	return u, ""
}

func (o fetchOptions) fetch(ctx context.Context, u string) ([]byte, error) {
	target, host := o.internalURL(u)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	if host != "" {
		req.Host = host
		req.Header.Set("X-Forwarded-Proto", schemeOf(o.origin))
	}
	resp, err := o.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Prova could not read the evidence: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Prova could not read the evidence (HTTP %d)", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("Prova could not read the evidence: %v", err)
	}
	if len(b) > maxImageBytes {
		return nil, errors.New("this screenshot is larger than 40 MB; open its url instead")
	}
	return b, nil
}

// frameTimes are the video moments to show: at, or each marker (at most 6), or the start.
func frameTimes(e *provav1.Evidence, at *float64) []int64 {
	if at != nil {
		return []int64{max(0, int64(*at*1000+0.5))}
	}
	var out []int64
	for _, m := range e.GetMarkers() {
		if len(out) == 6 {
			break
		}
		// A little after the marker, once the step's first frame has drawn.
		out = append(out, m.GetStartMs()+500)
	}
	if len(out) == 0 {
		out = []int64{1000}
	}
	return out
}

// videoFrame decodes one frame with ffmpeg, which reads the signed link itself.
func (o fetchOptions) videoFrame(ctx context.Context, u string, ms int64) (image.Image, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	target, host := o.internalURL(u)
	args := []string{"-hide_banner", "-loglevel", "error", "-ss", fmt.Sprintf("%.3f", float64(ms)/1000)}
	if host != "" {
		args = append(args, "-headers", "Host: "+host+"\r\nX-Forwarded-Proto: "+schemeOf(o.origin)+"\r\n")
	}
	args = append(args, "-i", target, "-frames:v", "1", "-f", "image2pipe", "-vcodec", "png", "-")
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, o.ffmpeg, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil || stdout.Len() == 0 {
		return nil, fmt.Errorf("Prova could not read a frame at %s of this video: %s", clock(ms), strings.TrimSpace(firstLine(stderr.String(), err)))
	}
	return png.Decode(&stdout)
}

func firstLine(s string, err error) string {
	if s = strings.TrimSpace(s); s == "" {
		if err != nil {
			return err.Error()
		}
		return "no frame there (past the end?)"
	}
	if i := strings.IndexByte(s, '\n'); i > 0 {
		return s[:i]
	}
	return s
}

func videoWithoutFFmpeg(e *provav1.Evidence, at *float64) string {
	ss := "1"
	if t := frameTimes(e, at); len(t) > 0 {
		ss = fmt.Sprintf("%.1f", float64(t[0])/1000)
	}
	return fmt.Sprintf("This Prova server cannot decode video frames (ffmpeg is not installed with its MCP server). If you can run commands, download the video from its url (valid 15 minutes) and grab frames yourself, for example: ffmpeg -ss %s -i '%s' -frames:v 1 frame.png. The step markers in get_proof say where each step starts.", ss, e.GetUrl())
}
