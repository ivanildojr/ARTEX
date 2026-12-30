// Package selfupdate implements ARTEX one-click update from the web page: fetch the new
// binary from GitHub Release, verify, stage, and swap atomically at the next startup.
//
// Division of work (see start.sh / start.bat):
//
//	start script = a dumb supervisor loop, only deciding "whether to relaunch based on the exit code after the process exits""
//	this package = all the error-prone logic (download / SHA256 verification / smoke test / swap / rollback on failure)
//
// The swap lives in Go rather than the scripts because sha256 verification and the smoke test would have to be written twice
// for sh and bat (sha256sum / shasum / certutil), and this is exactly the step that must not fail: swap in a
// binary that cannot run and the supervisor will faithfully relaunch it, leaving the user to rescue the machine by hand.
//
// A complete upgrade goes through three process startups:
//
//	① the old server receives /api/update/apply → download and verify → stage artex.new → exit 75
//	② the script relaunches the old version → Bootstrap finds artex.new → verify + smoke test → swap → exit 75
//	③ the script relaunches, now the new version → Bootstrap records one attempt → clears the marker after a successful start
//
// Any failing step falls back to the old version: ② if verification fails, delete the staged file and keep running the old one; ③ if it does not survive until
// the marker is cleared 3 times in a row (crashes on start), artex.old is swapped back automatically.
package selfupdate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ExitRestart is the exit code (EX_TEMPFAIL) meaning "supervisor, please relaunch me". The start script reruns immediately on seeing it,
// not counted in crash backoff. 0 means a normal user stop (the script leaves the loop); everything else is a crash.
const ExitRestart = 75

// maxAttempts is the number of start attempts allowed after a swap. Each start of the new version increments the count; surviving
// settleDelay clears the marker; crashing maxAttempts times in a row means the new version cannot start at all, so roll back automatically.
const maxAttempts = 3

// Paths is every file involved in one upgrade, all under the **directory of the executable**.
// Deliberately not CWD: when run as a service the working directory may be / or anything, and using CWD would put the staged file
// elsewhere and break the swap logic.
type Paths struct {
	Dir     string // directory of the executable
	Current string // the currently running binary        artex      / artex.exe
	New     string // the staged new version            artex.new  / artex.new.exe
	Sum     string // sha256 of the new version (hex) artex.new.sha256 / artex.new.exe.sha256
	Old     string // old version backed up before the swap      artex.old  / artex.old.exe
	Marker  string // upgrade state marker            artex.upgrade.json
}

// ResolvePaths derives all upgrade paths from the current executable.
//
// Windows .new/.old must also carry the .exe suffix, otherwise the smoke test and execution after the swap both fail,
// so strip the suffix before building the names, keeping the naming symmetric on both platforms.
func ResolvePaths() (Paths, error) {
	exe, err := os.Executable()
	if err != nil {
		return Paths{}, fmt.Errorf("locating the executable: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := filepath.Dir(exe)
	name := filepath.Base(exe)
	ext := filepath.Ext(name) // Windows it is ".exe"; on Unix usually empty
	stem := strings.TrimSuffix(name, ext)

	join := func(suffix string) string { return filepath.Join(dir, stem+suffix+ext) }
	return Paths{
		Dir:     dir,
		Current: exe,
		New:     join(".new"),
		Sum:     join(".new") + ".sha256",
		Old:     join(".old"),
		Marker:  filepath.Join(dir, stem+".upgrade.json"),
	}, nil
}

// marker records the progress of one swap, used to trigger automatic rollback when the new version cannot start.
type marker struct {
	From     string `json:"from"`     // version before the upgrade
	To       string `json:"to"`       // target version
	Attempts int    `json:"attempts"` // number of start attempts since the swap
	StagedAt int64  `json:"staged_at"`
}

func readMarker(path string) (marker, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return marker{}, false
	}
	var m marker
	if json.Unmarshal(b, &m) != nil {
		return marker{}, false
	}
	return m, true
}

func writeMarker(path string, m marker) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// cleanStaged removes the staged file. Used on successful swap, failed verification and user cancel, so a leftover
// artex.new is not retried at the next startup.
func cleanStaged(p Paths) {
	_ = os.Remove(p.New)
	_ = os.Remove(p.Sum)
}

// CompareVersions compares two version numbers and returns -1/0/1 (a<b / a==b / a>b).
// ok=false means at least one side is not a comparable version (such as "dev" of a local build or
// git describe "0.3.7-2-gabc1234-dirty" produced by it); the caller should then disable one-click update,
// otherwise a development build would be "upgraded" to the release, overwriting uncommitted changes.
func CompareVersions(a, b string) (int, bool) {
	av, aok := parseVersion(a)
	bv, bok := parseVersion(b)
	if !aok || !bok {
		return 0, false
	}
	for i := range 3 {
		if av[i] != bv[i] {
			if av[i] < bv[i] {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

// parseVersion parses version numbers of the form "v0.3.7" / "0.3.7" into [3]int.
//
// Only a clean three-part form is accepted: for non-tag builds build.sh uses git describe, producing
// "0.3.7-2-gabc1234" suffixed versions, which must be judged not comparable instead of being treated as
// 0.3.7 —— otherwise a development build would be misjudged as "already latest" or be overwritten by the release.
func parseVersion(s string) ([3]int, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return [3]int{}, false
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

// InDocker reports whether the process runs in a container. Under Docker the swap writes the container's writable layer,
// `docker compose up -d` recreating the container falls back to the version in the image: expected behaviour
// (the user was pulling a new image anyway), but the frontend needs this to explain it clearly.
func InDocker() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	b, err := os.ReadFile("/proc/1/cgroup")
	if err != nil {
		return false
	}
	s := string(b)
	return strings.Contains(s, "docker") || strings.Contains(s, "containerd")
}
