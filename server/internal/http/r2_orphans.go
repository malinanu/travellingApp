package httpapi

// Storage orphan report (BG13): once a week, list every object in the R2
// bucket and count those nothing in the database points at, by top-level
// folder, with the largest as a sample. Report only: nothing is deleted.
// Once a few reports look right, a later change can delete what they list.
//
// An object counts as referenced when its key is in a key column
// (media.object_key, media.thumb_key, pending_uploads.object_key) or its
// "/media/raw/<key>" path appears in any text or JSON column
// (postgres.ReferencedMediaKeys). Objects newer than the grace period
// (R2_ORPHAN_GRACE_DAYS, default 7) are left out: an upload can sit in R2
// before its confirm writes the row.

import (
	"container/heap"
	"context"
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spotto/server/internal/media"
	"github.com/spotto/server/internal/store/postgres"
)

const r2OrphanTask = "r2_orphan_report"

// objectLister lists the bucket; *media.R2 is one.
type objectLister interface {
	List(ctx context.Context, fn func(media.StoredObject) error) error
}

// objectLister returns the storage client when it can list, else nil.
func (s *Server) objectLister() objectLister {
	if s.Media == nil {
		return nil
	}
	l, _ := s.Media.(objectLister)
	return l
}

type r2OrphanConfig struct {
	graceDays int // R2_ORPHAN_GRACE_DAYS
	sample    int // R2_ORPHAN_SAMPLE: largest orphans listed in a report
}

func r2OrphanConfigFromEnv(getenv func(string) string) r2OrphanConfig {
	c := r2OrphanConfig{graceDays: 7, sample: 100}
	num := func(key string, dst *int, lo, hi int) {
		raw := strings.TrimSpace(getenv(key))
		if raw == "" {
			return
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < lo || n > hi {
			log.Printf("storage orphan report: ignoring %s=%q (want %d-%d)", key, raw, lo, hi)
			return
		}
		*dst = n
	}
	num("R2_ORPHAN_GRACE_DAYS", &c.graceDays, 1, 365)
	num("R2_ORPHAN_SAMPLE", &c.sample, 1, 1000)
	return c
}

// orphanTally adds up one bucket listing against the referenced keys.
type orphanTally struct {
	refs     map[string]struct{}
	newAfter time.Time // objects modified after this are too new to judge
	sampleN  int
	report   postgres.R2OrphanReport
	prefixes map[string]*postgres.R2PrefixCount
	largest  orphanHeap
}

func newOrphanTally(refs map[string]struct{}, newAfter time.Time, sampleN int) *orphanTally {
	return &orphanTally{refs: refs, newAfter: newAfter, sampleN: sampleN, prefixes: map[string]*postgres.R2PrefixCount{}}
}

func (t *orphanTally) add(o media.StoredObject) {
	t.report.Objects++
	t.report.Bytes += o.Size
	if _, ok := t.refs[o.Key]; ok {
		return
	}
	if o.Modified.After(t.newAfter) {
		t.report.TooNew++
		return
	}
	t.report.Orphans++
	t.report.OrphanBytes += o.Size
	prefix := o.Key
	if i := strings.IndexByte(prefix, '/'); i >= 0 {
		prefix = prefix[:i+1]
	} else {
		prefix = "(top level)"
	}
	pc := t.prefixes[prefix]
	if pc == nil {
		pc = &postgres.R2PrefixCount{Prefix: prefix}
		t.prefixes[prefix] = pc
	}
	pc.Count++
	pc.Bytes += o.Size
	obj := postgres.R2OrphanObject{Key: o.Key, Bytes: o.Size, Modified: o.Modified}
	if len(t.largest) < t.sampleN {
		heap.Push(&t.largest, obj)
	} else if len(t.largest) > 0 && obj.Bytes > t.largest[0].Bytes {
		t.largest[0] = obj
		heap.Fix(&t.largest, 0)
	}
}

// result finishes the report: folders by orphan bytes, sample largest first.
func (t *orphanTally) result() postgres.R2OrphanReport {
	r := t.report
	r.Referenced = int64(len(t.refs))
	r.ByPrefix = make([]postgres.R2PrefixCount, 0, len(t.prefixes))
	for _, pc := range t.prefixes {
		r.ByPrefix = append(r.ByPrefix, *pc)
	}
	sort.Slice(r.ByPrefix, func(i, j int) bool {
		if r.ByPrefix[i].Bytes != r.ByPrefix[j].Bytes {
			return r.ByPrefix[i].Bytes > r.ByPrefix[j].Bytes
		}
		return r.ByPrefix[i].Prefix < r.ByPrefix[j].Prefix
	})
	r.Sample = append([]postgres.R2OrphanObject{}, t.largest...)
	sort.Slice(r.Sample, func(i, j int) bool {
		if r.Sample[i].Bytes != r.Sample[j].Bytes {
			return r.Sample[i].Bytes > r.Sample[j].Bytes
		}
		return r.Sample[i].Key < r.Sample[j].Key
	})
	return r
}

// orphanHeap is a min-heap by size, keeping the largest N orphans.
type orphanHeap []postgres.R2OrphanObject

func (h orphanHeap) Len() int           { return len(h) }
func (h orphanHeap) Less(i, j int) bool { return h[i].Bytes < h[j].Bytes }
func (h orphanHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *orphanHeap) Push(x any)        { *h = append(*h, x.(postgres.R2OrphanObject)) }
func (h *orphanHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

// RunR2OrphanReport builds and saves one storage orphan report. A failed
// listing or scan is saved as an error report (so the admin page shows
// it) and returned, so the task's own health shows it too.
func (s *Server) RunR2OrphanReport(ctx context.Context, now time.Time) error {
	report, runErr := s.buildR2OrphanReport(ctx, now)
	report.StartedAt = now
	if _, err := s.Store.SaveR2OrphanReport(context.WithoutCancel(ctx), report); err != nil {
		return fmt.Errorf("save storage orphan report: %w", err)
	}
	if runErr == nil && report.Status == "ok" {
		log.Printf("storage orphan report: %d objects, %d unreferenced (%d bytes), %d too new to judge",
			report.Objects, report.Orphans, report.OrphanBytes, report.TooNew)
	}
	return runErr
}

func (s *Server) buildR2OrphanReport(ctx context.Context, now time.Time) (postgres.R2OrphanReport, error) {
	lister := s.objectLister()
	if lister == nil {
		return postgres.R2OrphanReport{Status: "skipped", Error: "Storage (R2) isn't configured"}, nil
	}
	cfg := r2OrphanConfigFromEnv(os.Getenv)
	// The database is read before the bucket: an object uploaded and
	// referenced after the scan is newer than the grace period anyway.
	refs, err := s.Store.ReferencedMediaKeys(ctx)
	if err != nil {
		return postgres.R2OrphanReport{Status: "error", Error: "database scan: " + err.Error()}, err
	}
	tally := newOrphanTally(refs, now.Add(-time.Duration(cfg.graceDays)*24*time.Hour), cfg.sample)
	if err := lister.List(ctx, func(o media.StoredObject) error { tally.add(o); return nil }); err != nil {
		r := tally.result()
		r.Status, r.Error = "error", "bucket listing: "+err.Error()
		return r, err
	}
	r := tally.result()
	r.Status = "ok"
	return r, nil
}

// r2OrphanSchedule runs the report on Sundays at 04:30 Sri Lanka time.
type r2OrphanSchedule struct{}

func (r2OrphanSchedule) Next(t time.Time) time.Time {
	at := 4*time.Hour + 30*time.Minute
	local := inSriLanka(t)
	daysAhead := (int(time.Sunday) - int(local.Weekday()) + 7) % 7
	next := startOfLocalDay(t).AddDate(0, 0, daysAhead).Add(at)
	if !next.After(t) {
		next = next.AddDate(0, 0, 7)
	}
	return next
}
