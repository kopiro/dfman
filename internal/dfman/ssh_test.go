package dfman

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A repository's own core.sshCommand selects its key; dfman must not override it.
func TestGitUsesRepositorySSHCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake ssh command is a POSIX shell script")
	}
	t.Setenv("GIT_SSH_COMMAND", "")
	os.Unsetenv("GIT_SSH_COMMAND")
	t.Setenv("GIT_SSH", "")
	os.Unsetenv("GIT_SSH")
	dir := t.TempDir()
	marker := filepath.Join(dir, "ssh-called")
	fake := filepath.Join(dir, "fake-ssh")
	put(t, fake, "#!/bin/sh\nprintf '%s\\n' \"$GIT_SSH_COMMAND\" > \""+marker+"\"\nexit 1\n")
	if e := os.Chmod(fake, 0755); e != nil {
		t.Fatal(e)
	}
	repo := filepath.Join(dir, "repo")
	if e := os.MkdirAll(repo, 0755); e != nil {
		t.Fatal(e)
	}
	g(t, repo, "init", "-q")
	g(t, repo, "remote", "add", "origin", "ssh://git@example.invalid/repo.git")
	g(t, repo, "config", "core.sshCommand", fake)
	if _, e := git(context.Background(), repo, "ls-remote", "origin"); e == nil {
		t.Fatal("fake ssh command should fail ls-remote")
	}
	got, e := os.ReadFile(marker)
	if e != nil {
		t.Fatalf("repository core.sshCommand was not used: %v", e)
	}
	if s := strings.TrimSpace(string(got)); s != "" {
		t.Fatalf("git ran with GIT_SSH_COMMAND=%q", s)
	}
}

func TestSyncRejectsSSHKeyFlag(t *testing.T) {
	d := t.TempDir()
	for _, args := range [][]string{{"sync", "--ssh-key", "k"}, {"repo", "sync", "--ssh-key=k"}} {
		var out, err bytes.Buffer
		argv := append([]string{"--config", filepath.Join(d, "dfman.conf"), "--state-dir", filepath.Join(d, "state")}, args...)
		if code := Execute(argv, "dev", strings.NewReader(""), &out, &err); code == 0 || !strings.Contains(err.String(), "unknown flag") {
			t.Fatalf("%v: exit=%d %s", args, code, err.String())
		}
	}
}
