package scraper

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// searchFunc mencari satu kata kunci. onLinks dipanggil selama daftar hasil
// terkumpul. Kalau Google langsung membuka satu tempat, datanya ada di single.
type searchFunc func(query string, onLinks func(links []string)) (links []string, single *Place, err error)

// fetchFunc mengambil detail tiap link.
type fetchFunc func(links []string, ev Events) error

// seenPlaces mengingat tempat yang datanya sudah berhasil diambil.
type seenPlaces struct {
	mu    sync.Mutex
	keys  map[string]bool
	known func(mapsURL string) bool // tempat dari proses sebelumnya; boleh nil
}

func (s *seenPlaces) add(mapsURL string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[PlaceKey(mapsURL)] = true
}

// filter memisahkan link yang belum pernah diambil.
func (s *seenPlaces) filter(links []string) (fresh []string, skipped int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range links {
		if s.keys[PlaceKey(l)] || (s.known != nil && s.known(l)) {
			skipped++
		} else {
			fresh = append(fresh, l)
		}
	}
	return fresh, skipped
}

// recorder mencatat setiap hasil sebelum meneruskannya.
type recorder struct {
	Events
	seen *seenPlaces
}

func (r recorder) Result(p Place) {
	r.seen.add(p.MapsURL)
	r.Events.Result(p)
}

// runBatch menjalankan kata kunci satu per satu dan menggabungkan hasilnya
// tanpa duplikat. Kata kunci yang gagal tidak menghentikan yang lain, kecuali
// Google meminta CAPTCHA. Error dikembalikan kalau semuanya gagal.
func runBatch(ctx context.Context, queries []string, known func(string) bool, search searchFunc, fetch fetchFunc, ev Events) error {
	seen := &seenPlaces{keys: make(map[string]bool), known: known}
	rec := recorder{Events: ev, seen: seen}
	found, succeeded := 0, 0
	var firstErr error

	for i, query := range queries {
		prefix := ""
		if len(queries) > 1 {
			prefix = fmt.Sprintf("[%d/%d] ", i+1, len(queries))
		}
		ev.Status(fmt.Sprintf("%sMencari \"%s\"...", prefix, query))

		links, single, err := search(query, func(links []string) {
			fresh, _ := seen.filter(links)
			ev.Found(found + len(fresh))
		})
		if err == nil {
			if single != nil {
				links = []string{single.MapsURL}
			}
			fresh, skipped := seen.filter(links)
			ev.Skipped(skipped)
			found += len(fresh)
			ev.Found(found)

			switch {
			case len(fresh) == 0:
			case single != nil:
				rec.Result(*single)
			default:
				ev.Status(fmt.Sprintf("%sMengambil detail %d tempat...", prefix, len(fresh)))
				err = fetch(fresh, rec)
			}
		}

		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, ErrCaptcha) {
			return err
		}
		ev.QueryDone(query, err)
		switch {
		case err == nil:
			succeeded++
		case firstErr == nil:
			firstErr = err
		}
	}

	if succeeded == 0 {
		return firstErr
	}
	return nil
}
