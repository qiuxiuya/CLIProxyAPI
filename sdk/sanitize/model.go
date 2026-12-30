package sanitize

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/redact"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/sanitize/guard"
)

// ModelName is the identifier reported for the bundled local detector.
const ModelName = "astrlink-guard"

// DefaultModelDir is resolved under CLIPROXY_HOME or the user cache dir when
// Config.ModelDir is empty.
const DefaultModelDir = "model"

// guardRev pins the AstrLink Guard repository revision (v0.1.3).
const guardRev = "7216b6a3b897ef903d4b1ba367ae6fb95b0fa5e4"

const modelBaseURL = "https://huggingface.co/QuantumNous/astrlink-guard/resolve/" + guardRev + "/int8/"

// modelFile is one pinned model artifact.
type modelFile struct {
	name   string
	size   int64
	sha256 string
}

var modelFiles = []modelFile{
	{name: "model_int8.onnx", size: 330781, sha256: "0a070d3113615e33ba3b84d6bd486f663a377c04c4b056e7381732179f51832a"},
	{name: "model_int8.onnx_data", size: 37124608, sha256: "0ba34216ceead01e0ae2dfd8e46d52b67e7aee80b04f722d9b758613a91c0067"},
	{name: "tokenizer.json", size: 1502881, sha256: "0cf3b235ef125658015a6c8026a5fe6f28088bf825101a990ec18a10200feef4"},
	{name: "config.json", size: 1804, sha256: "2c20003590d642e273c03c4c7c82d9849fa75f64bf29a71ec0a0c9a20ba4a150"},
}

// modelDownloadURL is a variable so tests can substitute a local server.
var modelDownloadURL = modelBaseURL

// ErrModelUnavailable reports that the local model could not be loaded.
var ErrModelUnavailable = errors.New("local sanitize model unavailable")

// ResolveModelDir returns the directory the local model lives in.
func ResolveModelDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir != "" {
		return dir
	}
	if root := strings.TrimSpace(os.Getenv("CLIPROXY_HOME")); root != "" {
		return filepath.Join(root, DefaultModelDir)
	}
	cache, err := os.UserCacheDir()
	if err == nil {
		return filepath.Join(cache, "cliproxyapi", DefaultModelDir)
	}
	return DefaultModelDir
}

// ModelInstalled reports whether every pinned model file is present on disk.
func ModelInstalled(dir string) bool {
	dir = ResolveModelDir(dir)
	for _, f := range modelFiles {
		info, err := os.Stat(filepath.Join(dir, f.name))
		if err != nil || info.IsDir() || info.Size() != f.size {
			return false
		}
	}
	return true
}

// EnsureModel verifies pinned model files and downloads missing or corrupt ones
// atomically. It never downloads from a caller-provided URL.
func EnsureModel(ctx context.Context, dir string, client *http.Client) error {
	if ctx == nil {
		ctx = context.Background()
	}
	dir = ResolveModelDir(dir)
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	modelMu.Lock()
	defer modelMu.Unlock()
	if modelReady[dir] {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create model directory: %w", err)
	}
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}
	for _, file := range modelFiles {
		if err := ctx.Err(); err != nil {
			return err
		}
		path := filepath.Join(dir, file.name)
		if err := checkModelFile(path, file); err == nil {
			continue
		}
		if err := downloadModelFile(ctx, client, file, dir, path); err != nil {
			return fmt.Errorf("prepare %s: %w", file.name, err)
		}
	}
	modelReady[dir] = true
	return nil
}

var (
	modelMu    sync.Mutex
	modelReady = map[string]bool{}
)

func checkModelFile(path string, expected modelFile) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != expected.size {
		return errors.New("size mismatch")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return err
	}
	if actual := hex.EncodeToString(h.Sum(nil)); actual != expected.sha256 {
		return fmt.Errorf("sha256 mismatch: got %s", actual)
	}
	return nil
}

func downloadModelFile(ctx context.Context, client *http.Client, file modelFile, dir, target string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelDownloadURL+file.name, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download status %d", resp.StatusCode)
	}
	tmp, err := os.CreateTemp(dir, "."+file.name+".*.part")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	h := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, file.size+1))
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if written != file.size {
		return fmt.Errorf("download size mismatch: got %d, want %d", written, file.size)
	}
	if actual := hex.EncodeToString(h.Sum(nil)); actual != file.sha256 {
		return fmt.Errorf("download sha256 mismatch: got %s", actual)
	}
	return os.Rename(tmpPath, target)
}

// ModelInfo describes the local detector for status display and tests.
type ModelInfo struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Size      int64  `json:"size"`
	Loaded    bool   `json:"loaded"`
}

// Size is the total download size of the pinned model files.
func Size() int64 {
	var n int64
	for _, f := range modelFiles {
		n += f.size
	}
	return n
}

// Status reports whether the local model is installed and loaded.
func Status(dir string) ModelInfo {
	loaded := false
	modelMu.Lock()
	loaded = loadedModel != nil
	modelMu.Unlock()
	return ModelInfo{Name: ModelName, Installed: ModelInstalled(dir), Size: Size(), Loaded: loaded}
}

// guardLabels maps the detector's labels to the names redact expects.
var guardLabels = map[string]string{
	"private_person":  "private_person",
	"private_address": "private_address",
	"phone":           "private_phone",
	"email":           "private_email",
	"account":         "account_number",
	"payment_card":    "account_number",
	"common_secret":   "secret",
	"url":             "private_url",
	"ip_address":      "ip_address",
	"private_date":    "private_date",
}

var (
	loadedModel  *guard.Model
	loadedModelM sync.Mutex
)

func loadModel(dir string) (*guard.Model, error) {
	loadedModelM.Lock()
	defer loadedModelM.Unlock()
	if loadedModel != nil {
		return loadedModel, nil
	}
	m, err := guard.Load(dir)
	if err != nil {
		return nil, ensureModelErr(err)
	}
	loadedModel = m
	return m, nil
}

// ProbeModel loads the local model now and reports whether it is usable.
func ProbeModel(dir string) error {
	_, err := loadModel(ResolveModelDir(dir))
	return err
}

func ensureModelErr(err error) error {
	return fmt.Errorf("%w: %v", ErrModelUnavailable, err)
}

// Detector returns a redact.Model that asks the local AstrLink Guard model.
// A text the model cannot read (because the model is not installed or failed
// to load) yields no model spans; the deterministic rules still apply.
func Detector(dir string, minScore float64) redact.Model {
	dir = ResolveModelDir(dir)
	return func(texts []string) [][]redact.Found {
		m, err := loadModel(dir)
		if err != nil {
			return make([][]redact.Found, len(texts))
		}
		out := make([][]redact.Found, len(texts))
		for i, text := range texts {
			for _, s := range m.Find(text) {
				label, ok := guardLabels[s.Label]
				if !ok {
					continue
				}
				if s.Score < minScore {
					continue
				}
				out[i] = append(out[i], redact.Found{
					Start: s.Start, End: s.End, Label: label,
					Score: float64(float32(s.Score)),
				})
			}
		}
		return out
	}
}

// EnsureModelAsync starts a background download when the model is missing.
type modelFetcher struct {
	mu          sync.Mutex
	started     map[string]bool
	client      *http.Client
	downloadDir string
}

var fetcher = &modelFetcher{started: map[string]bool{}, client: &http.Client{Timeout: 5 * time.Minute}}

// FetchModelAsync starts downloading a missing model once per directory.
// It never runs inside a request deadline.
func FetchModelAsync(dir string) {
	dir = ResolveModelDir(dir)
	fetcher.mu.Lock()
	if fetcher.started[dir] || ModelInstalled(dir) {
		fetcher.mu.Unlock()
		return
	}
	fetcher.started[dir] = true
	fetcher.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if err := EnsureModel(ctx, dir, fetcher.client); err != nil {
			fetcher.mu.Lock()
			delete(fetcher.started, dir)
			fetcher.mu.Unlock()
		}
	}()
}

// ForgetModel unloads the cached model instance. Used by tests.
func ForgetModel() {
	loadedModelM.Lock()
	loadedModel = nil
	loadedModelM.Unlock()
}
