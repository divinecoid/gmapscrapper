package scraper

import (
	"context"
	"errors"
	"slices"
	"testing"
)

type logEvents struct {
	found, skipped int
	results        []string
	done, failed   []string
}

func (e *logEvents) Status(string)        {}
func (e *logEvents) Found(n int)          { e.found = n }
func (e *logEvents) Result(p Place)       { e.results = append(e.results, p.MapsURL) }
func (e *logEvents) Failed(string, error) {}
func (e *logEvents) Skipped(n int)        { e.skipped += n }
func (e *logEvents) QueryDone(q string, err error) {
	e.done = append(e.done, q)
	if err != nil {
		e.failed = append(e.failed, q)
	}
}

// fakeSearch membalas daftar link per kata kunci; kata kunci lain gagal.
func fakeSearch(data map[string][]string) searchFunc {
	return func(q string, onLinks func([]string)) ([]string, *Place, error) {
		links, ok := data[q]
		if !ok {
			return nil, nil, errors.New("tidak ada hasil")
		}
		onLinks(links)
		return links, nil, nil
	}
}

func fetchOK(links []string, ev Events) error {
	for _, l := range links {
		ev.Result(Place{MapsURL: l})
	}
	return nil
}

func TestBatchMergesWithoutDuplicates(t *testing.T) {
	search := fakeSearch(map[string][]string{"a": {"u1", "u2"}, "b": {"u2", "u3"}, "c": {"u1"}})
	ev := &logEvents{}
	if err := runBatch(context.Background(), []string{"a", "x", "b", "c"}, nil, search, fetchOK, ev); err != nil {
		t.Fatal(err)
	}
	if want := []string{"u1", "u2", "u3"}; !slices.Equal(ev.results, want) {
		t.Errorf("results %v, want %v", ev.results, want)
	}
	if ev.found != 3 || ev.skipped != 2 {
		t.Errorf("found %d skipped %d, want 3 dan 2", ev.found, ev.skipped)
	}
	if !slices.Equal(ev.done, []string{"a", "x", "b", "c"}) || !slices.Equal(ev.failed, []string{"x"}) {
		t.Errorf("done %v failed %v", ev.done, ev.failed)
	}
}

func TestBatchSinglePlaceDeduplicated(t *testing.T) {
	single := func(string, func([]string)) ([]string, *Place, error) {
		return nil, &Place{MapsURL: "u1"}, nil
	}
	ev := &logEvents{}
	if err := runBatch(context.Background(), []string{"a", "b"}, nil, single, fetchOK, ev); err != nil {
		t.Fatal(err)
	}
	if len(ev.results) != 1 || ev.skipped != 1 {
		t.Errorf("results %v skipped %d", ev.results, ev.skipped)
	}
}

func TestBatchRetriesFailedPlaceOnNextQuery(t *testing.T) {
	calls := 0
	fetch := func(links []string, ev Events) error {
		calls++
		if calls == 1 {
			ev.Failed(links[0], errors.New("timeout"))
			return nil
		}
		return fetchOK(links, ev)
	}
	ev := &logEvents{}
	search := fakeSearch(map[string][]string{"a": {"u1"}, "b": {"u1"}})
	if err := runBatch(context.Background(), []string{"a", "b"}, nil, search, fetch, ev); err != nil {
		t.Fatal(err)
	}
	if len(ev.results) != 1 || ev.skipped != 0 {
		t.Errorf("results %v skipped %d", ev.results, ev.skipped)
	}
}

func TestBatchSkipsKnownPlaces(t *testing.T) {
	known := func(u string) bool { return u == "u1" }
	search := fakeSearch(map[string][]string{"a": {"u1", "u2"}})
	ev := &logEvents{}
	if err := runBatch(context.Background(), []string{"a"}, known, search, fetchOK, ev); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ev.results, []string{"u2"}) || ev.found != 1 || ev.skipped != 1 {
		t.Errorf("results %v found %d skipped %d", ev.results, ev.found, ev.skipped)
	}
}

func TestBatchErrors(t *testing.T) {
	if err := runBatch(context.Background(), []string{"x", "y"}, nil, fakeSearch(nil), fetchOK, &logEvents{}); err == nil {
		t.Error("semua gagal harus error")
	}

	searches := 0
	captcha := func(string, func([]string)) ([]string, *Place, error) {
		searches++
		return nil, nil, ErrCaptcha
	}
	err := runBatch(context.Background(), []string{"a", "b"}, nil, captcha, fetchOK, &logEvents{})
	if !errors.Is(err, ErrCaptcha) || searches != 1 {
		t.Errorf("captcha harus langsung berhenti: err=%v searches=%d", err, searches)
	}

	ctx, cancel := context.WithCancel(context.Background())
	fetch := func([]string, Events) error { cancel(); return ctx.Err() }
	ev := &logEvents{}
	err = runBatch(ctx, []string{"a", "b"}, nil, fakeSearch(map[string][]string{"a": {"u1"}, "b": {"u2"}}), fetch, ev)
	if !errors.Is(err, context.Canceled) || len(ev.done) != 0 {
		t.Errorf("stop: err=%v done=%v", err, ev.done)
	}
}
