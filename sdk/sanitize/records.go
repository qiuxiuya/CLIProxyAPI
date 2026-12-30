package sanitize

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Value is one value a request had masked, counted once per placeholder.
type Value struct {
	Placeholder string `json:"p"`
	Kind        string `json:"k"`
	By          string `json:"b"`
	Head        string `json:"h,omitempty"`
	Len         int    `json:"l"`
	N           int    `json:"n"`
	Action      string `json:"a,omitempty"`
}

// Record is one request's masking.
type Record struct {
	Key        int64     `json:"key"`
	Time       time.Time `json:"t"`
	Path       string    `json:"path,omitempty"`
	Protocol   string    `json:"protocol,omitempty"`
	Model      string    `json:"model,omitempty"`
	RequestID  string    `json:"requestId,omitempty"`
	N          int       `json:"n"`
	Values     []Value   `json:"values,omitempty"`
	Blocked    bool      `json:"blocked,omitempty"`
	Restored   int       `json:"restored,omitempty"`
	Unresolved int       `json:"unresolved,omitempty"`
	TookMS     int64     `json:"tookMs,omitempty"`
}

// Filter narrows List. Value, where set, keeps a record only if one of its
// values passes.
type Filter struct {
	Kind    string
	By      string
	Blocked bool
	Value   func(Value) bool
}

func (f Filter) takes(r Record) bool {
	if f.Blocked && !r.Blocked {
		return false
	}
	if f.Kind == "" && f.By == "" && f.Value == nil {
		return true
	}
	kinds := strings.Split(f.Kind, ",")
	for _, v := range r.Values {
		if (f.Kind == "" || containsString(kinds, v.Kind)) &&
			(f.By == "" || v.By == f.By) &&
			(f.Value == nil || f.Value(v)) {
			return true
		}
	}
	return false
}

func containsString(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

const (
	recordKeepDays  = 30
	recordKeepDocs  = 400
	recordDayFormat = "2006-01-02"
)

var records struct {
	mu       sync.Mutex
	dir      string
	last     int64
	recent   []Record
	pruned   time.Time
	restored map[string]restoredByDay
}

type restoredByDay struct {
	put        int
	unresolved int
}

// SetRecordsDir chooses where masking records are kept. "" keeps them in
// memory only.
func SetRecordsDir(dir string) {
	records.mu.Lock()
	defer records.mu.Unlock()
	records.dir = dir
}

// RecordsDir returns the current records directory.
func RecordsDir() string {
	records.mu.Lock()
	defer records.mu.Unlock()
	return records.dir
}

// Add records r, merging repeated placeholders. Errors are swallowed:
// recording must never break a request.
func Add(r Record) Record {
	r.Values = mergeValues(r.Values)
	if r.Time.IsZero() {
		r.Time = time.Now()
	}
	records.mu.Lock()
	defer records.mu.Unlock()
	r.Key = r.Time.UnixNano()
	if r.Key <= records.last {
		r.Key = records.last + 1
	}
	records.last = r.Key
	records.recent = append(records.recent, r)
	if len(records.recent) > recordKeepDocs {
		records.recent = append([]Record(nil), records.recent[len(records.recent)-recordKeepDocs:]...)
	}
	if dir := records.dir; dir != "" {
		if os.MkdirAll(dir, 0o700) == nil {
			path := filepath.Join(dir, r.Time.Local().Format(recordDayFormat)+".jsonl")
			if f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
				if b, errMarshal := json.Marshal(r); errMarshal == nil {
					_, _ = f.Write(append(b, '\n'))
				}
				_ = f.Close()
			}
			if now := time.Now(); now.Sub(records.pruned) > time.Hour {
				records.pruned = now
				pruneRecords(dir, now)
			}
		}
	}
	return r
}

// Restored records how many placeholders a response put back for key.
func Restored(key int64, put map[string]int, unresolved int) {
	if key == 0 || len(put) == 0 && unresolved == 0 {
		return
	}
	total := 0
	for _, n := range put {
		total += n
	}
	records.mu.Lock()
	defer records.mu.Unlock()
	for i := len(records.recent) - 1; i >= 0; i-- {
		if records.recent[i].Key != key {
			continue
		}
		records.recent[i].Restored += total
		records.recent[i].Unresolved += unresolved
		day := records.recent[i].Time.Local().Format(recordDayFormat)
		if records.restored == nil {
			records.restored = map[string]restoredByDay{}
		}
		agg := records.restored[day]
		agg.put += total
		agg.unresolved += unresolved
		records.restored[day] = agg
		return
	}
}

// mergeValues combines values with the same placeholder, summing N.
func mergeValues(vs []Value) []Value {
	at := map[string]int{}
	var out []Value
	for _, v := range vs {
		if v.N == 0 {
			v.N = 1
		}
		if i, ok := at[v.Placeholder]; ok {
			out[i].N += v.N
			if out[i].By == "known" && v.By != "known" {
				out[i].By = v.By
			}
			if v.Action == "block" {
				out[i].Action = v.Action
			}
			continue
		}
		at[v.Placeholder] = len(out)
		out = append(out, v)
	}
	return out
}

type recordDayFile struct{ day, path string }

func recordFiles(dir string) []recordDayFile {
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []recordDayFile
	for _, e := range es {
		n := e.Name()
		day, ok := strings.CutSuffix(n, ".jsonl")
		if !ok {
			continue
		}
		if _, errParse := time.Parse(recordDayFormat, day); errParse == nil {
			out = append(out, recordDayFile{day, filepath.Join(dir, n)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].day < out[j].day })
	return out
}

func readRecords(path string, each func(Record)) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var r Record
		if json.Unmarshal(line, &r) == nil {
			each(r)
		}
	}
}

// applyRecent overlays in-memory restore counts on r.
func applyRecent(r Record) Record {
	records.mu.Lock()
	defer records.mu.Unlock()
	for i := len(records.recent) - 1; i >= 0; i-- {
		if records.recent[i].Key == r.Key {
			r.Restored = records.recent[i].Restored
			r.Unresolved = records.recent[i].Unresolved
			break
		}
	}
	return r
}

// List returns up to limit records before key (0 means latest), newest first.
func List(before int64, limit int, f Filter) ([]Record, bool) {
	if limit <= 0 {
		limit = 50
	}
	records.mu.Lock()
	dir := records.dir
	recent := append([]Record(nil), records.recent...)
	records.mu.Unlock()

	var out []Record
	if dir != "" {
		fs := recordFiles(dir)
		for i := len(fs) - 1; i >= 0; i-- {
			if before > 0 && time.Unix(0, before).Local().Format(recordDayFormat) < fs[i].day {
				continue
			}
			var day []Record
			readRecords(fs[i].path, func(r Record) {
				if (before == 0 || r.Key < before) && f.takes(r) {
					day = append(day, r)
				}
			})
			sort.SliceStable(day, func(a, b int) bool { return day[a].Key < day[b].Key })
			for j := len(day) - 1; j >= 0; j-- {
				if len(out) == limit {
					return out, true
				}
				out = append(out, applyRecent(day[j]))
			}
		}
	}
	for j := len(recent) - 1; j >= 0; j-- {
		r := recent[j]
		if before > 0 && r.Key >= before {
			continue
		}
		if !f.takes(r) {
			continue
		}
		seen := false
		for _, o := range out {
			if o.Key == r.Key {
				seen = true
				break
			}
		}
		if seen {
			continue
		}
		if len(out) == limit {
			return out, true
		}
		out = append(out, r)
	}
	return out, false
}

// Get returns the record with key.
func Get(key int64) (Record, bool) {
	records.mu.Lock()
	for i := len(records.recent) - 1; i >= 0; i-- {
		if records.recent[i].Key == key {
			r := records.recent[i]
			records.mu.Unlock()
			return r, true
		}
	}
	dir := records.dir
	records.mu.Unlock()
	if dir == "" {
		return Record{}, false
	}
	day := time.Unix(0, key).Local().Format(recordDayFormat)
	var got Record
	ok := false
	readRecords(filepath.Join(dir, day+".jsonl"), func(r Record) {
		if r.Key == key {
			got, ok = r, true
		}
	})
	return got, ok
}

// Clear deletes every kept record on disk and in memory.
func Clear() error {
	records.mu.Lock()
	defer records.mu.Unlock()
	var errs []error
	if dir := records.dir; dir != "" {
		for _, d := range recordFiles(dir) {
			if err := os.Remove(d.path); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
	}
	records.recent, records.restored = nil, nil
	return errors.Join(errs...)
}

func pruneRecords(dir string, now time.Time) {
	oldest := now.Local().AddDate(0, 0, -recordKeepDays).Format(recordDayFormat)
	for _, d := range recordFiles(dir) {
		if d.day < oldest {
			_ = os.Remove(d.path)
		}
	}
}

// RecordDay is one day's counts in a summary.
type RecordDay struct {
	Day      string `json:"day"`
	Requests int    `json:"requests"`
	N        int    `json:"n"`
	Distinct int    `json:"distinct"`
}

// RecordCount is a kind's share in a summary.
type RecordCount struct {
	Name     string `json:"name"`
	N        int    `json:"n"`
	Distinct int    `json:"distinct"`
}

// RecordSeen is one distinct value in a summary.
type RecordSeen struct {
	Placeholder string    `json:"p"`
	Kind        string    `json:"kind"`
	By          string    `json:"by"`
	Head        string    `json:"head,omitempty"`
	Len         int       `json:"len"`
	N           int       `json:"n"`
	Requests    int       `json:"requests"`
	Last        time.Time `json:"last"`
}

// RecordSummary aggregates masking records over some days.
type RecordSummary struct {
	Days       []RecordDay    `json:"days"`
	Requests   int            `json:"requests"`
	N          int            `json:"n"`
	Distinct   int            `json:"distinct"`
	Warned     int            `json:"warned,omitempty"`
	Blocked    int            `json:"blocked,omitempty"`
	PutBack    int            `json:"putBack,omitempty"`
	NotPutBack int            `json:"notPutBack,omitempty"`
	Hours      [24]int        `json:"hours"`
	Kinds      []RecordCount  `json:"kinds"`
	By         map[string]int `json:"by"`
	Values     []RecordSeen   `json:"values"`
	Since      string         `json:"since,omitempty"`
}

const topRecordValues = 60

// Summary aggregates the records of the last days days.
func Summary(days int) RecordSummary {
	if days <= 0 {
		days = 7
	}
	if days > 30 {
		days = 30
	}
	now := time.Now().Local()
	out := RecordSummary{By: map[string]int{}}
	records.mu.Lock()
	dir := records.dir
	restored := records.restored
	recent := append([]Record(nil), records.recent...)
	records.mu.Unlock()

	byDay := map[string][]Record{}
	if dir != "" {
		for _, f := range recordFiles(dir) {
			readRecords(f.path, func(r Record) { byDay[f.day] = append(byDay[f.day], r) })
			if out.Since == "" || f.day < out.Since {
				out.Since = f.day
			}
		}
	}
	for _, r := range recent {
		day := r.Time.Local().Format(recordDayFormat)
		dup := false
		for _, o := range byDay[day] {
			if o.Key == r.Key {
				dup = true
				break
			}
		}
		if !dup {
			byDay[day] = append(byDay[day], r)
		}
	}

	vals := map[string]*RecordSeen{}
	kinds := map[string]*RecordCount{}
	kindVals := map[string]map[string]bool{}
	for i := days - 1; i >= 0; i-- {
		d := now.AddDate(0, 0, -i).Format(recordDayFormat)
		rs := byDay[d]
		dayVals := map[string]bool{}
		dayDistinctN := 0
		for _, r := range rs {
			out.Requests++
			out.N += r.N
			if r.Blocked {
				out.Blocked++
			}
			out.Hours[r.Time.Local().Hour()] += r.N
			for _, v := range r.Values {
				if v.Action == "warn" {
					out.Warned += v.N
					continue
				}
				if kinds[v.Kind] == nil {
					kinds[v.Kind] = &RecordCount{Name: v.Kind}
					kindVals[v.Kind] = map[string]bool{}
				}
				kinds[v.Kind].N += v.N
				kindVals[v.Kind][v.Placeholder] = true
				s := vals[v.Placeholder]
				if s == nil {
					s = &RecordSeen{Placeholder: v.Placeholder, Kind: v.Kind, By: v.By, Head: v.Head, Len: v.Len}
					vals[v.Placeholder] = s
				} else if s.By == "known" && v.By != "known" {
					s.By = v.By
				}
				s.N += v.N
				s.Requests++
				if r.Time.After(s.Last) {
					s.Last = r.Time
				}
				dayVals[v.Placeholder] = true
			}
		}
		dayDistinctN = len(dayVals)
		_ = dayDistinctN
		out.Days = append(out.Days, RecordDay{Day: d, Requests: len(rs), N: sumRecordN(rs), Distinct: len(dayVals)})
		if agg, ok := restored[d]; ok {
			out.PutBack += agg.put
			out.NotPutBack += agg.unresolved
		}
	}
	out.Distinct = len(vals)
	for _, s := range vals {
		out.By[s.By]++
		out.Values = append(out.Values, *s)
	}
	sort.Slice(out.Values, func(i, j int) bool {
		a, b := out.Values[i], out.Values[j]
		if a.N != b.N {
			return a.N > b.N
		}
		return a.Placeholder < b.Placeholder
	})
	if len(out.Values) > topRecordValues {
		out.Values = out.Values[:topRecordValues]
	}
	for k, c := range kinds {
		c.Distinct = len(kindVals[k])
		out.Kinds = append(out.Kinds, *c)
	}
	sort.Slice(out.Kinds, func(i, j int) bool {
		if out.Kinds[i].N != out.Kinds[j].N {
			return out.Kinds[i].N > out.Kinds[j].N
		}
		return out.Kinds[i].Name < out.Kinds[j].Name
	})
	if out.Kinds == nil {
		out.Kinds = []RecordCount{}
	}
	if out.Values == nil {
		out.Values = []RecordSeen{}
	}
	if out.Days == nil {
		out.Days = []RecordDay{}
	}
	return out
}

func sumRecordN(rs []Record) int {
	total := 0
	for _, r := range rs {
		total += r.N
	}
	return total
}
