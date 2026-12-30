package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"
)

// allowLocalTargets decides whether messages may be delivered to loopback / link-local addresses.
//
// Refused by default. These ranges are not where IM robots or public mail servers live, while what they can
// reach is very sensitive: management ports of other services on the same host and cloud metadata endpoints
// (169.254.169.254, from which instance credentials can be read). Delivery addresses are configured by an administrator, but an admin session borrowed via XSS/CSRF
// , or a second person sharing the same JWT, could read response content back just by changing the config:
// ——doJSON writes the first 200 bytes of 4xx/5xx response bodies into last_error, and the delivery history API
// echoes it, which is a semi-blind read primitive.
//
// But a "local SMTP relay" (postfix on 127.0.0.1:25) is a common setup for self-hosted mail,
// and a blanket ban would block people. So there is an explicit escape hatch instead of hardcoded allowance:
// setting ARTEX_NOTIFY_ALLOW_LOCAL=1 allows it.
//
// It is exported as AllowLocalTargetsEnv so tests can turn it on explicitly: the tests of this package and the server package
// make heavy use of httptest fake receivers on 127.0.0.1, which the guard would all block otherwise.
const AllowLocalTargetsEnv = "ARTEX_NOTIFY_ALLOW_LOCAL"

func allowLocalTargets() bool {
	v := strings.TrimSpace(os.Getenv(AllowLocalTargetsEnv))
	return v == "1" || strings.EqualFold(v, "true")
}

// isBlockedDialIP reports whether the target IP belongs to a range "not deliverable by default".
//
// Only loopback, link-local (including cloud metadata 169.254.169.254), unspecified and multicast are refused.
// **RFC1918 private networks are not** refused: self-hosted Mattermost / SMTP relays on the intranet are very common legitimate uses,
// and blocking them too would make the feature unusable in real environments. This trade-off is deliberate:——
// protection must stop the truly sensitive targets without breaking normal deployments.
func isBlockedDialIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	// IPv4-mapped IPv6 (::ffff:127.0.0.1) must be converted back to IPv4 before judging, otherwise the check is bypassed.
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	return ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast()
}

// blockInternalDial is the Control hook of the http.Transport dialer; it checks the target address**
// at connection time**.
//
// Why at the dial stage rather than only validating when saving the config: this is the final enforcement point.
// It covers both ways of bypassing config validation: DNS rebinding (resolves to a public IP at validation,
// to an internal IP at real connection time) and redirects (although cross-host redirects are already refused, a same-host redirect
// can still point the path elsewhere).
func blockInternalDial(_, address string, _ syscall.RawConn) error {
	if allowLocalTargets() {
		return nil
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return fmt.Errorf("cannot resolve the target address %q", host)
	}
	if isBlockedDialIP(ip) {
		return fmt.Errorf("refusing to deliver to a local/link-local address %s (to deliver to a local service on purpose, set %s=1)", ip, AllowLocalTargetsEnv)
	}
	return nil
}

// notifyTransport adds only a dial guard on top of the default Transport.
// Clone keeps all the default tuning (connection pool, HTTP/2, timeouts, proxy etc.),
// to avoid changing other behaviour just to add one check.
var notifyTransport = func() *http.Transport {
	t, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return &http.Transport{}
	}
	clone := t.Clone()
	clone.DialContext = (&net.Dialer{Timeout: 10 * time.Second, Control: blockInternalDial}).DialContext
	return clone
}()

// httpClient is the client shared by all channel deliveries.
//
// Deliberately does **not** reuse the project's global egress proxy (GlobalProxy on the server side): that proxy is for penetration
// target traffic, often an unstable tunnel, and notification availability should not be hostage to jitter in the target network.
// IM push connects directly. Timeout is 15 seconds: a peer slower than that is effectively broken.
//
// Refuse cross-host redirects: delivery addresses here are all "one fixed endpoint" and should not normally
// redirect to another host; and these services' credentials (DingTalk access_token, WeCom key, Telegram
// bot token) are **in the URL**, so following a cross-host redirect would hand the credentials to the redirect target. Same-host
// redirects (such as appending a trailing slash) are still allowed.
var httpClient = &http.Client{
	Timeout:   15 * time.Second,
	Transport: notifyTransport,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if len(via) > 0 && req.URL.Host != via[0].URL.Host {
			return fmt.Errorf("refusing cross-host redirect (%s → %s)", via[0].URL.Host, req.URL.Host)
		}
		return nil
	},
}

// respBodyLimit limits the size of the response body read. A misbehaving peer may return huge content, while we only need
// the error code and a short error description to show in the delivery history.
const respBodyLimit = 8 << 10

// doJSON sends one request and returns the (length-limited) response body.
//
// a nil payload sends an empty body (for GET or platforms that require no body).
// headers key/values are attached as is, for custom headers of the generic Webhook.
//
// Error classification is the core duty of this function: network layer failures and 5xx/408/429 are "retryable",
// other 4xx are "permanent": retrying a 403 only logs the same error 3 times.
func doJSON(ctx context.Context, method, url string, headers map[string]string, payload any) ([]byte, error) {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			// A serialization failure is a local bug (wrong config field type) and retrying will not fix it.
			return nil, Permanent(fmt.Errorf("failed to build the request body: %w", err))
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		// URL is invalid: most likely the user entered a wrong address; a permanent failure.
		// err must not be passed through here either: url.Parse error text contains the full address.
		return nil, Permanent(fmt.Errorf("illegal request URL: %s", redactRequestTarget(url)))
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		// connection refused, DNS failure, timeout: mostly transient faults, left to backoff retry.
		//
		// Error text must be redacted before going outward. Reason: http.Client.Do returns *url.Error,
		// whose Error() is `Op "full URL": underlying error`, and these services' credentials are **in the URL****
		// (DingTalk access_token, WeCom key, Feishu hook id, Telegram /bot<token>/).
		// Without redaction the credentials would flow along this error string to four places: notification_deliveries
		// 's last_error (persisted in plain text), the delivery history API response (**bypassing channel config masking**),
		// server logs, and the 502 text the test-send API returns to the frontend.
		return nil, fmt.Errorf("request failed: %s", redactTransportError(err))
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, respBodyLimit))
	if readErr != nil {
		return nil, fmt.Errorf("failed to read the response: %w", readErr)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return raw, nil
	}
	// 429 (rate limited) and 408 (timeout) are worth retrying; other 4xx are configuration or permission problems where retrying is pointless.
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusRequestTimeout {
		return nil, fmt.Errorf("the remote side rate-limited or timed out (HTTP %d): %s", resp.StatusCode, snippet(raw))
	}
	if resp.StatusCode >= 500 {
		return nil, fmt.Errorf("the remote service failed (HTTP %d): %s", resp.StatusCode, snippet(raw))
	}
	return nil, Permanent(fmt.Errorf("the remote side rejected the request (HTTP %d): %s", resp.StatusCode, snippet(raw)))
}

// snippet squeezes the response body into one short line for error messages. Responses may contain newlines and lots of whitespace,
// which would break the delivery history page layout if put straight into last_error.
func snippet(raw []byte) string {
	return OneLine(string(raw), 200)
}

// redactRequestTarget squeezes the delivery address into "scheme://host/…" for error messages.
//
// This is the only address redaction rule of this package, deliberately **blunt enough**: apart from scheme and host
// everything is dropped. There is no "generic and safe" way to tell which part of a URL is a credential:
//
//	DingTalk credential in the query      /robot/send?access_token=xxx
//	WeCom credential in the query      /cgi-bin/webhook/send?key=xxx
//	Feishu credential in the **last path segment**** /open-apis/bot/v2/hook/<hook_id>
//	Telegram credential in the **middle of the path**** /bot<token>/sendMessage
//
// "keeping only the useful part" would need per-channel patches, and missing any one is a credential leak.
// Keeping the host is enough for troubleshooting (DNS failure, connection failure and certificate errors can all be located);
// which robot it was is identified by the masked tail shown in the channel config.
//
// On parse failure return a fixed placeholder: never echo the original string.
func redactRequestTarget(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "(URL cannot be parsed)"
	}
	return u.Scheme + "://" + u.Host + "/…"
}

// redactTransportError strips the address from transport-layer errors, keeping only the underlying cause.
//
// *url.Error has the structure {Op, URL, Err}, and Error() prints the URL along.
// Here the Err field is taken explicitly, bypassing its Error(): more reliable than string replacement afterwards,
// which would have to handle all URL encoding/escaping variants and easily misses some.
func redactTransportError(err error) string {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		host := ""
		if u, parseErr := url.Parse(uerr.URL); parseErr == nil {
			host = u.Host
		}
		if uerr.Err != nil {
			return fmt.Sprintf("%s %s: %s", uerr.Op, host, uerr.Err)
		}
		return fmt.Sprintf("%s %s: unknown error", uerr.Op, host)
	}
	// non-*url.Error errors (such as those from the redirect policy) may also carry the address, so they all go through redaction.
	return redactURLsInText(err.Error())
}

// redactURLsInText replaces http(s) addresses in a text with the redacted form.
//
// A fallback for errors with no structured fields (redirect policy errors, third-party libraries' custom errors).
// Only http/https prefixes are recognized, split on whitespace and quotes: an address contains neither.
func redactURLsInText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		rest := s[i:]
		if strings.HasPrefix(rest, "http://") || strings.HasPrefix(rest, "https://") {
			end := len(rest)
			if j := strings.IndexAny(rest, " \t\n\"'"); j >= 0 {
				end = j
			}
			b.WriteString(redactRequestTarget(rest[:end]))
			i += end
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}
