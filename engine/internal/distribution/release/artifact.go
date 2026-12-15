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
	"time"
)

// The release artifact (T3): the two halves `jhon sync` composes, apart, so
// an end user installs a release with no checkout and no toolchain.
//
// Pack builds, from the committed HEAD of a checkout, what a synced release
// directory holds (the archived HEAD and build/jhon stamped with the
// version) into two artifacts (T233 S10), each with a sha256sum-compatible
// .sha256 and its SBOM (sbom.go) beside it: the core,
// jhon-<version>-linux-<arch>.tar.gz, all of it but shell/, and the shell,
// jhon-shell-<version>.tar.gz, the one folder shell/. InstallArtifact
// verifies a core, unpacks it into releases/<commit> (the commit its binary
// carries: the one naming scheme, which the renderer and publish read) with
// the shell of its version beside it as its shell/, and activates it as
// sync does.

// VersionPattern is what a packed version may be: it names the artifact.
var VersionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]*$`)

var commitID = regexp.MustCompile(`^[0-9a-f]{40}$`)

// ArtifactName is the artifact of version for arch.
func ArtifactName(version, arch string) string {
	return fmt.Sprintf("jhon-%s-linux-%s.tar.gz", version, arch)
}

// shellArtifactName is the shell artifact of version, for every arch.
func shellArtifactName(version string) string { return fmt.Sprintf("jhon-shell-%s.tar.gz", version) }

// Pack is `jhon release pack`: the artifacts of the source's committed HEAD,
// at ver (DevVersion when empty), in outDir (ArtifactsDir when empty: never
// the checkout, which the next pack needs clean), its Go tests passed. It
// writes nothing under the share directory.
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
	core, err := writeArtifact(stage, filepath.Join(outDir, ArtifactName(ver, arch)), SBOMName(ver, arch), "jhon", info, nil, ver, epoch)
	if err != nil {
		return o.Die(err.Error())
	}
	shell, err := writeArtifact(shellStage, filepath.Join(outDir, shellArtifactName(ver)), shellSBOMName(ver), "jhon-shell", nil, lock, ver, epoch)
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

// writeArtifact packs dir into the tarball dst with a sha256sum-compatible
// .sha256 and the SBOM bom beside it (sbom: its root package root, its Go
// half from info, its npm half from lock), and returns the three files. On
// an error it leaves none of them.
func writeArtifact(dir, dst, bom, root string, info *debug.BuildInfo, lock []byte, ver string, epoch time.Time) ([]string, error) {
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
	bom = filepath.Join(filepath.Dir(dst), bom)
	b, err := sbom(root, info, lock, filepath.Base(dst), ver, sum, epoch)
	if err == nil {
		err = os.WriteFile(bom, b, 0o644)
	}
	if err != nil {
		os.Remove(dst)
		os.Remove(dst + ".sha256")
		return nil, fmt.Errorf("cannot write %s: %v", bom, err)
	}
	return []string{dst, dst + ".sha256", bom}, nil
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
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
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
// it lies beside it, is verified the same way, unpacked apart, refused
// unless its shell/package.json is stamped that version, and placed as the
// release's shell/ before the release is activated (T233 S11, S12); with
// none the core is installed alone. A failed check or unpack changes
// nothing; earlier releases stay for a rollback.
func InstallArtifact(r Roots, o *Out, artifact string) int {
	name := filepath.Base(artifact)
	if why := verify(artifact); why != "" {
		return o.Die(why + "; nothing was changed")
	}
	releases := filepath.Join(r.Share, "releases")
	if err := os.MkdirAll(releases, 0o777); err != nil {
		return o.Die("cannot create " + releases + ": " + err.Error())
	}
	tmp := filepath.Join(releases, fmt.Sprintf(".unpacking-%d", os.Getpid()))
	if why := unpack(o, artifact, tmp); why != "" {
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
	if s := filepath.Join(filepath.Dir(artifact), shellArtifactName(ver)); Exists(s) {
		unpacked := filepath.Join(releases, fmt.Sprintf(".unpacking-shell-%d", os.Getpid()))
		defer os.RemoveAll(unpacked)
		shell = filepath.Join(unpacked, "shell")
		why := verify(s)
		if why == "" {
			why = unpack(o, s, unpacked)
		}
		if fi, err := os.Lstat(shell); why == "" && (err != nil || !fi.IsDir()) {
			why = filepath.Base(s) + " holds no shell/ folder"
		}
		if why == "" {
			var pkg struct{ Version string }
			b, err := os.ReadFile(filepath.Join(unpacked, shellPackage))
			if err == nil {
				err = json.Unmarshal(b, &pkg)
			}
			switch {
			case err != nil:
				why = filepath.Base(s) + " holds no readable " + shellPackage + ": " + err.Error()
			case pkg.Version != ver:
				why = fmt.Sprintf("%s holds jhon-shell %s, not the core's %s (a mismatched pair never runs)", filepath.Base(s), pkg.Version, ver)
			}
		}
		if why != "" {
			os.RemoveAll(tmp)
			return o.Die(why + "; nothing was changed")
		}
	}
	release := filepath.Join(releases, commit)
	built := false
	if IsDir(release) {
		err := restamp(tmp, release, ver, shell)
		os.RemoveAll(tmp)
		if err != nil {
			return o.Die("cannot re-stamp " + release + ": " + err.Error())
		}
	} else if err := placeShell(shell, tmp); err != nil {
		os.RemoveAll(tmp)
		return o.Die("cannot place the shell in " + tmp + ": " + err.Error() + "; nothing was changed")
	} else if err := os.Rename(tmp, release); err != nil {
		os.RemoveAll(tmp)
		return o.Die("cannot place the release at " + release + ": " + err.Error())
	} else {
		built = true
	}
	if code, ok := activate(r, o, commit, release, built, false); !ok {
		return code
	}
	sessions(o)
	_, active := stamp(release)
	fmt.Fprintf(o.W, "\nactivated jhon %s from %s\n", active, name)
	return 0
}

// restamp makes the existing release's pair the artifact's (T233 S12): its
// build/jhon is replaced by the unpacked artifact's when it is not stamped
// ver; its shell/ by shell, the shell artifact's unpacked shell/, when there
// is one, or else, when the binary is replaced, stamped ver in place
// (stampShell). The binary and the stamped shell files are written beside
// their targets first, and the shell artifact's is unpacked under
// releases/; the shell is renamed into place, then the binary, so a failed
// write leaves the release's pair as it was.
func restamp(unpacked, release, ver, shell string) error {
	_, have := stamp(release)
	dst := filepath.Join(release, Binary)
	bin := ""
	if src := filepath.Join(unpacked, Binary); have != ver && IsFile(src) {
		var err error
		if bin, err = stageFile(src, dst, 0o755); err != nil {
			return err
		}
	}
	switch {
	case shell != "":
		if err := placeShell(shell, release); err != nil {
			os.Remove(bin)
			return err
		}
	case bin != "":
		staged, err := stageShellStamp(release, ver)
		if err == nil {
			err = renameStaged(staged)
		}
		if err != nil {
			os.Remove(bin)
			return err
		}
	}
	if bin == "" {
		return nil
	}
	if err := os.Rename(bin, dst); err != nil {
		os.Remove(bin)
		return err
	}
	return nil
}

// placeShell renames the folder shell, unpacked on release's filesystem,
// into release as its shell/; a shell/ already there is moved aside first
// and removed once the new one is in place (a leftover is harmless), or put
// back when the new one cannot be placed. With no shell there is nothing to
// place.
func placeShell(shell, release string) error {
	if shell == "" {
		return nil
	}
	target := filepath.Join(release, "shell")
	old := fmt.Sprintf("%s.%d.old", target, os.Getpid())
	os.RemoveAll(old)
	if err := os.Rename(target, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(shell, target); err != nil {
		os.Rename(old, target)
		return err
	}
	os.RemoveAll(old)
	return nil
}

// verify is why artifact does not match the sha256 the .sha256 beside it
// names; "" when it does.
func verify(artifact string) string {
	b, err := os.ReadFile(artifact + ".sha256")
	if err != nil {
		return "no checksum beside the artifact: " + Tilde(artifact) + ".sha256"
	}
	want, _, _ := strings.Cut(strings.TrimSpace(string(b)), " ")
	got, err := sha256File(artifact)
	if err != nil {
		return "cannot read " + Tilde(artifact) + ": " + err.Error()
	}
	if !strings.EqualFold(want, got) {
		return "checksum mismatch for " + filepath.Base(artifact)
	}
	return ""
}

// unpack is why the gzipped tar artifact cannot be unpacked into dir, made
// anew, by the system tar (its output to o.E, and dir removed); "" when it
// is unpacked.
func unpack(o *Out, artifact, dir string) string {
	os.RemoveAll(dir)
	if err := os.Mkdir(dir, 0o777); err != nil {
		return "cannot create " + dir + ": " + err.Error()
	}
	if b, err := exec.Command("tar", "-xzf", artifact, "-C", dir).CombinedOutput(); err != nil {
		fmt.Fprintf(o.E, "%s\n", Substituted(b))
		os.RemoveAll(dir)
		return "cannot unpack " + filepath.Base(artifact)
	}
	return ""
}

// stamp is the commit and version the release's binary carries.
func stamp(release string) (commit, ver string) {
	b, err := exec.Command(filepath.Join(release, Binary), "version", "--json").Output()
	if err != nil {
		return "", ""
	}
	var v struct{ Version, Commit string }
	if json.Unmarshal(b, &v) != nil {
		return "", ""
	}
	return v.Commit, v.Version
}
