package httpapi

// seed_photo_purge removes, for good, the demo spots' photos that were
// copied from Google Maps when the spots were seeded (migration 217 hides
// them as status google_copy). It does nothing until the owner sets
// PURGE_SEED_GOOGLE_PHOTOS on the worker:
//
//	off      (default) keep everything
//	dry_run  log how many would go and a few of their keys
//	delete   delete the R2 objects and their media rows
//
// Only rows the seed import made (uploaded_by system-import) are ever
// touched; vendor and team uploads can't match. Each run handles a batch
// and the next run picks up the rest, so it is safe to run again: once
// nothing is left it only logs that.

import (
	"context"
	"fmt"
	"log"
	"strings"
)

const seedPhotoPurgeTask = "seed_photo_purge"

// seedPhotoPurgeBatch is how many copies one run deletes.
const seedPhotoPurgeBatch = 500

// seedPhotoPurgeResult is what one run did, for the log and the tests.
type seedPhotoPurgeResult struct {
	Mode      string
	Remaining int
	Deleted   int
	Failed    int
}

func (s *Server) runSeedPhotoPurge(ctx context.Context) error {
	res, err := s.purgeSeedGooglePhotos(ctx, s.PurgeSeedGooglePhotos, seedPhotoPurgeBatch)
	if err != nil {
		return err
	}
	switch res.Mode {
	case "dry_run":
		log.Printf("seed photo purge: dry run, %d seeded Google photo copies would be deleted (set PURGE_SEED_GOOGLE_PHOTOS=delete to delete them)", res.Remaining)
	case "delete":
		if res.Deleted > 0 || res.Failed > 0 {
			log.Printf("seed photo purge: deleted %d seeded Google photo copies, %d failed, %d left", res.Deleted, res.Failed, res.Remaining)
		} else if res.Remaining == 0 {
			log.Printf("seed photo purge: done, no seeded Google photo copies left")
		}
	}
	if res.Failed > 0 {
		return fmt.Errorf("seed photo purge: %d copies couldn't be deleted from R2, they are retried next run", res.Failed)
	}
	return nil
}

// purgeSeedGooglePhotos runs one batch in the given mode. Any mode other
// than dry_run or delete does nothing.
func (s *Server) purgeSeedGooglePhotos(ctx context.Context, mode string, batch int) (seedPhotoPurgeResult, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	res := seedPhotoPurgeResult{Mode: mode}
	if mode != "dry_run" && mode != "delete" {
		res.Mode = "off"
		return res, nil
	}
	n, err := s.Store.CountGoogleCopyMedia(ctx)
	if err != nil {
		return res, err
	}
	res.Remaining = n
	if n == 0 {
		return res, nil
	}
	items, err := s.Store.GoogleCopyMedia(ctx, batch)
	if err != nil {
		return res, err
	}
	if mode == "dry_run" {
		for i, m := range items {
			if i == 5 {
				break
			}
			log.Printf("seed photo purge: dry run, would delete %s (media %s, vendor %s)", m.ObjectKey, m.ID, m.OwnerID)
		}
		return res, nil
	}
	if s.Media == nil {
		return res, fmt.Errorf("seed photo purge: R2 isn't configured on this worker, nothing deleted")
	}
	for _, m := range items {
		if ctx.Err() != nil {
			break
		}
		keys := []string{m.ObjectKey}
		if m.ThumbKey != "" {
			keys = append(keys, m.ThumbKey)
		}
		ok := true
		for _, key := range keys {
			if key == "" {
				continue
			}
			if err := s.Media.Delete(ctx, key); err != nil {
				log.Printf("seed photo purge: delete R2 object %s of media %s: %v", key, m.ID, err)
				ok = false
			}
		}
		if !ok {
			res.Failed++
			continue // the row stays, so the next run tries again
		}
		gone, err := s.Store.DeleteGoogleCopyMedia(ctx, m.ID)
		if err != nil {
			log.Printf("seed photo purge: delete media row %s: %v", m.ID, err)
			res.Failed++
			continue
		}
		if gone {
			res.Deleted++
			res.Remaining--
		}
	}
	return res, nil
}
