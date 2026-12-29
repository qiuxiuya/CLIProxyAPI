package privacy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestEnsureModelDefaultDir(t *testing.T) {
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	if err = os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
	if got := ResolveModelDir(""); !strings.HasSuffix(got, DefaultModelDir) {
		t.Fatalf("got %q", got)
	}
}

func TestEnsureModel(t *testing.T) {
	oldURL := modelDownloadURL
	oldFiles := modelFiles
	t.Cleanup(func() { modelDownloadURL, modelFiles = oldURL, oldFiles })
	modelReady = map[string]bool{}
	var hits atomic.Int32
	files := []modelFile{}
	payload := map[string][]byte{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		name := strings.TrimPrefix(r.URL.Path, "/")
		body, ok := payload[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if name == "bad" {
			body = []byte("wrong")
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	for _, name := range []string{"model_int8.onnx", "model_int8.onnx_data", "tokenizer.json", "config.json"} {
		d := []byte("fixture-" + name)
		h := sha256.Sum256(d)
		f := modelFile{name: name, size: int64(len(d)), sha256: hex.EncodeToString(h[:])}
		payload[name] = d
		files = append(files, f)
	}
	modelFiles, modelDownloadURL = files, srv.URL+"/"
	dir := filepath.Join(t.TempDir(), "model")
	if err := EnsureModel(context.Background(), dir, srv.Client()); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 4 {
		t.Fatalf("downloads=%d", hits.Load())
	}
	for _, f := range modelFiles {
		if err := checkFile(filepath.Join(dir, f.name), f); err != nil {
			t.Fatal(err)
		}
	}
	hits.Store(0)
	if err := EnsureModel(context.Background(), dir, srv.Client()); err != nil || hits.Load() != 0 {
		t.Fatal(err, hits.Load())
	}
	if err := os.WriteFile(filepath.Join(dir, modelFiles[0].name), []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	modelReady = map[string]bool{}
	if err := EnsureModel(context.Background(), dir, srv.Client()); err != nil || hits.Load() != 1 {
		t.Fatal(err, hits.Load())
	}
}

func TestEnsureModelBadDigestAndFailure(t *testing.T) {
	oldURL, oldFiles := modelDownloadURL, modelFiles
	t.Cleanup(func() { modelDownloadURL, modelFiles = oldURL, oldFiles })
	files := []modelFile{}
	payload := map[string][]byte{}
	for _, name := range []string{"model_int8.onnx", "model_int8.onnx_data", "tokenizer.json", "config.json"} {
		d := []byte(fmt.Sprintf("response:%s", name))
		h := sha256.Sum256(d)
		files = append(files, modelFile{name: name, size: int64(len(d)), sha256: hex.EncodeToString(h[:])})
		payload[name] = d
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimPrefix(r.URL.Path, "/") == "model_int8.onnx" {
			_, _ = w.Write([]byte("not the model"))
			return
		}
		_, _ = w.Write(payload[strings.TrimPrefix(r.URL.Path, "/")])
	}))
	t.Cleanup(srv.Close)
	modelFiles, modelDownloadURL = files, srv.URL+"/"
	dir := filepath.Join(t.TempDir(), "fresh")
	if err := EnsureModel(context.Background(), dir, srv.Client()); err == nil {
		t.Fatal("expected digest failure")
	}
	matches, err := filepath.Glob(filepath.Join(dir, "*.part"))
	if err != nil || len(matches) != 0 {
		t.Fatal("partial file leaked", matches, err)
	}
	if _, err := os.Stat(filepath.Join(dir, files[0].name)); !os.IsNotExist(err) {
		t.Fatal("bad target installed", err)
	}
	modelDownloadURL = srv.URL + "/missing/"
	if err := EnsureModel(context.Background(), dir, srv.Client()); err == nil {
		t.Fatal("expected network failure")
	}
}
