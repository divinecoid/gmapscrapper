package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"gmapscraper/internal/scraper"
	"gmapscraper/internal/store"
	"gmapscraper/internal/store/storetest"
)

func fakePlace(id int) scraper.Place {
	return scraper.Place{
		Name: "=HYPERLINK(1)", Phone: "081234567890", Address: fmt.Sprintf("Jl. A, No. %d", id),
		MapsURL: fmt.Sprintf("https://www.google.com/maps/place/x/data=!1s0x1:0x%d", id),
	}
}

// fakeRun meniru scraper: setiap kata kunci menghasilkan tempat 1.
func fakeRun(ctx context.Context, opt scraper.Options, ev scraper.Events) error {
	ev.Found(1)
	if p := fakePlace(1); !opt.Known(p.MapsURL) {
		ev.Result(p)
	} else {
		ev.Skipped(1)
	}
	if opt.Queries[0] == "lama" {
		<-ctx.Done()
		return ctx.Err()
	}
	for i, q := range opt.Queries {
		var err error
		if i > 0 {
			ev.Skipped(1)
		}
		if q == "kosong" {
			err = errors.New("tidak ada hasil")
		}
		ev.QueryDone(q, err)
	}
	return nil
}

func setup(t *testing.T, run RunFunc) (*Manager, http.Handler, *store.Store) {
	t.Helper()
	db := storetest.Open(t)
	m := NewManager(run, db)
	return m, New(m, Config{}), db
}

func call(h http.Handler, method, path, body string, header map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:8787"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range header {
		if k == "Host" {
			r.Host = v
			continue
		}
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func wait(t *testing.T, m *Manager) Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m.Wait(ctx)
	job, ok := m.Current()
	if !ok || job.Status == StatusRunning {
		t.Fatalf("job belum selesai: %+v", job)
	}
	return job
}

func start(t *testing.T, m *Manager, h http.Handler, body string) Job {
	t.Helper()
	if w := call(h, "POST", "/api/jobs", body, nil); w.Code != 202 {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	return wait(t, m)
}

func TestGuard(t *testing.T) {
	_, h, _ := setup(t, fakeRun)
	cases := []struct {
		name   string
		header map[string]string
		want   int
	}{
		{"tanpa origin", nil, 200},
		{"extension", map[string]string{"Origin": "chrome-extension://abc"}, 200},
		{"website lain", map[string]string{"Origin": "https://evil.example"}, 403},
		{"dns rebinding", map[string]string{"Host": "evil.example:8787"}, 403},
	}
	for _, c := range cases {
		for _, path := range []string{"/api/health", "/api/places"} {
			if got := call(h, "GET", path, "", c.header).Code; got != c.want {
				t.Errorf("%s %s: status %d, want %d", c.name, path, got, c.want)
			}
		}
	}
}

func TestValidation(t *testing.T) {
	_, h, _ := setup(t, fakeRun)
	many := make([]string, limitQueries+1)
	for i := range many {
		many[i] = fmt.Sprintf(`"q%d"`, i)
	}
	for _, body := range []string{
		`{}`, `{"queries":[" ",""]}`, `{"queries":[` + strings.Join(many, ",") + `]}`,
		`{"queries":["a"],"max":501}`, `{"queries":["a"],"concurrency":6}`, `{"queries":["a"],"lat":1}`, `bukan json`,
	} {
		if got := call(h, "POST", "/api/jobs", body, nil).Code; got != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", body, got)
		}
	}
	got := call(h, "POST", "/api/jobs", `{"queries":["a"]}`, map[string]string{"Content-Type": "text/plain"}).Code
	if got != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain: status %d, want 415", got)
	}
}

func TestCleanQueries(t *testing.T) {
	got, err := cleanQueries([]string{"  pabrik   plastik ", "", "Pabrik Plastik", "gudang"})
	if want := []string{"pabrik plastik", "gudang"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q (%v), want %q", got, err, want)
	}
}

func TestBatchJob(t *testing.T) {
	m, h, _ := setup(t, fakeRun)
	job := start(t, m, h, `{"queries":["a","kosong","b"]}`)
	if job.Status != StatusDone || job.QueriesDone != 3 || job.Skipped != 2 {
		t.Errorf("job: %+v", job)
	}
	if len(job.Warnings) != 1 || !strings.HasPrefix(job.Warnings[0], "kosong: ") || !strings.Contains(job.Message, "1 kata kunci gagal") {
		t.Errorf("warnings %q message %q", job.Warnings, job.Message)
	}
}

func TestSecondRunDoesNotRecordAgain(t *testing.T) {
	m, h, db := setup(t, fakeRun)
	first := start(t, m, h, `{"queries":["a"]}`)
	if len(first.Results) != 1 || first.Results[0].CreatedAt.IsZero() {
		t.Fatalf("run pertama: %+v", first)
	}
	second := start(t, m, h, `{"queries":["a"]}`)
	if second.Status != StatusDone || len(second.Results) != 0 || second.Skipped != 1 {
		t.Errorf("run kedua: %+v", second)
	}
	if n, _ := db.Count(); n != 1 {
		t.Errorf("isi database %d, want 1", n)
	}
	// Tidak ada data baru, tapi seluruh database tetap bisa diexport.
	if got := call(h, "GET", "/api/jobs/current/export?format=csv", "", nil).Code; got != 404 {
		t.Errorf("export job kosong: %d", got)
	}
	if got := call(h, "GET", "/api/places/export?format=csv", "", nil).Code; got != 200 {
		t.Errorf("export semua: %d", got)
	}
}

// Tempat dengan ID berbeda tapi isinya sama ditolak saat disimpan.
func TestDuplicateContentCountedAsSkipped(t *testing.T) {
	run := func(_ context.Context, _ scraper.Options, ev scraper.Events) error {
		a, b := fakePlace(1), fakePlace(1)
		b.MapsURL = fakePlace(2).MapsURL
		ev.Result(a)
		ev.Result(b)
		ev.Result(scraper.Place{MapsURL: fakePlace(3).MapsURL}) // tanpa nama
		return nil
	}
	m, h, db := setup(t, run)
	job := start(t, m, h, `{"queries":["a"]}`)
	if len(job.Results) != 1 || job.Skipped != 1 || job.Failed != 1 || job.Processed != 3 {
		t.Errorf("job: %+v", job)
	}
	if n, _ := db.Count(); n != 1 {
		t.Errorf("isi database %d, want 1", n)
	}
}

func TestDatabaseFailureStopsJob(t *testing.T) {
	var db *store.Store
	run := func(ctx context.Context, _ scraper.Options, ev scraper.Events) error {
		db.Close()
		ev.Result(fakePlace(1))
		<-ctx.Done()
		return ctx.Err()
	}
	m, h, opened := setup(t, run)
	db = opened
	job := start(t, m, h, `{"queries":["a"]}`)
	if job.Status != StatusError || !strings.Contains(job.Message, "database") {
		t.Errorf("job: %+v", job)
	}
}

func TestJobAndExport(t *testing.T) {
	m, h, _ := setup(t, fakeRun)

	if got := call(h, "GET", "/api/jobs/current", "", nil).Code; got != 404 {
		t.Fatalf("sebelum job: %d", got)
	}
	if got := call(h, "GET", "/api/places/export?format=csv", "", nil).Code; got != 404 {
		t.Fatalf("database kosong: %d", got)
	}
	start(t, m, h, `{"queries":["pabrik"]}`)

	var job Job
	if err := json.Unmarshal(call(h, "GET", "/api/jobs/current", "", nil).Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	if job.Status != StatusDone || len(job.Results) != 1 {
		t.Fatalf("job: %+v", job)
	}
	var summary struct{ Total int }
	if err := json.Unmarshal(call(h, "GET", "/api/places", "", nil).Body.Bytes(), &summary); err != nil || summary.Total != 1 {
		t.Errorf("total %d err %v", summary.Total, err)
	}

	created := job.Results[0].CreatedAt.Local().Format("2006-01-02 15:04:05")
	csv := call(h, "GET", "/api/jobs/current/export?format=csv", "", nil).Body.String()
	for _, want := range []string{"Created At", created, "'=HYPERLINK(1)", `"Jl. A, No. 1"`} {
		if !strings.Contains(csv, want) {
			t.Errorf("csv tidak berisi %q: %s", want, csv)
		}
	}
	if all := call(h, "GET", "/api/places/export?format=csv", "", nil).Body.String(); all != csv {
		t.Errorf("export database harus sama dengan export job:\n%s\n%s", all, csv)
	}

	body, _ := io.ReadAll(call(h, "GET", "/api/places/export?format=xlsx", "", nil).Body)
	f, err := excelize.OpenReader(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if phone, _ := f.GetCellValue("Hasil", "E2"); phone != "081234567890" {
		t.Errorf("telepon di xlsx = %q", phone)
	}
	if got, _ := f.GetCellValue("Hasil", "G2"); got != created {
		t.Errorf("created at di xlsx = %q, want %q", got, created)
	}
	if formula, _ := f.GetCellFormula("Hasil", "B2"); formula != "" {
		t.Errorf("nama tidak boleh jadi rumus: %q", formula)
	}
}

func TestBusyAndStop(t *testing.T) {
	m, h, db := setup(t, fakeRun)
	call(h, "POST", "/api/jobs", `{"queries":["lama"]}`, nil)
	if got := call(h, "POST", "/api/jobs", `{"queries":["lain"]}`, nil).Code; got != 409 {
		t.Errorf("job kedua: %d, want 409", got)
	}
	// Data sudah masuk database sebelum job selesai.
	deadline := time.Now().Add(5 * time.Second)
	for n := 0; n == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		n, _ = db.Count()
	}
	if got := call(h, "POST", "/api/jobs/current/stop", "", nil).Code; got != 202 {
		t.Errorf("stop: %d", got)
	}
	if job := wait(t, m); job.Status != StatusStopped {
		t.Errorf("status %s, want stopped", job.Status)
	}
	if n, _ := db.Count(); n != 1 {
		t.Errorf("data harus tetap tersimpan setelah stop: %d", n)
	}
}
