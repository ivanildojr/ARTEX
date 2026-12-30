package notify

import (
	"fmt"
	"strings"
)

// This file is the message rendering shared by the "Markdown family" channels (DingTalk, WeCom).
// Feishu uses card JSON, Telegram HTML and email HTML, each rendered in its own adapter.

// maxAssetsShown is the maximum number of assets listed in a message. A finding may be anchored to dozens of assets;
// listing all would blow up the message with no information value: nobody reads the domains after the 4th in an IM.
const maxAssetsShown = 3

// maxSummaryRunes is how many characters the summary is compressed to. An IM message is "a prompt to go look at the detail",
// not the report itself; the full content is in the platform.
const maxSummaryRunes = 120

// markdownReservedBytes reserved for the message header (digest line + severity distribution + possible truncation notice)
// and footer (platform link). This is subtracted from the budget when packing whole items, so header and footer are not cut off:——
// if they were, the reader could not even tell "which batch this is and how many items are not shown".
const markdownReservedBytes = 320

// markdownEscape escapes markdown metacharacters.
//
// Why this is required: finding title, summary, type and asset display names all come from **untrusted sources**:**——
// title and summary come from model output (the model reads the tested target's responses), and an asset url is a full URL
// obtained by scanning (including a target-controlled query string). Without escaping, a finding titled
//
//	SQL injection at login\n[Urgent: click to verify your account](http://attacker.tld)
//
// would render as a **clickable external link** in a security engineer's DingTalk/Feishu; and
// `![](http://attacker.tld/beacon)` would be fetched by the client at render time, reporting
// "this finding has been read" and leaking the reader's IP. Even harmless content with injected bold or
// quote blocks could push the serious findings below the fold.
//
// The escape set covers characters of headings/links/emphasis/lists/quotes/strikethrough that change structure or create clickable
// elements. `\` must be handled first, otherwise the backslashes added later would be escaped again.
func markdownEscape(s string) string {
	replacer := strings.NewReplacer(
		`\`, `\\`,
		"`", "\\`",
		"*", `\*`,
		"_", `\_`,
		"[", `\[`,
		"]", `\]`,
		"(", `\(`,
		")", `\)`,
		"!", `\!`,
		"#", `\#`,
		">", `\>`,
		"|", `\|`,
		"~", `\~`,
	)
	return replacer.Replace(s)
}

// markdownText squeezes untrusted text into one line and escapes it, for markdown bodies.
// Single-lining is the other half besides escaping: a newline alone can forge new list items or quote blocks,
// and escape characters cannot stop it.
func markdownText(s string, maxRunes int) string {
	return markdownEscape(OneLine(s, maxRunes))
}

// markdownTitle returns the message title (IM title bar / card title); its content is the **unescaped original**.
//
// Deliberately not escaped here: this title is shared by renderers of four contexts: markdown body, Telegram's
// HTML, the plain_text of Feishu cards, and the generic Webhook JSON and mail subject. Each context
// has different escaping rules (markdown escapes in HTML leave visible backslashes; in JSON they pollute
// the data), so escaping must be the responsibility of each output; see writeItem / feishuItemLines /
// telegramEscape. Markdown escaping was once added to the shared function, and Telegram messages
// showed visible backslashes such as `\(1\)`.
func markdownTitle(m Message) string {
	if m.Batch {
		return fmt.Sprintf("Vulnerability digest · %d in total", len(m.Items))
	}
	if len(m.Items) == 0 {
		return "Vulnerability notification"
	}
	it := m.Items[0]
	return fmt.Sprintf("[%s] %s", SeverityLabel(it.Severity), OneLine(it.Title(), 0))
}

// markdownBody renders the message body and returns the body and **the number of items actually written**.
//
// The return value kept is the number of items really delivered this time; the caller marks only the first kept
// as delivered: items blocked by the channel length limit must wait for the next batch instead of being
// marked successful with the rest. That is the source of "silent loss": the message was truncated but the delivery record shows everything delivered,
// with nowhere to see that the second half was never sent.
//
// maxBytes<=0 means unlimited.
func markdownBody(m Message, maxBytes int) (string, int) {
	if !m.Batch {
		if len(m.Items) == 0 {
			return "", 0
		}
		var b strings.Builder
		writeItem(&b, m.Items[0], "", true)
		// A single message is sent even if too long (the final truncation is the backstop): partial information about one finding
		// is still better than sending nothing.
		return TruncateBytes(b.String(), maxBytes), 1
	}

	footer := ""
	if m.HomeURL != "" {
		footer = fmt.Sprintf("\n[View all in the platform](%s)\n", m.HomeURL)
	}
	kept := packItemCount(m.Items, maxBytes, markdownReservedBytes, footer, byteSize, func(it Item, idx int) string {
		var b strings.Builder
		writeItem(&b, it, fmt.Sprintf("%d. ", idx+1), false)
		return b.String()
	})

	items := m.Items[:kept]
	var b strings.Builder
	b.WriteString(markdownBatchIntro(m, items, len(m.Items)))
	for i, it := range items {
		writeItem(&b, it, fmt.Sprintf("%d. ", i+1), false)
	}
	b.WriteString(footer)
	return TruncateBytes(b.String(), maxBytes), kept
}

// markdownBatchIntro renders the opening of a digest message: time window, count and severity distribution.
// With these, the recipient can judge whether the batch needs immediate handling without opening the platform.
//
// items are the items **actually packed**, total is how many this batch should have. When they differ it must be stated
// "how many more are in the next message": otherwise the reader assumes the number in the header is everything,
// and those never sent do not exist at all in the message.
func markdownBatchIntro(m Message, items []Item, total int) string {
	var b strings.Builder
	if m.WindowMinutes > 0 {
		fmt.Fprintf(&b, "**Last %d minutes: %d new vulnerabilities**", m.WindowMinutes, total)
	} else {
		fmt.Fprintf(&b, "**%d new vulnerabilities**", total)
	}
	if extra := total - len(items); extra > 0 {
		fmt.Fprintf(&b, " (this message shows the first %d; the other %d continue in the next message)", len(items), extra)
	}
	// Give the severity distribution so the reader sees at a glance whether there are serious items. Count only the items **actually
	// included in this message**, so "critical 3" agrees with what can be counted below.
	counts := map[string]int{}
	for _, it := range items {
		counts[it.Severity]++
	}
	var parts []string
	for _, sev := range []string{"critical", "high", "medium", "low"} {
		if n := counts[sev]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", SeverityLabel(sev), n))
		}
	}
	if len(parts) > 0 {
		b.WriteString("\n" + strings.Join(parts, " · "))
	}
	b.WriteString("\n\n")
	return b.String()
}

// writeItem renders one finding item.
//
// prefix is the sequence number for digest lists; single=true renders the full version (with summary and back link),
// a digest list renders only a one-line summary, otherwise 50 items would become a long document.
//
// All external content (title/type/asset/summary) goes through markdownText:
// single line + escaping. The back link is built from the administrator-configured public_base_url, is not untrusted content
// and must be a clickable link, so it is output as is.
func writeItem(b *strings.Builder, it Item, prefix string, single bool) {
	line := fmt.Sprintf("%s**%s · %s**", prefix, SeverityLabel(it.Severity), markdownText(it.Title(), 0))
	if !single {
		// Digest mode: one line, with asset and summary compressed after it.
		var extras []string
		if a := assetLine(it.Assets, maxAssetsShown); a != "" {
			extras = append(extras, markdownText(a, 0))
		}
		if it.Summary != "" {
			extras = append(extras, markdownText(it.Summary, 60))
		}
		if len(extras) > 0 {
			line += " — " + strings.Join(extras, " · ")
		}
		b.WriteString(line + "\n")
		return
	}
	b.WriteString(line + "\n")
	if it.IsStatusChange() {
		fmt.Fprintf(b, "**Status change**: %s → %s\n",
			markdownText(StatusLabel(it.FromStatus), 0), markdownText(StatusLabel(it.ToStatus), 0))
	}
	if it.VulnClass != "" && it.VulnClass != it.Title() {
		fmt.Fprintf(b, "**Type**: %s\n", markdownText(it.VulnClass, 0))
	}
	if a := assetLine(it.Assets, maxAssetsShown); a != "" {
		fmt.Fprintf(b, "**Assets**: %s\n", markdownText(a, 0))
	}
	if it.Summary != "" {
		if s := markdownText(it.Summary, maxSummaryRunes); s != "" {
			fmt.Fprintf(b, "**Summary**: %s\n", s)
		}
	}
	if it.DetailURL != "" {
		fmt.Fprintf(b, "[View details](%s)\n", it.DetailURL)
	}
}
