package api

import (
	"bytes"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/privacy"
)

// trustedWriter is inside response compression, after authentication and
// translation. It never exposes restored output to an upstream or tool runner.
type trustedWriter struct {
	gin.ResponseWriter
	stream *privacy.Stream
	buf    bytes.Buffer
	bypass bool
	sse    bool
}

func (w *trustedWriter) Unwrap() http.ResponseWriter       { return w.ResponseWriter }
func (w *trustedWriter) Written() bool                     { return w.buf.Len() > 0 || w.ResponseWriter.Written() }
func (w *trustedWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }
func (w *trustedWriter) WriteHeaderNow() {
	w.Header().Del("Content-Length")
	w.ResponseWriter.WriteHeaderNow()
}
func (w *trustedWriter) Flush() { w.Header().Del("Content-Length"); w.ResponseWriter.Flush() }
func (w *trustedWriter) Write(b []byte) (int, error) {
	if w.bypass || (w.ResponseWriter.Written() && w.Status() >= 300) {
		return w.ResponseWriter.Write(b)
	}
	w.Header().Del("Content-Length")
	w.sse = strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream")
	n := len(b)
	if w.buf.Len()+n > 4<<20 {
		w.bypass = true
		w.finishRaw()
		w.buf.Write(b)
		return n, nil
	}
	if w.sse {
		for {
			i := bytes.IndexByte(b, '\n')
			if i < 0 {
				break
			}
			w.buf.Write(b[:i+1])
			line := w.stream.Line(w.buf.String())
			w.buf.Reset()
			b = b[i+1:]
			if line != "" {
				if _, err := w.ResponseWriter.WriteString(line); err != nil {
					return 0, err
				}
			}
		}
	}
	w.buf.Write(b)
	return n, nil
}
func (w *trustedWriter) finishRaw() {
	if prefix := w.stream.Flush(); prefix != "" {
		_, _ = w.ResponseWriter.WriteString(prefix)
	}
	if w.buf.Len() > 0 {
		_, _ = w.ResponseWriter.Write(w.buf.Bytes())
		w.buf.Reset()
	}
}
func (w *trustedWriter) finish() {
	if w.sse || w.bypass {
		w.finishRaw()
		return
	}
	if w.buf.Len() > 0 {
		_, _ = w.ResponseWriter.Write(w.stream.JSON(w.buf.Bytes()))
	}
}
