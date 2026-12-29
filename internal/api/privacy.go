package api

import (
	"bytes"
	"context"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/logging"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/privacy"
	log "github.com/sirupsen/logrus"
)

const privacyKey = "cpa.privacy"

type privacyEvent struct {
	Time      string         `json:"time"`
	Scan      string         `json:"scan"`
	Hits      map[string]int `json:"hits"`
	Code      string         `json:"code,omitempty"`
	Protocol  string         `json:"protocol"`
	RequestID string         `json:"requestId"`
}

var privacyEvents struct {
	sync.Mutex
	items []privacyEvent
}

const privacyEventLimit = 200

func recordPrivacyEvent(c *gin.Context, protocol string, r privacy.Report, code string) {
	event := privacyEvent{Time: time.Now().UTC().Format(time.RFC3339Nano), Scan: r.Status, Hits: r.Counts, Code: code, Protocol: protocol}
	if c != nil {
		event.RequestID = logging.GetGinRequestID(c)
	}
	privacyEvents.Lock()
	privacyEvents.items = append(privacyEvents.items, event)
	if len(privacyEvents.items) > privacyEventLimit {
		privacyEvents.items = privacyEvents.items[len(privacyEvents.items)-privacyEventLimit:]
	}
	privacyEvents.Unlock()
}
func ListPrivacyEvents(c *gin.Context) {
	privacyEvents.Lock()
	items := append([]privacyEvent(nil), privacyEvents.items...)
	privacyEvents.Unlock()
	c.JSON(http.StatusOK, gin.H{"events": items})
}

type policy struct {
	guard    *privacy.Guard
	protocol string
}

// preparePrivacyModel fetches the pinned model asynchronously, outside request deadlines.
func (s *Server) preparePrivacyModel(cfg privacy.Config) {
	go func() {
		if err := privacy.EnsureModel(context.Background(), cfg.ModelDir, nil); err != nil {
			log.WithField("error", err.Error()).Error("failed to prepare local privacy model")
		}
	}()
}

func protocol(c *gin.Context) string {
	if c.Request.Method != http.MethodPost {
		return ""
	}
	path := c.Request.URL.Path
	switch path {
	case "/v1/chat/completions", "/v1/messages", "/v1/messages/count_tokens":
		return "chat"
	case "/v1/completions":
		return "completion"
	case "/v1/responses", "/v1/responses/compact", "/backend-api/codex/responses", "/backend-api/codex/responses/compact":
		return "responses"
	}
	if strings.HasPrefix(path, "/v1beta/models/") {
		_, action, ok := strings.Cut(path, ":")
		if !ok {
			return ""
		}
		switch action {
		case "generateContent", "streamGenerateContent", "countTokens":
			return "gemini"
		}
	}
	return ""
}

// Select a single config generation before any request or deferred error capture.
func (s *Server) privacyPolicy() gin.HandlerFunc {
	var mu sync.Mutex
	var previous *config.Config
	var guard *privacy.Guard
	return func(c *gin.Context) {
		cfg := s.getConfig()
		if cfg == nil || !cfg.Privacy.Enabled || c.Request.Method == http.MethodOptions {
			return
		}
		path := c.Request.URL.Path
		if !strings.HasPrefix(path, "/v1/") && !strings.HasPrefix(path, "/v1beta/") && !strings.HasPrefix(path, "/backend-api/codex/") && !strings.HasPrefix(path, "/openai/v1/") && !strings.HasPrefix(path, "/muse-code/") {
			return
		}
		if c.Request.Method == http.MethodGet && (path == "/v1/models" || strings.HasPrefix(path, "/v1/models/") || path == "/v1beta/models" || strings.HasPrefix(path, "/v1beta/models/")) {
			return
		}
		proto := protocol(c)
		if proto == "" {
			// Unsupported endpoints are passed through untouched instead of
			// being rejected while privacy filtering is enabled.
			if cfg.Privacy.Strict {
				c.AbortWithStatusJSON(415, gin.H{"error": "privacy_unsupported"})
			}
			return
		}
		mu.Lock()
		if previous != cfg {
			previous = cfg
			guard = privacy.New(cfg.Privacy, nil)
		}
		p := policy{guard, proto}
		mu.Unlock()
		c.Request = c.Request.WithContext(logging.WithPrivateRequest(c.Request.Context()))
		c.Set(privacyKey, p)
	}
}
func skipPrivate(next gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := c.Get(privacyKey); !ok {
			next(c)
		}
	}
}

// Only these fixed metadata fields may reach the privacy audit sink.
func audit(c *gin.Context, protocol string, r privacy.Report, code string) {
	log.WithFields(log.Fields{"scan": r.Status, "hits": r.Counts, "code": code}).Info("privacy")
	recordPrivacyEvent(c, protocol, r, code)
}
func protectModelRequest(c *gin.Context) {
	value, ok := c.Get(privacyKey)
	if !ok {
		return
	}
	p := value.(policy)
	req := c.Request
	media, _, _ := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if (req.Header.Get("Content-Type") != "" && media != "application/json") || req.Header.Get("Content-Encoding") != "" || req.Body == nil {
		// Non-JSON requests (multipart uploads, compressed bodies) are not
		// rejected by default; they continue without payload masking.
		if p.guard.Strict() {
			c.AbortWithStatusJSON(415, gin.H{"error": "privacy_unsupported"})
		}
		return
	}
	body, err := io.ReadAll(io.LimitReader(req.Body, int64(p.guard.MaxBytes())+1))
	closeErr := req.Body.Close()
	if err != nil || closeErr != nil {
		c.Header("X-Privacy-Scan", "incomplete")
		audit(c, p.protocol, privacy.Report{Status: "incomplete", Counts: map[string]int{}}, "privacy_body")
		return
	}
	if len(body) > p.guard.MaxBytes() && !p.guard.Strict() {
		// Oversized payloads are passed through untouched instead of rejected.
		c.Header("X-Privacy-Scan", "skipped")
		audit(c, p.protocol, privacy.Report{Status: "skipped", Counts: map[string]int{}}, "")
		return
	}
	clean, mapping, report, err := p.guard.Protect(req.Context(), p.protocol, body, c.GetString("userApiKey") != "")
	c.Header("X-Privacy-Scan", report.Status)
	if err != nil {
		// Strict mode only: fail closed as configured.
		code, status := "privacy_format", http.StatusBadRequest
		if err == privacy.ErrScan {
			code, status = "privacy_scan", http.StatusServiceUnavailable
		}
		audit(c, p.protocol, report, code)
		c.AbortWithStatusJSON(status, gin.H{"error": code})
		return
	}
	audit(c, p.protocol, report, "")
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(clean)), nil }
	req.Body, _ = req.GetBody()
	req.ContentLength = int64(len(clean))
	req.TransferEncoding = nil
	req.Header.Set("Content-Length", strconv.Itoa(len(clean)))
	c.Set(gin.BodyBytesKey, clean)
	if mapping == nil {
		return
	}
	defer mapping.Close()
	writer := &trustedWriter{ResponseWriter: c.Writer, stream: mapping.Stream()}
	c.Writer = writer
	defer func() { c.Writer = writer.ResponseWriter }()
	c.Next()
	writer.finish()
}
