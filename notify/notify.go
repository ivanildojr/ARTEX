// Package notify implements the IM / email push channel adapter layer for finding discovery.
//
// Layering: this is a **leaf package** depending only on the standard library. It knows neither the database nor server. Channel config
// is passed as map[string]any (the notification_channels.config JSONB column)
// and the content to push as Message. The benefit of this split: signature computation, UTF-8 truncation and filter matching,
// the parts that are really easy to get wrong, can be unit tested without PostgreSQL, and the host only orchestrates on the server side.
//
// Concurrency contract: Channel implementations must be **stateless**. One Channel instance is reused concurrently by several channel configs
// (even several robot instances of the same channel), all credentials come in through the cfg argument,
// and caching things like the webhook URL in the implementation's own fields is not allowed.
package notify

// Channel type identifiers. The values are also the legal set of notification_channels.kind, validated by a server-side
// whitelist (same as findings.status, no DB CHECK, to make adding channels easier).
const (
	KindDingTalk = "dingtalk" // DingTalk custom robot
	KindFeishu   = "feishu"   // Feishu (incl. Lark) custom robot
	KindWeCom    = "wecom"    // WeCom group robot
	KindWebhook  = "webhook"  // generic Webhook: custom method/headers/JSON template
	KindTelegram = "telegram" // Telegram Bot API
	KindEmail    = "email"    // SMTP email
)

// Event types, matching notification_events.kind.
const (
	EventFindingCreated       = "finding_created"
	EventFindingStatusChanged = "finding_status_changed"
)

// InitKind is the fallback value for an empty kind in config.
const InitKind = KindDingTalk

// severityRank maps finding severity to a comparable ordinal. Unknown severities return 0, so any
// min_severity setting keeps unknown severities out: when in doubt do not push, to avoid false-positive floods.
var severityRank = map[string]int{
	"low":      1,
	"medium":   2,
	"high":     3,
	"critical": 4,
}

// SeverityRank returns the ordinal of a severity; 0 for unknown.
func SeverityRank(severity string) int { return severityRank[severity] }

// SeverityLabel returns the severity name with emoji, used for message titles and card colours.
// Unknown severities are echoed as is, not invented.
func SeverityLabel(severity string) string {
	switch severity {
	case "critical":
		return "🔴 Critical"
	case "high":
		return "🟠 High"
	case "medium":
		return "🟡 Medium"
	case "low":
		return "🔵 Low"
	default:
		return severity
	}
}

// StatusLabel translates the handling status into a label, used in status change messages.
func StatusLabel(status string) string {
	switch status {
	case "pending":
		return "Pending"
	case "in_progress":
		return "In progress"
	case "confirmed":
		return "Confirmed"
	case "resolved":
		return "Handled"
	case "fixed":
		return "Fixed"
	case "false_positive":
		return "False positive"
	case "ignored":
		return "Ignored"
	case "duplicate":
		return "Duplicate"
	case "risk_accepted":
		return "Risk accepted"
	default:
		return status
	}
}

// AtLeast reports whether severity reaches the min threshold. An empty min means no threshold, everything passes.
// Note that unknown severities have ordinal 0 and are rejected by any non-empty min (see the severityRank comment).
func AtLeast(severity, min string) bool {
	if min == "" {
		return true
	}
	return SeverityRank(severity) >= SeverityRank(min)
}
