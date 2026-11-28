package provider

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strings"
	"sync"
)

// Outbound request body encodings accepted by Provider.RequestEncoding (#7588).
const (
	RequestEncodingOff  = ""
	RequestEncodingGzip = "gzip"
	RequestEncodingZstd = "zstd"
)

// requestCompressMin skips tiny POSTs where compression headers and framing
// overhead aren't worth the CPU.
const requestCompressMin = 4 << 10

var requestGzipPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(nil, gzip.DefaultCompression)
		return w
	},
}

// ParseRequestEncoding normalizes a user-supplied request encoding value.
// Empty, "off", "none", and "plain" turn outbound compression off; "gzip" and
// "zstd" enable it.
func ParseRequestEncoding(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "off", "none", "plain", "default", "no":
		return RequestEncodingOff, true
	case RequestEncodingGzip:
		return RequestEncodingGzip, true
	case RequestEncodingZstd:
		return RequestEncodingZstd, true
	default:
		return "", false
	}
}

// TakesRequestEncoding reports whether Provider.RequestEncoding can be used on
// p: an API-key provider with an endpoint, never a signed-in account, plugin
// provider, Remote magpie (which negotiates dcz/zstd itself), or SigV4-signed
// Bedrock provider (whose body is hashed before send).
func (p Provider) TakesRequestEncoding() bool {
	return p.Account == nil && !p.IsPlugin() && !p.IsRemoteMagpie() && !p.SignsWithAccessKey() && hasEndpoint(p) && !subscriptionID(p.ID)
}

// OutboundRequestEncoding returns the active outbound Content-Encoding for p
// ("gzip" or "zstd"), or "" when outbound compression is off or inapplicable.
func (p Provider) OutboundRequestEncoding() string {
	if !p.TakesRequestEncoding() {
		return RequestEncodingOff
	}
	enc, ok := ParseRequestEncoding(p.RequestEncoding)
	if !ok {
		return RequestEncodingOff
	}
	return enc
}

// CompressRequest compresses req's body with encoding ("gzip" or "zstd") when
// req is a plain POST of at least 4 KiB and compression shrinks the payload.
// It sets Content-Encoding and updates ContentLength via SetBody, returning
// the wire byte count and whether compression was applied.
func CompressRequest(req *http.Request, body []byte, encoding string) (int, bool) {
	if req == nil || req.Method != http.MethodPost || len(body) < requestCompressMin {
		return len(body), false
	}
	enc, ok := ParseRequestEncoding(encoding)
	if !ok || enc == RequestEncodingOff {
		return len(body), false
	}
	if cur := req.Header.Get("Content-Encoding"); cur != "" && !strings.EqualFold(cur, "identity") {
		return len(body), false
	}
	if ct := strings.ToLower(strings.TrimSpace(req.Header.Get("Content-Type"))); strings.HasPrefix(ct, "multipart/") {
		return len(body), false
	}

	var compressed []byte
	switch enc {
	case RequestEncodingGzip:
		var buf bytes.Buffer
		buf.Grow(len(body)/4 + 64)
		gw := requestGzipPool.Get().(*gzip.Writer)
		gw.Reset(&buf)
		_, werr := gw.Write(body)
		cerr := gw.Close()
		requestGzipPool.Put(gw)
		if werr != nil || cerr != nil {
			return len(body), false
		}
		compressed = buf.Bytes()
	case RequestEncodingZstd:
		compressed = codexZstd.EncodeAll(body, make([]byte, 0, len(body)/8+64))
	default:
		return len(body), false
	}

	if len(compressed) >= len(body) {
		return len(body), false
	}
	SetBody(req, compressed)
	req.Header.Del("Content-Length")
	req.Header.Del("Transfer-Encoding")
	req.Header.Set("Content-Encoding", enc)
	return len(compressed), true
}
