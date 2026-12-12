package ai

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// Reading the text of image subtitles (PGS) with a vision model (#104): the
// captions are sent as small pictures, several per request, and the model
// answers each one's text, marking the ones it can't read for sure.

const (
	imageTextChunk    = 20 // captions per request
	imageTextParallel = 4  // requests at a time
	imageTextOut      = 20 // answer tokens per caption (the JSON entry of a line or two)
)

// pictureTokens is how many prompt tokens a caption picture (a wide, short
// crop of a line or two of text) counts for with model (#106). Gemini 3 bills
// every image at its default media resolution, 1,120 tokens whatever its size,
// and older Gemini tiles such a picture into about as many; Claude counts
// width × height / 750, about 200 for a 1,100 × 130 caption. Other models get
// the Gemini count, the higher one, so the estimate errs on the side of more;
// a past read with the model then calibrates it (ImageTextEstimate.Calibrate).
func pictureTokens(model string) int {
	if strings.HasPrefix(model, "anthropic/") {
		return 200
	}
	return 1120
}

// CaptionText is a caption's text as read by the model.
type CaptionText struct {
	Text string `json:"text"`
	Sure bool   `json:"sure"`
}

// ImageTextEstimate is the expected cost of reading a track's captions.
type ImageTextEstimate struct {
	Captions  int     `json:"captions"`
	Requests  int     `json:"requests"`
	Model     string  `json:"model"`
	Cost      float64 `json:"cost"`       // -1: no price in the model list
	BatchCost float64 `json:"batch_cost"` // the Batch API's price when the model has one
	// Calibrated is how many past reads with the model set the cost per
	// caption (0: counted from the model's tokens and price).
	Calibrated int `json:"calibrated"`
}

// Calibrate sets the cost from the real cost per caption of past reads with
// the same model (#106): what OpenRouter billed, which no token count
// guesses better. The batch price keeps its ratio to the regular one.
func (e *ImageTextEstimate) Calibrate(perCaption float64, reads int) {
	if reads == 0 || perCaption <= 0 || e.Cost < 0 {
		return
	}
	cost := perCaption * float64(e.Captions)
	if e.Cost > 0 {
		e.BatchCost *= cost / e.Cost
	} else {
		e.BatchCost = cost
	}
	e.Cost, e.Calibrated = cost, reads
}

// imageTextModel is the model reading image subtitles.
func (s *Service) imageTextModel(ctx context.Context) (*Client, string, error) {
	c, cfg, err := s.Client(ctx)
	if err != nil {
		return nil, "", err
	}
	m := cfg.Model(CaseImageText)
	if m == "" || m == ModelOff {
		return nil, "", &SetupError{"no AI model is set for image subtitles: pick one in Settings"}
	}
	return c, m, nil
}

// EstimateImageText sizes reading n captions; no request is made.
func (s *Service) EstimateImageText(ctx context.Context, n int) (ImageTextEstimate, error) {
	_, model, err := s.imageTextModel(ctx)
	if err != nil {
		return ImageTextEstimate{}, err
	}
	e := ImageTextEstimate{Captions: n, Requests: (n + imageTextChunk - 1) / imageTextChunk, Model: model, Cost: -1, BatchCost: -1}
	models, _, err := s.Models(ctx, false)
	if err != nil {
		return e, nil // no list: no price
	}
	u := Usage{PromptTokens: n*pictureTokens(model) + e.Requests*tokens(imageTextPrompt("en", imageTextChunk)), CompletionTokens: n * imageTextOut}
	for _, m := range models {
		if m.ID == model {
			per := u.PromptTokens / max(1, e.Requests)
			e.Cost, e.BatchCost = m.Pricing.At(per).Cost(u), m.Pricing.At(per).Cost(u)
			if m.Batch != nil {
				e.BatchCost = m.Batch.At(per).Cost(u)
			}
		}
	}
	return e, nil
}

// imageTextPrompt asks for the text of n pictures, in order.
func imageTextPrompt(lang string, n int) string {
	return fmt.Sprintf("Subtitle pictures. Below are %d subtitle captions from a film (language: %s), as pictures, numbered 0 to %d in the order given.\n"+
		"Write each one's text exactly as shown: keep its line breaks as \\n, its punctuation, ♪ and italics as <i>…</i>. Don't translate or correct it.\n"+
		`Answer JSON only: [{"i":0,"text":"...","sure":true}, ...], one entry per picture; "sure":false when a word may be misread; "text":"" when a picture has no text.`,
		n, cmp.Or(lang, "unknown"), n-1)
}

// parseImageText reads the model's answer for n pictures; ok false when it isn't one.
func parseImageText(text string, n int) ([]CaptionText, bool) {
	i, j := strings.Index(text, "["), strings.LastIndex(text, "]")
	if i < 0 || j <= i {
		return nil, false
	}
	var raw []struct {
		I    *int   `json:"i"`
		Text string `json:"text"`
		Sure *bool  `json:"sure"`
	}
	if json.Unmarshal([]byte(text[i:j+1]), &raw) != nil {
		return nil, false
	}
	out, seen := make([]CaptionText, n), 0
	for _, r := range raw {
		if r.I == nil || *r.I < 0 || *r.I >= n {
			continue
		}
		out[*r.I] = CaptionText{Text: strings.TrimSpace(strings.ReplaceAll(r.Text, "\r\n", "\n")), Sure: r.Sure == nil || *r.Sure}
		seen++
	}
	return out, seen*10 >= n*9 // a few missing pictures are kept as unsure blanks
}

// ReadImageText reads the text of caption pictures (PNG) with the image
// subtitle model: imageTextChunk per request, a few at a time; a picture the
// answer leaves out comes back empty and unsure. progress gets the pictures done.
func (s *Service) ReadImageText(ctx context.Context, lang string, pngs [][]byte, progress func(done int)) ([]CaptionText, float64, error) {
	c, model, err := s.imageTextModel(ctx)
	if err != nil {
		return nil, 0, err
	}
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		firstErr error
		cost     float64
		done     int
		out      = make([]CaptionText, len(pngs))
		sem      = make(chan struct{}, imageTextParallel)
	)
	for start := 0; start < len(pngs); start += imageTextChunk {
		end := min(start+imageTextChunk, len(pngs))
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			texts, spent, err := s.readChunk(ctx, c, model, lang, pngs[start:end])
			mu.Lock()
			defer mu.Unlock()
			cost += spent
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			copy(out[start:end], texts)
			done += end - start
			if progress != nil {
				progress(done)
			}
		}()
	}
	wg.Wait()
	if err := cmpErr(ctx.Err(), firstErr); err != nil {
		return nil, cost, err
	}
	return out, cost, nil
}

func (s *Service) readChunk(ctx context.Context, c *Client, model, lang string, pngs [][]byte) ([]CaptionText, float64, error) {
	images := make([]string, len(pngs))
	for i, p := range pngs {
		images[i] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(p)
	}
	req := ChatRequest{Model: model, Temperature: ptr(0.0), MaxTokens: len(pngs)*imageTextOut*3 + 100,
		Messages: []Message{{Role: "user", Content: imageTextPrompt(lang, len(pngs)), Images: images}}}
	cost := 0.0
	for range 2 {
		res, err := c.Chat(ctx, req)
		if err != nil {
			return nil, cost, err
		}
		cost += res.Cost
		if texts, ok := parseImageText(res.Text, len(pngs)); ok {
			return texts, cost, nil
		}
	}
	return nil, cost, &AnswerError{"the model's reading of the subtitle pictures was invalid twice: try again or pick another model in Settings"}
}

// cmpErr is the first non-nil error.
func cmpErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}
