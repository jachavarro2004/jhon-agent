//go:build unix

package execution

import (
	"os"
	"path/filepath"
	"testing"
)

// T317 (L253): the cut marker lies in the cache, which a sandboxed command
// may write; its bytes reach the run's note in words, each control and
// format character escaped as Go writes it, a line end too, so the note
// draws nothing over the terminal and starts no line of its own. The read
// stays bounded (T312): a marker past the limit is no marker.
func TestT317TheCutMarkersBytesReachTheNoteEscaped(t *testing.T) {
	data := filepath.Join(t.TempDir(), "cache", "testmon.data")
	if err := os.MkdirAll(filepath.Dir(data), 0o755); err != nil {
		t.Fatal(err)
	}
	for planted, want := range map[string]string{
		"hit its 20 min deadline\n":                "hit its 20 min deadline",
		"x\x1b]0;own\x07\r-\u009b-\u202e-\nFAKE\n": `x\x1b]0;own\a\r-\u009b-\u202e-\nFAKE`,
		"ñandú 日本 🙂\n":                             "ñandú 日本 🙂",
	} {
		if err := os.WriteFile(cutFile(data), []byte(planted), 0o644); err != nil {
			t.Fatal(err)
		}
		if why, cut := FirstRunCut(data); !cut || why != want {
			t.Errorf("FirstRunCut over %q = %q, %v; want %q", planted, why, cut, want)
		}
	}
	big := make([]byte, 4<<10+1)
	for i := range big {
		big[i] = 0x1b
	}
	if err := os.WriteFile(cutFile(data), big, 0o644); err != nil {
		t.Fatal(err)
	}
	if why, cut := FirstRunCut(data); cut || why != "" {
		t.Errorf("a marker past the limit was read: %d bytes, %v", len(why), cut)
	}
}
