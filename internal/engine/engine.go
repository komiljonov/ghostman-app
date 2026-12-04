// Package engine executes HTTP requests. It is the product core: everything the
// UI shows about a response is computed here.
package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	// DefaultTimeout bounds a whole request: connect, send, and reading the body.
	DefaultTimeout = 30 * time.Second
	// MaxBodyPreview is the largest body slice returned to callers. Larger bodies
	// are counted but not held, so multi-MB payloads never cross the Wails bridge.
	MaxBodyPreview = 256 * 1024
	// MaxFullBody is how much of a body is kept (Go-side only, never sent to the
	// UI) for "Save response to file". Bigger bodies keep their first MaxFullBody
	// bytes and are flagged FullCapped.
	MaxFullBody = 20 * 1024 * 1024
)

// Header is a single request or response header.
type Header struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Enabled bool   `json:"enabled"`
}

// Body types.
const (
	BodyNone      = "none"
	BodyRaw       = "raw"
	BodyForm      = "form"
	BodyMultipart = "multipart"
)

// Body is what to send as the request body.
type Body struct {
	Type        string   `json:"type"` // none | raw | form | multipart
	ContentType string   `json:"contentType"`
	Content     string   `json:"content"`
	Fields      []Header `json:"fields"` // form fields; only enabled rows with a key are sent
	Parts       []Part   `json:"parts"`  // multipart fields (multipart.go); same rule
}

// RequestSpec describes a request to send. Only enabled headers/params/fields with
// a non-empty key are used; query params are appended to any query already in URL.
type RequestSpec struct {
	Method      string   `json:"method"`
	URL         string   `json:"url"`
	Headers     []Header `json:"headers"`
	QueryParams []Header `json:"queryParams"`
	Body        Body     `json:"body"`
	// Auth is the effective auth config (resolved by the UI's cascade), applied
	// as a derived header / query row at send time (auth.go). nil = no auth.
	Auth *Auth `json:"auth,omitempty"`
}

// Response is the result of a completed HTTP exchange (any status code).
type Response struct {
	Status     int      `json:"status"`
	StatusText string   `json:"statusText"`
	Proto      string   `json:"proto"`
	Headers    []Header `json:"headers"`
	DurationMs int64    `json:"durationMs"`
	// BodySize is the full (decoded) body size in bytes, even when Body is truncated.
	BodySize    int64  `json:"bodySize"`
	Body        string `json:"body"`
	Truncated   bool   `json:"truncated"`
	ContentType string `json:"contentType"`
	// Formatted is true when Body was pretty-printed (valid, untruncated JSON).
	Formatted bool `json:"formatted"`
	// RawBody is the body exactly as received, set only when Formatted (for the
	// Raw view); otherwise Body already is the raw text. Both are within the cap.
	RawBody string `json:"rawBody,omitempty"`
	// Media is "" for text, else image | audio | video | pdf | binary (MediaKind).
	// A media body is NOT sent as text (Body empty): the UI shows it from MediaURL
	// (set by the app for image / audio / video) or offers it as a file.
	Media    string `json:"media"`
	MediaURL string `json:"mediaUrl,omitempty"`

	// Hops is every exchange of this send in order: the initial request and each
	// followed redirect, with its phase timings. DurationMs is their total.
	Hops []Hop `json:"hops"`

	// Full is the complete body as received (bytes, any content), up to
	// MaxFullBody; FullCapped is set when the body was larger. Never crosses the
	// Wails bridge (json:"-"): only saving to a file reads it.
	Full       []byte `json:"-"`
	FullCapped bool   `json:"-"`
}

// Engine sends requests. It is safe for concurrent use.
type Engine struct {
	client  *http.Client
	timeout time.Duration // a whole send, redirects included
	proxies proxyClients  // one client per proxy config (proxy.go)
}

// Timeout is the engine's own bound of a whole send, used when SendOptions.Timeout is 0.
func (e *Engine) Timeout() time.Duration { return e.timeout }

// New returns an Engine whose sends (all hops together) are bounded by timeout,
// unless a send brings its own (SendOptions.Timeout).
func New(timeout time.Duration) *Engine {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = 10 * time.Second
	// No ResponseHeaderTimeout: the send's own deadline (per send, possibly longer
	// than the engine default) is the one bound for headers and body alike.
	// The client never follows redirects itself: Send does (redirect.go), so each
	// hop gets its own trace.
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &Engine{client: client, timeout: timeout}
}

// SendOptions are per-send client settings.
type SendOptions struct {
	FollowRedirects bool
	// FullBodyCap bounds the Go-side copy of the body (Response.Full, used by
	// Save-to-file and history): 0 = MaxFullBody (20 MB), > 0 = that many bytes,
	// < 0 = no cap. No cap means a response is held in memory WHOLE for as long
	// as it is the tab's active response — a 2 GB download takes 2 GB of RAM.
	// The UI preview stays capped at MaxBodyPreview either way.
	FullBodyCap int64
	// Proxy is the resolved proxy (nil = direct). Each hop applies its bypass
	// list to its own host (proxy.go).
	Proxy *Proxy
	// Timeout is the OVERALL deadline of this send: every hop of the redirect
	// chain and the body, from the first dial to the last byte. 0 = the engine's
	// own (New). Fixed when the send starts: a setting changed meanwhile does
	// not move it.
	Timeout time.Duration
	// TimeoutSource says where Timeout came from, for the error ("set on folder
	// 'reports'", "global default"); "" = not named.
	TimeoutSource string
}

func (o SendOptions) limit(def time.Duration) time.Duration {
	if o.Timeout > 0 {
		return o.Timeout
	}
	return def
}

// timeoutError is the message of a send that hit its overall deadline: the
// limit, and where it came from when known.
func timeoutError(limit time.Duration, source string) error {
	if source == "" {
		return fmt.Errorf("request timed out after %s", FormatLimit(limit))
	}
	return fmt.Errorf("request timed out after %s (%s)", FormatLimit(limit), source)
}

// FormatLimit writes a timeout as people do: "5s", "90s", "1.5s", "500ms".
func FormatLimit(d time.Duration) string {
	switch {
	case d%time.Second == 0:
		return fmt.Sprintf("%ds", d/time.Second)
	case d >= time.Second:
		return strconv.FormatFloat(d.Seconds(), 'f', -1, 64) + "s"
	default:
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
}

func (o SendOptions) fullBodyCap() int64 {
	switch {
	case o.FullBodyCap == 0:
		return MaxFullBody
	case o.FullBodyCap < 0:
		return -1
	default:
		return o.FullBodyCap
	}
}

// SendError is a failed send: the readable reason plus the hops made so far
// (the failed one last, with its FailedPhase), for the timing panel.
type SendError struct {
	Err        error
	Hops       []Hop
	DurationMs int64
}

func (e *SendError) Error() string { return e.Err.Error() }
func (e *SendError) Unwrap() error { return e.Err }

// HopsOf returns the hops carried by a send error (nil for other errors).
func HopsOf(err error) []Hop {
	var se *SendError
	if errors.As(err, &se) {
		return se.Hops
	}
	return nil
}

// SendRequest sends spec following redirects (the default).
func (e *Engine) SendRequest(ctx context.Context, spec RequestSpec) (*Response, error) {
	return e.Send(ctx, spec, SendOptions{FollowRedirects: true})
}

// Send executes spec and returns the final response (any status code), with one
// Hop per exchange. With FollowRedirects off, a 3xx is itself the response.
// Transport-level failures (bad URL, DNS, refused, timeout) and an over-long
// redirect chain are returned as a *SendError with a human-readable message.
func (e *Engine) Send(ctx context.Context, spec RequestSpec, opts SendOptions) (*Response, error) {
	req, err := buildRequest(ctx, ApplyAuth(spec))
	if err != nil {
		return nil, err // nothing was sent: no hops
	}
	client, err := e.clientFor(opts.Proxy)
	if err != nil {
		return nil, err
	}
	// via names the proxy a hop goes through ("" = direct).
	via := func(r *http.Request) string {
		if opts.Proxy == nil || Bypassed(opts.Proxy.Bypass, r.URL.Hostname()) {
			return ""
		}
		return opts.Proxy.Label()
	}
	// ONE deadline for the whole chain (every hop and the body), fixed now.
	limit := opts.limit(e.timeout)
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	req = req.WithContext(ctx)

	start := time.Now()
	// describe: the send's own deadline is named with its limit and source; any
	// other failure (a dial timeout included) keeps its own message.
	describe := func(err error) error {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return timeoutError(limit, opts.TimeoutSource)
		}
		return describeError(err, time.Since(start))
	}
	chain := newRedirectChain(req)
	var hops []Hop
	fail := func(err error) error {
		return &SendError{Err: err, Hops: hops, DurationMs: time.Since(start).Milliseconds()}
	}
	for {
		tr := newHopTrace()
		resp, err := client.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), tr.clientTrace())))
		if err != nil {
			hops = append(hops, tr.hop(req, nil, err, via(req)))
			msg := describe(err)
			if isProxyConnect(err) {
				msg = fmt.Errorf("could not connect through the proxy %s: %w", opts.Proxy.Label(), msg)
			}
			return nil, fail(msg)
		}
		var next *http.Request
		if opts.FollowRedirects {
			if next, err = chain.next(req, resp); err != nil {
				drainRedirectBody(resp)
				tr.markBodyDone()
				hops = append(hops, tr.hop(req, resp, nil, via(req)))
				return nil, fail(err)
			}
		}
		if next == nil {
			return e.finish(req, resp, tr, hops, start, opts.fullBodyCap(), via(req), describe)
		}
		drainRedirectBody(resp)
		tr.markBodyDone()
		hops = append(hops, tr.hop(req, resp, nil, via(req)))
		if len(hops) >= MaxRequests {
			return nil, fail(errTooManyRedirects)
		}
		req = next
	}
}

// drainRedirectBody reads a little of a redirect's body (like net/http) so a
// small one leaves the connection reusable, then closes it.
func drainRedirectBody(resp *http.Response) {
	const maxSlurp = 2 << 10
	if resp.ContentLength == -1 || resp.ContentLength <= maxSlurp {
		_, _ = io.CopyN(io.Discard, resp.Body, maxSlurp)
	}
	_ = resp.Body.Close()
}

// finish reads the final response's body and builds the Response.
func (e *Engine) finish(req *http.Request, resp *http.Response, tr *hopTrace, hops []Hop, start time.Time, fullCap int64, via string, describe func(error) error) (*Response, error) {
	defer resp.Body.Close()

	var full bytes.Buffer
	var src io.Reader = resp.Body
	if fullCap >= 0 {
		src = io.LimitReader(resp.Body, fullCap)
	}
	n, err := io.Copy(&full, src)
	if err == nil {
		// Count (and discard) whatever is left so BodySize reflects the full body.
		var rest int64
		rest, err = io.Copy(io.Discard, resp.Body)
		n += rest
	}
	tr.markBodyDone()
	if err != nil {
		hops = append(hops, tr.hop(req, resp, err, via))
		return nil, &SendError{Err: describe(err), Hops: hops, DurationMs: time.Since(start).Milliseconds()}
	}
	hops = append(hops, tr.hop(req, resp, nil, via))
	duration := time.Since(start)

	kept := full.Bytes()
	contentType := resp.Header.Get("Content-Type")
	media := MediaKind(contentType, kept)
	var pv Preview
	if media == MediaNone {
		pv = PreviewBody(kept, n, contentType) // media bodies never cross the bridge as text
	}

	return &Response{
		Status:      resp.StatusCode,
		StatusText:  http.StatusText(resp.StatusCode),
		Proto:       resp.Proto,
		Headers:     flattenHeaders(resp.Header),
		DurationMs:  duration.Round(time.Millisecond).Milliseconds(), // rounded, like the hop totals
		BodySize:    n,
		Body:        pv.Body,
		Truncated:   pv.Truncated,
		ContentType: contentType,
		Formatted:   pv.Formatted,
		RawBody:     pv.RawBody,
		Media:       media,
		Hops:        hops,
		Full:        kept,
		FullCapped:  n > int64(len(kept)),
	}, nil
}

// Preview is the bounded, displayable form of a body (what crosses the bridge).
type Preview struct {
	Body      string
	RawBody   string // set only when Formatted
	Truncated bool   // the body was longer than the preview (or than what is held)
	Formatted bool
}

// PreviewBody builds the UI preview of a body: at most MaxBodyPreview bytes (cut
// on a rune boundary), JSON pretty-printed when complete. total is the body's
// full size, which may exceed len(body) when only a prefix is held.
func PreviewBody(body []byte, total int64, contentType string) Preview {
	// A copy: the preview must not alias the held body (prettyJSON may replace it).
	p := append([]byte(nil), body[:min(len(body), MaxBodyPreview)]...)
	truncated := total > int64(len(p))
	if truncated {
		p = trimPartialRune(p)
	}
	out := Preview{Body: string(p), Truncated: truncated}
	if !truncated && isJSONContentType(contentType) {
		if pretty, ok := prettyJSON(p); ok {
			out.RawBody, out.Body, out.Formatted = string(p), string(pretty), true
		}
	}
	return out
}

// SentURL is the URL a spec is sent to: its URL with the enabled query params
// appended (as buildRequest does), an API key in the query included. "" when the URL is unusable.
func SentURL(spec RequestSpec) string {
	spec = ApplyAuth(spec)
	u, err := url.Parse(strings.TrimSpace(spec.URL))
	if err != nil {
		return strings.TrimSpace(spec.URL)
	}
	appendQuery(u, spec.QueryParams)
	return u.String()
}

// SentBody is the body a spec sends, as text (form fields urlencoded), and its
// implied Content-Type.
func SentBody(b Body) (string, string) {
	if b.Type == BodyMultipart { // file parts as placeholders, never their bytes
		return MultipartSummary(b.Parts), "multipart/form-data"
	}
	r, ct := encodeBody(b)
	if r == nil {
		return "", ""
	}
	raw, _ := io.ReadAll(r)
	return string(raw), ct
}

// SentHeaders are the enabled header rows (as sent, auth-derived included), plus the body's implied
// Content-Type when no header sets one.
func SentHeaders(spec RequestSpec) []Header {
	out := enabled(ApplyAuth(spec).Headers)
	if _, ct := SentBody(spec.Body); ct != "" {
		has := false
		for _, h := range out {
			if strings.EqualFold(strings.TrimSpace(h.Key), "Content-Type") {
				has = true
			}
		}
		if !has {
			out = append(out, Header{Key: "Content-Type", Value: ct, Enabled: true})
		}
	}
	return out
}

func isJSONContentType(ct string) bool {
	ct = strings.ToLower(ct)
	return strings.Contains(ct, "/json") || strings.Contains(ct, "+json")
}

// prettyJSON indents a JSON document. A truncated body is never passed in (it
// would not parse), and output that would grow past twice the preview cap is
// left unformatted so the bridge payload stays bounded.
func prettyJSON(body []byte) ([]byte, bool) {
	var out bytes.Buffer
	if err := json.Indent(&out, body, "", "  "); err != nil || out.Len() > 2*MaxBodyPreview {
		return nil, false
	}
	return out.Bytes(), true
}

func buildRequest(ctx context.Context, spec RequestSpec) (*http.Request, error) {
	method := strings.ToUpper(strings.TrimSpace(spec.Method))
	if method == "" {
		method = http.MethodGet
	}

	u, err := parseSendURL(spec.URL) // the same validation as Prepare (code generation)
	if err != nil {
		return nil, err
	}

	appendQuery(u, spec.QueryParams)

	// Files of a multipart body are checked here, before anything is sent.
	pl, err := bodyPayload(spec.Body)
	if err != nil {
		return nil, err
	}
	var body io.ReadCloser
	bodyContentType := ""
	if pl != nil {
		if body, err = pl.open(); err != nil {
			return nil, err
		}
		bodyContentType = pl.contentType
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, fmt.Errorf("invalid request: %w", err)
	}
	if pl != nil {
		// Exact length (no chunking); GetBody re-opens it for 307 / 308 (re-streams files).
		req.ContentLength, req.GetBody = pl.length, pl.open
		if pl.length == 0 {
			req.Body, req.GetBody = http.NoBody, func() (io.ReadCloser, error) { return http.NoBody, nil }
		}
	}
	for _, h := range enabled(spec.Headers) {
		key := strings.TrimSpace(h.Key)
		if strings.EqualFold(key, "Host") {
			req.Host = h.Value
			continue
		}
		req.Header.Add(key, h.Value)
	}
	// The body's content type applies unless the user set Content-Type explicitly.
	if bodyContentType != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", bodyContentType)
	}
	return req, nil
}

// enabled returns the rows that are enabled and have a key, in order.
func enabled(rows []Header) []Header {
	out := make([]Header, 0, len(rows))
	for _, r := range rows {
		if r.Enabled && strings.TrimSpace(r.Key) != "" {
			out = append(out, r)
		}
	}
	return out
}

// encodePairs percent-encodes rows as k=v&k=v, keeping order and duplicates.
func encodePairs(rows []Header) string {
	parts := make([]string, 0, len(rows))
	for _, r := range rows {
		parts = append(parts, url.QueryEscape(strings.TrimSpace(r.Key))+"="+url.QueryEscape(r.Value))
	}
	return strings.Join(parts, "&")
}

// appendQuery adds the enabled params after whatever query the URL already has
// (which is kept exactly as typed).
func appendQuery(u *url.URL, params []Header) {
	extra := encodePairs(enabled(params))
	switch {
	case extra == "":
	case u.RawQuery == "":
		u.RawQuery = extra
	default:
		u.RawQuery += "&" + extra
	}
}

// encodeBody returns the body reader and the content type it implies.
func encodeBody(b Body) (io.Reader, string) {
	switch b.Type {
	case BodyRaw:
		ct := strings.TrimSpace(b.ContentType)
		if ct == "" {
			ct = "text/plain"
		}
		return strings.NewReader(b.Content), ct
	case BodyForm:
		return strings.NewReader(encodePairs(enabled(b.Fields))), "application/x-www-form-urlencoded"
	default:
		return nil, ""
	}
}

// describeError turns transport errors into messages a user can act on.
func describeError(err error, elapsed time.Duration) error {
	var dnsErr *net.DNSError
	var opErr *net.OpError
	if inner, ok := stripProxyConnect(err); ok {
		return describeError(inner, elapsed) // the dial to the proxy itself, with its address
	}
	switch {
	case errors.Is(err, context.Canceled):
		return errors.New("request cancelled")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded), isTimeout(err):
		return fmt.Errorf("request timed out after %s", elapsed.Round(time.Millisecond))
	case errors.As(err, &dnsErr):
		return fmt.Errorf("could not resolve host %q", dnsErr.Name)
	case errors.Is(err, syscall.ECONNREFUSED) || isWSARefused(err):
		addr := ""
		if errors.As(err, &opErr) && opErr.Addr != nil {
			addr = " at " + opErr.Addr.String()
		}
		return fmt.Errorf("connection refused%s", addr)
	}
	return fmt.Errorf("request failed: %w", unwrapURLError(err))
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// isWSARefused matches Windows' WSAECONNREFUSED, which syscall.ECONNREFUSED
// does not cover on every Go/Windows combination.
func isWSARefused(err error) bool {
	const wsaeconnrefused = 10061
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == wsaeconnrefused
}

// unwrapURLError drops the `Get "http://...":` prefix *url.Error adds, since
// the UI already shows the method and URL.
func unwrapURLError(err error) error {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		return uerr.Err
	}
	return err
}

func flattenHeaders(h http.Header) []Header {
	keys := make([]string, 0, len(h))
	for key := range h {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]Header, 0, len(h))
	for _, key := range keys {
		for _, v := range h[key] {
			out = append(out, Header{Key: key, Value: v, Enabled: true})
		}
	}
	return out
}

// trimPartialRune drops a UTF-8 sequence cut in half by truncation.
func trimPartialRune(b []byte) []byte {
	for i := 0; i < utf8.UTFMax && len(b) > 0; i++ {
		r, size := utf8.DecodeLastRune(b)
		if r != utf8.RuneError || size != 1 {
			return b
		}
		b = b[:len(b)-1]
	}
	return b
}
