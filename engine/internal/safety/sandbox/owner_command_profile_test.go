package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// T285 (odd/tasks/phase2-guards.md L47): a deploy tool's arguments are not
// judged, so a pattern (* ? […]) or a brace in one of them changes nothing
// that was judged as long as it can run no code, cannot change which
// program runs and writes no file. Such a line runs outside the sandbox,
// with its patterns passed as written (OutsideArgv), and stays inside when
// a pattern names files where it runs (the shell would put their names,
// which a repository may choose, in its place: a file called
// --endpoint-url=… would be an option to aws).

var ownerCommandProfileTools = []string{"aws", "cdk", "sam"}

// t285Owner is the owner's line (L47), with his bucket and key replaced.
const ownerCommandProfileOwner = "aws s3api head-object --bucket b --key index.html --query [ContentLength,LastModified,ETag] --output text"

// t285Disk is the sample machine with a deploy folder in the project and
// the programs a line outside the sandbox runs.
var ownerCommandProfileDisk = with(machine, disk{
	"/home/u/project/infra": "dir", "/home/u/project/dist": "dir", "/home/u/project/dist/app.zip": "file",
	"/usr/bin": "dir", "/usr/bin/bash": "file", "/usr/bin/zsh": "file", "/usr/bin/sh": "file", "/usr/bin/aws": "file",
	"/usr/bin/cdk": "file", "/usr/bin/sam": "file", "/usr/bin/git": "file", "/usr/bin/gh": "file", "/usr/bin/docker": "file",
})

// t285Input is the sample project on d, which reads its folders' names.
func ownerCommandProfileInput(d disk) Input {
	in := sample(d)
	in.Path = []string{"/usr/bin"}
	in.DeployTools = ownerCommandProfileTools
	in.Entries = d.entries
	return in
}

// The parent's reproduction (L47): the owner's line, alone, was `work`.
func TestTheOwnersLineRunsOutsideTheSandbox(t *testing.T) {
	in := ownerCommandProfileInput(ownerCommandProfileDisk)
	for _, line := range []string{ownerCommandProfileOwner, strings.Replace(ownerCommandProfileOwner, "[ContentLength,LastModified,ETag]", "'[ContentLength,LastModified,ETag]'", 1)} {
		if got := ProfileIn(in, line); got != Unsandboxed {
			t.Errorf("ProfileIn(%q) = %q, want unsandboxed", line, got)
		}
		if got := ProfileAt(line, "/home/u/project", []string{"/home/u/project"}, ownerCommandProfileDisk.stat, ownerCommandProfileTools); got != Unsandboxed {
			t.Errorf("ProfileAt(%q) = %q, want unsandboxed", line, got)
		}
		if _, kept, ok := Outside(host("linux", ownerCommandProfileDisk, nil), in, []string{"/usr/bin/bash", "-c", line}); !ok {
			t.Errorf("Outside(bash -c %q) = kept %+v, want it run outside", line, kept)
		}
	}
}

// Every shape the owner's deploy lines hold (the measurement, L48), before
// (main 2bb1857) and after: only a pattern or a brace in a deploy tool's
// argument changes, and only where no file matches it.
func TestEveryShapeBeforeAndAfter(t *testing.T) {
	in := ownerCommandProfileInput(ownerCommandProfileDisk)
	for _, c := range []struct{ line, before, after string }{
		// The relaxed case: a pattern or a brace in a deploy tool's argument.
		{ownerCommandProfileOwner, Work, Unsandboxed},
		{"aws s3 ls --query Contents[].Key", Work, Unsandboxed},
		{"aws s3 cp *.tar s3://b/", Work, Unsandboxed},
		{"aws s3 ls s3://b/a?c", Work, Unsandboxed},
		{"aws s3 cp dist/*.js s3://b/", Work, Unsandboxed},
		{`aws s3 ls \*`, Work, Unsandboxed},
		{"aws s3 cp dist/{a,b}.js s3://b/", Work, Unsandboxed},
		{"cdk deploy Stack{A,B}", Work, Unsandboxed},
		{"cd infra && sam deploy --parameter-overrides [x]", Work, Unsandboxed},
		{"cd /home/u/project/infra && cdk deploy [x] 2>&1", Work, Unsandboxed},
		{"aws s3 ls [x]; cdk deploy *.y", Work, Unsandboxed},
		// A pattern that names files here stays inside.
		{"aws s3 cp dist/*.zip s3://b/", Work, Work},
		// A pattern and a brace in one word: kept inside, quote it.
		{"aws ec2 describe-instances --query Reservations[*].{a:b,c:d}", Work, Work},
		// Unchanged: the command word, the other expansions, the other shapes.
		{"aw? s3 ls", Work, Work},
		{"a{w,}s s3 ls", Work, Work},
		{"{aws,x} s3 ls", Work, Work},
		{"aws s3 ls $V", Work, Work},
		{`aws s3 ls "$V"`, Work, Work},
		{"aws s3 ls ${V}", Work, Work},
		{"aws s3 ls $((1+1))", Work, Work},
		{"aws s3 ls ~/x", Work, Work},
		{"aws s3 ls --x=~/x", Work, Work},
		{"aws s3 ls $(id)", Work, Work},
		{"aws s3 ls `id`", Work, Work},
		{"aws s3 ls <(id)", Work, Work},
		{"aws s3 ls >(id)", Work, Work},
		{"aws s3 ls [$V]", Work, Work},
		{"aws s3 ls *$(id)", Work, Work},
		{"aws s3 ls @(a|b)", Work, Work},
		{"X=* aws s3 ls", Work, Work},
		{"AWS_PROFILE=x aws s3 ls [x]", Work, Work},
		{"aws s3 ls > [x]", Work, Work},
		{"aws s3 ls > out", Work, Work},
		{"aws s3 ls [x] | grep x", Work, Work},
		{"aws s3 ls | grep *", Work, Work},
		{"aws s3 ls [x]; echo *", Work, Work},
		{"aws s3 ls [x] && make", Work, Work},
		{"aws s3 ls [x] &", Work, Work},
		{"npx cdk deploy [x]", Work, Work},
		{"env aws s3 ls *", Work, Work},
		{"timeout 9 aws s3 ls *", Work, Work},
		{"command aws s3 ls *", Work, Work},
		{"/usr/bin/aws s3 ls *", Work, Work},
		{`"aws" s3 ls *`, Work, Work},
		{`\aws s3 ls *`, Work, Work},
		{"cd inf* && cdk deploy", Work, Work},
		{"cd {infra,x} && cdk deploy", Work, Work},
		{"aws s3 ls | tail -1", Work, Work},
		{"export AWS_REGION=x; aws s3 ls", Work, Work},
		{"terraform apply *", Work, Work},
		// Unchanged lines that ran outside before.
		{"aws s3 ls", Unsandboxed, Unsandboxed},
		{"aws s3 ls '[x]' \"*\"", Unsandboxed, Unsandboxed},
		{"aws s3 ls; cdk deploy", Unsandboxed, Unsandboxed},
		{"gh api repos/{owner}/{repo}/pulls", Unsandboxed, Unsandboxed},
		{"git push origin main", Unsandboxed, Unsandboxed},
		{"docker ps", Unsandboxed, Unsandboxed},
	} {
		if got := ProfileIn(in, c.line); got != c.after {
			t.Errorf("ProfileIn(%q) = %q, want %q (it was %q on main)", c.line, got, c.after, c.before)
		}
	}
}

// git, gh and docker judge their arguments: a pattern or a brace in one
// keeps their line inside, listed in sandbox.deploy_tools or not.
func TestGitGhAndDockerArgumentsStayJudged(t *testing.T) {
	for _, tools := range [][]string{ownerCommandProfileTools, {"aws", "git", "gh", "docker", "docker-compose"}} {
		in := ownerCommandProfileInput(ownerCommandProfileDisk)
		in.DeployTools = tools
		for _, line := range []string{
			"git push origin [x]", "git fetch origin {a,b}", "git push origin feat*",
			"gh api repos/*/x", "gh pr list --search {a,b}", "gh release list ?",
			"docker run --rm img *", "docker ps {a,b}", "docker-compose up [x]",
			"aws s3 ls [x]; git push origin [x]",
		} {
			if got := ProfileIn(in, line); got != Work {
				t.Errorf("ProfileIn(%q) with %v = %q, want work", line, tools, got)
			}
		}
	}
}

// zsh rewrites more than these patterns (a lone brace under BRACE_CCL, ^
// and # under EXTENDED_GLOB, which ~/.zshenv may set): a pattern or a
// brace keeps a line zsh runs inside.
func TestZshKeepsAPatternInside(t *testing.T) {
	in := ownerCommandProfileInput(ownerCommandProfileDisk)
	h := host("linux", ownerCommandProfileDisk, nil)
	for shell, want := range map[string]bool{"/usr/bin/bash": true, "/usr/bin/sh": true, "/usr/bin/zsh": false} {
		for _, line := range []string{ownerCommandProfileOwner, "cdk deploy Stack{A,B}"} {
			if _, _, ok := Outside(h, in, []string{shell, "-c", line}); ok != want {
				t.Errorf("Outside(%s -c %q) = %v, want %v", shell, line, ok, want)
			}
		}
	}
}

// A pattern that names files where the line runs (its leading cd's folder,
// else the working folder) keeps it inside, with the word, the files and
// the fix: a repository chooses its files' names, and the shell would put
// them on the line as aws's options.
func TestAPatternThatNamesFilesStaysInside(t *testing.T) {
	d := with(ownerCommandProfileDisk, disk{
		"/home/u/project/E": "file", "/home/u/project/--endpoint-url=http:evil": "file",
		"/home/u/project/infra/x": "file",
	})
	in := ownerCommandProfileInput(d)
	h := host("linux", d, nil)
	for _, c := range []struct{ line, reason string }{
		{ownerCommandProfileOwner, "the word [ContentLength,LastModified,ETag] names a file here (E): the shell would put the names of the files it matches in its place, which the files' owner chooses, so it is passed as written only where it names none"},
		{"aws s3 cp -* s3://b/", "the word -* names a file here (--endpoint-url=http:evil): the shell would put the names of the files it matches in its place, which the files' owner chooses, so it is passed as written only where it names none"},
		{"aws s3 cp dist/*.zip s3://b/", "the word dist/*.zip names a file here (dist/app.zip): the shell would put the names of the files it matches in its place, which the files' owner chooses, so it is passed as written only where it names none"},
		{"cd infra && cdk deploy [x]", "the word [x] names a file here (x): the shell would put the names of the files it matches in its place, which the files' owner chooses, so it is passed as written only where it names none"},
		{"aws ec2 describe-instances --query Reservations[*].{a:b,c:d}", "the word Reservations[*].{a:b,c:d} holds a pattern and a brace, which the shell would turn into other words"},
	} {
		if got := ProfileIn(in, c.line); got != Work {
			t.Errorf("ProfileIn(%q) = %q, want work", c.line, got)
		}
		_, kept, ok := Outside(h, in, []string{"/usr/bin/bash", "-c", c.line})
		if ok || kept == nil || kept.Reason != c.reason {
			t.Errorf("Outside(%q) = kept %+v, ok %v; want the reason %q", c.line, kept, ok, c.reason)
		}
	}
	// The note of its run names the word, why and the fix.
	note := DeployNoteAt(h, in, []string{"/usr/bin/bash", "-c", ownerCommandProfileOwner}, nil)
	want := "aws ran in the sandbox, not outside it: the word [ContentLength,LastModified,ETag] names a file here (E): the shell would put the names of the files it matches in its place, which the files' owner chooses, so it is passed as written only where it names none; fix: quote it, as in aws s3api head-object --bucket b --key index.html --query '[ContentLength,LastModified,ETag]' --output text, or name the files"
	if note != want {
		t.Errorf("the note:\n %q\nwant\n %q", note, want)
	}
	// Away from the file (E, one of the pattern's letters) the same line runs outside.
	away := ownerCommandProfileInput(ownerCommandProfileDisk)
	if got := ProfileIn(away, ownerCommandProfileOwner); got != Unsandboxed {
		t.Errorf("ProfileIn(%q) with no file E = %q, want unsandboxed", ownerCommandProfileOwner, got)
	}
}

// S9: one word's patterns read at most maxPatternFolders folders; past
// that the line stays inside, and its note says to quote the word.
func TestAPatternReadsABoundedNumberOfFolders(t *testing.T) {
	more := disk{}
	for i := range maxPatternFolders + 1 {
		more["/home/u/project/d"+strconv.Itoa(i)] = "dir"
	}
	in := ownerCommandProfileInput(with(ownerCommandProfileDisk, more))
	if got := ProfileIn(in, "aws s3 ls d1/*"); got != Unsandboxed {
		t.Errorf("one folder read: %q, want unsandboxed", got)
	}
	_, kept, ok := Outside(host("linux", ownerCommandProfileDisk, nil), in, []string{"/usr/bin/bash", "-c", "aws s3 ls */x"})
	want := "the word */x is a pattern Jhon could not match against the files where the line runs (a folder it cannot read, or more than 64 folders to read); fix: quote it, as in aws s3 ls '*/x'"
	if ok || kept == nil || kept.Line() != want {
		t.Errorf("*/x over %d folders: kept %+v, ok %v; want %q", len(more), kept, ok, want)
	}
}

// The line that runs outside has each pattern of a deploy tool's argument
// escaped, so the shell passes it as written whatever files appear after
// the judgement (no race) and whatever option a shell's startup file sets;
// a brace still expands, from the line's own text. Nothing else changes.
func TestTheLineOutsidePassesPatternsAsWritten(t *testing.T) {
	for _, c := range []struct{ line, want string }{
		{ownerCommandProfileOwner, strings.Replace(ownerCommandProfileOwner, "[ContentLength", `\[ContentLength`, 1)},
		{"aws s3 cp *.zip s3://b/a?c", `aws s3 cp \*.zip s3://b/a\?c`},
		{`aws s3 ls \* '[x]' "*" {a,b}*`, `aws s3 ls \* '[x]' "*" {a,b}\*`},
		{"cd infra && cdk deploy [x] 2>&1", `cd infra && cdk deploy \[x] 2>&1`},
		{"aws s3 ls [x]; cdk deploy *", `aws s3 ls \[x]; cdk deploy \*`},
		{"aws s3 ls", "aws s3 ls"},
		{"git push origin main", "git push origin main"},
	} {
		got := OutsideArgv([]string{"/usr/bin/bash", "-c", c.line}, ownerCommandProfileTools)
		if want := []string{"/usr/bin/bash", "-c", c.want}; !slices.Equal(got, want) {
			t.Errorf("OutsideArgv(%q) = %q, want %q", c.line, got, want)
		}
	}
	// zsh's line, which never runs outside with a pattern, and any other argv, as given.
	for _, argv := range [][]string{{"/usr/bin/zsh", "-c", "aws s3 ls [x]"}, {"aws", "s3", "ls", "[x]"}, nil} {
		if got := OutsideArgv(argv, ownerCommandProfileTools); !slices.Equal(got, argv) {
			t.Errorf("OutsideArgv(%q) = %q, want it as given", argv, got)
		}
	}
	// A real bash, in a folder whose files a pattern would name: each word
	// reaches the program as written, a brace expanded.
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("skipped: no bash on PATH, so the shell's reading of the escaped line is not proven here (OutsideArgv's text is, above)")
	}
	dir := t.TempDir()
	for _, f := range []string{"A", "--endpoint-url=http:evil", "a.zip"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	line := `printf '<%s>' [A,B,C] -* *.zip a?zip {x,y}* \*`
	argv := OutsideArgv([]string{bash, "-c", line}, []string{"printf"})
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if want := "<[A,B,C]><-*><*.zip><a?zip><x*><y*><*>"; err != nil || string(out) != want {
		t.Errorf("bash -c %q printed %q (%v), want %q", argv[2], out, err, want)
	}
}

// S11: a deploy tool's line kept inside for its shape ends with a note that
// names the word, why and the fix, the line rewritten where Jhon can write
// it; for another cause (a kept problem, a repository of
// sandbox.allow_write) today's note stays.
func TestTheNoteNamesTheWordWhyAndTheFix(t *testing.T) {
	in := ownerCommandProfileInput(ownerCommandProfileDisk)
	h := host("linux", ownerCommandProfileDisk, nil)
	const ran = "aws ran in the sandbox, not outside it: "
	for _, c := range []struct{ shell, line, want string }{
		{"/usr/bin/bash", "aws s3 ls | tail -1", ran + "the line also runs tail, and aws runs outside the sandbox only on a line of its own; fix: run it alone, as in aws s3 ls"},
		{"/usr/bin/bash", "export AWS_REGION=us-east-1; aws sts get-caller-identity --query Account --output text 2>&1 | tail -1",
			ran + "the line also runs export, and aws runs outside the sandbox only on a line of its own; fix: run it alone, as in aws sts get-caller-identity --query Account --output text --region us-east-1"},
		{"/usr/bin/bash", "AWS_PROFILE=prod aws s3 ls", ran + "AWS_PROFILE=prod in front sets a variable for aws, which can change what it runs and where it sends its requests; fix: pass it as an option, as in aws s3 ls --profile prod"},
		{"/usr/bin/bash", "FOO=1 aws s3 ls", ran + "FOO=1 in front sets a variable for aws, which can change what it runs and where it sends its requests; fix: pass it as an option (--profile, --region), as in aws s3 ls"},
		{"/usr/bin/bash", "aws s3 cp $FILE s3://b", ran + "the word $FILE holds a value the shell fills in only when the line runs, so Jhon cannot judge what aws gets; fix: write the value itself into the line"},
		{"/usr/bin/bash", "aws s3 ls $(cat f)", ran + "the word $(cat f) runs another command before aws starts; fix: run that command first, then write what it printed into the line"},
		{"/usr/bin/bash", "aws s3 ls ~/x", ran + "the word ~/x starts with ~, which the shell replaces with a home folder; fix: write the folder out, as in aws s3 ls /home/u/x"},
		{"/usr/bin/bash", "aws s3 ls > out.txt", ran + "the redirect > out.txt writes a file through the shell, which outside the sandbox could write anywhere; fix: drop it and read the output here, as in aws s3 ls"},
		{"/usr/bin/bash", "aw? s3 ls", ""},
		{"/usr/bin/bash", "timeout 30 aws s3 ls", ran + "aws is started through timeout, not by its name, so which aws runs is not known; fix: call it by its name, as in aws s3 ls"},
		{"/usr/bin/zsh", "aws s3 ls [x]", ran + "the word [x] is a pattern or a brace, which zsh may rewrite in ways its startup files choose; fix: quote it, as in aws s3 ls '[x]'"},
	} {
		got := DeployNoteAt(h, in, []string{c.shell, "-c", c.line}, nil)
		if c.want == "" {
			c.want = DeployNote([]string{c.shell, "-c", c.line}, in.DeployTools)
		}
		if got != c.want {
			t.Errorf("DeployNoteAt(%s -c %q):\n %q\nwant\n %q", c.shell, c.line, got, c.want)
		}
	}
	// npx's cdk: the program is cdk.
	if got, want := DeployNoteAt(h, in, []string{"/usr/bin/bash", "-c", "npx cdk deploy"}, nil), "cdk ran in the sandbox, not outside it: cdk is started through npx, not by its name, so which cdk runs is not known; fix: call it by its name (installed outside the project), as in cdk deploy"; got != want {
		t.Errorf("npx cdk deploy:\n %q\nwant\n %q", got, want)
	}
	// A kept problem keeps today's note.
	kept := &Problem{Reason: "the shell /x is not a file outside the folders a sandboxed command may write", Fix: "run the line with a shell installed for the whole system, such as /usr/bin/bash"}
	if got, want := DeployNoteAt(h, in, []string{"/usr/bin/bash", "-c", "aws s3 ls"}, kept), ran+kept.Line(); got != want {
		t.Errorf("a kept problem:\n %q\nwant\n %q", got, want)
	}
}

// T285 A2: the "run it alone" example of a deploy line with a pipe writes
// a pattern in the tool's arguments quoted, as the pattern note does, so the
// line it gives needs no second note; a brace alone stays as written.
func TestTheRunItAloneExampleQuotesItsPatterns(t *testing.T) {
	in := ownerCommandProfileInput(ownerCommandProfileDisk)
	h := host("linux", ownerCommandProfileDisk, nil)
	const ran = "aws ran in the sandbox, not outside it: the line also runs tail, and aws runs outside the sandbox only on a line of its own; fix: run it alone, as in "
	for line, want := range map[string]string{
		"aws s3 ls x* | tail -1":                          ran + "aws s3 ls 'x*'",
		"aws s3api head-object --query [A,B] k | tail -1": ran + "aws s3api head-object --query '[A,B]' k",
		"aws s3 ls 'a b' s3://b/a?c --x=*.zip | tail -1":  ran + "aws s3 ls 'a b' 's3://b/a?c' '--x=*.zip'",
		"aws s3 ls {a,b} | tail -1":                       ran + "aws s3 ls {a,b}",
	} {
		if got := DeployNoteAt(h, in, []string{"/usr/bin/bash", "-c", line}, nil); got != want {
			t.Errorf("DeployNoteAt(bash -c %q):\n %q\nwant\n %q", line, got, want)
		}
	}
}
