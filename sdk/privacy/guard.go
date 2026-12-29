// Package privacy scans protocol text before it is copied for retries or translation.
package privacy

import (
	"context"
	"crypto/rand"
	"errors"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/privacy/guard"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/MoeForge/moego/regexp"
)

var ErrFormat = errors.New("privacy_invalid_request")
var ErrScan = errors.New("privacy_scan_incomplete")

type Config struct {
	Enabled       bool               `yaml:"enabled" json:"enabled"`
	ModelDir      string             `yaml:"model-dir" json:"modelDir"`
	Keywords      []string           `yaml:"keywords" json:"keywords"`
	Thresholds    map[string]float64 `yaml:"thresholds" json:"thresholds"`
	AllowDegraded bool               `yaml:"allow-degraded" json:"allowDegraded"`
	MaxBytes      int                `yaml:"max-bytes" json:"maxBytes"`
	Concurrency   int                `yaml:"concurrency" json:"concurrency"`
	TimeoutMS     int                `yaml:"timeout-ms" json:"timeoutMs"`
	Restore       bool               `yaml:"restore" json:"restore"`
}

// Span uses half-open UTF-8 byte offsets. Detector must return one non-nil slice per input.
type Span struct {
	Start, End int
	Category   string
	Confidence float64
}
type Detector func(context.Context, []string) ([][]Span, error)
type Guard struct {
	cfg    Config
	slots  chan struct{}
	detect Detector
}
type Report struct {
	Status string
	Counts map[string]int
}

func New(cfg Config, detect Detector) *Guard {
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = 1 << 20
	}
	if cfg.TimeoutMS <= 0 {
		cfg.TimeoutMS = 5000
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 2
	}
	g := &Guard{cfg: cfg, slots: make(chan struct{}, cfg.Concurrency), detect: detect}
	if detect == nil {
		g.detect = g.local
	}
	return g
}
func (g *Guard) MaxBytes() int { return g.cfg.MaxBytes }
func (g *Guard) local(ctx context.Context, texts []string) ([][]Span, error) {
	dir := ResolveModelDir(g.cfg.ModelDir)
	m, err := loadGuard(dir)
	if err != nil {
		return nil, ErrScan
	}
	defer m.Close()
	batch := make([][]Span, len(texts))
	for i, text := range texts {
		if ctx.Err() != nil {
			return nil, ErrScan
		}
		spans := m.Find(text)
		row := make([]Span, 0, len(spans))
		for _, s := range spans {
			row = append(row, Span{s.Start, s.End, s.Label, s.Score})
		}
		batch[i] = row
	}
	return batch, ctx.Err()
}

var guardMu sync.Mutex
var loadedGuard struct {
	path  string
	model *guard.Model
	err   error
}

func loadGuard(dir string) (*guard.Model, error) {
	guardMu.Lock()
	defer guardMu.Unlock()
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if loadedGuard.path == abs && loadedGuard.model != nil {
		return loadedGuard.model, nil
	}
	if loadedGuard.path == abs && loadedGuard.err != nil {
		return nil, loadedGuard.err
	}
	m, err := guard.Load(abs)
	loadedGuard.path, loadedGuard.model, loadedGuard.err = abs, m, err
	if err != nil {
		return nil, err
	}
	return m, nil
}

var categories = map[string]bool{"private_person": true, "private_address": true, "private_date": true, "account": true, "phone": true, "email": true, "common_secret": true, "ip_address": true, "payment_card": true, "url": true}

func (g *Guard) scan(ctx context.Context, texts []string) ([][]Span, bool) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(g.cfg.TimeoutMS)*time.Millisecond)
	defer cancel()
	select {
	case g.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, false
	}
	done := make(chan [][]Span, 1)
	go func() {
		defer func() { <-g.slots }()
		b, err := g.detect(ctx, texts)
		if err != nil {
			b = nil
		}
		done <- b
	}()
	select {
	case <-ctx.Done():
		return nil, false
	case b := <-done:
		if ctx.Err() != nil || len(b) != len(texts) {
			return nil, false
		}
		for i, row := range b {
			if row == nil {
				return nil, false
			}
			t := texts[i]
			for _, s := range row {
				if !categories[s.Category] || s.Start < 0 || s.End <= s.Start || s.End > len(t) || !utf8.RuneStart(t[s.Start]) || (s.End < len(t) && !utf8.RuneStart(t[s.End])) || math.IsNaN(s.Confidence) || s.Confidence < 0 || s.Confidence > 1 {
					return nil, false
				}
			}
		}
		return b, true
	}
}

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?:sk-|rk-|gh[pousr]_|github_pat_|xox[baprs]-|AIza|AKIA)[A-Za-z0-9_\-]{12,}`),
	regexp.MustCompile(`eyJ[\w-]+\.[\w-]+\.[\w-]+`),
	regexp.MustCompile(`(?i)\bbearer\s+([a-z0-9._~+/=-]+)`),
	regexp.MustCompile(`(?i)(?:api[_-]?key|(?:access[_-]?|refresh[_-]?)?token|passw(?:or)?d|pwd|secret)\b["']?\s*[:=]\s*("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s,;]+)`),
}

type hit struct {
	Span
	priority int
}

func (g *Guard) matches(t string, model []Span, secret bool) []hit {
	var hits []hit
	if secret {
		hits = append(hits, hit{Span{0, len(t), "secret", 1}, 2})
	}
	for _, re := range secretPatterns {
		for _, m := range re.FindAllStringSubmatchIndex(t, -1) {
			a, b := m[len(m)-2], m[len(m)-1]
			hits = append(hits, hit{Span{a, b, "secret", 1}, 2})
		}
	}
	for _, word := range g.cfg.Keywords {
		if word == "" {
			continue
		}
		for start := 0; start < len(t); {
			p := strings.Index(t[start:], word)
			if p < 0 {
				break
			}
			start += p
			hits = append(hits, hit{Span{start, start + len(word), "keyword", 1}, 1})
			start++
		}
	}
	for _, s := range model {
		if s.Confidence >= g.cfg.Thresholds[s.Category] {
			hits = append(hits, hit{s, 0})
		}
	}
	// Union overlapping intervals; prefer secrets, then keywords, then model labels.
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Start < hits[j].Start })
	out := hits[:0]
	for _, h := range hits {
		if len(out) == 0 || out[len(out)-1].End <= h.Start {
			out = append(out, h)
			continue
		}
		last := &out[len(out)-1]
		last.End = max(last.End, h.End)
		if h.priority > last.priority {
			last.Category = h.Category
			last.priority = h.priority
		}
	}
	return out
}

// Mapping is a capability held only by the authenticated request's response writer.
type Mapping struct {
	values  map[string]string
	expires time.Time
}

var marker = regexp.MustCompile(`\[P_[A-Z2-7]{26}\]`)

func (m *Mapping) restore(t string) string {
	if m == nil || !time.Now().Before(m.expires) {
		return t
	}
	return marker.ReplaceAllStringFunc(t, func(k string) string {
		if v, ok := m.values[k]; ok {
			return v
		}
		return k
	})
}
func (m *Mapping) Close() {
	if m != nil {
		clear(m.values)
	}
}

func (g *Guard) Protect(ctx context.Context, protocol string, body []byte, authenticated bool) ([]byte, *Mapping, Report, error) {
	report := Report{"rejected", map[string]int{}}
	if len(body) > g.cfg.MaxBytes {
		return nil, nil, report, ErrFormat
	}
	p, err := parse(protocol, body)
	if err != nil {
		return nil, nil, report, ErrFormat
	}
	var m *Mapping
	var reuse map[string]string
	if authenticated && g.cfg.Restore {
		m = &Mapping{map[string]string{}, time.Now().Add(5 * time.Minute)}
		reuse = map[string]string{}
	}
	batch, ok := g.scan(ctx, p.texts)
	if !ok {
		report.Status = "incomplete"
		if !g.cfg.AllowDegraded || ctx.Err() != nil {
			return nil, nil, report, ErrScan
		}
	} else {
		report.Status = "complete"
	}
	for i, t := range p.texts {
		var model []Span
		if ok {
			model = batch[i]
		}
		var out strings.Builder
		start := 0
		for _, h := range g.matches(t, model, p.fields[i].secret) {
			report.Counts[h.Category]++
			out.WriteString(t[start:h.Start])
			replacement := "[REDACTED]"
			if m != nil {
				v := t[h.Start:h.End]
				if prev := reuse[v]; prev != "" {
					replacement = prev
				} else if len(reuse) < 1024 {
					replacement = "[P_" + rand.Text() + "]"
					reuse[v] = replacement
					m.values[replacement] = strings.Clone(v)
				}
			}
			out.WriteString(replacement)
			start = h.End
		}
		if start > 0 {
			out.WriteString(t[start:])
			if p.fields[i].set(out.String()) != nil {
				return nil, nil, report, ErrFormat
			}
		}
	}
	result, err := p.finish()
	if err != nil {
		return nil, nil, report, ErrFormat
	}
	return result, m, report, nil
}
