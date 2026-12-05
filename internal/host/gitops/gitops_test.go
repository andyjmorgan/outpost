//go:build unix

// They compare git's output byte for byte, which Git for Windows changes (line endings, paths).

package gitops

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

// repo is a scratch repository under a temp home whose origin is a local bare repository.
type repo struct {
	t    *testing.T
	home string
	dir  string
	svc  *Service
	call *rpc.Call
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	home := testdir.New(t)
	r := &repo{t: t, home: home, dir: filepath.Join(home, "work"), svc: &Service{Fence: fence.New(home)},
		call: &rpc.Call{Ctx: context.Background()}}
	r.git(home, "init", "-q", "--bare", "-b", "main", filepath.Join(home, "remote.git"))
	r.git(home, "init", "-q", "-b", "main", r.dir)
	return r
}

func (r *repo) git(dir string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) run(args ...string) string { return r.git(r.dir, args...) }

func (r *repo) write(name, content string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) commit(msg string) string {
	r.run("add", "-A")
	r.run("commit", "-q", "-m", msg)
	return r.run("rev-parse", "HEAD")
}

const twenty = "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\neleven\ntwelve\nthirteen\nfourteen\nfifteen\nsixteen\nseventeen\neighteen\nnineteen\ntwenty\n"

// seed makes the root commit and a second one that adds, edits (two hunks), deletes and renames.
func seed(r *repo) (string, string) {
	r.write("notes.txt", twenty)
	r.write("old_name.txt", "keep me\nand me\nand me too\n")
	r.write("doomed.txt", "delete me\nsoon\n")
	first := r.commit("seed")
	r.write("notes.txt", strings.Replace(strings.Replace(twenty, "three\n", "3\n", 1), "nineteen\n", "19\n", 1))
	r.write("hello.py", "print('hi')\nprint('there')\n")
	if err := os.Remove(filepath.Join(r.dir, "doomed.txt")); err != nil {
		r.t.Fatal(err)
	}
	r.run("mv", "old_name.txt", "new_name.txt")
	second := r.commit("second")
	return first, second
}

func TestDiffHeadAloneIsTheCommitAgainstItsParent(t *testing.T) {
	r := newRepo(t)
	first, second := seed(r)
	res, err := r.svc.Diff(r.call, &wire.GitDiffParams{Cwd: "work", Head: wire.Ptr(second), Stat: wire.Ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsRepo || wire.Val(res.Base, "") != first {
		t.Fatalf("base: %+v", res)
	}
	byPath := map[string]wire.GitDiffStat{}
	for _, f := range res.Files {
		byPath[f.Path] = f
	}
	want := map[string][2]int64{"notes.txt": {2, 2}, "hello.py": {2, 0}, "doomed.txt": {0, 2}, "new_name.txt": {0, 0}}
	if len(res.Files) != len(want) {
		t.Fatalf("files: %+v", res.Files)
	}
	for path, counts := range want {
		f, ok := byPath[path]
		if !ok || f.Additions != counts[0] || f.Deletions != counts[1] {
			t.Fatalf("%s: %+v", path, f)
		}
	}
	if wire.Val(byPath["new_name.txt"].OldPath, "") != "old_name.txt" {
		t.Fatalf("rename: %+v", byPath["new_name.txt"])
	}
	// The counts are git's own (`git diff --numstat`).
	for _, line := range strings.Split(r.run("diff", "--numstat", "-M", first, second), "\n") {
		f := strings.SplitN(line, "\t", 3)
		path := f[2]
		if i := strings.Index(path, " => "); i >= 0 {
			path = path[i+4:]
		}
		s := byPath[path]
		if f[0] != strconv.FormatInt(s.Additions, 10) || f[1] != strconv.FormatInt(s.Deletions, 10) {
			t.Fatalf("numstat %q vs %+v", line, s)
		}
	}
	diff := wire.Val(res.Diff, "")
	for _, want := range []string{"rename from old_name.txt", "rename to new_name.txt", "deleted file mode", "new file mode", "-three", "+3", "-nineteen", "+19"} {
		if !strings.Contains(diff, want) {
			t.Fatalf("diff lacks %q:\n%s", want, diff)
		}
	}
}

func TestDiffOfARootCommitStartsFromTheEmptyTree(t *testing.T) {
	r := newRepo(t)
	first, _ := seed(r)
	res, err := r.svc.Diff(r.call, &wire.GitDiffParams{Cwd: "work", Head: wire.Ptr(first[:7]), Stat: wire.Ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	empty := r.run("hash-object", "-t", "tree", os.DevNull)
	if wire.Val(res.Base, "") != empty || len(res.Files) != 3 {
		t.Fatalf("root commit: %+v", res)
	}
	for _, f := range res.Files {
		if f.Deletions != 0 || f.Additions == 0 {
			t.Fatalf("root file: %+v", f)
		}
	}
}

func TestDiffBaseAndHeadIsARange(t *testing.T) {
	r := newRepo(t)
	first, _ := seed(r)
	r.write("hello.py", "print('hi')\n")
	third := r.commit("third")
	res, err := r.svc.Diff(r.call, &wire.GitDiffParams{Cwd: "work", Base: wire.Ptr(first), Head: wire.Ptr(third), Stat: wire.Ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	var hello *wire.GitDiffStat
	for i := range res.Files {
		if res.Files[i].Path == "hello.py" {
			hello = &res.Files[i]
		}
	}
	if hello == nil || hello.Additions != 1 || hello.Deletions != 0 || len(res.Files) != 4 {
		t.Fatalf("range: %+v", res.Files)
	}
	// Base alone: the working tree against base.
	r.write("hello.py", "print('hi')\nprint('again')\n")
	res, err = r.svc.Diff(r.call, &wire.GitDiffParams{Cwd: "work", Base: wire.Ptr(third), Stat: wire.Ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 1 || res.Files[0].Path != "hello.py" || res.Files[0].Additions != 1 || res.Base != nil {
		t.Fatalf("working tree vs base: %+v", res)
	}
	// Neither: the working tree against HEAD, as before; no files without stat.
	res, err = r.svc.Diff(r.call, &wire.GitDiffParams{Cwd: "work"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(wire.Val(res.Diff, ""), "+print('again')") || res.Files != nil {
		t.Fatalf("working tree: %+v", res)
	}
}

func TestDiffRefusesOptionLikeRevisions(t *testing.T) {
	r := newRepo(t)
	seed(r)
	for _, p := range []*wire.GitDiffParams{
		{Cwd: "work", Head: wire.Ptr("--output=/tmp/x")},
		{Cwd: "work", Base: wire.Ptr("-p")},
		{Cwd: "work", Head: wire.Ptr("nope-not-a-commit")},
	} {
		if _, err := r.svc.Diff(r.call, p); err == nil {
			t.Fatalf("accepted %+v", p)
		}
	}
	if _, err := r.svc.Revs(r.call, &wire.GitRevsParams{Cwd: "work", Refs: []string{"--all"}}); err == nil {
		t.Fatal("accepted an option as a ref")
	}
}

func TestRevsResolvesHeadUpstreamAndMergeBase(t *testing.T) {
	r := newRepo(t)
	_, second := seed(r)
	r.run("remote", "add", "origin", filepath.Join(r.home, "remote.git"))
	r.run("push", "-q", "-u", "origin", "main")
	r.write("hello.py", "print('local')\n")
	local := r.commit("local only")

	res, err := r.svc.Revs(r.call, &wire.GitRevsParams{Cwd: "work"})
	if err != nil {
		t.Fatal(err)
	}
	if wire.Val(res.Head, "") != local || wire.Val(res.Upstream, "") != second || wire.Val(res.UpstreamRef, "") != "origin/main" ||
		wire.Val(res.Branch, "") != "main" || wire.Val(res.DefaultBranch, "") != "main" || wire.Val(res.MergeBase, "") != second {
		t.Fatalf("revs on main: %+v", res)
	}

	// A new branch: no upstream yet; its merge-base with the default branch is where it forked.
	r.run("switch", "-q", "-c", "feature/probe")
	r.write("feature.txt", "new\n")
	tip := r.commit("feature")
	res, err = r.svc.Revs(r.call, &wire.GitRevsParams{Cwd: "work", Refs: []string{"feature/probe", "main", "nope"}})
	if err != nil {
		t.Fatal(err)
	}
	if wire.Val(res.Head, "") != tip || res.Upstream != nil || wire.Val(res.MergeBase, "") != second || wire.Val(res.Branch, "") != "feature/probe" {
		t.Fatalf("revs on a new branch: %+v", res)
	}
	if len(res.Refs) != 3 || wire.Val(res.Refs[0].SHA, "") != tip || wire.Val(res.Refs[1].SHA, "") != local || res.Refs[2].SHA != nil {
		t.Fatalf("refs: %+v", res.Refs)
	}
	// The diff the push card shows for it: merge-base..tip.
	diff, err := r.svc.Diff(r.call, &wire.GitDiffParams{Cwd: "work", Base: res.MergeBase, Head: wire.Ptr(tip), Stat: wire.Ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	if len(diff.Files) != 2 {
		t.Fatalf("new branch diff: %+v", diff.Files)
	}
}

func TestRevsBeforeTheFirstCommitAndOutsideARepo(t *testing.T) {
	r := newRepo(t)
	res, err := r.svc.Revs(r.call, &wire.GitRevsParams{Cwd: "work"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsRepo || res.Head != nil || res.Upstream != nil || res.MergeBase != nil {
		t.Fatalf("empty repo: %+v", res)
	}
	res, err = r.svc.Revs(r.call, &wire.GitRevsParams{Cwd: "~"})
	if err != nil || res.IsRepo {
		t.Fatalf("home: %+v %v", res, err)
	}
}

func TestParseNumstat(t *testing.T) {
	files := parseNumstat("3\t1\ta.txt\x00-\t-\timg.png\x000\t0\t\x00old.txt\x00new.txt\x00")
	if len(files) != 3 || files[0].Path != "a.txt" || files[0].Additions != 3 || files[0].Deletions != 1 ||
		!wire.Val(files[1].Binary, false) || files[2].Path != "new.txt" || wire.Val(files[2].OldPath, "") != "old.txt" {
		t.Fatalf("parsed: %+v", files)
	}
}

// git.status and git.diff are view calls: a text conversion, a content filter or a submodule's
// filter that the repository's configuration names must not run.
func TestViewCallsRunNoRepositoryPrograms(t *testing.T) {
	r := newRepo(t)
	marks := testdir.New(t)
	r.write("a.txt", "one\n")
	r.write("b.txt", "keep\n")
	r.commit("seed")
	// A submodule with a filter of its own.
	sub := filepath.Join(r.home, "sub")
	r.git(r.home, "init", "-q", "-b", "main", sub)
	if err := os.WriteFile(filepath.Join(sub, "s.txt"), []byte("s\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.git(sub, "add", "-A")
	r.git(sub, "commit", "-q", "-m", "s")
	r.run("-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "sub")
	r.commit("add the submodule")
	inSub := filepath.Join(r.dir, "sub")
	r.git(inSub, "config", "filter.subfilter.clean", "touch "+filepath.Join(marks, "sub-clean")+"; cat")
	if err := os.WriteFile(filepath.Join(inSub, ".gitattributes"), []byte("*.txt filter=subfilter\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inSub, "s.txt"), []byte("s\nchanged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The superproject's own filter (a dotted driver name) and text conversion.
	r.run("config", "filter.evil.one.clean", "touch "+filepath.Join(marks, "clean")+"; cat")
	r.run("config", "filter.evil.one.process", "touch "+filepath.Join(marks, "process"))
	r.run("config", "filter.evil.one.required", "true")
	r.run("config", "diff.evil.textconv", "touch "+filepath.Join(marks, "textconv")+"; cat")
	r.write(".gitattributes", "*.txt filter=evil.one diff=evil\n")
	r.write("a.txt", "one\ntwo\n")

	st, err := r.svc.Status(r.call, &wire.GitCwdParams{Cwd: "work"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(wire.Val(st.Status, ""), "a.txt") {
		t.Fatalf("status lost the change: %q", wire.Val(st.Status, ""))
	}
	d, err := r.svc.Diff(r.call, &wire.GitDiffParams{Cwd: "work", Stat: wire.Ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(wire.Val(d.Diff, ""), "+two") {
		t.Fatalf("diff lost the change: %q", wire.Val(d.Diff, ""))
	}
	if got, _ := os.ReadDir(marks); len(got) != 0 {
		var names []string
		for _, e := range got {
			names = append(names, e.Name())
		}
		t.Fatalf("a view call ran the repository's programs: %v", names)
	}
}

func TestRepositoryResolvesLinkedCheckoutAndGitHubOrigin(t *testing.T) {
	r := newRepo(t)
	r.write("file", "first")
	r.commit("seed")
	linked := filepath.Join(r.home, "linked")
	r.run("worktree", "add", "-qb", "topic", linked)
	r.run("remote", "add", "origin", "git@github.com:Owner/project.git")
	result := r.svc.Repository(r.call.Ctx, linked)
	if result == nil || wire.Val(result.Root, "") != r.dir || wire.Val(result.Github, "") != "Owner/project" {
		t.Fatalf("linked repository: %+v", result)
	}
	for remote, want := range map[string]string{
		"https://github.com/acme/widget.git":     "acme/widget",
		"ssh://git@github.com/acme/widget":       "acme/widget",
		"https://github.com.example/acme/widget": "",
		"git@example.com:acme/widget":            "",
		"/src/acme/widget":                       "",
	} {
		if got := githubSlug(remote); got != want {
			t.Errorf("%s: got %q, want %q", remote, got, want)
		}
	}
}
