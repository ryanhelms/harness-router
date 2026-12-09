// Package images is the images plugin: local image generation behind the
// generate.v1 contract. Its code uses SDK types only; the kernel host and
// cmd adapt kernel types to them.
package images

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
	"github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
)

// ID is the plugin ID. The kernel stores the admit extension under it, so
// the decision's image data is Extensions["images"].
const ID = "images"

// Capability is the capability the plugin generates.
const Capability = generatev1.Capability("image.generate")

// defaultSize is the square size a turn gets when it names none and the
// selected worker supports it.
const defaultSize = 1024

// maxPromptBytes is the longest prompt the plugin admits.
const maxPromptBytes = 12288

var (
	dimensions             = regexp.MustCompile(`(?i)\b([0-9]{1,6})\s*(?:px\s*)?(?:x|×|by)\s*([0-9]{1,6})(?:\s*px)?\b`)
	aspect                 = regexp.MustCompile(`\b([0-9]{1,3})\s*:\s*([0-9]{1,3})\b`)
	incidentalSize         = regexp.MustCompile(`(?i)\b(?:legible|readable|recognizable|visible|clear|recognisable|viewed|displayed|shown|scales? down|when scaled|shrunk)\s+(?:(?:down|even|when|only)\s+){0,3}(?:at|to|as small as|as)\s+(?:just\s+)?[0-9]{1,6}\s*(?:px|pixels?)\b`)
	pixels                 = regexp.MustCompile(`(?i)\b([0-9]{2,6})\s*(?:px|pixels?)\b`)
	squareSide             = regexp.MustCompile(`(?i)\b([0-9]{2,6})\s*(?:[- ]pixel\s+)?square\b`)
	explicitOrientation    = regexp.MustCompile(`(?i)\b(panoram(?:ic|a)|widescreen|non[- ]square|cinemascope|ultrawide|a[0-6][ -](poster|print|paper))\b|\b(portrait|landscape|horizontal|vertical|wide|tall)[ -]+(orientation|aspect|format|layout|image|canvas|poster|banner)\b`)
	edits                  = regexp.MustCompile(`(?i)\b(inpaint|outpaint|upscal(?:e|ing)|retouch|crop|resize|remove (?:the )?background)\b|\b(edit|modify|change|erase|replace|remove|transform|redraw|recolor)\b.{0,65}\b(this|the|my|original|attached|existing|previous|uploaded|provided)\s+(image|photo|poster|picture|logo|illustration|background)\b|\b(edit|modify|change|enhance)\s+(?:this|that|it)\b`)
	asksImage              = regexp.MustCompile(`(?i)\b(?:draw|render|paint|illustrate|sketch)\b|\b(?:make|generate|create|design|produce|need|want)\b.{0,96}\b(?:image|picture|poster|graphic|illustration|banner|photo|photograph|logo|wallpaper|portrait|artwork|painting|watercolou?r|album cover|book cover|sticker|icon|thumbnail)\b`)
	imageMeta              = regexp.MustCompile(`(?i)^\s*(?:(?:@local|@private|please|can you|could you)\s+)*(?:(?:explain|describe|discuss|debug|review|compare|analy[sz]e|critique|teach|implement|refactor|test)\b|(?:how|why|what) (?:do|can|does|to|is|are|would|should)\b)|\b(?:write|create|generate|draft|give|suggest|improve|rewrite|brainstorm|provide|compose)\s+(?:(?:me|us|an?|the|some|short|brief|detailed|sample|example|set of|step[- ]by[- ]step|python|javascript|typescript|go|rust|java|swift|image[- ]generation|text[- ]to[- ]image|midjourney|system|better)\s+){0,8}(?:code|function|program|method|script|module|caption|prompts?|outline|instructions|tutorial|manual|guidelines|copy|description)\b|\b(?:do (?:not|n.t)|don.t|never) (?:draw|render|generate an image|create an image)\b`)
	explicitSide           = regexp.MustCompile(`(?i)\b(?:width|height|side length|size)\s*(?:of\s+|[:=]\s*)?([0-9]{2,6})\b|\bsquare\s+(?:at\s+|of\s+)?([0-9]{2,6})\b`)
	unsupportedImageOutput = regexp.MustCompile(`(?i)\b(?:transparent background|alpha channel|vector (?:file|output|format)|(?:as|in|create|generate|provide|deliver|export(?:ed)? (?:to|as)|format[:=]?)\s+(?:an?\s+)?(?:svg|jp[e]?g|webp|gif|pdf|tiff)|[0-9]+[kp] resolution|[0-9]{3,4}p|[3-9]k)\b|\b(?:draw|render|make|generate|create|design|produce)\s+(?:me\s+)?(?:[2-9][0-9]*|two|three|four|five|several|multiple)\s+(?:(?:different|separate|distinct|individual)\s+)?(?:pictures|images|posters|outputs|files|illustrations|variations)\b`)
)

// VoterHint is the text the kernel adds to the voter's question for an
// image work type.
func VoterHint() generatev1.VoterHint {
	return generatev1.VoterHint{
		Yes: "The user wants a newly rendered image as the answer.",
		No:  "Discussing a design, writing a prompt or caption, analyzing or editing an existing image, or using external tools.",
	}
}

// Extension is the images entry of a decision's extensions.
type Extension struct {
	Size            int    `json:"size,omitempty"`
	WorkerReadiness string `json:"worker_readiness,omitempty"`
	JobID           string `json:"job_id,omitempty"`
}

// Admitter is the generate.v1 admit of the images plugin. Ready reports
// whether a worker can render now; with a nil Ready, nothing runs, so a
// non-preview admission keeps no candidates.
type Admitter struct {
	Ready func(model string) bool
}

// Admit decides which image candidates a turn may use.
//
// It keeps nothing for a turn that is not an image request, such as a
// coding or explanatory prompt, unless a rule matched or the prompt is one of
// the work type's examples. It declines the turn for a prompt that is too
// long or holds a NUL byte, and for a size or output no square preset can
// render. Otherwise it keeps, in order, the candidates with a registered
// worker that supports the size: the size the prompt names, else the
// default of the first candidate (1024 when it supports it, else its
// smallest). A preview keeps them with unknown readiness; otherwise only
// ready workers stay, and the extension carries the size.
func (a Admitter) Admit(_ context.Context, req generatev1.AdmitRequest) (generatev1.AdmitReply, error) {
	reply := generatev1.AdmitReply{Candidates: []generatev1.ModelID{}}
	prompt := req.Facts.Prompt
	// Avoid sending unrelated coding or explanatory turns to a remote voter
	// just because an image work type is enabled.
	if imageMeta.MatchString(prompt) || !req.Facts.MatchedRule && !asksImage.MatchString(prompt) && !slices.ContainsFunc(req.WorkType.PositiveExamples, func(example string) bool { return strings.EqualFold(example, strings.TrimSpace(prompt)) }) {
		return reply, nil
	}
	if len(prompt) > maxPromptBytes || strings.IndexByte(prompt, 0) >= 0 {
		return decline(), nil
	}
	size, ok := requestSize(prompt)
	if !ok {
		return decline(), nil
	}
	if size == 0 && len(req.Candidates) > 0 {
		if w, ok := media.Worker(string(req.Candidates[0])); ok {
			size = defaultFor(w)
		}
	}
	for _, id := range req.Candidates {
		w, registered := media.Worker(string(id))
		if !registered || size > 0 && !w.SupportsSize(size) {
			continue
		}
		if !req.Facts.Preview && (a.Ready == nil || !a.Ready(string(id))) {
			continue
		}
		reply.Candidates = append(reply.Candidates, id)
	}
	if len(reply.Candidates) == 0 {
		return reply, nil
	}
	ext := Extension{Size: size}
	readiness := generatev1.ReadinessReady
	if req.Facts.Preview {
		readiness = generatev1.ReadinessUnknown
		ext = Extension{WorkerReadiness: string(readiness)}
	}
	raw, err := json.Marshal(ext)
	if err != nil {
		return generatev1.AdmitReply{}, err
	}
	reply.Readiness, reply.Extension = &readiness, raw
	return reply, nil
}

func decline() generatev1.AdmitReply {
	yes := true
	return generatev1.AdmitReply{Candidates: []generatev1.ModelID{}, DeclineTurn: &yes}
}

// defaultFor is the size a worker renders when the prompt names none.
func defaultFor(w media.WorkerCapability) int {
	if w.SupportsSize(defaultSize) || len(w.SquareSizes) == 0 {
		return defaultSize
	}
	return w.SquareSizes[0]
}

// requestSize finds the square size a prompt asks for, or 0 when it names
// none. It reports false for a size or output the square presets cannot
// render: it never silently downscales a requested size or crops to a
// different aspect.
func requestSize(prompt string) (int, bool) {
	if explicitOrientation.MatchString(prompt) || edits.MatchString(prompt) || unsupportedImageOutput.MatchString(prompt) {
		return 0, false
	}
	prompt = incidentalSize.ReplaceAllString(prompt, "")
	size := 0
	add := func(n int) bool {
		if n < 1 || n > 16384 || size != 0 && size != n {
			return false
		}
		size = n
		return true
	}
	for _, m := range dimensions.FindAllStringSubmatch(prompt, -1) {
		a, _ := strconv.Atoi(m[1])
		b, _ := strconv.Atoi(m[2])
		if a != b || !add(a) {
			return 0, false
		}
	}
	for _, m := range aspect.FindAllStringSubmatch(prompt, -1) {
		a, _ := strconv.Atoi(m[1])
		b, _ := strconv.Atoi(m[2])
		if a != b || a == 0 {
			return 0, false
		}
	}
	for _, re := range []*regexp.Regexp{pixels, squareSide} {
		for _, m := range re.FindAllStringSubmatch(prompt, -1) {
			n, _ := strconv.Atoi(m[1])
			if !add(n) {
				return 0, false
			}
		}
	}
	for _, m := range explicitSide.FindAllStringSubmatch(prompt, -1) {
		for _, group := range m[1:] {
			if group != "" {
				v, _ := strconv.Atoi(group)
				if !add(v) {
					return 0, false
				}
			}
		}
	}
	return size, true
}
