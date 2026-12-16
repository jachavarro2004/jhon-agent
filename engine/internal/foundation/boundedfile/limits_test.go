package boundedfile

import "testing"

// TestTheTableHoldsEachCallersLimit: the table of limits (T309) holds,
// for each caller, the limit it read with before T309; a change here
// changes what Jhon reads and must be meant.
func TestTheTableHoldsEachCallersLimit(t *testing.T) {
	for _, c := range []struct {
		name     string
		got, was int64
	}{
		{"FileLimit (ReadFile)", FileLimit, 64 << 20},
		{"GitPathLimit (project gitPathLimit)", GitPathLimit, 64 << 10},
		{"LddConfigLimit (project LddConfigLimit)", LddConfigLimit, 1 << 20},
		{"TasksLimit (ldd TasksLimit)", TasksLimit, 4 << 20},
		{"UntrackedFileLimit (ldd route, 1024*1024)", UntrackedFileLimit, 1024 * 1024},
		{"PackedRefsLimit (cli doctor, 1<<20)", PackedRefsLimit, 1 << 20},
		{"ScriptLimit (guard scriptMaxBytes)", ScriptLimit, 512 * 1024},
		{"OwnFileLimit (guard ownFileLimit)", OwnFileLimit, 1 << 20},
		{"InstallRecordLimit (session recordLimit)", InstallRecordLimit, 64 << 10},
		{"PRBodyLimit (hook bodyLimit)", PRBodyLimit, 1 << 18},
		{"ContextBandLimit (hook contextnotice, 64)", ContextBandLimit, 64},
		{"ReaderModuleLimit (execution maxReaderBytes)", ReaderModuleLimit, 1 << 20},
		{"PytestPluginLimit (execution progress, 1<<20)", PytestPluginLimit, 1 << 20},
		{"PytestEntryPointsLimit (execution progress, 1<<10)", PytestEntryPointsLimit, 1 << 10},
		{"TestmonRecordLimit (execution, T312)", TestmonRecordLimit, 1 << 30},
		{"CutMarkerLimit (execution FirstRunCut, T312)", CutMarkerLimit, 4 << 10},
		{"ChecksumLimit (release verify, T233 S40)", ChecksumLimit, 4 << 10},
		{"ConfigLimit (sandbox configLimit)", ConfigLimit, 1 << 20},
		{"CopyFileLimit (sandbox copyFileLimit)", CopyFileLimit, 256 << 10},
		{"ClaudeSettingsLimit (cli claudeSettingsLimit)", ClaudeSettingsLimit, 1 << 20},
		{"NoSizeLimit (sandbox programFile, 1<<62)", NoSizeLimit, 1 << 62},
	} {
		if c.got != c.was {
			t.Errorf("%s is %d, was %d", c.name, c.got, c.was)
		}
	}
}
