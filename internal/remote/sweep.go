//go:build darwin || linux

package remote

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	keepRuns = 7 * 24 * time.Hour // finished runs: record, output, kept files
	keepSlot = 30 * 24 * time.Hour
	keepSent = time.Hour // a snapshot sent for a run that never started
	maxPacks = 50        // packs of a repository before its unused objects are dropped
	// A disk with less than a tenth free, or less than this, loses the
	// checkouts not used for longest.
	diskLow = 20 << 30
)

func (h *Host) sweepLoop(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	h.Sweep(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case dir := <-h.measure:
			h.measureSlot(dir)
			h.Sweep(ctx)
		case <-t.C:
			h.Sweep(ctx)
		}
	}
}

// measureSlot writes down how much a checkout takes. A run that starts
// meanwhile is measured when it ends.
func (h *Host) measureSlot(dir string) {
	n := diskUse(dir)
	h.mu.Lock()
	defer h.mu.Unlock()
	st, err := readJSON[slotState](dir + ".json")
	if err != nil {
		return
	}
	st.Bytes = n
	_ = writeJSON(dir+".json", st)
}

// diskUse is what the files under dir take on disk, a hard-linked one once.
func diskUse(dir string) int64 {
	var n int64
	seen := map[uint64]bool{}
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok || (st.Nlink > 1 && !d.IsDir() && seen[st.Ino]) {
			return nil
		}
		if st.Nlink > 1 && !d.IsDir() {
			seen[st.Ino] = true
		}
		n += st.Blocks * 512
		return nil
	})
	return n
}

// Sweep removes what is not needed any more: old runs, checkouts not used for
// a month, and while the checkouts take more than DiskCap or the disk is
// nearly full, the checkout not used for longest. A checkout in use stays.
func (h *Host) Sweep(ctx context.Context) {
	h.init()
	h.live.Lock()
	for id, t := range h.runs {
		if t.EndedAt != nil && time.Since(*t.EndedAt) > keepRuns {
			_ = os.RemoveAll(h.dir(id))
			delete(h.runs, id)
		}
	}
	h.live.Unlock()

	low := h.rules().minFree
	slots := h.slots()
	var total int64
	for _, s := range slots {
		total += s.Bytes
	}
	slices.SortFunc(slots, func(a, b slotEntry) int { return a.UsedAt.Compare(b.UsedAt) })
	for i, s := range slots {
		var fsys syscall.Statfs_t
		free, all := int64(1<<62), int64(0)
		if syscall.Statfs(h.Root, &fsys) == nil {
			free, all = int64(fsys.Bavail)*int64(fsys.Bsize), int64(fsys.Blocks)*int64(fsys.Bsize)
		}
		why := ""
		switch {
		case time.Since(s.UsedAt) > keepSlot:
			why = "not used for a month"
		case h.DiskCap > 0 && total > h.DiskCap && len(slots)-i > 1: // the last one is what someone works with
			why = "the checkouts take more than " + strconv.FormatInt(h.DiskCap>>30, 10) + "G"
		case free < low && len(slots)-i > 1:
			why = "less than the min_free of the disk is free"
		case free < min(all/10, diskLow):
			why = "the disk is nearly full"
		default:
			continue
		}
		if h.dropSlot(ctx, s) {
			total -= s.Bytes
			h.Log.Info("checkout removed", "slot", s.dir, "why", why, "bytes", s.Bytes)
		}
	}
	h.dropObjects(ctx)
}

// dropSlot removes one checkout, unless a run is in it.
func (h *Host) dropSlot(ctx context.Context, s slotEntry) bool {
	h.mu.Lock()
	lock, err := tryLock(s.dir + ".lock")
	if err != nil {
		h.mu.Unlock()
		return false
	}
	defer lock.Close()
	// Out of the way first: the next run may take the number while this is still deleting.
	trash := s.dir + ".trash-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	_ = os.Remove(s.dir + ".json")
	err = os.Rename(s.dir, trash)
	_, _ = git(ctx, h.bare(s.repo), nil, nil, "worktree", "prune", "--expire=now")
	_, _ = git(ctx, h.bare(s.repo), nil, nil, "update-ref", "-d", "refs/slots/"+strconv.Itoa(s.n))
	h.mu.Unlock()
	if err == nil {
		err = RemoveTree(trash)
	}
	if err != nil {
		h.Log.Warn("remove checkout", "slot", s.dir, "err", err)
	}
	return true
}

// Repos are the directories of the repositories this host has.
func (h *Host) Repos() (dirs []string) {
	bares, _ := filepath.Glob(filepath.Join(h.Root, "*", "git"))
	for _, b := range bares {
		if hexRE.MatchString(filepath.Base(filepath.Dir(b))) {
			dirs = append(dirs, filepath.Dir(b))
		}
	}
	return dirs
}

// dropObjects removes snapshots no checkout holds, and repositories without one.
func (h *Host) dropObjects(ctx context.Context) {
	bares, _ := filepath.Glob(filepath.Join(h.Root, "*", "git"))
	for _, dir := range bares {
		out, err := git(ctx, dir, nil, nil, "for-each-ref", "--format=%(refname)")
		if err != nil {
			continue
		}
		left := 0
		for _, ref := range strings.Fields(string(out)) {
			if c, ok := strings.CutPrefix(ref, "refs/sent/"); ok {
				fi, err := os.Stat(filepath.Join(dir, "refs", "sent", c))
				if err != nil || time.Since(fi.ModTime()) > keepSent {
					_, _ = git(ctx, dir, nil, nil, "update-ref", "-d", ref)
					continue
				}
			}
			left++
		}
		packs, _ := filepath.Glob(filepath.Join(dir, "objects", "pack", "*.pack"))
		if left > 0 && len(packs) < h.packsMax {
			continue
		}
		h.packs.Lock() // no pack is coming in and no repository is being made
		out, err = git(ctx, dir, nil, nil, "for-each-ref", "--format=%(refname)")
		if fi, serr := os.Stat(dir); err == nil && len(out) == 0 && serr == nil && time.Since(fi.ModTime()) > keepSent {
			_ = os.RemoveAll(filepath.Dir(dir))
		} else if err == nil && len(packs) >= h.packsMax {
			if _, err := git(ctx, dir, nil, nil, "gc", "--quiet", "--prune=now"); err != nil {
				h.Log.Warn("gc", "repo", dir, "err", err)
			}
		}
		h.packs.Unlock()
	}
	// Left by a removal that was cut short.
	trash, _ := filepath.Glob(filepath.Join(h.Root, "*", "slot-*.trash-*"))
	for _, d := range trash {
		if fi, err := os.Stat(d); err == nil && time.Since(fi.ModTime()) > keepSent {
			_ = RemoveTree(d)
		}
	}
}
