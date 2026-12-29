package privacy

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
)

const (
	// DefaultModelDir is resolved relative to the running server's working directory.
	DefaultModelDir = "model"
	modelRevision   = "7216b6a3b897ef903d4b1ba367ae6fb95b0fa5e4"
	modelBaseURL    = "https://huggingface.co/QuantumNous/astrlink-guard/resolve/" + modelRevision + "/int8/"
)

type modelFile struct {
	name   string
	sha256 string
	size   int64
}

var modelFiles = []modelFile{
	{name: "model_int8.onnx", sha256: "0a070d3113615e33ba3b84d6bd486f663a377c04c4b056e7381732179f51832a", size: 330781},
	{name: "model_int8.onnx_data", sha256: "0ba34216ceead01e0ae2dfd8e46d52b67e7aee80b04f722d9b758613a91c0067", size: 37124608},
	{name: "tokenizer.json", sha256: "0cf3b235ef125658015a6c8026a5fe6f28088bf825101a990ec18a10200feef4", size: 1502881},
	{name: "config.json", sha256: "2c20003590d642e273c03c4c7c82d9849fa75f64bf29a71ec0a0c9a20ba4a150", size: 1804},
}

var modelMu sync.Mutex
var modelReady = map[string]bool{}
var modelDownloadURL = modelBaseURL

// ResolveModelDir returns an explicit path unchanged, or DefaultModelDir under
// the current working directory when unset.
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

func checkFile(path string, expected modelFile) error {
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
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if actual != expected.sha256 {
		return fmt.Errorf("sha256 mismatch: got %s", actual)
	}
	return nil
}

// EnsureModel validates a pinned model directory and downloads missing or bad
// files atomically. It never downloads from a caller-provided URL.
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
		if err := checkFile(path, file); err == nil {
			continue
		}
		if err := downloadModelFile(ctx, client, file, dir, path); err != nil {
			return fmt.Errorf("prepare %s: %w", file.name, err)
		}
	}
	modelReady[dir] = true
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
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download status %d", resp.StatusCode)
	}
	tmp, err := os.CreateTemp(dir, "."+file.name+".*.part")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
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
	actual := hex.EncodeToString(h.Sum(nil))
	if actual != file.sha256 {
		return fmt.Errorf("download sha256 mismatch: got %s", actual)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return err
	}
	return nil
}
