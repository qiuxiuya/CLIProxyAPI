package middleware

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// A request body larger than the capture budget must be captured with a bounded
// read, while downstream handlers still receive the complete payload.
func TestCaptureRequestInfoBodyTruncatesCaptureButPreservesHandlerBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const limit = 1024
	payload := bytes.Repeat([]byte("a"), limit*4)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(payload))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("maxRequestBodyBytes", int64(limit))

	info, errCapture := captureRequestInfo(c, true)
	if errCapture != nil {
		t.Fatalf("captureRequestInfo() error = %v", errCapture)
	}
	if len(info.Body) > limit+len("\n[REQUEST BODY TRUNCATED]") {
		t.Fatalf("captured body len = %d, want the %d-byte budget plus the truncation marker", len(info.Body), limit)
	}
	if !strings.Contains(string(info.Body), "[REQUEST BODY TRUNCATED]") {
		t.Fatalf("captured body is missing the truncation marker")
	}

	restored, errRead := io.ReadAll(c.Request.Body)
	if errRead != nil {
		t.Fatalf("reading restored body: %v", errRead)
	}
	if !bytes.Equal(restored, payload) {
		t.Fatalf("restored body len = %d, want the full %d-byte payload", len(restored), len(payload))
	}
}

// A body within the capture budget is captured verbatim and left readable downstream.
func TestCaptureRequestInfoBodyKeepsSmallBodyIntact(t *testing.T) {
	gin.SetMode(gin.TestMode)
	payload := []byte(`{"model":"gpt-5","input":"ok"}`)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(payload))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("maxRequestBodyBytes", int64(1024))

	info, errCapture := captureRequestInfo(c, true)
	if errCapture != nil {
		t.Fatalf("captureRequestInfo() error = %v", errCapture)
	}
	if !bytes.Equal(info.Body, payload) {
		t.Fatalf("captured body = %q, want %q", info.Body, payload)
	}
	if strings.Contains(string(info.Body), "TRUNCATED") {
		t.Fatalf("small body must not be marked truncated")
	}

	restored, errRead := io.ReadAll(c.Request.Body)
	if errRead != nil {
		t.Fatalf("reading restored body: %v", errRead)
	}
	if !bytes.Equal(restored, payload) {
		t.Fatalf("restored body = %q, want %q", restored, payload)
	}
}
