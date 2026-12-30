package api

import (
	"bytes"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/logging"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/redact"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/sanitize"
	log "github.com/sirupsen/logrus"
)

// buildSanitizeRecord summarizes what masking swapped in one request. It
// records placeholders, kinds and hints only; never the masked values.
func buildSanitizeRecord(c *gin.Context, body []byte, hits []redact.Hit, took time.Duration) sanitize.Record {
	rec := sanitize.Record{
		Time:      time.Now(),
		TookMS:    took.Milliseconds(),
		Path:      c.Request.URL.Path,
		Protocol:  c.Request.URL.Path,
		RequestID: logging.GetGinRequestID(c),
	}
	if doc := ojson.ParseBytes(body); doc.Exists() {
		if model := doc.Get("model"); model.Type == ojson.String {
			rec.Model = model.Str
		}
	}
	for _, h := range hits {
		v := sanitize.Value{
			Placeholder: h.Placeholder,
			Kind:        h.Kind,
			By:          h.By,
			Head:        h.Head,
			Len:         h.Len,
			Action:      h.Action,
		}
		if v.Action == redact.Block {
			rec.Blocked = true
		}
		if v.Action == redact.Warn {
			v.N = 1
		} else {
			v.N = 1
			rec.N++
		}
		rec.Values = append(rec.Values, v)
	}
	return rec
}

// configureSanitizeStorage points the placeholder key and sent-history at the
// directory beside the configuration file. It must run before requests arrive.
// Storage is only initialized when masking is enabled, so disabled servers
// never create files.
func (s *Server) configureSanitizeStorage(cfg *config.Config) {
	if cfg == nil || !cfg.Sanitize.Wanted() {
		return
	}
	dir := s.currentPath
	if s.configFilePath != "" {
		dir = filepath.Dir(s.configFilePath)
	}
	if dir == "" {
		return
	}
	redact.SetKeyPath(filepath.Join(dir, "redact.key"))
	redact.SetSentPath(filepath.Join(dir, "redact-sent"))
	// Records live beside the placeholder key so operators can inspect or
	// clear them with the rest of the config directory.
	sanitize.SetRecordsDir(filepath.Join(dir, "sanitize-records"))
}

// isSanitizeRoute reports whether the request targets a model API route that
// may carry prompt text. Management, model listing and asset routes are left
// untouched.
func isSanitizeRoute(path string) bool {
	switch {
	case path == "/v1" || strings.HasPrefix(path, "/v1/"):
		if path == "/v1/models" || strings.HasPrefix(path, "/v1/models/") {
			return false
		}
		return true
	case path == "/v1beta" || strings.HasPrefix(path, "/v1beta/"):
		if path == "/v1beta/models" || strings.HasPrefix(path, "/v1beta/models/") {
			return false
		}
		return true
	case path == "/openai/v1" || strings.HasPrefix(path, "/openai/v1/"):
		return true
	case path == "/backend-api/codex" || strings.HasPrefix(path, "/backend-api/codex/"):
		return true
	case path == "/muse-code" || strings.HasPrefix(path, "/muse-code/"):
		return true
	default:
		return false
	}
}

func sanitizeRequestWanted(c *gin.Context, cfg *config.Config) bool {
	if c == nil || c.Request == nil || c.Request.URL == nil || cfg == nil {
		return false
	}
	if !cfg.Sanitize.Wanted() || !isSanitizeRoute(c.Request.URL.Path) {
		return false
	}
	if c.Request.Method == http.MethodOptions || c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead {
		return false
	}
	return !strings.EqualFold(strings.TrimSpace(c.Request.Header.Get("Upgrade")), "websocket")
}

// sanitizePolicyMiddleware marks payload-bearing model requests as private
// before request logging and auth capture run, so raw prompts are never
// spooled to disk or error logs while masking is enabled.
func (s *Server) sanitizePolicyMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if sanitizeRequestWanted(c, s.getConfig()) {
			c.Request = c.Request.WithContext(logging.WithPrivateRequest(c.Request.Context()))
		}
		c.Next()
	}
}

// sanitizeMiddleware masks outbound model requests and restores placeholders
// in the response, following the outbound masking rules.
func (s *Server) sanitizeMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		cfg := s.getConfig()
		if cfg == nil || !sanitizeRequestWanted(c, cfg) {
			c.Next()
			return
		}
		sc := cfg.Sanitize
		media, _, _ := mime.ParseMediaType(c.Request.Header.Get("Content-Type"))
		if c.Request.Body == nil || (c.Request.Header.Get("Content-Type") != "" && media != "application/json") || c.Request.Header.Get("Content-Encoding") != "" {
			if sc.Strict {
				c.AbortWithStatusJSON(http.StatusUnsupportedMediaType, gin.H{"error": "sanitize_unsupported"})
				return
			}
			c.Next()
			return
		}
		limit := int64(sc.EffectiveMaxBytes())
		body, errRead := io.ReadAll(io.LimitReader(c.Request.Body, limit+1))
		_ = c.Request.Body.Close()
		if errRead != nil {
			if sc.Strict {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "sanitize_body"})
				return
			}
			c.Next()
			return
		}
		if int64(len(body)) > limit {
			if sc.Strict {
				c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": "sanitize_body"})
				return
			}
			c.Request.Body = io.NopCloser(bytes.NewReader(body))
			c.Next()
			return
		}
		if sc.WantsModel() {
			if !sanitize.ModelInstalled(sc.ModelDir) {
				// Fetch in the background; the deterministic rules still run.
				sanitize.FetchModelAsync(sc.ModelDir)
				if !sc.AllowDegraded {
					c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "sanitize_model_unavailable"})
					return
				}
			} else if errModel := sanitize.ProbeModel(sc.ModelDir); errModel != nil {
				log.WithError(errModel).Warn("sanitize: local model failed to load")
				if !sc.AllowDegraded {
					c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "sanitize_model_unavailable"})
					return
				}
			}
		}
		began := time.Now()
		opts := sc.Options()
		var hits []redact.Hit
		opts.Seen = func(h redact.Hit) { hits = append(hits, h) }
		clean, _ := redact.MaskJSON(body, opts)
		rec := buildSanitizeRecord(c, body, hits, time.Since(began))
		for _, h := range hits {
			if h.Action == redact.Block {
				rec.Blocked = true
				sanitize.Add(rec)
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "sanitize_blocked", "kind": h.Kind})
				return
			}
		}
		if len(hits) > 0 || rec.N > 0 {
			rec = sanitize.Add(rec)
		}
		c.Request = c.Request.WithContext(logging.WithPrivateRequest(c.Request.Context()))
		restore := !sc.NoRestore
		c.Request.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(clean)), nil }
		c.Request.Body = io.NopCloser(bytes.NewReader(clean))
		c.Request.ContentLength = int64(len(clean))
		c.Request.TransferEncoding = nil
		c.Request.Header.Set("Content-Length", strconv.Itoa(len(clean)))
		c.Set(gin.BodyBytesKey, clean)

		if !restore {
			c.Next()
			return
		}
		wrapper := newSanitizeWriter(c.Writer)
		c.Writer = wrapper
		defer func() {
			wrapper.Finish()
			if rec.Key != 0 {
				sanitize.Restored(rec.Key, wrapper.rw.Put(), wrapper.rw.Unresolved())
			}
			c.Writer = wrapper.ResponseWriter
		}()
		c.Next()
	}
}

// sanitizeWriter is a gin.ResponseWriter that restores placeholder values in
// the response body through redact.Writer.
type sanitizeWriter struct {
	gin.ResponseWriter
	rw     *redact.Writer
	size   int
	status int
}

func newSanitizeWriter(w gin.ResponseWriter) *sanitizeWriter {
	return &sanitizeWriter{ResponseWriter: w, rw: redact.NewWriter(w), status: http.StatusOK}
}

func (w *sanitizeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *sanitizeWriter) WriteHeader(code int) {
	if code > 0 {
		w.status = code
	}
	w.rw.WriteHeader(code)
}

func (w *sanitizeWriter) WriteHeaderNow() {
	w.Header().Del("Content-Length")
	w.ResponseWriter.WriteHeaderNow()
}

func (w *sanitizeWriter) Write(p []byte) (int, error) {
	n, err := w.rw.Write(p)
	w.size += n
	return n, err
}

func (w *sanitizeWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func (w *sanitizeWriter) Status() int { return w.status }

func (w *sanitizeWriter) Size() int { return w.size }

func (w *sanitizeWriter) Written() bool { return w.size > 0 || w.ResponseWriter.Written() }

func (w *sanitizeWriter) Flush() { w.rw.Flush() }

// FlushError preserves transport errors for streaming cancellation.
func (w *sanitizeWriter) FlushError() error {
	if flusher, ok := w.ResponseWriter.(interface{ FlushError() error }); ok {
		return flusher.FlushError()
	}
	w.rw.Flush()
	return nil
}

func (w *sanitizeWriter) Finish() {
	w.rw.Finish()
}

// configureSanitizeOnReload ensures a sanitize config update takes effect
// without restarting the process.
func configureSanitizeConfig(cfg *config.Config) {
	if cfg == nil {
		return
	}
	if !cfg.Sanitize.Wanted() {
		return
	}
	log.Debug("sanitize: outbound request masking is enabled")
	if cfg.Sanitize.WantsModel() && !sanitize.ModelInstalled(cfg.Sanitize.ModelDir) {
		// Fetch the pinned model outside any request deadline. Until it is
		// available the deterministic rules mask requests (or fail closed when
		// AllowDegraded is false).
		sanitize.FetchModelAsync(cfg.Sanitize.ModelDir)
	}
}
