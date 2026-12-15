package dfman

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func executeControl(t *testing.T, config, state string, args ...string) string {
	t.Helper()
	var out, err bytes.Buffer
	argv := append([]string{"--config", config, "--state-dir", state}, args...)
	if code := Execute(argv, "dev", strings.NewReader(""), &out, &err); code != 0 {
		t.Fatalf("%v: exit=%d %s", args, code, err.String())
	}
	return out.String()
}

func TestSyncControlsPreserveConfiguration(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "nested", "dfman.conf")
	state := filepath.Join(d, "state")
	executeControl(t, p, state, "sync", "pause")
	c, err := LoadConfig(p)
	if err != nil || c.Agent.Enabled {
		t.Fatal(c, err)
	}
	c.Notification = false
	c.Agent.Interval = "23m"
	c.Agent.SyncMode = "reset"
	c.Folders = []Folder{{Source: "~/unavailable-source", Target: "~/unavailable-target"}}
	if err := SaveConfig(p, c); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"pause", "pause", "resume", "resume"} {
		executeControl(t, p, state, "sync", action)
		c.Agent.Enabled = action == "resume"
		got, err := LoadConfig(p)
		if err != nil || !reflect.DeepEqual(got, c) {
			t.Fatalf("%s: %+v %v", action, got, err)
		}
	}
	put(t, p, "notification=false\n")
	c, err = LoadConfig(p)
	if err != nil || !c.Agent.Enabled {
		t.Fatal("automatic sync must default to enabled", c, err)
	}
	put(t, p, "invalid TOML\n")
	for _, action := range []string{"pause", "resume"} {
		if Execute([]string{"--config", p, "sync", action}, "dev", nil, io.Discard, io.Discard) == 0 {
			t.Fatal("accepted invalid config")
		}
		if get(t, p) != "invalid TOML\n" {
			t.Fatal("overwrote invalid config")
		}
	}
}

func TestPausedAutomaticSyncLeavesManualSyncAvailable(t *testing.T) {
	for _, mode := range []string{"normal", "reset"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			c := DefaultConfig()
			c.Notification = false
			c.Agent.SyncMode = mode
			c.Folders = f.folders()
			p := filepath.Join(f.dir, "config")
			state := filepath.Join(f.dir, "state")
			if err := SaveConfig(p, c); err != nil {
				t.Fatal(err)
			}
			executeControl(t, p, state, "sync", "pause")
			file := filepath.Join(f.local, "dotfiles", ".test")
			put(t, file, "agent-authored change")
			head := g(t, f.local, "rev-parse", "HEAD")
			remoteHead := g(t, f.remote, "rev-parse", "HEAD")
			if out := executeControl(t, p, state, "_package", "run"); !strings.Contains(out, "disabled") {
				t.Fatal(out)
			}
			if g(t, f.local, "rev-parse", "HEAD") != head || g(t, f.remote, "rev-parse", "HEAD") != remoteHead || get(t, file) != "agent-authored change" {
				t.Fatal("paused automatic sync modified Git or files")
			}
			if _, err := os.Stat(state); !os.IsNotExist(err) {
				t.Fatal("paused run created state", err)
			}
			executeControl(t, p, state, "sync")
			if g(t, f.local, "rev-parse", "HEAD") == head || g(t, f.remote, "rev-parse", "HEAD") != g(t, f.local, "rev-parse", "HEAD") {
				t.Fatal("manual sync did not commit and push while paused")
			}
			executeControl(t, p, state, "sync", "resume")
			g(t, f.other, "pull", "--ff-only")
			put(t, filepath.Join(f.other, "dotfiles", ".test"), "remote change")
			g(t, f.other, "add", ".")
			g(t, f.other, "commit", "-m", "Remote change")
			g(t, f.other, "push")
			executeControl(t, p, state, "_package", "run")
			if get(t, file) != "remote change" || get(t, filepath.Join(f.target, ".test")) != "remote change" {
				t.Fatal("resumed automatic sync did not pull and link")
			}
		})
	}
}

func TestPauseWaitsForAutomaticRunLock(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "config")
	if err := SaveConfig(p, DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	lock, err := lockConfig(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	finished := make(chan int, 1)
	go func() {
		finished <- Execute([]string{"--config", p, "sync", "pause"}, "dev", nil, io.Discard, io.Discard)
	}()
	select {
	case code := <-finished:
		t.Fatalf("pause returned before active run finished: %d", code)
	case <-time.After(200 * time.Millisecond):
	}
	if err := lock.Unlock(); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-finished:
		if code != 0 {
			t.Fatal(code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pause did not complete after active run finished")
	}
	if c, err := LoadConfig(p); err != nil || c.Agent.Enabled {
		t.Fatal(c, err)
	}
}
