package hook

import "testing"

// T318 B6: a URL of this machine, in any spelling git and the resolver
// accept, is not a network one; private and link-local ranges are other
// machines; a host that cannot be classified fails closed.
func TestT318NetworkURL(t *testing.T) {
	for u, want := range map[string]bool{
		// This machine.
		"http://0:9/evil.git":                    false,
		"http://2130706433:9/evil.git":           false,
		"http://localhost.:9/evil.git":           false,
		"http://127.1/evil.git":                  false,
		"http://0x7f.1/evil.git":                 false,
		"http://0177.0.0.1/evil.git":             false,
		"http://127.0.0.1./evil.git":             false,
		"http://[::ffff:127.0.0.1]:9/evil.git":   false,
		"http://[::]/evil.git":                   false,
		"http://[::1]:9/evil.git":                false,
		"https://a.localhost/evil.git":           false,
		"ssh://git@[::1]/evil.git":               false,
		"ssh://git@LOCALHOST/evil.git":           false,
		"git@127.0.0.1:evil.git":                 false,
		"git@[::1]:evil.git":                     false,
		"[::1]:evil.git":                         false,
		"file:///tmp/evil.git":                   false,
		"/tmp/evil.git":                          false,
		"../evil.git":                            false,
		"ext::sh -c x":                           false,
		"http://%31%32%37.0.0.1/evil.git":        false,
		"http://999.1.1.1/evil.git":              false,
		"http://$HOST/evil.git":                  false,
		"ftp://example.com/evil.git":             false,
		"http://0x7f000001/evil.git":             false,
		"http://127.0.0.1:9@example.com/x.git":   true, // the host is example.com
		"https://github.com/acme/app.git":        true,
		"git@github.com:acme/app.git":            true,
		"ssh://git@github.com:22/acme/app.git":   true,
		"https://10.0.0.5/acme/app.git":          true,
		"git@192.168.1.10:acme/app.git":          true,
		"http://169.254.1.1/acme/app.git":        true,
		"https://[2001:db8::1]/acme/app.git":     true,
		"git://git.example.org/app.git":          true,
		"https://git.example.org./acme/app.git":  true,
		"user@git.example.org:acme/app.git":      true,
		"https://1.2.3.4/acme/app.git":           true,
		"https://sub.example.com:8443/a/app.git": true,
	} {
		if got := networkURL(u); got != want {
			t.Errorf("networkURL(%q) = %v, want %v", u, got, want)
		}
	}
}
