// Package update is `jhon update` (T6, S8, S9): it reads the latest release
// of the public repository, picks the artifact for this machine, compares it
// with the version stamped into this binary, downloads the tarball, its
// .sha256 and its .sigstore.json, verifies the sha256 and then the cosign
// keyless signature with sigstore-go against the expected signer, and hands
// the verified artifact to release.InstallArtifact, which activates it;
// with pi on, the shell artifact of the same release comes beside a core
// that has no shell/, verified the same way, and the pair is installed
// (T233 S31).
// Rollback re-activates an earlier release kept on disk.
//
// Any failure before the install (the network, a missing asset, the
// checksum, the signature, the signer) changes nothing on disk outside a
// temporary directory, and says what failed. The sigstore modules are
// imported by this package alone (test/architecture).
package update

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/version"
)

// LatestURL is where the latest release is read (S9): the public repository
// jachavarro2004/jhon-agent, where releases are published from v0.3.1 on
// (T18); JHON_RELEASES_URL overrides it (the tests' httptest server).
const LatestURL = "https://api.github.com/repos/jachavarro2004/jhon-agent/releases/latest"

// Source is the repository releases come from, as the update screen shows it.
const Source = "github.com/jachavarro2004/jhon-agent"

// Asset is one file of a release.
type Asset struct{ Name, URL string }

// Latest is the latest release: its version (the tag without its v), the
// date it was published, the bullet lines of its notes, and this machine's
// tarball with its checksum and its signature bundle; and the shell
// artifact's three assets, found by their exact names in the same release,
// or why they are not there (T233 S31), which only Fetch with Pi on reads.
type Latest struct {
	Version, Date        string
	Notes                []string
	Tarball, Sum, Bundle Asset
	shell                []Asset
	shellErr             error
}

// Client finds, downloads and verifies releases.
type Client struct {
	URL     string
	HTTP    *http.Client
	Arch    string
	Current string
	// HTTPSOnly refuses a URL, an asset's or a redirect's, that is not
	// https, and a release marked pre-release: the default;
	// JHON_RELEASES_URL (the tests', an rc's) lifts both.
	HTTPSOnly bool
	// Pi is whether the pi runtime is on (settings.RuntimeOn, as the install
	// step reads it), set by the caller before Fetch: Fetch then brings the
	// shell artifact beside a core that holds no shell/package.json (T233
	// S31).
	Pi bool
	// trust is the verifier's trusted material and policy: the Sigstore
	// public-good instance in production; tests inject a virtual one.
	trust func() (Trust, error)
}

// New is the client of this binary: the S9 URL (or JHON_RELEASES_URL),
// this machine's architecture, the stamped version, the public-good trust.
func New() *Client {
	url := os.Getenv("JHON_RELEASES_URL")
	c := &Client{URL: url, HTTP: &http.Client{Timeout: 2 * time.Minute}, Arch: runtime.GOARCH, Current: version.Version, trust: publicGood}
	if url == "" {
		c.URL, c.HTTPSOnly = LatestURL, true
		c.HTTP.CheckRedirect = httpsRedirects
	}
	if testTrust != nil {
		c.trust = testTrust
	}
	return c
}

// Newer is whether latest is a newer version than current. A development
// build (0.0.0-dev, 0.0.0-dev+<commit>) is older than any release.
func Newer(current, latest string) bool {
	return semver.Compare("v"+latest, "v"+current) > 0
}

// IsDev is whether v is a development build's version (version.IsDev).
func IsDev(v string) bool { return version.IsDev(v) }

// ErrNoRelease is Latest's answer when /releases/latest is 404: GitHub's
// answer while only pre-releases are published (S11). It is not a failure.
var ErrNoRelease = errors.New("no stable release is published yet")

// Latest reads the latest release and finds this machine's artifact in it.
// A release marked pre-release is refused from the default URL (S11): an rc
// is offered only through JHON_RELEASES_URL. A 404 from a URL ending in
// /releases/latest is ErrNoRelease; from any other (a JHON_RELEASES_URL
// naming a tag) it is the missing release it says.
func (c *Client) Latest(ctx context.Context) (Latest, error) {
	var buf bytes.Buffer
	if err := c.get(ctx, c.URL, c.URL, &buf, maxAPI); err != nil {
		var se *statusError
		if errors.As(err, &se) && se.code == http.StatusNotFound && strings.HasSuffix(strings.TrimRight(c.URL, "/"), "/releases/latest") {
			return Latest{}, ErrNoRelease
		}
		return Latest{}, err
	}
	b := buf.Bytes()
	var gh ghRelease
	if err := json.Unmarshal(b, &gh); err != nil {
		return Latest{}, fmt.Errorf("the latest release at %s is not a GitHub release: %v", c.URL, err)
	}
	v := strings.TrimPrefix(gh.Tag, "v")
	if !semver.IsValid("v"+v) || !release.VersionPattern.MatchString(v) {
		return Latest{}, fmt.Errorf("the latest release's tag %q is not a version", gh.Tag)
	}
	if gh.Pre && c.HTTPSOnly {
		return Latest{}, fmt.Errorf("the latest release %s is marked pre-release; only JHON_RELEASES_URL offers one", v)
	}
	l := Latest{Version: v, Date: strings.SplitN(gh.Published, "T", 2)[0]}
	for _, line := range strings.Split(gh.Body, "\n") {
		if n, ok := strings.CutPrefix(strings.TrimSpace(line), "- "); ok {
			l.Notes = append(l.Notes, n)
		}
	}
	name := release.ArtifactName(v, c.Arch)
	as, err := c.find(v, gh, name)
	if err != nil {
		return l, err
	}
	l.Tarball, l.Sum, l.Bundle = as[0], as[1], as[2]
	l.shell, l.shellErr = c.find(v, gh, release.ShellArtifactName(v))
	return l, nil
}

// ghRelease is a release as GitHub's API answers it.
type ghRelease struct {
	Tag       string `json:"tag_name"`
	Published string `json:"published_at"`
	Body      string `json:"body"`
	Pre       bool   `json:"prerelease"`
	Assets    []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

// find is the assets of gh, release v, named name, name.sha256 and
// name.sigstore.json exactly, in that order; one missing, or not at an
// https URL when the client is https only, is refused.
func (c *Client) find(v string, gh ghRelease, name string) ([]Asset, error) {
	var out []Asset
	for _, n := range []string{name, name + ".sha256", name + ".sigstore.json"} {
		var found Asset
		for _, a := range gh.Assets {
			if a.Name == n {
				found = Asset{a.Name, a.URL}
			}
		}
		if found.URL == "" {
			return nil, fmt.Errorf("release %s has no %s", v, n)
		}
		if u, err := url.Parse(found.URL); c.HTTPSOnly && (err != nil || u.Scheme != "https") {
			return nil, fmt.Errorf("release %s's %s is not at an https URL: %s", v, n, found.URL)
		}
		out = append(out, found)
	}
	return out, nil
}

// Fetch downloads l's tarball, checksum and signature into dir, each within
// its size limit, verifies the sha256, then the signature, then that the
// tarball's jhon is stamped l's version, and returns the tarball's path (its
// .sha256 beside it, as release.InstallArtifact reads it) and who signed it.
// With Pi on and a tarball that holds no shell/package.json (a release from
// before the two artifacts holds it, and installs as it did), the shell
// artifact of release l and its .sha256 and .sigstore.json are downloaded
// and verified the same way into dir, beside the tarball, where
// release.InstallArtifact takes them and installs the pair, its stamped
// version checked, before anything is activated (T233 S31); one missing or
// failing fails Fetch.
func (c *Client) Fetch(ctx context.Context, l Latest, dir string) (artifact, signer string, err error) {
	artifact, signer, err = c.verified(ctx, l.Tarball, l.Sum, l.Bundle, dir)
	if err != nil {
		return "", "", err
	}
	v, err := stamped(artifact, dir)
	if err != nil {
		return "", "", err
	}
	if v != l.Version {
		return "", "", fmt.Errorf("%s holds jhon %s, not the release's %s", l.Tarball.Name, v, l.Version)
	}
	if !c.Pi {
		return artifact, signer, nil
	}
	has, err := holdsShell(artifact)
	if err != nil {
		return "", "", err
	}
	if has {
		return artifact, signer, nil
	}
	if l.shellErr != nil {
		return "", "", l.shellErr
	}
	if _, _, err := c.verified(ctx, l.shell[0], l.shell[1], l.shell[2], dir); err != nil {
		return "", "", err
	}
	return artifact, signer, nil
}

// verified downloads a tarball, its checksum and its signature bundle into
// dir, each within its size limit, verifies the sha256, then the signature
// (the release workflow's, Verify), and returns the tarball's path and who
// signed it.
func (c *Client) verified(ctx context.Context, tarball, sum, bundle Asset, dir string) (artifact, signer string, err error) {
	for _, a := range []struct {
		Asset
		limit int64
	}{{tarball, maxTarball}, {sum, maxSum}, {bundle, maxBundle}} {
		if err := c.download(ctx, a.Asset, dir, a.limit); err != nil {
			return "", "", err
		}
	}
	artifact = filepath.Join(dir, tarball.Name)
	if err := checkSum(artifact, artifact+".sha256"); err != nil {
		return "", "", err
	}
	trust, err := c.trust()
	if err != nil {
		return "", "", fmt.Errorf("cannot load Sigstore's trusted root: %v", err)
	}
	if signer, err = Verify(artifact, filepath.Join(dir, bundle.Name), trust); err != nil {
		return "", "", err
	}
	return artifact, signer, nil
}

// FetchShell downloads jhon-shell-<v>.tar.gz, its .sha256 and its
// .sigstore.json, found by their exact names in release v, into dir and
// verifies them as Fetch does (T233 S25); it returns the tarball's path, its
// .sha256 beside it as release.PlaceShell reads it, and who signed it. The
// shell's stamped version is release.PlaceShell's to check. Release v is
// read where the client's URL names the latest release, its /latest
// replaced by /tags/v<v>, as GitHub's API answers a release by its tag; a
// URL that names a release already (a JHON_RELEASES_URL naming a tag) is
// read as it is, and a shell of another version in it is refused by
// release.PlaceShell.
func (c *Client) FetchShell(ctx context.Context, v, dir string) (artifact, signer string, err error) {
	u := strings.TrimRight(c.URL, "/")
	if latest, ok := strings.CutSuffix(u, "/latest"); ok {
		u = latest + "/tags/v" + v
	}
	var buf bytes.Buffer
	if err := c.get(ctx, u, u, &buf, maxAPI); err != nil {
		return "", "", err
	}
	var gh ghRelease
	if err := json.Unmarshal(buf.Bytes(), &gh); err != nil {
		return "", "", fmt.Errorf("the release at %s is not a GitHub release: %v", u, err)
	}
	as, err := c.find(v, gh, release.ShellArtifactName(v))
	if err != nil {
		return "", "", err
	}
	return c.verified(ctx, as[0], as[1], as[2], dir)
}
