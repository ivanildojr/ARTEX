package selfupdate

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Repo is the release source. Hardcoded rather than configurable: a configurable update source would give anyone able to change config a
// remote code execution channel, which a penetration testing platform must not open.
const Repo = "Autumn-27/artex"

// EnableEnv is the environment variable that turns self-update on. It is OFF by
// default: the upstream repository above was removed (the account still
// exists). If it reappears, whoever controls that account (the original author
// or anyone who takes it over) controls both the release binaries and the
// SHA256SUMS published next to them, so the checksum check cannot tell a
// malicious build from a genuine one or tie it to the reviewed source. While disabled, the server never contacts GitHub (no background version
// checks either). Only enable it after pointing Repo at a repository you
// control and trust.
const EnableEnv = "ARTEX_SELFUPDATE"

// Enabled reports whether self-update was explicitly enabled via EnableEnv.
// Only "1", "true", "yes" or "on" (case-insensitive) enable it; anything else,
// including an unset variable, keeps it disabled.
func Enabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnableEnv))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// latestURL is GitHub's "latest release" API. It automatically skips prereleases and drafts.
const latestURL = "https://api.github.com/repos/" + Repo + "/releases/latest"

// allowedHosts restricts the domains the upgrade chain may access. Together with checkRedirect below,
// any hop redirected to a host outside the list fails outright: the first gate against DNS poisoning / man-in-the-middle
// replacing the binary; the second is the SHA256SUMS comparison.
var allowedHosts = map[string]bool{
	"api.github.com":                       true,
	"github.com":                           true,
	"objects.githubusercontent.com":        true, // release object storage where release assets actually live
	"release-assets.githubusercontent.com": true,
	"raw.githubusercontent.com":            true,
}

// Release is the fields of a GitHub Release we care about.
type Release struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	HTMLURL     string    `json:"html_url"`
	Assets      []Asset   `json:"assets"`
}

// Asset is one file attached to a Release.
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// NewClient builds an HTTP client that only accepts GitHub domains. An empty proxy means direct.
//
// Deliberately does not reuse the default Transport: the upgrade chain must force TLS with certificate verification and must not be affected by
// InsecureSkipVerify and the like set elsewhere.
func NewClient(proxy string) *http.Client {
	tr := &http.Transport{
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: 15 * time.Second,
	}
	if p := strings.TrimSpace(proxy); p != "" {
		if pu, err := url.Parse(p); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	return &http.Client{
		Transport: tr,
		Timeout:   30 * time.Minute, // downloads the whole package; must not be cut off by a per-request timeout
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("too many redirects")
			}
			return checkURL(req.URL)
		},
	}
}

// checkURL enforces https + the domain whitelist.
func checkURL(u *url.URL) error {
	if u.Scheme != "https" {
		return fmt.Errorf("refusing a non-HTTPS URL: %s", u.Scheme+"://"+u.Host)
	}
	if !allowedHosts[strings.ToLower(u.Hostname())] {
		return fmt.Errorf("refusing a non-GitHub domain: %s", u.Hostname())
	}
	return nil
}

// FetchLatest queries the latest release.
func FetchLatest(ctx context.Context, c *http.Client) (*Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		return nil, err
	}
	if err := checkURL(req.URL); err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "artex-selfupdate")

	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to reach GitHub (a global proxy can be configured in the system settings): %w", err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusForbidden, resp.StatusCode == http.StatusTooManyRequests:
		// The unauthenticated GitHub API allows 60 requests per IP per hour, easily hit when sharing an egress IP.
		return nil, fmt.Errorf("GitHub API rate limit reached (60 per hour); please try again later")
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("repository %s has not published any official release yet", Repo)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("GitHub returned %d", resp.StatusCode)
	}

	var rel Release
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, fmt.Errorf("failed to parse the Release: %w", err)
	}
	if strings.TrimSpace(rel.TagName) == "" {
		return nil, fmt.Errorf("the Release is missing a tag")
	}
	return &rel, nil
}

// AssetName returns the release package name for the current platform, matching package_binary in build.sh:
// artex-<version>-<os>-<arch>.zip (version without the v prefix).
func AssetName(tag, goos, goarch string) string {
	return fmt.Sprintf("artex-%s-%s-%s.zip", strings.TrimPrefix(tag, "v"), goos, goarch)
}

// FindAsset finds an asset by name in a Release.
func (r *Release) FindAsset(name string) (Asset, bool) {
	for _, a := range r.Assets {
		if strings.EqualFold(a.Name, name) {
			return a, true
		}
	}
	return Asset{}, false
}
