package dfman

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncOnlyRegistration(t *testing.T) {
	d := t.TempDir()
	p, state := filepath.Join(d, "config"), filepath.Join(d, "state")
	source := filepath.Join(d, "private notes")
	put(t, filepath.Join(source, "private.txt"), "keep")
	for range 2 {
		executeControl(t, p, state, "repo", "add", "--no-link", source)
	}
	executeControl(t, p, state, "sync", "pause")
	executeControl(t, p, state, "sync", "resume")
	executeControl(t, p, state, "config", "validate")
	c, err := LoadConfig(p)
	if err != nil || len(c.Folders) != 1 || c.Folders[0].linksEnabled() || c.Folders[0].Target != "" {
		t.Fatal(c, err)
	}
	before := get(t, p)
	if !strings.Contains(before, "link = false") || strings.Contains(before, "target =") {
		t.Fatal(before)
	}
	for _, args := range [][]string{
		{"repo", "add", source},
		{"repo", "add", "--no-link", source, d},
		{"repo", "add", "--no-link", filepath.Join(d, "missing")},
		{"create", filepath.Join(source, "private.txt"), "--repo", source},
	} {
		if Execute(append([]string{"--config", p, "--state-dir", state}, args...), "dev", nil, io.Discard, io.Discard) == 0 || get(t, p) != before {
			t.Fatalf("unexpected success or changed configuration for %v", args)
		}
	}
	if out := executeControl(t, p, state, "list"); !strings.Contains(out, "Sync only") || strings.Contains(out, "private.txt") {
		t.Fatal(out)
	}
	executeControl(t, p, state, "repo", "remove", source)
	c, err = LoadConfig(p)
	if err != nil || len(c.Folders) != 0 {
		t.Fatal(c, err)
	}
}

func TestLinkDefaultsAndConflicts(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config")
	const folder = "[[folders]]\nsource = '~/notes'\n"
	for _, setting := range []string{"", "link = true\n"} {
		put(t, p, folder+setting)
		c, err := LoadConfig(p)
		if err != nil || !c.Folders[0].linksEnabled() || c.Folders[0].Target != "~" {
			t.Fatal(c, err)
		}
	}
	for _, invalid := range []string{"link = 'false'", "link = false\n[[folders]]\nsource = '~/notes/.'"} {
		put(t, p, folder+invalid)
		if _, err := LoadConfig(p); err == nil {
			t.Fatalf("accepted %q", invalid)
		}
	}
}

func TestSyncOnlyDoesNotInspectLinkContents(t *testing.T) {
	d := t.TempDir()
	source, target := filepath.Join(d, "source"), filepath.Join(d, "target")
	put(t, filepath.Join(source, "..#escape"), "unsafe as a link")
	put(t, filepath.Join(source, "existing"), "private")
	put(t, filepath.Join(target, "existing"), "keep")
	folders := []Folder{{Source: source, Target: target, Link: new(false)}}
	var out bytes.Buffer
	for _, dry := range []bool{true, false} {
		if err := Link(folders, LinkOptions{DryRun: dry, Force: true, Verbose: true, Input: strings.NewReader("y\n"), Output: &out}); err != nil {
			t.Fatal(err)
		}
	}
	if out.Len() != 0 || get(t, filepath.Join(target, "existing")) != "keep" {
		t.Fatal("attempted to create or replace a link", out.String())
	}
	// Walking even a missing source would fail. Validation still checks the root.
	folders[0].Source = filepath.Join(d, "missing")
	if err := Doctor(folders, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := (Config{Folders: folders}).Selected(""); err == nil {
		t.Fatal("missing source passed validation")
	}
}

func TestSyncOnlyManualAndAgent(t *testing.T) {
	for _, mode := range []string{"normal", "reset"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			p, state := filepath.Join(f.dir, "config"), filepath.Join(f.dir, "state")
			c := DefaultConfig()
			c.Notification = false
			c.Agent.SyncMode = mode
			c.Folders = []Folder{{Source: f.local, Link: new(false)}}
			if err := SaveConfig(p, c); err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(f.local, "private"), "local change")
			executeControl(t, p, state, "sync", "--repo", f.local)
			if got := g(t, f.remote, "show", "main:private"); got != "local change" {
				t.Fatal(got)
			}
			g(t, f.other, "pull", "--ff-only")
			f.push(t, "private", "remote change")
			executeControl(t, p, state, "_package", "run")
			if get(t, filepath.Join(f.local, "private")) != "remote change" {
				t.Fatal("agent did not pull")
			}
			for _, name := range []string{"private", "dotfiles", ".gitignore"} {
				if _, err := os.Lstat(filepath.Join(home, name)); !os.IsNotExist(err) {
					t.Fatal("unexpected link", name, err)
				}
			}
			c.Folders = append(c.Folders, f.folders()...)
			if err := SaveConfig(p, c); err != nil {
				t.Fatal(err)
			}
			executeControl(t, p, state, "_package", "run")
			if get(t, filepath.Join(f.target, ".test")) != "base\n" {
				t.Fatal("agent did not link enabled folder")
			}
			if _, err := os.Lstat(filepath.Join(home, "private")); !os.IsNotExist(err) {
				t.Fatal("mixed configuration linked private file", err)
			}
		})
	}
}
