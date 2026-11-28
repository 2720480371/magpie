package gateway

import (
	"bytes"
	"io"
	"net/http"
	"strings"
)

// shouldRetryUncompressed reports whether res looks like an upstream rejecting
// a Content-Encoding-compressed request body (#7588). On 415/501 it always
// retries; on 400 it peeks up to 4 KiB and retries only when the body is empty
// or explicitly points at content-encoding / raw compressed bytes, restoring
// res.Body untouched when it decides not to retry.
func shouldRetryUncompressed(res *http.Response) bool {
	if res == nil {
		return false
	}
	switch res.StatusCode {
	case http.StatusUnsupportedMediaType, http.StatusNotImplemented:
		if res.Body != nil {
			res.Body.Close()
		}
		return true
	case http.StatusBadRequest:
		if res.Body == nil {
			return true
		}
		head, err := io.ReadAll(io.LimitReader(res.Body, 4096))
		if err != nil {
			res.Body = io.NopCloser(io.MultiReader(bytes.NewReader(head), res.Body))
			return false
		}
		trimmed := bytes.TrimSpace(head)
		if len(trimmed) == 0 {
			res.Body.Close()
			return true
		}
		low := strings.ToLower(string(trimmed))
		if strings.Contains(low, "content-encoding") ||
			strings.Contains(low, "unsupported encoding") ||
			strings.Contains(low, "unsupported media") ||
			strings.Contains(low, "invalid character '\\x1f'") ||
			strings.Contains(low, "invalid character '\\u001f'") ||
			strings.Contains(low, "unexpected token") {
			res.Body.Close()
			return true
		}
		// Keep the unread remainder intact for callers.
		orig := res.Body
		res.Body = struct {
			io.Reader
			io.Closer
		}{
			Reader: io.MultiReader(bytes.NewReader(head), orig),
			Closer: orig,
		}
		return false
	default:
		return false
	}
}
