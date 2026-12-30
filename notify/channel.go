package notify

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
)

// Channel is the adapter of one notification channel. Implementations must be **stateless**: the same instance is reused concurrently
// by several channel configs, and credentials always come in through the cfg argument.
type Channel interface {
	// Kind returns the channel type identifier; it must match the registry key.
	Kind() string
	// Validate is called when saving a config, validating required fields and formats. The returned error is shown directly to
	// the person configuring, so the text must say "which field is missing" rather than a vague "invalid config".
	Validate(cfg map[string]any) error
	// Send delivers one message and returns **the number of items actually delivered** and an error.
	//
	// Why return a count: every platform has a message length limit, and a digest that does not fit the whole batch is truncated.
	// If the caller marked the whole batch delivered unconditionally, the cut items would vanish: absent from the message,
	// shown as successful in the delivery history, with nowhere to discover the finding was never sent. With kept returned,
	// the caller marks only the first kept items and leaves the rest for the next batch.
	//
	// A returned error means delivery failed; *PermanentError means it should not be retried.
	// On failure kept is meaningless and the caller should ignore it.
	Send(ctx context.Context, cfg map[string]any, m Message) (int, error)
	// DefaultRatePerMin returns the channel's officially recommended delivery limit per minute, used as the default rate limit
	// of a new channel instance. 0 means no known limit.
	DefaultRatePerMin() int
	// SecretKeys returns the key names in this channel's config that are credentials. Their values are masked in API responses,
	// and receiving a masked value on update keeps the stored one. Only the implementation knows which fields are credentials
	// (for WeCom the whole Webhook URL is the credential, while for DingTalk only its secret is),
	// so this knowledge must come from the channel and cannot be guessed by upper layers.
	SecretKeys() []string
	// DestinationKeys returns the key names in this channel's config that decide "where messages are sent".
	//
	// Like SecretKeys this is security-relevant: target address and credentials are two separate sets of fields,
	// and if "change only the address, keep the credentials" were allowed, anyone able to edit channel config could send the real stored credentials
	// to a server they control, making the masking of channel config meaningless.
	// See PrepareConfigUpdate.
	DestinationKeys() []string
}

// registry is the channel registry. An explicit literal is used on purpose instead of init() self-registration: "which channels exist"
// can be seen in one place, and adding a channel exposes omissions at compile time rather than relying on runtime side effects.
var registry = map[string]Channel{
	KindDingTalk: dingTalkChannel{},
	KindFeishu:   feishuChannel{},
	KindWeCom:    weComChannel{},
	KindWebhook:  webhookChannel{},
	KindTelegram: telegramChannel{},
	KindEmail:    emailChannel{},
}

// Get returns the channel implementation for a type.
func Get(kind string) (Channel, bool) {
	c, ok := registry[kind]
	return c, ok
}

// ValidKind reports whether kind is a supported channel type.
func ValidKind(kind string) bool {
	_, ok := registry[kind]
	return ok
}

// Kinds returns all supported channel types in lexical order (for a stable UI dropdown).
func Kinds() []string {
	out := make([]string, 0, len(registry))
	for k := range registry {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// PermanentError marks a delivery failure that should not be retried: bad credentials, target refusal, invalid request body etc.
// Retrying only makes sense for transient faults (network jitter, rate limiting, peer 5xx); backing off repeatedly on a permanent failure
// will never succeed and buries the real error under retry logs.
type PermanentError struct{ Err error }

func (e *PermanentError) Error() string { return e.Err.Error() }
func (e *PermanentError) Unwrap() error { return e.Err }

// Permanent marks err as a permanent failure. Returns nil when err is nil,
// so it can be written as `return Permanent(someCheck())`.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &PermanentError{Err: err}
}

// IsPermanent reports whether the err chain carries the permanent failure marker.
func IsPermanent(err error) bool {
	var pe *PermanentError
	return errors.As(err, &pe)
}

// ---- config reading helper ----
//
// Channel config comes from a JSONB column; after encoding/json decoding it is map[string]any,
// numbers are always float64 and arrays []any. The helpers below unify this conversion and tolerate type drift caused by
// fields left empty in the UI (such as a port entered as a string).

// cfgString reads a string config item, trimming surrounding whitespace: copy-pasting from web forms easily brings it along.
func cfgString(cfg map[string]any, key string) string {
	v, ok := cfg[key]
	if !ok {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

// cfgInt reads an integer config item, accepting both float64 (JSON default) and string sources.
func cfgInt(cfg map[string]any, key string) int {
	switch v := cfg[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return 0
		}
		return n
	default:
		return 0
	}
}

// cfgBool reads a boolean config item, accepting the strings "true"/"1".
func cfgBool(cfg map[string]any, key string) bool {
	switch v := cfg[key].(type) {
	case bool:
		return v
	case string:
		s := strings.ToLower(strings.TrimSpace(v))
		return s == "true" || s == "1" || s == "yes"
	default:
		return false
	}
}

// cfgStrings reads a string array config item, trimming whitespace and dropping empty strings.
func cfgStrings(cfg map[string]any, key string) []string {
	raw, ok := cfg[key].([]any)
	if !ok {
		// Also accepts a single string, for form submissions with only one value.
		if s := cfgString(cfg, key); s != "" {
			return []string{s}
		}
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		s, ok := v.(string)
		if !ok {
			continue
		}
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// cfgMap reads a string map config item (such as custom HTTP headers), trimming keys and values and dropping empty keys.
func cfgMap(cfg map[string]any, key string) map[string]string {
	raw, ok := cfg[key].(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		s, ok := v.(string)
		if !ok {
			continue
		}
		out[k] = s
	}
	return out
}
