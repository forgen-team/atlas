// Package embed keeps an embedding of each code piece (function, method,
// component, class) of the latest snapshots and finds the pieces nearest to
// a question. It helps the question → starting point step of impact
// questions: the rule-based targets (internal/impactask) stay the starting
// points, and the nearest pieces are walked as hints whose reach is folded
// under "더 보기" (impact.Input.HintSymbolIDs).
//
// The Mac collection makes the embeddings after extraction (Index, only the
// pieces not embedded yet) and they go up with the copy; the server embeds
// the question only (Nearest). Both call an ollama-compatible /api/embed.
package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
)

// Version is the piece format (text, kinds, filter). A new Version — or a
// new model — makes every piece again (the model column holds both).
const Version = "1"

// DefaultModel is the multilingual code embedding model measured on the
// 2026-12-18 experiment (Korean question ↔ code).
const DefaultModel = "qwen3-embedding:0.6b"

// DefaultURL is ollama on the same machine.
const DefaultURL = "http://127.0.0.1:11434"

// Piece shape [추정 — 실험 값]: the symbol's first lines, cut at a length.
const (
	bodyLines = 40
	maxChars  = 1200
	batchSize = 32
)

// kinds are the symbol kinds embedded: code that does something (types,
// interfaces and constants are named by the code that uses them).
var kinds = []string{"function", "method", "component", "class"}

// ErrUnavailable: no embedding server answers or it lacks the model.
var ErrUnavailable = errors.New("embed: embedding server unavailable")

// Config says where to embed. A zero URL is off.
type Config struct {
	URL   string
	Model string
}

// FromEnv reads ATLAS_EMBED_URL ("off" turns it off; empty is DefaultURL)
// and ATLAS_EMBED_MODEL.
func FromEnv(getenv func(string) string) Config {
	c := Config{URL: strings.TrimRight(strings.TrimSpace(getenv("ATLAS_EMBED_URL")), "/"), Model: strings.TrimSpace(getenv("ATLAS_EMBED_MODEL"))}
	switch c.URL {
	case "off", "none":
		c.URL = ""
	case "":
		c.URL = DefaultURL
	}
	if c.Model == "" {
		c.Model = DefaultModel
	}
	return c
}

// On says the config names a server.
func (c Config) On() bool { return c.URL != "" }

// key is the model column: the model and the piece format.
func (c Config) key() string { return c.Model + "@" + Version }

// queryPrefix is the instruction the model wants before a query (Qwen3
// embedding models are trained with one; the pieces get none).
func (c Config) queryPrefix() string {
	if strings.HasPrefix(c.Model, "qwen3-embedding") {
		return "Instruct: Given a Korean description of a code change, retrieve the code that implements it\nQuery: "
	}
	return ""
}

var client = &http.Client{}

// probe checks quickly that the server answers and has the model, so a
// missing server costs one short request, not a long embed timeout.
func (c Config) probe(ctx context.Context) error {
	if !c.On() {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+"/api/tags", nil)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	var tags struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&tags) != nil {
		return fmt.Errorf("%w: %s", ErrUnavailable, resp.Status)
	}
	for _, m := range tags.Models {
		if m.Name == c.Model || m.Name == c.Model+":latest" {
			return nil
		}
	}
	return fmt.Errorf("%w: model %s not pulled", ErrUnavailable, c.Model)
}

// embed returns one normalized vector per text.
func (c Config) embed(ctx context.Context, texts []string) ([][]float32, error) {
	body, err := json.Marshal(map[string]any{"model": c.Model, "input": texts, "truncate": true})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/api/embed", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("embed: %s", resp.Status)
	}
	var r struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, fmt.Errorf("embed: %w", err)
	}
	if len(r.Embeddings) != len(texts) {
		return nil, fmt.Errorf("embed: %d vectors for %d texts", len(r.Embeddings), len(texts))
	}
	for _, v := range r.Embeddings {
		normalize(v)
	}
	return r.Embeddings, nil
}

func normalize(v []float32) {
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	if n == 0 {
		return
	}
	n = math.Sqrt(n)
	for i := range v {
		v[i] = float32(float64(v[i]) / n)
	}
}

// quantize stores a normalized vector as int8 with one scale.
func quantize(v []float32) (scale float64, q []byte) {
	var m float64
	for _, x := range v {
		m = max(m, math.Abs(float64(x)))
	}
	q = make([]byte, len(v))
	if m == 0 {
		return 0, q
	}
	scale = m / 127
	for i, x := range v {
		q[i] = byte(int8(math.Round(float64(x) / scale)))
	}
	return scale, q
}

// dot is the similarity of a stored vector with a normalized query.
func dot(scale float64, q []byte, query []float32) float64 {
	var s float32
	for i, b := range q {
		s += float32(int8(b)) * query[i]
	}
	return float64(s) * scale
}
