// T318 second look (verifier, /var/tmp/t318v/r2/rows/delta.txt:16,
// bypass.txt:3): a fetch of origin by name through an HTTP proxy is a daily
// line behind a corporate proxy; 4b88d43 allowed it, the candidate refuses
// it, and its refusal names `git fetch origin`, which fails where the proxy
// is the only way out. An owner-set http.proxy is free on both, and
// ALL_PROXY/https_proxy on the line are free on both.

package guards

import "testing"

func TestT318VerifyProxyFetchStaysFree(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	m.withTracking(t)
	m.cases(t, "a fetch of origin through a proxy", 0, [][2]string{
		{m.p, "git -c http.proxy=http://proxy:3128 fetch origin"},
		{m.p, "git -c http.https://github.com/.proxy=http://proxy:3128 fetch origin"},
		{m.p, "https_proxy=http://proxy:3128 git fetch origin"},
	})
}
