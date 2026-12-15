package dfman

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func addModule(t *testing.T, parent fixture, child fixture, path string) {
	t.Helper()
	g(t, parent.other, "-c", "protocol.file.allow=always", "submodule", "add", child.remote, path)
	g(t, parent.other, "commit", "-m", "Register pinned module")
	g(t, parent.other, "push")
}

func goodSync(t *testing.T, f fixture, reset bool) Result {
	t.Helper()
	r := f.sync(reset)
	if r.Code() != 0 {
		t.Fatalf("sync failed: %+v", r)
	}
	return r
}

func TestRegisteredSubmodules(t *testing.T) {
	// Permit only local fixture transports, including recursive clones.
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	for _, reset := range []bool{false, true} {
		t.Run(map[bool]string{false: "normal", true: "reset"}[reset], func(t *testing.T) {
			parent, child, leaf := setup(t), setup(t), setup(t)
			path := "dotfiles/skill #1"
			addModule(t, child, leaf, "nested")
			addModule(t, parent, child, path)
			work := filepath.Join(parent.local, path)
			g(t, parent.local, "config", "submodule.recurse", "true")
			r := goodSync(t, parent, reset)
			text := get(t, filepath.Join(work, "nested", "dotfiles", ".test"))
			if !r.Pulled || strings.ReplaceAll(text, "\r\n", "\n") != "base\n" {
				t.Fatalf("nested working copy %q after sync: %+v", text, r)
			}
			initial := g(t, work, "rev-parse", "HEAD")
			child.push(t, "v2", "new")
			goodSync(t, parent, reset)
			if g(t, work, "rev-parse", "HEAD") != initial {
				t.Fatal("followed child tip without parent pin")
			}
			// A second clone deliberately records the published revision.
			author := filepath.Join(parent.other, path)
			g(t, author, "fetch", "origin")
			g(t, author, "checkout", "--detach", "origin/main")
			g(t, parent.other, "add", "--", path)
			g(t, parent.other, "commit", "-m", "Advance pinned module")
			g(t, parent.other, "push")
			put(t, filepath.Join(work, "dotfiles", ".test"), "owner draft")
			put(t, filepath.Join(work, "new file"), "untracked")
			r = goodSync(t, parent, reset)
			if !strings.Contains(r.Detail, "Kept local") || r.Pushed || r.LocalSaved || get(t, filepath.Join(work, "dotfiles", ".test")) != "owner draft" {
				t.Fatal(r)
			}
			g(t, work, "restore", "dotfiles/.test")
			if err := os.Remove(filepath.Join(work, "new file")); err != nil {
				t.Fatal(err)
			}
			goodSync(t, parent, reset)
			if g(t, work, "rev-parse", "HEAD") != g(t, author, "rev-parse", "HEAD") {
				t.Fatal("deferred pin not retried")
			}

			// Even a clean, committed, unpublished child checkout is owner work.
			g(t, work, "config", "user.name", "Test")
			g(t, work, "config", "user.email", "test@example.invalid")
			put(t, filepath.Join(work, "local"), "mine")
			g(t, work, "add", "local")
			g(t, work, "-c", "commit.gpgsign=false", "commit", "-m", "Local only")
			local := g(t, work, "rev-parse", "HEAD")
			if !reset {
				put(t, filepath.Join(parent.local, "ordinary"), "sync me")
			}
			r = goodSync(t, parent, reset)
			if g(t, work, "rev-parse", "HEAD") != local || g(t, parent.remote, "rev-parse", "main:"+path) == local || g(t, child.remote, "rev-parse", "main") == local {
				t.Fatalf("published or replaced local work: %+v", r)
			}
			if !reset && g(t, parent.remote, "show", "main:ordinary") != "sync me" {
				t.Fatal("ordinary parent changes skipped")
			}
		})
	}
}

func TestRemovedModuleIsNotRestaged(t *testing.T) {
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	parent, child := setup(t), setup(t)
	path := "dotfiles/module"
	addModule(t, parent, child, path)
	goodSync(t, parent, false)
	work := filepath.Join(parent.local, path)
	put(t, filepath.Join(work, "private"), "mine")
	g(t, parent.other, "rm", "-f", path)
	g(t, parent.other, "commit", "-m", "Remove module")
	g(t, parent.other, "push")
	goodSync(t, parent, false)
	r := goodSync(t, parent, false)
	if r.Pushed || get(t, filepath.Join(work, "private")) != "mine" || g(t, parent.remote, "ls-tree", "main", "--", path) != "" {
		t.Fatal(r)
	}
}

func TestExplicitStagedPinUsesPublishedChild(t *testing.T) {
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	parent, child := setup(t), setup(t)
	path := "dotfiles/skill"
	addModule(t, parent, child, path)
	goodSync(t, parent, false)
	work := filepath.Join(parent.local, path)
	g(t, work, "config", "user.name", "Test")
	g(t, work, "config", "user.email", "test@example.invalid")
	put(t, filepath.Join(work, "feature"), "new")
	g(t, work, "add", "feature")
	g(t, work, "-c", "commit.gpgsign=false", "commit", "-m", "Feature")
	pin := g(t, work, "rev-parse", "HEAD")
	g(t, parent.local, "config", "submodule."+path+".ignore", "all")
	g(t, parent.local, "add", "--", path)
	if r := parent.sync(false); r.Code() == 0 || g(t, parent.remote, "rev-parse", "main:"+path) == pin {
		t.Fatalf("published missing child: %+v", r)
	}
	g(t, work, "push", "origin", "HEAD:main")
	goodSync(t, parent, false)
	if g(t, parent.remote, "rev-parse", "main:"+path) != pin {
		t.Fatal("manual pin not published")
	}
}

func TestResetDiscardsStagedParentPinButKeepsChild(t *testing.T) {
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	parent, child := setup(t), setup(t)
	path := "dotfiles/skill"
	addModule(t, parent, child, path)
	goodSync(t, parent, true)
	work := filepath.Join(parent.local, path)
	child.push(t, "unregistered", "feature")
	g(t, work, "fetch", "origin")
	g(t, work, "checkout", "--detach", "origin/main")
	g(t, parent.local, "add", path)
	r := goodSync(t, parent, true)
	if !r.LocalSaved || g(t, parent.local, "rev-parse", ":"+path) != g(t, parent.remote, "rev-parse", "main:"+path) || g(t, work, "rev-parse", "HEAD") != g(t, child.other, "rev-parse", "HEAD") {
		t.Fatal(r)
	}
}

func TestConfiguredModuleFolderIsLinkedThroughParentSync(t *testing.T) {
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	parent, child := setup(t), setup(t)
	path := "dotfiles/module"
	addModule(t, parent, child, path)
	goodSync(t, parent, false)
	folders := append(parent.folders(), Folder{Source: filepath.Join(parent.local, path, "dotfiles"), Target: parent.target})
	rs := Sync(context.Background(), folders, false)
	if len(rs) != 1 || rs[0].Repo == "" || rs[0].Code() != 0 {
		t.Fatal(rs)
	}
	rs = Sync(context.Background(), folders[1:], false)
	if len(rs) != 1 || rs[0].Code() == 0 {
		t.Fatalf("unscoped child writer: %+v", rs)
	}
}
