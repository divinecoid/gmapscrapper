package server

import (
	"testing"

	"gmapscraper/internal/scraper"
)

func TestJobBatchesWaitForFiftyAndFlushOnTermination(t *testing.T) {
	m := NewManager(nil, nil)
	m.job = &Job{ID: "job", Status: StatusRunning, Results: make([]scraper.Place, 49)}

	initial, _ := m.nextBatch("", 0, "", true)
	if initial.Job.ID != "job" || initial.Next != 0 || len(initial.Job.Results) != 0 {
		t.Fatalf("initial message: %+v", initial)
	}
	if batch, _ := m.nextBatch("job", 0, StatusRunning, false); batch != nil {
		t.Fatal("sent a partial batch while running")
	}

	m.job.Results = append(m.job.Results, scraper.Place{})
	batch, _ := m.nextBatch("job", 0, StatusRunning, false)
	if batch == nil || batch.Next != 50 || len(batch.Job.Results) != 50 {
		t.Fatalf("first full batch: %+v", batch)
	}

	m.job.Results = append(m.job.Results, make([]scraper.Place, 73)...)
	m.job.Status = StatusStopped
	for _, expected := range []struct{ after, next, size int }{{50, 100, 50}, {100, 123, 23}} {
		batch, _ := m.nextBatch("job", expected.after, StatusStopped, false)
		if batch == nil || batch.Next != expected.next || len(batch.Job.Results) != expected.size {
			t.Fatalf("after %d: %+v", expected.after, batch)
		}
	}
	if batch, _ := m.nextBatch("job", 123, StatusStopped, false); batch != nil {
		t.Fatal("sent a duplicate terminal batch")
	}
}
