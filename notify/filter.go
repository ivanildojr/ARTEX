package notify

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Filter is the contract of the notification_channels.filter JSONB column: the filter conditions of a channel instance.
// All fields are optional, default "no filtering": this is exactly the fallback for malformed config, see ParseFilter.
type Filter struct {
	// MinSeverity is the minimum severity threshold (low/medium/high/critical); empty = no threshold.
	MinSeverity string `json:"min_severity"`
	// TaskIDs / AssetIDs empty array means no restriction; non-empty requires the event to intersect it.
	TaskIDs  []int64 `json:"task_ids"`
	AssetIDs []int64 `json:"asset_ids"`
	// VulnClassInclude empty accepts all; non-empty requires vulnclass to hit any of the keywords.
	// VulnClassExclude hitting any keyword excludes (exclusion wins over inclusion).
	// Matching is case-insensitive substring: safer than regex, since a misconfigured regex would not silently disable the channel.
	VulnClassInclude []string `json:"vulnclass_include"`
	VulnClassExclude []string `json:"vulnclass_exclude"`
	// OnStatusChange decides whether this channel receives finding status change events (meaningful only in realtime mode).
	OnStatusChange bool `json:"on_status_change"`
}

// ParseFilter parses the channel filter config.
//
// **never returns error.** A deliberate design choice: a malformed filter config always degrades to the zero-value
// Filter (= no filtering = everything matches), because for a finding notification system **one extra push is far better
// than silently missing a high severity one**. Turning a parse failure into "no push" would give the user a channel that looks configured
// but pushes nothing: the worst failure mode.
func ParseFilter(raw []byte) Filter {
	var f Filter
	if len(raw) == 0 {
		return f
	}
	// On parse failure f stays zero, i.e. no filtering.
	_ = json.Unmarshal(raw, &f)
	return f
}

// ValidMinSeverity reports whether s is a valid severity threshold (empty string means no threshold).
func ValidMinSeverity(s string) bool {
	if s == "" {
		return true
	}
	_, ok := severityRank[s]
	return ok
}

// Validate validates the fields of the filter config with **restricted values**, for use when saving a channel.
//
// Why it must be blocked at write time: Match judges an unknown threshold as `rank >= 0`, always true,——
// so one typo in min_severity ("hgih") would make the filter **silently stop working** and become
// "push everything". This agrees with the package's "better extra than missed" trade-off (nothing is missed),
// but the consequence is that the user believes they push by severity while actually flooding the group with every finding,
// with nothing to indicate the misconfiguration. Such "silent degradation" should be stopped at the entrance.
//
// Note that Validate is used only on the **write** path. The read path keeps ParseFilter's lenient semantics,
// so bad values already in historical data do not make a whole channel unreadable.
func (f Filter) Validate() error {
	if !ValidMinSeverity(f.MinSeverity) {
		return fmt.Errorf("invalid minimum severity %q; allowed: low / medium / high / critical, or leave empty for no limit", f.MinSeverity)
	}
	return nil
}

// Match decides whether an event should be delivered to a channel with this filter.
//
// **never returns error**, for the same reason as ParseFilter: any internal anomaly counts as a match.
// Evaluation order: event type → severity threshold → task/asset scope → finding type keywords.
func Match(f Filter, s Snapshot) bool {
	// Only channels that explicitly enable it receive status change events. Off by default, because most users
	// expect "push" to mean "a new finding was discovered", not a running log of every status transition.
	if s.Kind == EventFindingStatusChanged && !f.OnStatusChange {
		return false
	}
	if !AtLeast(s.Severity, f.MinSeverity) {
		return false
	}
	if len(f.TaskIDs) > 0 && !slices.Contains(f.TaskIDs, s.TaskID) {
		return false
	}
	if len(f.AssetIDs) > 0 && !intersectsInt(f.AssetIDs, s.AssetIDs) {
		return false
	}
	// Exclusion first: hitting any exclude keyword is out, even if the include list matches too.
	if len(f.VulnClassExclude) > 0 && containsAnyFold(s.VulnClass, f.VulnClassExclude) {
		return false
	}
	if len(f.VulnClassInclude) > 0 && !containsAnyFold(s.VulnClass, f.VulnClassInclude) {
		return false
	}
	return true
}

func intersectsInt(a, b []int64) bool {
	// A linear scan of small sets is enough; both sides are "a few dozen hand-picked items",
	// and building a map would cost more than it gains.
	for _, v := range b {
		if slices.Contains(a, v) {
			return true
		}
	}
	return false
}

// containsAnyFold reports whether s contains any of keywords (case-insensitive).
func containsAnyFold(s string, keywords []string) bool {
	lower := strings.ToLower(s)
	for _, kw := range keywords {
		kw = strings.ToLower(strings.TrimSpace(kw))
		if kw != "" && strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}
