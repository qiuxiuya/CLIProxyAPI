// Package guard runs the CPU inference path adapted from Magpie (MIT).
// The original code is Copyright (c) 2026 yetone; see third_party/magpie-guard.
package guard

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
)

var labels = []string{"O",
	"B-email", "I-email", "B-phone", "I-phone", "B-account", "I-account",
	"B-payment_card", "I-payment_card", "B-ip_address", "I-ip_address",
	"B-url", "I-url", "B-common_secret", "I-common_secret",
	"B-private_address", "I-private_address", "B-private_date", "I-private_date",
	"B-private_person", "I-private_person"}

// Files are the model files Load reads.
var Files = []string{"model_int8.onnx", "model_int8.onnx_data", "tokenizer.json"}

// Model is the loaded CPU classifier.
type Model struct {
	tok *tokenizer
	net *net
}

// Span is a half-open UTF-8 byte range detected by the model.
type Span struct {
	Start, End int
	Label      string
	Score      float64
}

const (
	MinScore = 0.8
	Floor    = 0.5
	window   = maxPos - 2
	overlap  = 128
)

func Load(dir string) (*Model, error) {
	tok, err := loadTokenizer(filepath.Join(dir, "tokenizer.json"), vocabSize)
	if err != nil {
		return nil, fmt.Errorf("tokenizer: %w", err)
	}
	nt, err := loadNet(filepath.Join(dir, "model_int8.onnx"))
	if err != nil {
		return nil, fmt.Errorf("model: %w", err)
	}
	if nt.labels != len(labels) {
		return nil, fmt.Errorf("model: %d labels, not %d", nt.labels, len(labels))
	}
	return &Model{tok: tok, net: nt}, nil
}

// Close is retained for a symmetric lifecycle; CPU memory is reclaimed by the GC.
func (m *Model) Close() {}

// Cores is the CPU parallelism available to one inference.
func Cores() int { return max(1, min(4, runtime.GOMAXPROCS(0)/2)) }

var cores = make(chan struct{}, Cores())

func take(want int) int {
	n := 0
	for n < want {
		cores <- struct{}{}
		n++
	}
	return n
}
func give(n int) {
	for range n {
		<-cores
	}
}

// Find returns overlapping spans with scores at or above Floor.
func (m *Model) Find(text string) []Span {
	toks := m.tok.encode(text)
	n := len(toks)
	if n == 0 {
		return nil
	}
	var starts []int
	for start := 0; ; start += window - overlap {
		starts = append(starts, start)
		if start+window >= n {
			break
		}
	}
	ids := func(start int) []int {
		end := min(start+window, n)
		out := make([]int, 0, end-start+2)
		out = append(out, 0)
		for _, t := range toks[start:end] {
			out = append(out, t.id)
		}
		return append(out, 2)
	}
	lgs := make([][]float32, len(starts))
	at := min(Cores(), len(starts))
	var next atomic.Int32
	var wg sync.WaitGroup
	var c carried
	for range at {
		wg.Go(func() {
			defer c.catch()
			for wi := int(next.Add(1)) - 1; wi < len(starts); wi = int(next.Add(1)) - 1 {
				func() {
					procs := take(max(1, Cores()/at))
					defer give(procs)
					lgs[wi] = m.net.logits(ids(starts[wi]), procs)
				}()
			}
		})
	}
	wg.Wait()
	c.rethrow()

	lab := make([]int, n)
	prob := make([]float64, n)
	margin := make([]int, n)
	for i := range margin {
		margin[i] = -1
	}
	k := len(labels)
	for wi, start := range starts {
		end := min(start+window, n)
		lg := lgs[wi]
		for i := 0; i < end-start; i++ {
			j := start + i
			mg := min(i, end-start-1-i)
			if mg <= margin[j] {
				continue
			}
			row := lg[(i+1)*k : (i+2)*k]
			best, mx := 0, row[0]
			for c, v := range row {
				if v > mx {
					best, mx = c, v
				}
			}
			var sum float64
			for _, v := range row {
				sum += math.Exp(float64(v - mx))
			}
			margin[j], lab[j], prob[j] = mg, best, 1/sum
		}
	}
	return decode(toks, lab, prob)
}

type carried struct{ p atomic.Pointer[any] }

func (c *carried) catch() {
	if r := recover(); r != nil {
		c.p.CompareAndSwap(nil, &r)
	}
}
func (c *carried) rethrow() {
	if p := c.p.Load(); p != nil {
		panic(*p)
	}
}

func decode(toks []token, lab []int, prob []float64) []Span {
	var spans []Span
	cur := -1
	for j, t := range toks {
		if t.start == t.end {
			continue
		}
		tag := labels[lab[j]]
		if tag == "O" {
			cur = -1
			continue
		}
		kind := tag[2:]
		if tag[0] == 'B' || cur < 0 || spans[cur].Label != kind {
			spans = append(spans, Span{t.start, t.end, kind, prob[j]})
			cur = len(spans) - 1
			continue
		}
		spans[cur].End = t.end
		spans[cur].Score = min(spans[cur].Score, prob[j])
	}
	out := spans[:0]
	for _, s := range spans {
		if s.Score >= Floor {
			out = append(out, s)
		}
	}
	return out
}

var errNoModel = errors.New("model not loaded")
