package boundedfile

// The limits of Jhon's bounded reads, one table (T309): every caller names
// its limit here, so each is seen beside the others; the values are the ones
// each caller had before T309. A file over its limit is not read (Read's
// *Error, Over), as a FIFO or a device is not.
const (
	// FileLimit is ReadFile's limit: above any file of a project Jhon reads
	// whole (the largest of this repository's is a task record of 355 KB),
	// so only what is no regular file, or no real one, is refused.
	FileLimit = 64 << 20

	// GitPathLimit: a `.git` file, a worktree's gitdir file or a commondir
	// file, each holding one path (project).
	GitPathLimit = 64 << 10
	// LddConfigLimit: the LDD config (project; this repository's is 557
	// bytes).
	LddConfigLimit = 1 << 20
	// TasksLimit: a change's tasks file (ldd; the largest of this
	// repository's own task records is 355 KB).
	TasksLimit = 4 << 20
	// UntrackedFileLimit: an untracked file whose lines route counts (ldd).
	UntrackedFileLimit = 1 << 20
	// PackedRefsLimit: the packed-refs file doctor reads a branch from
	// (cli).
	PackedRefsLimit = 1 << 20
	// ScriptLimit: a script a line runs, read for what it runs (guard).
	ScriptLimit = 512 << 10
	// OwnFileLimit: a file a project or a line may plant that the guard
	// reads (a go.mod, the install record a line's HOME names).
	OwnFileLimit = 1 << 20
	// InstallRecordLimit: Jhon's install record (session): a date, a commit
	// and a path.
	InstallRecordLimit = 64 << 10
	// PRBodyLimit: a PR body file (hook): GitHub takes a body of 65,536
	// characters, at most 4 bytes each.
	PRBodyLimit = 1 << 18
	// ContextBandLimit: the context notice's band file (hook), one number.
	ContextBandLimit = 64
	// ReaderModuleLimit: a test module a search for readers reads
	// (execution): a larger file is generated data, not a test that names a
	// path.
	ReaderModuleLimit = 1 << 20
	// PytestPluginLimit and PytestEntryPointsLimit: the progress plugin's
	// module and its entry points, as Jhon wrote them (execution).
	PytestPluginLimit      = 1 << 20
	PytestEntryPointsLimit = 1 << 10
	// TestmonRecordLimit: a pytest-testmon record and its write-ahead log
	// (execution), which Jhon reads or hands to python3 outside the sandbox
	// from the cache a sandboxed command can write (T312). 1 GiB is 60 times
	// the largest record measured on the owner's machine (17 MB, 2026-12-01):
	// room for a far larger project's record, and still a bound on what a
	// planted sparse file makes sqlite read and a run's copy hold.
	TestmonRecordLimit = 1 << 30
	// RecordOutputLimit: what the python3 that reads or merges a record
	// prints (execution, T324); an output past it is none, as an
	// unreadable record's. The largest honest output is the tests that ran
	// each touched file (TestmonReachers), every name once per file: the
	// largest record measured (17 MB, above) names each of its tests in
	// one row of its own beside that test's fingerprints, so 16 MiB holds
	// every name such a record can hold for at least one touched file, and
	// for many in a record of real tests (a name of about 100 bytes, each
	// test with many fingerprint rows). A view in a planted record printed
	// 20 MB from 8 KiB (L253).
	RecordOutputLimit = 16 << 20
	// CutMarkerLimit: a first run's cut marker (execution), one line Jhon
	// writes ("hit its 20 min deadline"); a larger file is none of Jhon's.
	CutMarkerLimit = 4 << 10
	// ChecksumLimit: the .sha256 beside a release artifact `jhon release
	// install` reads (release, T233 S40), one sha256sum line: 64 hex digits,
	// two spaces and the artifact's name, under 330 bytes with the longest
	// file name; a larger file is no checksum line.
	ChecksumLimit = 4 << 10
	// ConfigLimit: a configuration file a bridged call depends on (sandbox:
	// cdk.json, .cdk.json, samconfig, the owner's AWS config and
	// credentials file).
	ConfigLimit = 1 << 20
	// CopyFileLimit: one file the sandbox's copy note reads (a script, a
	// package.json).
	CopyFileLimit = 256 << 10
	// ClaudeSettingsLimit: a Claude Code settings file `jhon sandbox
	// status` reads (cli).
	ClaudeSettingsLimit = 1 << 20
	// CommitTreeLimit: the bytes of a commit's files that discovery's view
	// of that commit writes, all its files together (discover, T316): a
	// larger tree is not read, and the run says so.
	CommitTreeLimit = 256 << 20
	// NoSizeLimit: a file only judged and read in part (the sandbox's
	// programFile reads two bytes of a node).
	NoSizeLimit = 1 << 62
)
