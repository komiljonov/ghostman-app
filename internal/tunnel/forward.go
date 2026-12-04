// Package tunnel is the desktop side of Tunnels (webhook endpoints in "live"
// mode): one WebSocket per live, non-paused endpoint that has a local target on
// this machine, all at once and independent of the UI. The server forwards each
// capture as a "req" frame; the app replays it against the local target through
// the request engine's traced path and answers with a "resp" frame (or, on a
// local failure with "fallback on local failure" set, with nothing — the server
// then sends the endpoint's configured response).
//
// Protocol (server README "Tunnels"): JSON text frames; headers are
// [{key, value}]; id is the capture id; app pings are echoed verbatim.
package tunnel

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"ghostman/internal/engine"
)

// Header is one [{key, value}] row of a frame.
type Header struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// ReqFrame is server → app: one captured request to replay.
type ReqFrame struct {
	Type    string   `json:"type"`
	ID      int64    `json:"id"`
	Method  string   `json:"method"`
	Path    string   `json:"path"`
	Query   string   `json:"query"`
	Headers []Header `json:"headers"`
	BodyB64 string   `json:"body_b64"`
}

// Timings are what the app measured for one forwarded request: app_ms from the
// frame arriving to the reply being written, and the local request's phases
// (httptrace via the engine). Measured values only; nil = did not happen.
type Timings struct {
	AppMs      float64  `json:"app_ms"`
	ConnectMs  *float64 `json:"connect_ms"`
	WaitMs     *float64 `json:"wait_ms"`
	DownloadMs *float64 `json:"download_ms"`
	Reused     bool     `json:"reused"`
}

// RespFrame is app → server: the local response.
type RespFrame struct {
	Type    string   `json:"type"`
	ID      int64    `json:"id"`
	Status  int      `json:"status"`
	Headers []Header `json:"headers"`
	BodyB64 string   `json:"body_b64"`
	Timings Timings  `json:"timings"`
}

// Config is one endpoint's LOCAL forwarding config (this machine only).
type Config struct {
	Target                 string // http(s) base URL of the local server
	AppendPath             bool   // append the capture's path + query to Target
	FallbackOnLocalFailure bool   // on a local failure send no reply (the server falls back)
}

// MaxBody caps the body of a reply (the server stores 1 MiB of it).
const MaxBody = 1 << 20

// LocalTimeout bounds one local request: inside the server's 15 s deadline, so
// the sender gets our 502 (with the reason) rather than a silent fallback.
const LocalTimeout = 10 * time.Second

// Request headers not copied to the local request: transport-level ones (the
// engine / net/http set their own) and hop-by-hop headers.
var dropRequest = map[string]bool{
	"host": true, "content-length": true, "connection": true, "accept-encoding": true,
	"transfer-encoding": true, "keep-alive": true, "upgrade": true, "te": true, "trailer": true,
	"proxy-connection": true,
}

// Response headers not sent back: the server writes its own transport headers.
var dropResponse = map[string]bool{
	"content-length": true, "connection": true, "transfer-encoding": true, "keep-alive": true,
	"upgrade": true, "te": true, "trailer": true, "proxy-connection": true,
}

// ValidateTarget checks a target URL: absolute http(s) with a host.
func ValidateTarget(raw string) (string, error) {
	t := strings.TrimSpace(raw)
	u, err := url.Parse(t)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("enter an http:// or https:// URL, e.g. http://localhost:8787")
	}
	return t, nil
}

// LocalURL is where a frame goes: the target as is, or (AppendPath) the
// target's path + the capture's path, with the capture's query added to any
// the target already has.
func LocalURL(target string, appendPath bool, path, query string) (string, error) {
	u, err := url.Parse(target)
	if err != nil {
		return "", err
	}
	if !appendPath {
		return target, nil
	}
	if path != "" && path != "/" {
		u.Path = strings.TrimRight(u.Path, "/") + "/" + strings.TrimLeft(path, "/")
		u.RawPath = ""
		if strings.HasSuffix(path, "/") && !strings.HasSuffix(u.Path, "/") {
			u.Path += "/"
		}
	} else if u.Path == "" {
		u.Path = "/"
	}
	switch {
	case query == "":
	case u.RawQuery == "":
		u.RawQuery = query
	default:
		u.RawQuery += "&" + query
	}
	return u.String(), nil
}

// BuildSpec turns a frame into the engine request: the method, the local URL,
// the received headers verbatim minus transport ones (Host comes from the
// target), X-Ghostman-Tunnel + X-Forwarded-Host, the body as is. No {{var}}
// resolution and no auth: the request is replayed, not authored.
func BuildSpec(cfg Config, slug string, f ReqFrame) (engine.RequestSpec, error) {
	target, err := LocalURL(cfg.Target, cfg.AppendPath, f.Path, f.Query)
	if err != nil {
		return engine.RequestSpec{}, fmt.Errorf("invalid target URL: %w", err)
	}
	body, err := base64.StdEncoding.DecodeString(f.BodyB64)
	if err != nil {
		return engine.RequestSpec{}, errors.New("the request body was not valid base64")
	}
	spec := engine.RequestSpec{Method: f.Method, URL: target}
	originalHost := ""
	for _, h := range f.Headers {
		k := strings.ToLower(strings.TrimSpace(h.Key))
		if k == "host" && originalHost == "" {
			originalHost = h.Value
		}
		if dropRequest[k] || k == "x-ghostman-tunnel" || k == "x-forwarded-host" {
			continue
		}
		spec.Headers = append(spec.Headers, engine.Header{Key: h.Key, Value: h.Value, Enabled: true})
	}
	spec.Headers = append(spec.Headers, engine.Header{Key: "X-Ghostman-Tunnel", Value: slug, Enabled: true})
	if originalHost != "" {
		spec.Headers = append(spec.Headers, engine.Header{Key: "X-Forwarded-Host", Value: originalHost, Enabled: true})
	}
	if len(body) > 0 {
		// Raw bytes as the engine's raw body, no implied Content-Type (the
		// received one, if any, is among the headers).
		spec.Body = engine.Body{Type: engine.BodyRaw, Content: string(body)}
	}
	return spec, nil
}

// Forward replays one frame and returns the reply, or ok=false when nothing must
// be sent (a local failure with FallbackOnLocalFailure). received is when the
// frame arrived (app_ms runs from it; the caller stamps it again right before
// writing).
func Forward(ctx context.Context, eng *engine.Engine, cfg Config, slug string, f ReqFrame, received time.Time) (RespFrame, bool) {
	out := RespFrame{Type: "resp", ID: f.ID, Headers: []Header{}}
	spec, err := BuildSpec(cfg, slug, f)
	if err == nil {
		var resp *engine.Response
		resp, err = eng.Send(ctx, spec, engine.SendOptions{FollowRedirects: false, FullBodyCap: MaxBody})
		if err == nil {
			out.Status = resp.Status
			for _, h := range resp.Headers {
				if !dropResponse[strings.ToLower(h.Key)] {
					out.Headers = append(out.Headers, Header{Key: h.Key, Value: h.Value})
				}
			}
			if resp.FullCapped {
				out.Headers = append(out.Headers, Header{Key: "X-Ghostman-Truncated",
					Value: fmt.Sprintf("body cut to %d of %d bytes", len(resp.Full), resp.BodySize)})
			}
			out.BodyB64 = base64.StdEncoding.EncodeToString(resp.Full)
			out.Timings = hopTimings(resp.Hops)
			out.Timings.AppMs = Millis(time.Since(received))
			return out, true
		}
		out.Timings = hopTimings(engine.HopsOf(err))
	}
	if cfg.FallbackOnLocalFailure {
		return RespFrame{}, false
	}
	// Default: the sender sees the truth, not a stale canned response.
	out.Status = 502
	out.Headers = []Header{{Key: "Content-Type", Value: "text/plain; charset=utf-8"}}
	out.BodyB64 = base64.StdEncoding.EncodeToString([]byte("ghostman tunnel: " + err.Error()))
	out.Timings.AppMs = Millis(time.Since(received))
	return out, true
}

// hopTimings: the local request's measured phases (its one hop — redirects are
// not followed).
func hopTimings(hops []engine.Hop) Timings {
	if len(hops) == 0 {
		return Timings{}
	}
	h := hops[len(hops)-1]
	return Timings{ConnectMs: h.ConnectMs, WaitMs: h.WaitMs, DownloadMs: h.DownloadMs, Reused: h.ConnectionReused}
}

// Millis is a duration in ms with µs precision.
func Millis(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
