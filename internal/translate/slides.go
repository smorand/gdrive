// Package translate translates the text of a Google Slides presentation in place.
package translate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"google.golang.org/api/slides/v1"
)

var idRe = regexp.MustCompile(`/d/([a-zA-Z0-9_-]+)`)

// ExtractID returns the file ID from a Drive/Docs URL, or the input unchanged.
func ExtractID(s string) string {
	if m := idRe.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	if u, err := url.Parse(s); err == nil && u.Query().Get("id") != "" {
		return u.Query().Get("id")
	}
	return s
}

// segment is one text run to replace.
type segment struct {
	objectID   string
	cell       *slides.TableCellLocation
	start, end int64
	lead, core string
	trail      string
}

// Translator translates a batch of strings.
type Translator func(ctx context.Context, lang string, texts []string) ([]string, error)

// collect walks page elements and gathers translatable text runs.
func collect(els []*slides.PageElement, out *[]segment) {
	for _, el := range els {
		if el.ElementGroup != nil {
			collect(el.ElementGroup.Children, out)
		}
		if el.Shape != nil {
			addText(el.ObjectId, nil, el.Shape.Text, out)
		}
		if el.Table != nil {
			for r, row := range el.Table.TableRows {
				for c, cell := range row.TableCells {
					loc := &slides.TableCellLocation{RowIndex: int64(r), ColumnIndex: int64(c)}
					addText(el.ObjectId, loc, cell.Text, out)
				}
			}
		}
	}
}

func addText(id string, cell *slides.TableCellLocation, t *slides.TextContent, out *[]segment) {
	if t == nil {
		return
	}
	for _, te := range t.TextElements {
		if te.TextRun == nil {
			continue
		}
		content := strings.TrimRight(te.TextRun.Content, "\n\v")
		core := strings.TrimSpace(content)
		if core == "" {
			continue
		}
		lead := content[:strings.Index(content, core)]
		trail := content[len(lead)+len(core):]
		start := te.StartIndex + int64(len([]rune(lead)))
		*out = append(*out, segment{id, cell, start, start + int64(len([]rune(core))), lead, core, trail})
	}
}

// Presentation translates every text run of the slides (not masters, not notes)
// and returns the number of runs changed.
func Presentation(ctx context.Context, srv *slides.Service, id, lang string, tr Translator) (int, error) {
	p, err := srv.Presentations.Get(id).Context(ctx).Do()
	if err != nil {
		return 0, fmt.Errorf("cannot read presentation (Slides scope missing? delete ~/.credentials/token_gdrive.json to re-authenticate): %w", err)
	}
	var segs []segment
	for _, s := range p.Slides {
		collect(s.PageElements, &segs)
	}
	if len(segs) == 0 {
		return 0, nil
	}
	uniq, seen := []string{}, map[string]bool{}
	for _, s := range segs {
		if !seen[s.core] {
			seen[s.core] = true
			uniq = append(uniq, s.core)
		}
	}
	res, err := tr(ctx, lang, uniq)
	if err != nil {
		return 0, err
	}
	tmap := map[string]string{}
	for i, u := range uniq {
		tmap[u] = res[i]
	}
	// Reverse order per object so earlier indexes stay valid.
	sort.SliceStable(segs, func(i, j int) bool {
		a, b := segs[i], segs[j]
		if a.objectID != b.objectID {
			return a.objectID < b.objectID
		}
		ca, cb := cellKey(a.cell), cellKey(b.cell)
		if ca != cb {
			return ca < cb
		}
		return a.start > b.start
	})
	var reqs []*slides.Request
	for _, s := range segs {
		t := tmap[s.core]
		if t == "" || t == s.core {
			continue
		}
		// Insert after the run's last char (inherits its style), then delete the original.
		reqs = append(reqs,
			&slides.Request{InsertText: &slides.InsertTextRequest{ObjectId: s.objectID, CellLocation: s.cell, InsertionIndex: s.end, Text: t}},
			&slides.Request{DeleteText: &slides.DeleteTextRequest{ObjectId: s.objectID, CellLocation: s.cell,
				TextRange: &slides.Range{Type: "FIXED_RANGE", StartIndex: &s.start, EndIndex: &s.end}}},
		)
	}
	for i := 0; i < len(reqs); i += 400 {
		j := min(i+400, len(reqs))
		_, err := srv.Presentations.BatchUpdate(id, &slides.BatchUpdatePresentationRequest{Requests: reqs[i:j]}).Context(ctx).Do()
		if err != nil {
			return 0, fmt.Errorf("batch update: %w", err)
		}
	}
	return len(reqs) / 2, nil
}

func cellKey(c *slides.TableCellLocation) int64 {
	if c == nil {
		return -1
	}
	return c.RowIndex*100000 + c.ColumnIndex
}

const systemPrompt = `You are a translation engine for slide decks. Input: a JSON array of strings. Output: ONLY a JSON array of the same length, same order, each string translated into the target language. Rules: keep meaning, tone and brevity (text must fit the same box); keep numbers, URLs, emails, code, product and brand names, and already-correct target-language text unchanged; keep leading/trailing punctuation and inner line breaks; never merge, split, add or explain. No markdown, no code fences.`

// LLM translates through an OpenAI-compatible chat endpoint configured by
// GDRIVE_OPENAI_BASE_URL, GDRIVE_OPENAI_MODEL_KEY and GDRIVE_OPENAI_MODEL_NAME.
func LLM(ctx context.Context, lang string, texts []string) ([]string, error) {
	base, key, model := os.Getenv("GDRIVE_OPENAI_BASE_URL"), os.Getenv("GDRIVE_OPENAI_MODEL_KEY"), os.Getenv("GDRIVE_OPENAI_MODEL_NAME")
	if base == "" || key == "" || model == "" {
		return nil, fmt.Errorf("set GDRIVE_OPENAI_BASE_URL, GDRIVE_OPENAI_MODEL_KEY and GDRIVE_OPENAI_MODEL_NAME")
	}
	c := llmClient{base: strings.TrimRight(base, "/"), key: key, model: model}
	const chunk = 80
	out := make([]string, len(texts))
	errs := make([]error, (len(texts)+chunk-1)/chunk)
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i := 0; i < len(texts); i += chunk {
		j := min(i+chunk, len(texts))
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			r, err := c.translate(ctx, lang, texts[i:j])
			errs[i/chunk] = err
			copy(out[i:j], r)
		}()
	}
	wg.Wait()
	for _, e := range errs {
		if e != nil {
			return nil, e
		}
	}
	return out, nil
}

type llmClient struct{ base, key, model string }

// translate retries on transient errors and splits the batch when the model
// returns a wrong number of items.
func (c llmClient) translate(ctx context.Context, lang string, texts []string) ([]string, error) {
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		var res []string
		var retry bool
		res, retry, err = c.try(ctx, lang, texts)
		if err == nil {
			return res, nil
		}
		if !retry {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(1<<attempt) * time.Second):
		}
	}
	if len(texts) > 1 {
		h := len(texts) / 2
		l, e1 := c.translate(ctx, lang, texts[:h])
		r, e2 := c.translate(ctx, lang, texts[h:])
		if e1 == nil && e2 == nil {
			return append(l, r...), nil
		}
	}
	return nil, err
}

func (c llmClient) try(ctx context.Context, lang string, texts []string) ([]string, bool, error) {
	in, _ := json.Marshal(texts)
	body, _ := json.Marshal(map[string]any{
		"model": c.model,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": "Target language: " + lang + "\n" + string(in)},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 120 * time.Second}).Do(req)
	if err != nil {
		return nil, true, err
	}
	defer resp.Body.Close()
	var r struct {
		Choices []struct {
			Message struct{ Content string } `json:"message"`
		} `json:"choices"`
	}
	if resp.StatusCode != 200 {
		return nil, resp.StatusCode == 429 || resp.StatusCode >= 500, fmt.Errorf("llm: HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil || len(r.Choices) == 0 {
		return nil, true, fmt.Errorf("llm: bad response: %v", err)
	}
	res, err := parseArray(r.Choices[0].Message.Content, len(texts))
	return res, true, err
}

// parseArray extracts a JSON string array of length n from a model reply.
func parseArray(s string, n int) ([]string, error) {
	s = strings.TrimSpace(s)
	if i, j := strings.Index(s, "["), strings.LastIndex(s, "]"); i >= 0 && j > i {
		s = s[i : j+1]
	}
	var out []string
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil, fmt.Errorf("llm: reply is not a JSON string array: %w", err)
	}
	if len(out) != n {
		return nil, fmt.Errorf("llm: got %d items, want %d", len(out), n)
	}
	return out, nil
}
