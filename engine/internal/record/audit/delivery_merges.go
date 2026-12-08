package audit

import (
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"slices"
	"strings"
)

// defaultBranches are read as the default branch when a command switches to one before merging.
var defaultBranches = []string{"main", "master"}

var remotePrefix = lazyregexp.New(`^(?:origin|upstream)/`)

// MergesToDefault is whether a command line merges into the default branch:
// `gh pr merge`, a `git merge` of another branch after `git checkout` or
// `git switch` to `main` or `master` earlier in the same line, or a `git
// fetch` whose refspec moves the default branch to another one (`git fetch
// . fix/x:main`, a fast-forward, T220 S3). A merge of the default branch
// into the current one, or a fetch of it into itself (`git fetch origin
// main:main`), syncs a branch; `git merge-base` merges nothing.
func MergesToDefault(command string) bool {
	onDefault := false
	for _, x := range codeless(plain(command)) {
		if x.Program == "gh" && len(x.Args) > 1 && x.Args[0] == "pr" && x.Args[1] == "merge" {
			return true
		}
		if x.Program != "git" {
			continue
		}
		var operands []string
		for _, a := range x.Args[indexOf(x.Args, x.Sub)+1:] {
			if !strings.HasPrefix(a, "-") {
				operands = append(operands, a)
			}
		}
		switch {
		case x.Sub == "checkout" || x.Sub == "switch":
			onDefault = slices.ContainsFunc(operands, func(a string) bool { return slices.Contains(defaultBranches, a) })
		case x.Sub == "merge" && onDefault && slices.ContainsFunc(operands, func(a string) bool {
			return !slices.Contains(defaultBranches, remotePrefix.ReplaceAllString(a, ""))
		}):
			return true
		case x.Sub == "fetch" && len(operands) > 1 && !slices.Contains(x.Args, "--dry-run") && slices.ContainsFunc(operands[1:], fetchesIntoDefault):
			return true
		}
	}
	return false
}

// fetchesIntoDefault is whether a fetch refspec moves the default branch to
// another branch: its destination is `main` or `master`, its source is not.
func fetchesIntoDefault(spec string) bool {
	src, dest, ok := strings.Cut(strings.TrimPrefix(spec, "+"), ":")
	branch := func(ref string) string {
		return remotePrefix.ReplaceAllString(strings.TrimPrefix(ref, "refs/heads/"), "")
	}
	return ok && src != "" && slices.Contains(defaultBranches, branch(dest)) && !slices.Contains(defaultBranches, branch(src))
}

// pushesDefault is whether a git push updates the default branch: a refspec
// whose destination is it, or no refspec while on it.
func pushesDefault(x Invocation, onDefault bool) bool {
	var operands []string
	for _, a := range x.Args[indexOf(x.Args, x.Sub)+1:] {
		if !strings.HasPrefix(a, "-") {
			operands = append(operands, a)
		}
	}
	if len(operands) < 2 {
		return onDefault
	}
	for _, spec := range operands[1:] {
		dest := strings.TrimPrefix(spec, "+")
		if _, after, ok := strings.Cut(dest, ":"); ok {
			dest = after
		}
		if slices.Contains(defaultBranches, strings.TrimPrefix(dest, "refs/heads/")) {
			return true
		}
	}
	return false
}

var (
	deployName  = lazyregexp.New(ci(`deploy`))
	deployFlows = []string{"serverless", "sls", "fly", "flyctl"}
)

// infraDeploy is whether x is an infrastructure deploy, whose artifact is the commit it deploys from.
func infraDeploy(x Invocation) bool {
	ws := append([]string{x.Program}, x.Args...)
	cdk := slices.Contains(ws, "cdk") || slices.Contains(ws, "aws-cdk")
	return (cdk && slices.Contains(ws, "deploy")) || ((x.Program == "terraform" || x.Program == "tofu") && x.Sub == "apply")
}

// InfraDeploy is whether a command line runs an infrastructure deploy: `cdk
// deploy`, `terraform apply`, `tofu apply`.
func InfraDeploy(line string) bool {
	return slices.ContainsFunc(codeless(plain(line)), infraDeploy)
}

// Publishes is whether command runs `jhon publish`, which refuses to push
// anything but the release `jhon sync` built and tested from HEAD.
func Publishes(command string) bool {
	return slices.ContainsFunc(codeless(plain(command)), func(x Invocation) bool { return x.Program == "jhon" && x.Sub == "publish" })
}
