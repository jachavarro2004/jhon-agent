package sandbox

import (
	"bytes"
	"encoding/base64"
	"io"
	"net/url"
	"slices"
	"sync"
)

// RemovedMarker is what the scanner writes in place of a credential the
// bridge handed (T286 S3b).
const RemovedMarker = "[jhon: a credential the bridge handed was removed]"

// Scanner passes what a brokered tool writes on to w, every value the
// bridge handed that tool (Add) replaced by RemovedMarker: the value as it
// is, base64-encoded (standard and URL alphabets, padded or not) and
// URL-encoded (query and path escaping). A value split across writes is
// found too: the end of a write that could start a value is held back
// until the next write tells, never more than the longest form less one
// byte; every other byte is written at once, in its order, unchanged.
type Scanner struct {
	w       io.Writer
	mu      sync.Mutex
	forms   [][]byte
	starts  [256]bool
	longest int
	held    []byte
	removed int
	// watch is a word to note (Watch), seen the end of what passed that
	// could start it, saw whether it passed.
	watch, seen []byte
	saw         bool
}

// NewScanner is a scanner that writes to w.
func NewScanner(w io.Writer) *Scanner { return &Scanner{w: w} }

// Add adds values, and their encoded forms, to what s replaces from now on.
// An empty value is none.
func (s *Scanner) Add(values ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range values {
		if v == "" {
			continue
		}
		b := []byte(v)
		for _, f := range []string{v, base64.StdEncoding.EncodeToString(b), base64.RawStdEncoding.EncodeToString(b),
			base64.URLEncoding.EncodeToString(b), base64.RawURLEncoding.EncodeToString(b), url.QueryEscape(v), url.PathEscape(v)} {
			if !slices.ContainsFunc(s.forms, func(x []byte) bool { return string(x) == f }) {
				s.forms = append(s.forms, []byte(f))
			}
		}
	}
	// The longest first: a padded form before the unpadded one inside it.
	slices.SortStableFunc(s.forms, func(a, b []byte) int { return len(b) - len(a) })
	for _, f := range s.forms {
		s.starts[f[0]] = true
		s.longest = max(s.longest, len(f))
	}
}

// Removed is how many values s replaced.
func (s *Scanner) Removed() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.removed
}

// Write replaces what it finds in what it holds and p, writes all of it but
// a possible start of a value at its end, and holds that.
func (s *Scanner) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.see(p)
	if len(s.forms) == 0 && len(s.held) == 0 {
		_, err := s.w.Write(p)
		return len(p), err
	}
	data := s.replace(append(s.held, p...), false)
	keep := s.heldFrom(data)
	out := data[:keep]
	s.held = append(s.held[:0:0], data[keep:]...)
	if len(out) > 0 {
		if _, err := s.w.Write(out); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// Close writes what s still holds.
func (s *Scanner) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.held) == 0 {
		return nil
	}
	data := s.replace(s.held, true)
	s.held = nil
	_, err := s.w.Write(data)
	return err
}

// replace is data with every form replaced, the longest first. Before the
// stream's end (final false) a form found at data's end that a longer one
// could still continue (an unpadded base64 form before its padding) is
// left, for heldFrom to hold.
func (s *Scanner) replace(data []byte, final bool) []byte {
	for _, f := range s.forms {
		if !bytes.Contains(data, f) {
			continue
		}
		var out []byte
		rest := data
		for {
			i := bytes.Index(rest, f)
			if i < 0 {
				break
			}
			if !final && s.continues(rest[i:], len(f)) {
				out = append(out, rest[:i+len(f)]...)
				rest = rest[i+len(f):]
				continue
			}
			s.removed++
			out = append(append(out, rest[:i]...), RemovedMarker...)
			rest = rest[i+len(f):]
		}
		data = append(out, rest...)
	}
	return data
}

// continues is whether tail, which starts with a form of n bytes and runs
// to the end of what is held, is the start of a longer form.
func (s *Scanner) continues(tail []byte, n int) bool {
	for _, g := range s.forms {
		if len(g) > n && len(g) > len(tail) && bytes.HasPrefix(g, tail) {
			return true
		}
	}
	return false
}

// heldFrom is where the part of data that could start a form begins: the
// first position in its last longest-1 bytes whose rest is a form's
// start; len(data) when none is.
func (s *Scanner) heldFrom(data []byte) int {
	from := max(0, len(data)-(s.longest-1))
	for i := from; i < len(data); i++ {
		if !s.starts[data[i]] {
			continue
		}
		rest := data[i:]
		for _, f := range s.forms {
			if len(rest) < len(f) && bytes.HasPrefix(f, rest) {
				return i
			}
		}
	}
	return len(data)
}

// Watch has s note whether word passes through it, split across writes
// too (Saw); it changes no byte for it.
func (s *Scanner) Watch(word string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watch = []byte(word)
}

// Saw is whether the word s watches (Watch) passed through it.
func (s *Scanner) Saw() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saw
}

// see notes whether the watched word is in what s saw last and p.
func (s *Scanner) see(p []byte) {
	if len(s.watch) == 0 || s.saw {
		return
	}
	seen := append(s.seen, p...)
	if bytes.Contains(seen, s.watch) {
		s.saw, s.seen = true, nil
		return
	}
	s.seen = append(s.seen[:0:0], seen[max(0, len(seen)-len(s.watch)+1):]...)
}
