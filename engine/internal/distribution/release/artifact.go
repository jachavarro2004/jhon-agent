package release

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/render"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
)

// The release artifact (T3): the two halves `jhon sync` composes, apart, so
// an end user installs a release with no checkout and no toolchain.
//
// Pack builds, from the committed HEAD of a checkout, what a synced release
// directory holds (the archived HEAD and build/jhon stamped with the
// version) into two artifacts (T233 S10), each with a sha256sum-compatible
// .sha256 and its SBOM (sbom.go) beside it: the core,
// jhon-<version>-linux-<arch>.tar.gz, all of it but shell/, and the shell,
// jhon-shell-<version>.tar.gz, the one folder shell/; a commit with no
// shell/ is refused before the build (S17). InstallArtifact verifies a core,
// unpacks it into releases/<commit> (the commit its binary carries: the one
// naming scheme, which the renderer and publish read) with the shell of its
// version beside it, when the core's owner owns it (S16), as its shell/, and
// activates it as sync does.

// VersionPattern is what a packed version may be: it names the artifact.
var VersionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]*$`)

var commitID = regexp.MustCompile(`^[0-9a-f]{40}$`)

// ArtifactName is the artifact of version for arch.
func ArtifactName(version, arch string) string {
	return fmt.Sprintf("jhon-%s-linux-%s.tar.gz", version, arch)
}

// ShellArtifactName is the shell artifact of version, for every arch.
func ShellArtifactName(version string) string { return fmt.Sprintf("jhon-shell-%s.tar.gz", version) }

// HasShell is whether the release directory release has its jhon-shell:
// a shell/package.json, the file doctor and `jhon start pi` read and
// without which the install step fetches the shell (T233 S25, S29).
func HasShell(release string) bool { return IsFile(filepath.Join(release, ShellPackage)) }

// Pack is `jhon release pack`: the artifacts of the source's committed HEAD,
// at ver (DevVersion when empty), in outDir (ArtifactsDir when empty: never
// the checkout, which the next pack needs clean), its Go tests passed. A
// HEAD with no shell/ folder is refused before the build, nothing packed
// (T233 S17). It writes nothing under the share directory.
func Pack(r Roots, o *Out, ver, outDir string) int {
	if code, ok := r.NeedRepo(o, "release pack"); !ok {
		return code
	}
	if dirty(r.Source, false) {
		return o.Die("working tree is dirty; commit first (pack builds the committed HEAD)")
	}
	commit, ok := git(r.Source, false, "rev-parse", "--verify", "HEAD")
	if !ok {
		return o.Die("cannot resolve HEAD in " + r.Source)
	}
	epoch, ok := commitTime(r.Source, commit)
	if !ok {
		return o.Die("cannot read the commit time of " + commit)
	}
	if ver == "" {
		ver = DevVersion(commit)
	}
	arch, ok := goCmd(r.Source, "env", "GOARCH")
	if !ok {
		return o.Die("go env GOARCH failed: " + arch)
	}
	stage, err := os.MkdirTemp("", "jhon-pack-")
	if err != nil {
		return o.Die("cannot create a staging directory: " + err.Error())
	}
	defer os.RemoveAll(stage)
	if !archive(r.Source, commit, stage) {
		return o.Die(fmt.Sprintf("git archive of %s failed; nothing was packed", commit))
	}
	if fi, err := os.Lstat(filepath.Join(stage, "shell")); err != nil || !fi.IsDir() {
		return o.Die(fmt.Sprintf("release %s has no shell/ folder, which jhon-shell is packed from; nothing was packed", commit))
	}
	if out, ok := buildBinary(stage, r.Source, commit, ver); !ok {
		fmt.Fprintf(o.E, "%s\n", out)
		return o.Die(fmt.Sprintf("release %s failed to build %s; nothing was packed", commit, Binary))
	}
	if out, ok := SourceChecks(stage, r.Source, commit); !ok {
		fmt.Fprintf(o.E, "%s\n", out)
		return o.Die(fmt.Sprintf("release %s failed its Go tests or validation; nothing was packed", commit))
	}
	if outDir == "" {
		outDir = ArtifactsDir()
	}
	if err := os.MkdirAll(outDir, 0o777); err != nil {
		return o.Die("cannot create " + outDir + ": " + err.Error())
	}
	// The shell is its own artifact (T233 S10): its folder leaves the
	// core's tree for one of its own, packed as shell/.
	shellStage, err := os.MkdirTemp("", "jhon-pack-shell-")
	if err != nil {
		return o.Die("cannot create a staging directory: " + err.Error())
	}
	defer os.RemoveAll(shellStage)
	if err := os.Rename(filepath.Join(stage, "shell"), filepath.Join(shellStage, "shell")); err != nil {
		return o.Die("cannot set the shell apart: " + err.Error())
	}
	info, err := buildinfo.ReadFile(filepath.Join(stage, Binary))
	if err != nil {
		return o.Die("cannot read the build info of " + Binary + ": " + err.Error())
	}
	lock, err := os.ReadFile(filepath.Join(shellStage, shellLock))
	if errors.Is(err, fs.ErrNotExist) {
		lock, err = nil, nil
	}
	if err != nil {
		return o.Die("cannot read " + shellLock + ": " + err.Error())
	}
	core, err := writeArtifact(stage, filepath.Join(outDir, ArtifactName(ver, arch)), SBOMName(ver, arch), "jhon", sbomHalf{goInfo: info}, ver, epoch)
	if err != nil {
		return o.Die(err.Error())
	}
	shell, err := writeArtifact(shellStage, filepath.Join(outDir, ShellArtifactName(ver)), shellSBOMName(ver), "jhon-shell", sbomHalf{npmLock: lock}, ver, epoch)
	if err != nil {
		for _, p := range core {
			os.Remove(p)
		}
		return o.Die(err.Error())
	}
	for _, p := range append(core, shell...) {
		o.OK(Tilde(p))
	}
	return 0
}

// sbomHalf is what an artifact's SBOM lists below its root package: the Go
// half, from the binary's build info, or the npm half, from the shell's
// package-lock.json; each is left out when nil.
type sbomHalf struct {
	goInfo  *debug.BuildInfo
	npmLock []byte
}

// writeArtifact packs dir into the tarball dst with a sha256sum-compatible
// .sha256 and the SBOM named bom beside it (sbom: its root package root,
// then half), and returns the three files. On an error it leaves none of
// them.
func writeArtifact(dir, dst, bom, root string, half sbomHalf, ver string, epoch time.Time) ([]string, error) {
	dst, _ = filepath.Abs(dst)
	if err := tarball(dir, dst, epoch); err != nil {
		return nil, fmt.Errorf("cannot write %s: %v", dst, err)
	}
	sum, err := sha256File(dst)
	if err == nil {
		err = os.WriteFile(dst+".sha256", []byte(sum+"  "+filepath.Base(dst)+"\n"), 0o644)
	}
	if err != nil {
		os.Remove(dst)
		return nil, fmt.Errorf("cannot write %s.sha256: %v", dst, err)
	}
	bomPath := filepath.Join(filepath.Dir(dst), bom)
	b, err := sbom(root, half.goInfo, half.npmLock, filepath.Base(dst), ver, sum, epoch)
	if err == nil {
		err = os.WriteFile(bomPath, b, 0o644)
	}
	if err != nil {
		os.Remove(dst)
		os.Remove(dst + ".sha256")
		return nil, fmt.Errorf("cannot write %s: %v", bomPath, err)
	}
	return []string{dst, dst + ".sha256", bomPath}, nil
}

// ArtifactsDir is where pack writes without --out: under the user's cache.
func ArtifactsDir() string { return filepath.Join(cacheDir(), "jhon", "artifacts") }

// commitTime is the committer time of commit: every timestamp in the
// artifact, so the same commit packs to the same bytes (T52).
func commitTime(source, commit string) (time.Time, bool) {
	out, ok := git(source, true, "log", "-1", "--format=%ct", commit)
	sec, err := strconv.ParseInt(out, 10, 64)
	if !ok || err != nil {
		return time.Time{}, false
	}
	return time.Unix(sec, 0).UTC(), true
}

// tarball writes dir's entries, relative to it, into the gzipped tar dst,
// through a file beside it renamed into place. It is reproducible (T52):
// entries sorted by name, every mtime the given one, owned by 0:0 with no
// user or group names, modes 0755 or 0644 (0777 for a symlink), GNU
// headers with no PAX records, and a gzip header with no name or mtime.
func tarball(dir, dst string, mtime time.Time) error {
	tmp := fmt.Sprintf("%s.%d.tmp", dst, os.Getpid())
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	err = writeTarball(dir, f, mtime)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func writeTarball(dir string, w io.Writer, mtime time.Time) error {
	zw, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(zw)
	// WalkDir visits each directory's entries in lexical order.
	err = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		h := &tar.Header{Name: filepath.ToSlash(rel), ModTime: mtime.Truncate(time.Second), Format: tar.FormatGNU}
		switch {
		case d.IsDir():
			h.Typeflag, h.Name, h.Mode = tar.TypeDir, h.Name+"/", 0o755
		case info.Mode()&os.ModeSymlink != 0:
			if h.Linkname, err = os.Readlink(p); err != nil {
				return err
			}
			h.Typeflag, h.Mode = tar.TypeSymlink, 0o777
		case info.Mode().IsRegular():
			h.Typeflag, h.Mode, h.Size = tar.TypeReg, 0o644, info.Size()
			if info.Mode()&0o111 != 0 {
				h.Mode = 0o755
			}
		default:
			return fmt.Errorf("%s: not a file, directory or symlink", rel)
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			return nil
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		defer src.Close()
		_, err = io.Copy(tw, src)
		return err
	})
	if err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return zw.Close()
}

func sha256File(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return sha256Of(f)
}

// sha256Of is the sha256 of what r holds, in hex.
func sha256Of(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// InstallArtifact is `jhon release install <artifact>`: verify the artifact
// against the .sha256 beside it, unpack it into releases/<commit> unless
// that release exists (re-stamped from the artifact when its binary reports
// another version, as a synced dev build of the same commit does), and activate it as sync does (the renderer's
// preflight, current, the runtime projections). The shell artifact of the
// version the artifact's binary reports, jhon-shell-<version>.tar.gz, when
// it lies beside it, is opened once without waiting, a link refused, and
// refused unless the artifact's owner owns the open file and it is a
// regular file (T233 S16, S33); verified the same
// way and unpacked apart from that open file, refused unless its
// shell/package.json is stamped that version, and placed as the release's
// shell/ before the release is activated (T233 S11, S12); with none the core is installed alone. A failed check or unpack
// changes nothing; earlier releases stay for a rollback.
func InstallArtifact(r Roots, o *Out, artifact string) (code int) {
	if !r.beginTrackedAttempt(o) {
		return 1
	}
	defer r.endTrackedAttempt(o, &code)
	name := filepath.Base(artifact)
	if why := verify(artifact, nil); why != "" {
		return o.Die(why + "; nothing was changed")
	}
	releases := filepath.Join(r.Share, "releases")
	if t := r.transaction; t != nil {
		if _, err := os.Lstat(releases); os.IsNotExist(err) {
			// The same absent-path backup used for projections removes
			// only empty directories, not unrelated files created in them.
			t.dirs, err = saveTargets([]render.RecoveryTarget{{Path: releases}})
			if err != nil {
				return o.Die("cannot save the releases directory: " + err.Error())
			}
		}
	}
	if err := os.MkdirAll(releases, 0o777); err != nil {
		return o.Die("cannot create " + releases + ": " + err.Error())
	}
	tmp := filepath.Join(releases, fmt.Sprintf(".unpacking-%d", os.Getpid()))
	if why := unpack(o, artifact, nil, tmp); why != "" {
		return o.Die(why + "; nothing was changed")
	}
	commit, ver := stamp(tmp)
	if !commitID.MatchString(commit) {
		os.RemoveAll(tmp)
		return o.Die(name + " holds no " + Binary + " stamped with its commit; nothing was changed")
	}
	// Only the shell/ folder of the shell artifact is taken: whatever else
	// it holds stays in its own unpacking folder, removed with it.
	shell := ""
	if s := filepath.Join(filepath.Dir(artifact), ShellArtifactName(ver)); Exists(s) {
		unpacked := filepath.Join(releases, fmt.Sprintf(".unpacking-shell-%d", os.Getpid()))
		defer os.RemoveAll(unpacked)
		var why string
		if shell, why = unpackShell(o, artifact, s, unpacked, ver); why != "" {
			os.RemoveAll(tmp)
			return o.Die(why + "; nothing was changed")
		}
	}
	release := filepath.Join(releases, commit)
	built := false
	var held []kept
	if IsDir(release) {
		staged, err := stageRestamp(tmp, release, ver, shell)
		if err == nil {
			held, err = replaceKeeping(staged)
		}
		os.RemoveAll(tmp)
		if err != nil {
			return o.Die("cannot re-stamp " + release + ": " + err.Error())
		}
	} else {
		var staged [][2]string
		if shell != "" {
			staged = [][2]string{{shell, filepath.Join(tmp, "shell")}}
		}
		if err := replaceAll(staged); err != nil {
			os.RemoveAll(tmp)
			return o.Die("cannot place the shell in " + tmp + ": " + err.Error() + "; nothing was changed")
		}
		if err := os.Rename(tmp, release); err != nil {
			os.RemoveAll(tmp)
			return o.Die("cannot place the release at " + release + ": " + err.Error())
		}
		built = true
	}
	report := r.recoveryReporter(o)
	restorePair := func(report recoveryReporter) {
		if err := putBack(held, nil); err != nil {
			report(release, err)
		}
	}
	var placed os.FileInfo
	if r.transaction != nil && len(held) > 0 {
		var err error
		placed, err = os.Stat(release)
		if err != nil {
			restorePair(report)
			return o.Die("cannot identify " + release + ": " + err.Error())
		}
	}
	if code, ok := activate(r, o, commit, release, built, false, nil); !ok {
		if t := r.transaction; t == nil || !t.preserveRelease {
			restorePair(report)
		}
		return code
	}
	if placed != nil {
		r.transaction.settlePair = func(success bool, report recoveryReporter) {
			if err := expectRelease(release, placed); err != nil {
				report(release, err)
				return
			}
			if !success {
				restorePair(report)
				return
			}
			discardKept(held)
			for _, k := range held {
				if k.old != "" {
					if _, err := os.Lstat(k.old); !os.IsNotExist(err) {
						report(k.old, errors.New("could not discard retained backup"))
					}
				}
			}
		}
	} else {
		discardKept(held)
	}
	if t := r.transaction; t != nil {
		var paths []string
		if built {
			paths = append(paths, release)
		}
		for _, k := range held {
			paths = append(paths, k.target)
			if k.old != "" {
				paths = append(paths, k.old)
			}
		}
		for _, path := range paths {
			if err := t.retain(path); err != nil {
				t.preserveRelease = true
				report(path, err)
				return o.Die("cannot retain activation state for " + path)
			}
		}
	}
	sessions(o)
	_, active := stamp(release)
	fmt.Fprintf(o.W, "\nactivated jhon %s from %s\n", active, name)
	return 0
}

// unpackShell opens the shell artifact s once, without waiting (a FIFO
// does not block it) and a link not followed but refused (T233 S33); when
// core is given, refuses it unless the owner of core owns the open file
// (S16), or its entry when the open is denied (S41); refuses an open file
// that is not a regular file; verifies it
// against the .sha256 beside s, unpacks the same open file apart into dir
// (made anew) and returns dir's shell/, refused unless it is a folder whose
// package.json is stamped ver, the core's (S3, S11): why says what failed,
// "" when it is the shell of ver. Both the shell artifact beside a core
// (InstallArtifact) and the one a release's binary fetched (PlaceShell, no
// core) are judged here.
func unpackShell(o *Out, core, s, dir, ver string) (shell, why string) {
	shell = filepath.Join(dir, "shell")
	notOwned := Tilde(s) + " does not belong to the owner of " + Tilde(core) + ": another user may have put it there; remove it to install the core alone, or install the pair from a folder of your own"
	f, err := os.OpenFile(s, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return shell, Tilde(s) + " is a link: put the file itself beside the core artifact"
	}
	if err != nil {
		// A file the core's owner may not open is judged by its entry's
		// owner, so another user's gets the owner refusal (S41).
		if core != "" && errors.Is(err, fs.ErrPermission) {
			if fi, lerr := os.Lstat(s); lerr == nil && !sameOwner(core, fi) {
				return shell, notOwned
			}
		}
		return shell, "cannot read " + Tilde(s) + ": " + err.Error()
	}
	defer f.Close()
	fi, err := f.Stat()
	if core != "" && (err != nil || !sameOwner(core, fi)) {
		return shell, notOwned
	}
	if err != nil {
		return shell, "cannot read " + Tilde(s) + ": " + err.Error()
	}
	if !fi.Mode().IsRegular() {
		return shell, Tilde(s) + " is not a regular file: put the file itself beside the core artifact"
	}
	why = verify(s, f)
	if why == "" {
		why = unpack(o, s, f, dir)
	}
	if fi, err := os.Lstat(shell); why == "" && (err != nil || !fi.IsDir()) {
		why = filepath.Base(s) + " holds no shell/ folder"
	}
	if why == "" {
		var pkg struct{ Version string }
		b, err := os.ReadFile(filepath.Join(dir, ShellPackage))
		if err == nil {
			err = json.Unmarshal(b, &pkg)
		}
		switch {
		case err != nil:
			why = filepath.Base(s) + " holds no readable " + ShellPackage + ": " + err.Error()
		case pkg.Version != ver:
			why = fmt.Sprintf("%s holds jhon-shell %s, not the core's %s (a mismatched pair never runs)", filepath.Base(s), pkg.Version, ver)
		}
	}
	return shell, why
}

// PlaceShell makes the shell artifact s, verified against the .sha256
// beside it and stamped ver (unpackShell), the shell/ of release, an
// installed release directory with none (T233 S25): unpacked apart beside
// the release, then renamed into it (replaceAll). Nothing of it is left
// when it fails, and the release is as it was.
func PlaceShell(o *Out, release, s, ver string) error {
	unpacked := filepath.Join(filepath.Dir(release), fmt.Sprintf(".unpacking-shell-%d", os.Getpid()))
	defer os.RemoveAll(unpacked)
	shell, why := unpackShell(o, "", s, unpacked, ver)
	if why != "" {
		return errors.New(why)
	}
	return replaceAll([][2]string{{shell, filepath.Join(release, "shell")}})
}

// restamp makes the existing release's pair the artifact's (T233 S12): its
// build/jhon is replaced by the unpacked artifact's when it is not stamped
// ver; its shell/ by shell, the shell artifact's unpacked shell/, when there
// is one, or else, when the binary is replaced, stamped ver in place
// (stampShell). The binary and the stamped shell files are written beside
// their targets first, and the shell artifact's is unpacked under
// releases/; then the shell and the binary replace their targets as one
// step (replaceAll, T233 S15): when a replacement fails, what was already
// replaced is put back, so the release's pair is as it was, and a put-back
// that fails is said in the error with where the old one lies.
func restamp(unpacked, release, ver, shell string) error {
	staged, err := stageRestamp(unpacked, release, ver, shell)
	if err != nil {
		return err
	}
	return replaceAll(staged)
}

func stageRestamp(unpacked, release, ver, shell string) ([][2]string, error) {
	_, have := stamp(release)
	dst := filepath.Join(release, Binary)
	bin := ""
	if src := filepath.Join(unpacked, Binary); have != ver && IsFile(src) {
		var err error
		if bin, err = stageFile(src, dst, 0o755); err != nil {
			return nil, err
		}
	}
	var staged [][2]string
	switch {
	case shell != "":
		staged = [][2]string{{shell, filepath.Join(release, "shell")}}
	case bin != "":
		var err error
		if staged, err = stageShellStamp(release, ver); err != nil {
			os.Remove(bin)
			return nil, err
		}
	}
	if bin != "" {
		staged = append(staged, [2]string{bin, dst})
	}
	return staged, nil
}

// sameOwner is whether the user who owns the file core names owns the
// shell artifact shell describes: the open file's (T233 S33), or its
// entry's when it cannot be opened (S41); an owner that cannot be read is
// another.
func sameOwner(core string, shell os.FileInfo) bool {
	cfi, err := os.Stat(core)
	if err != nil {
		return false
	}
	c, cok := owner(cfi)
	s, sok := owner(shell)
	return cok && sok && c == s
}

// owner is the user id that owns the file fi describes, and whether it
// could be read: a variable, as no test can make a file of another user.
var owner = func(fi os.FileInfo) (uint32, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}

// verify is why artifact, read from the open file f when given (T233 S33),
// does not match the sha256 the .sha256 beside it names; "" when it does.
// The .sha256, the core's or the shell's, is read by Jhon's bounded reader
// (T233 S40), a link not followed: what it refuses (a link, a FIFO, a
// directory, a file over boundedfile.ChecksumLimit, one that cannot be
// opened or read) is said in its words; only a file that is not there is
// no checksum.
func verify(artifact string, f *os.File) string {
	sum := artifact + ".sha256"
	b, err := boundedfile.Read(sum, boundedfile.ChecksumLimit, boundedfile.NoFollow)
	if errors.Is(err, boundedfile.ErrNotRead) {
		return err.Error()
	}
	if err != nil {
		return "no checksum beside the artifact: " + Tilde(sum)
	}
	want, _, _ := strings.Cut(strings.TrimSpace(string(b)), " ")
	var got string
	if f == nil {
		got, err = sha256File(artifact)
	} else {
		got, err = sha256Of(f)
	}
	if err != nil {
		return "cannot read " + Tilde(artifact) + ": " + err.Error()
	}
	if !strings.EqualFold(want, got) {
		return "checksum mismatch for " + filepath.Base(artifact)
	}
	return ""
}

// unpack is why the gzipped tar artifact, read from the open file f from
// its start when given (T233 S33), cannot be unpacked into dir, made anew,
// by the system tar (its output to o.E, and dir removed); "" when it is
// unpacked.
func unpack(o *Out, artifact string, f *os.File, dir string) string {
	os.RemoveAll(dir)
	if err := os.Mkdir(dir, 0o777); err != nil {
		return "cannot create " + dir + ": " + err.Error()
	}
	cmd := exec.Command("tar", "-xzf", artifact, "-C", dir)
	if f != nil {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			os.RemoveAll(dir)
			return "cannot read " + Tilde(artifact) + ": " + err.Error()
		}
		cmd = exec.Command("tar", "-xzf", "-", "-C", dir)
		cmd.Stdin = f
	}
	if b, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(o.E, "%s\n", Substituted(b))
		os.RemoveAll(dir)
		return "cannot unpack " + filepath.Base(artifact)
	}
	return ""
}

// stamp is the commit and version the release's binary carries.
func stamp(release string) (commit, ver string) {
	cmd := exec.Command(filepath.Join(release, Binary), "version", "--json")
	// Retained binaries also dispatch ordinary CLI startup. A version
	// lookup must not flush the caller's Engram queue before eligibility.
	cmd.Env = releaseProbeEnv()
	b, err := cmd.Output()
	if err != nil {
		return "", ""
	}
	var v struct{ Version, Commit string }
	if json.Unmarshal(b, &v) != nil {
		return "", ""
	}
	return v.Commit, v.Version
}
