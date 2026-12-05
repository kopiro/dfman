package dfman

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Git's index already contains any gitlink the owner explicitly staged. Keep it
// intact while staging ordinary files, including after a submodule was removed.
func stageParent(ctx context.Context, root string) error {
	raw, err := git(ctx, root, "ls-files", "-z", "--stage", "--others", "--exclude-standard")
	if err != nil {
		return err
	}
	args := []string{"add", "-A", "--", "."}
	for _, entry := range strings.Split(raw, "\x00") {
		var path string
		switch {
		case strings.HasSuffix(entry, "/"): // an untracked embedded repository
			path = strings.TrimSuffix(entry, "/")
		case strings.HasPrefix(entry, "160000 "):
			_, path, _ = strings.Cut(entry, "\t")
		}
		if path != "" {
			args = append(args, ":(top,exclude,literal)"+path)
		}
	}
	_, err = git(ctx, root, args...)
	return err
}

type gitlink struct{ path, oid string }

func treeLinks(ctx context.Context, dir, rev string) ([]gitlink, error) {
	out, err := git(ctx, dir, "ls-tree", "-rz", rev)
	if err != nil {
		return nil, err
	}
	var links []gitlink
	for _, entry := range strings.Split(out, "\x00") {
		if strings.HasPrefix(entry, "160000 commit ") {
			info, path, _ := strings.Cut(entry, "\t")
			links = append(links, gitlink{path, strings.TrimPrefix(info, "160000 commit ")})
		}
	}
	return links, nil
}

// Store the last managed pin locally in each checkout. This distinguishes a
// previously installed pin from an unpublished local commit, even after a retry.
const pinRef = "refs/worktree/dfman/submodule-pin"

func updateModules(ctx context.Context, root, previous string, kept *[]string) error {
	links, err := treeLinks(ctx, root, "HEAD")
	if err != nil || len(links) == 0 {
		return err
	}
	oldPins := map[string]string{}
	if previous != "" && previous != "HEAD" {
		old, err := treeLinks(ctx, root, previous)
		if err != nil {
			return err
		}
		for _, l := range old {
			oldPins[l.path] = l.oid
		}
	}
	// A submodule can itself contain an explicitly staged pin or edited URL.
	// Use its committed registry only after the owner has finished editing it.
	for _, link := range links {
		if err := updateModule(ctx, root, link, oldPins[link.path], kept); err != nil {
			return fmt.Errorf("submodule %q: %w", link.path, err)
		}
	}
	return nil
}

func updateModule(ctx context.Context, parent string, link gitlink, oldPin string, kept *[]string) error {
	dir := filepath.Join(parent, filepath.FromSlash(link.path))
	deferLocal := func() error {
		*kept = append(*kept, dir)
		return nil
	}
	// Refuse to follow a replaced worktree directory into a different checkout.
	for p := dir; p != parent; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil && !info.IsDir() {
			return deferLocal()
		}
	}
	spec := ":(top,literal)" + link.path
	index, err := git(ctx, parent, "ls-files", "-z", "--stage", "--", spec)
	if err != nil {
		return err
	}
	if index != "160000 "+link.oid+" 0\t"+link.path+"\x00" {
		return deferLocal()
	}
	registry, err := git(ctx, parent, "diff", "--name-only", "HEAD", "--", ".gitmodules")
	if err != nil {
		return err
	}
	if registry != "" {
		return deferLocal()
	}
	_, err = os.Lstat(filepath.Join(dir, ".git"))
	previous := ""
	if os.IsNotExist(err) {
		// Native Git validates the URL and path and applies its transport policy.
		_, err = git(ctx, parent, "submodule", "update", "--init", "--checkout", "--", spec)
		if err != nil {
			return err
		}
	} else {
		if err != nil {
			return err
		}
		previous, err = git(ctx, dir, "rev-parse", "--verify", "HEAD")
		if err != nil {
			return err
		}
		if previous != link.oid {
			managed, err := git(ctx, dir, "for-each-ref", "--format=%(objectname)", pinRef)
			if err != nil {
				return err
			}
			if previous != managed && previous != oldPin {
				return deferLocal()
			}
			// Persist the baseline before fetching. A failed transfer or a dirty
			// checkout can then be retried after the parent has advanced.
			if _, err := git(ctx, dir, "update-ref", pinRef, previous); err != nil {
				return err
			}
			dirty, err := git(ctx, dir, "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=none")
			if err != nil {
				return err
			}
			if dirty != "" {
				return deferLocal()
			}
		}
		if _, err := git(ctx, parent, "submodule", "sync", "--", spec); err != nil {
			return err
		}
		if previous != link.oid {
			if _, err := git(ctx, dir, "cat-file", "-e", link.oid+"^{commit}"); err != nil {
				if _, err := git(ctx, dir, "fetch", "--no-recurse-submodules", "origin", link.oid); err != nil {
					return err
				}
			}
			if _, err := git(ctx, dir, "checkout", "--detach", "--no-overwrite-ignore", link.oid); err != nil {
				return err
			}
		}
	}
	if _, err := git(ctx, dir, "update-ref", pinRef, link.oid); err != nil {
		return err
	}
	return updateModules(ctx, dir, previous, kept)
}
