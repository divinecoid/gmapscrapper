package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"time"

	"gmapscraper/internal/scraper"
	"gmapscraper/internal/store"
)

// Status job.
const (
	StatusRunning = "running"
	StatusDone    = "done"
	StatusStopped = "stopped"
	StatusError   = "error"
)

// RunFunc menjalankan scraping; diganti dengan fungsi tiruan saat test.
type RunFunc func(ctx context.Context, opt scraper.Options, ev scraper.Events) error

// Job adalah potret keadaan satu proses scraping.
type Job struct {
	ID          string   `json:"id"`
	Queries     []string `json:"queries"`
	QueriesDone int      `json:"queriesDone"`
	Status      string   `json:"status"`
	Message     string   `json:"message"`
	Found       int      `json:"found"`     // tempat baru yang akan diambil
	Processed   int      `json:"processed"` // sudah diambil, berhasil atau tidak
	Failed      int      `json:"failed"`
	Skipped     int      `json:"skipped"` // duplikat yang tidak disimpan
	Warnings    []string `json:"warnings"`
	// Results hanya berisi data yang baru disimpan oleh job ini.
	Results []scraper.Place `json:"results"`
}

var errBusy = errors.New("masih ada proses yang berjalan")

const resultBatchSize = 50

type jobBatch struct {
	Job  *Job `json:"job"`
	Next int  `json:"next"`
	More bool `json:"more"`
}

// Manager menjalankan satu job dalam satu waktu dan menyimpan job terakhir.
// Semua data hasil scraping disimpan ke database.
type Manager struct {
	run   RunFunc
	store *store.Store

	mu       sync.Mutex
	job      *Job
	cancel   context.CancelFunc
	done     chan struct{}
	changed  chan struct{}
	stopped  bool
	storeErr error // database gagal; job dibatalkan
}

// NewManager membuat Manager.
func NewManager(run RunFunc, db *store.Store) *Manager {
	return &Manager{run: run, store: db, changed: make(chan struct{})}
}

// Start memulai job baru di background.
func (m *Manager) Start(opt scraper.Options) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.job != nil && m.job.Status == StatusRunning {
		return Job{}, errBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &Job{
		ID:       time.Now().Format("20060102-150405.000000000"),
		Queries:  slices.Clone(opt.Queries),
		Status:   StatusRunning,
		Message:  "Memulai...",
		Warnings: []string{},
		Results:  []scraper.Place{},
	}
	m.job, m.cancel, m.stopped, m.storeErr = job, cancel, false, nil
	m.done = make(chan struct{})
	m.notifyLocked()

	opt.Known = func(mapsURL string) bool {
		has, err := m.store.Has(mapsURL)
		if err != nil {
			// Aman diteruskan: Insert tetap menolak duplikat.
			log.Printf("gagal cek database: %v", err)
		}
		return has
	}

	go m.execute(ctx, cancel, job, opt, m.done)
	return m.snapshotLocked(), nil
}

func (m *Manager) execute(ctx context.Context, cancel context.CancelFunc, job *Job, opt scraper.Options, done chan struct{}) {
	defer close(done)
	defer cancel()

	err := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("scraper crash: %v", r)
			}
		}()
		return m.run(ctx, opt, &jobEvents{m: m, job: job})
	}()

	m.mu.Lock()
	defer m.mu.Unlock()
	summary := fmt.Sprintf("%d data baru disimpan, %d duplikat dilewati.", len(job.Results), job.Skipped)
	switch {
	case m.storeErr != nil:
		job.Status = StatusError
		job.Message = "Gagal menyimpan ke database: " + m.storeErr.Error()
	case m.stopped:
		job.Status = StatusStopped
		job.Message = "Dihentikan. " + summary
	case err != nil:
		job.Status = StatusError
		job.Message = err.Error()
	default:
		job.Status = StatusDone
		job.Message = "Selesai. " + summary
		if n := len(job.Warnings); n > 0 {
			job.Message += fmt.Sprintf(" %d kata kunci gagal.", n)
		}
	}
	log.Printf("job %s: %s (%s)", job.ID, job.Status, job.Message)
	m.notifyLocked()
}

func (m *Manager) notifyLocked() {
	close(m.changed)
	m.changed = make(chan struct{})
}

// nextBatch reads a bounded snapshot and returns the notification channel
// under the same lock so a subscriber cannot miss a result or job transition.
func (m *Manager) nextBatch(id string, offset int, status string, initial bool) (*jobBatch, <-chan struct{}) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.job == nil {
		if initial {
			return &jobBatch{}, m.changed
		}
		return nil, m.changed
	}
	job := *m.job
	if id != job.ID || offset > len(job.Results) {
		offset = 0
	}
	available := len(job.Results) - offset
	if !initial && id == job.ID && status == job.Status && available < resultBatchSize &&
		(job.Status == StatusRunning || available == 0) {
		return nil, m.changed
	}
	next := offset
	if available >= resultBatchSize || job.Status != StatusRunning {
		next += min(available, resultBatchSize)
	}
	more := job.Status != StatusRunning && next < len(job.Results)
	job.Results = slices.Clone(job.Results[offset:next:next])
	job.Warnings = slices.Clone(job.Warnings)
	return &jobBatch{Job: &job, Next: next, More: more}, m.changed
}

// Current mengembalikan job terakhir.
func (m *Manager) Current() (Job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job == nil {
		return Job{}, false
	}
	return m.snapshotLocked(), true
}

// Stop menghentikan job yang sedang berjalan.
func (m *Manager) Stop() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job == nil || m.job.Status != StatusRunning {
		return false
	}
	m.stopped = true
	m.job.Message = "Menghentikan..."
	m.cancel()
	return true
}

// Wait menunggu job terakhir benar-benar selesai.
func (m *Manager) Wait(ctx context.Context) {
	m.mu.Lock()
	done := m.done
	m.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (m *Manager) snapshotLocked() Job {
	j := *m.job
	j.Results = slices.Clone(m.job.Results)
	j.Warnings = slices.Clone(m.job.Warnings)
	return j
}

// jobEvents meneruskan kejadian dari scraper ke satu job.
type jobEvents struct {
	m   *Manager
	job *Job
}

func (e *jobEvents) update(fn func(j *Job)) {
	e.m.mu.Lock()
	defer e.m.mu.Unlock()
	fn(e.job)
}

func (e *jobEvents) Status(msg string) { e.update(func(j *Job) { j.Message = msg }) }

func (e *jobEvents) Found(total int) { e.update(func(j *Job) { j.Found = total }) }

// Result langsung menyimpan data ke database, jadi data yang sudah diambil
// tidak hilang walaupun proses terputus.
func (e *jobEvents) Result(p scraper.Place) {
	saved, inserted, err := e.m.store.Insert(p)
	e.update(func(j *Job) {
		j.Processed++
		switch {
		case errors.Is(err, store.ErrInvalid):
			log.Printf("data ditolak (%s): %v", p.MapsURL, err)
			j.Failed++
		case err != nil:
			log.Printf("gagal simpan %q: %v", p.Name, err)
			j.Failed++
			e.m.storeErr = err
			e.m.cancel()
		case !inserted:
			j.Skipped++
		default:
			j.Results = append(j.Results, saved)
			if len(j.Results)%resultBatchSize == 0 {
				e.m.notifyLocked()
			}
		}
	})
}

func (e *jobEvents) Failed(mapsURL string, err error) {
	log.Printf("gagal ambil %s: %v", mapsURL, err)
	e.update(func(j *Job) {
		j.Processed++
		j.Failed++
	})
}

func (e *jobEvents) Skipped(n int) { e.update(func(j *Job) { j.Skipped += n }) }

func (e *jobEvents) QueryDone(query string, err error) {
	if err != nil {
		log.Printf("kata kunci %q gagal: %v", query, err)
	}
	e.update(func(j *Job) {
		j.QueriesDone++
		if err != nil {
			j.Warnings = append(j.Warnings, fmt.Sprintf("%s: %v", query, err))
		}
	})
}
