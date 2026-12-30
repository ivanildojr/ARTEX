package agent

import (
	"log"
	"path/filepath"

	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/noaadapter"
)

// noaWarn returns a diagnostics sink tagging non-fatal noa messages with the
// session, routed through the package logger (agents have no per-instance one).
func noaWarn(session string) func(string) {
	return func(msg string) { log.Printf("[noa] %s: %s", session, msg) }
}

// noa is the "model-driven context compaction" mechanism introduced in norma v0.4.0, offered as an experimental platform feature the user
// toggles in system settings. It is mutually exclusive with built-in compaction: noaadapter.Enable is the only entry point and attaches at once
// the context manager (Compactor), the Compress tool and three persistent prompt sections; not calling Enable means it is off
// (built-in compaction works as usual). The switch is resolved by the noaEnabledFn injected into each agent and read once per
// run, so toggling only affects runs started afterwards and no agent rebuild is needed.

// enableNoa wires noa into opts when the resolver reports it enabled. archiveRoot is the persistent base directory for the compacted originals
// (the global workDir: all agents write under <workDir>/noa instead of scattering across task/intent directories), and sessionID
// names the archive subdirectory under it (globally unique, so no collisions within one base directory).
//
// noa is experimental: a failure to wire it in must not interrupt a real task. Errors are reported through onWarn and fall back to built-in compaction.
// On success, clear opts.Compaction so agentcore does not warn about "two context managers set at once".
func enableNoa(opts *agentcore.Options, enabled func() bool, archiveRoot, sessionID string, onWarn func(string)) {
	if enabled == nil || !enabled() {
		return
	}
	if opts.OnWarn == nil {
		opts.OnWarn = onWarn
	}
	if err := noaadapter.Enable(opts, noaadapter.Options{
		ArchiveBaseDir: filepath.Join(archiveRoot, "noa"),
		SessionID:      sessionID,
		OnWarn:         onWarn,
	}); err != nil {
		if onWarn != nil {
			onWarn("noa compression failed to enable; falling back to built-in compression: " + err.Error())
		}
		return
	}
	// Compactor overrides Compaction, but when both exist agentcore warns every time; clear it explicitly.
	opts.Compaction = nil
}
