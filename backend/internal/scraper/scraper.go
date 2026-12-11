// Package scraper mengambil data bisnis dari Google Maps memakai Chrome yang
// dikendalikan lewat DevTools Protocol.
package scraper

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"sync"
	"time"

	"github.com/chromedp/chromedp"
)

// Place adalah data satu bisnis.
type Place struct {
	ID      int64  `json:"id,omitempty"` // diisi oleh penyimpanan
	Name    string `json:"name"`
	Address string `json:"address"`
	Website string `json:"website"`
	Phone   string `json:"phone"`
	MapsURL string `json:"mapsUrl"`
	// CreatedAt adalah waktu data pertama kali disimpan ke database; diisi
	// oleh penyimpanan, bukan oleh scraper.
	CreatedAt time.Time `json:"createdAt"`
	// ContactedAt adalah waktu bisnis ini ditandai sudah dihubungi; nil
	// berarti belum.
	ContactedAt     *time.Time `json:"contactedAt"`
	LastContactedAt *time.Time `json:"lastContactedAt"`
	// PhoneType adalah jenis nomor telepon (HP, kantor, dan seterusnya);
	// diisi oleh penyimpanan saat data dibaca.
	PhoneType    string `json:"phoneType,omitempty"`
	PhoneCountry string `json:"phoneCountry,omitempty"`
	// GetcontactName adalah nama pemilik nomor menurut Getcontact, diisi
	// manual lewat dashboard.
	GetcontactName string `json:"getcontactName"`
	Origin         string `json:"origin"`
	LeadType       string `json:"leadType"`
}

// Options mengatur satu kali proses scraping.
type Options struct {
	Queries     []string // dijalankan berurutan, hasilnya digabung
	Lat, Lng    *float64 // area pencarian, berlaku untuk semua kata kunci
	Zoom        int
	Max         int // maksimal hasil per kata kunci
	Concurrency int
	ShowBrowser bool
	ChromePath  string // kosong = deteksi otomatis
	// NoSandbox mematikan sandbox Chrome. Hanya untuk container, yang tidak
	// mengizinkan sandbox tersebut.
	NoSandbox bool
	// Known melaporkan tempat yang datanya sudah dimiliki, supaya detailnya
	// tidak diambil lagi. Boleh nil.
	Known func(mapsURL string) bool
}

// Events dipanggil selama proses berjalan. Bisa dipanggil dari beberapa
// goroutine sekaligus.
type Events interface {
	Status(msg string)
	// Found melaporkan total tempat unik yang ditemukan sejauh ini.
	Found(total int)
	Result(p Place)
	Failed(mapsURL string, err error)
	// Skipped menambah jumlah tempat yang dilewati karena sudah diambil.
	Skipped(n int)
	// QueryDone dipanggil setelah satu kata kunci selesai; err tidak nil
	// kalau kata kunci itu gagal.
	QueryDone(query string, err error)
}

// ErrCaptcha berarti Google meminta verifikasi. Scraper berhenti, tidak
// mencoba melewatinya.
var ErrCaptcha = errors.New("Google meminta CAPTCHA. Tunggu beberapa saat, kurangi jumlah tab paralel, lalu coba lagi")

var errNoResults = errors.New("tidak ada hasil untuk kata kunci ini")

const (
	pageTimeout  = 60 * time.Second
	placeTimeout = 45 * time.Second
	scrollPause  = 1200 * time.Millisecond
	maxIdleRound = 10 // berhenti scroll kalau tidak ada hasil baru
)

// Run mencari tiap kata kunci lalu mengambil detail tiap tempat, memakai satu
// browser untuk semuanya.
func Run(ctx context.Context, opt Options, ev Events) error {
	if len(opt.Queries) == 0 {
		return errors.New("kata kunci kosong")
	}

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(ctx, allocatorOptions(opt)...)
	defer cancelAlloc()
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	defer cancelBrowser()

	ev.Status("Membuka browser...")
	// Run pertama tidak boleh pakai timeout, karena akan ikut mematikan browser.
	if err := chromedp.Run(browserCtx); err != nil {
		return fmt.Errorf("gagal menjalankan Chrome/Edge: %w", err)
	}

	searched := false
	search := func(query string, onLinks func([]string)) ([]string, *Place, error) {
		if searched {
			// Jeda antar kata kunci.
			if err := sleep(browserCtx, time.Second+rand.N(2*time.Second)); err != nil {
				return nil, nil, err
			}
		}
		searched = true
		searchURL, err := BuildSearchURL(query, opt)
		if err != nil {
			return nil, nil, err
		}
		return collect(browserCtx, searchURL, opt.Max, onLinks)
	}
	fetch := func(links []string, ev Events) error {
		return fetchAll(browserCtx, links, opt.Concurrency, ev)
	}

	err := runBatch(browserCtx, opt.Queries, opt.Known, search, fetch, ev)
	if err != nil && ctx.Err() == nil && browserCtx.Err() != nil && !errors.Is(err, ErrCaptcha) {
		return errors.New("browser tertutup atau koneksinya terputus")
	}
	return err
}

func allocatorOptions(opt Options) []chromedp.ExecAllocatorOption {
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts,
		chromedp.Flag("headless", !opt.ShowBrowser),
		chromedp.Flag("lang", "id-ID"),
		chromedp.Flag("blink-settings", "imagesEnabled=false"),
		chromedp.WindowSize(1366, 900),
	)
	if opt.NoSandbox {
		opts = append(opts, chromedp.NoSandbox)
	}
	if path := browserPath(opt.ChromePath); path != "" {
		opts = append(opts, chromedp.ExecPath(path))
	}
	return opts
}

// browserPath memakai path dari user. Kalau kosong, chromedp mencari Chrome
// sendiri; Edge dipakai hanya kalau Chrome tidak ada.
func browserPath(custom string) string {
	if custom != "" {
		return custom
	}
	chrome := []string{
		os.Getenv("ProgramFiles") + `\Google\Chrome\Application\chrome.exe`,
		os.Getenv("ProgramFiles(x86)") + `\Google\Chrome\Application\chrome.exe`,
		os.Getenv("LOCALAPPDATA") + `\Google\Chrome\Application\chrome.exe`,
	}
	edge := []string{
		os.Getenv("ProgramFiles(x86)") + `\Microsoft\Edge\Application\msedge.exe`,
		os.Getenv("ProgramFiles") + `\Microsoft\Edge\Application\msedge.exe`,
	}
	for _, p := range append(chrome, edge...) {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func runWithTimeout(ctx context.Context, d time.Duration, actions ...chromedp.Action) error {
	tctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return chromedp.Run(tctx, actions...)
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// waitPageState menunggu sampai halaman pencarian bisa dikenali.
func waitPageState(ctx context.Context) (string, error) {
	deadline := time.Now().Add(pageTimeout)
	for time.Now().Before(deadline) {
		var state string
		// Evaluate bisa gagal sesaat ketika halaman sedang berpindah.
		if err := runWithTimeout(ctx, 10*time.Second, chromedp.Evaluate(jsPageState, &state)); err == nil && state != "" {
			return state, nil
		}
		if err := sleep(ctx, 500*time.Millisecond); err != nil {
			return "", err
		}
	}
	return "", errors.New("tidak ada hasil, atau halaman Google Maps gagal dimuat")
}

// collect membuka halaman pencarian dan mengumpulkan link tempat. Kalau Google
// langsung membuka satu tempat, datanya dikembalikan lewat single.
func collect(ctx context.Context, searchURL string, limit int, onLinks func([]string)) (links []string, single *Place, err error) {
	if err := runWithTimeout(ctx, pageTimeout, chromedp.Navigate(searchURL)); err != nil {
		return nil, nil, fmt.Errorf("gagal membuka Google Maps: %w", err)
	}

	state, err := waitPageState(ctx)
	if err != nil {
		return nil, nil, err
	}
	if state == "consent" {
		var clicked bool
		if err := runWithTimeout(ctx, 10*time.Second, chromedp.Evaluate(jsRejectConsent, &clicked)); err != nil || !clicked {
			return nil, nil, errors.New("halaman persetujuan cookie Google tidak bisa dilewati; coba aktifkan \"Tampilkan jendela browser\"")
		}
		if err := sleep(ctx, 2*time.Second); err != nil {
			return nil, nil, err
		}
		if state, err = waitPageState(ctx); err != nil {
			return nil, nil, err
		}
	}

	switch state {
	case "captcha":
		return nil, nil, ErrCaptcha
	case "empty":
		return nil, nil, errNoResults
	case "place":
		p, err := readPlace(ctx)
		if err != nil {
			return nil, nil, err
		}
		return nil, &p, nil
	}

	seen := make(map[string]bool)
	idle := 0
	for len(links) < limit && idle < maxIdleRound {
		var page struct {
			Links []string `json:"links"`
			End   bool     `json:"end"`
		}
		if err := runWithTimeout(ctx, 15*time.Second, chromedp.Evaluate(jsCollectAndScroll, &page)); err != nil {
			return nil, nil, fmt.Errorf("gagal membaca daftar hasil: %w", err)
		}

		before := len(links)
		for _, l := range page.Links {
			key := PlaceKey(l)
			if !seen[key] && len(links) < limit {
				seen[key] = true
				links = append(links, l)
			}
		}
		onLinks(links)

		if page.End {
			break
		}
		if len(links) == before {
			idle++
		} else {
			idle = 0
		}
		if err := sleep(ctx, scrollPause); err != nil {
			return nil, nil, err
		}
	}
	if len(links) == 0 {
		return nil, nil, errNoResults
	}
	return links, nil, nil
}

// fetchAll membuka tiap link tempat memakai beberapa tab paralel.
func fetchAll(browserCtx context.Context, links []string, concurrency int, ev Events) error {
	ctx, cancel := context.WithCancelCause(browserCtx)
	defer cancel(nil)

	jobs := make(chan string)
	go func() {
		defer close(jobs)
		for _, l := range links {
			select {
			case jobs <- l:
			case <-ctx.Done():
				return
			}
		}
	}()

	var wg sync.WaitGroup
	for range max(1, min(concurrency, len(links))) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tabCtx, cancelTab := chromedp.NewContext(ctx)
			defer cancelTab()
			if err := chromedp.Run(tabCtx); err != nil {
				cancel(fmt.Errorf("gagal membuka tab: %w", err))
				return
			}
			for link := range jobs {
				p, err := fetchPlace(tabCtx, link)
				switch {
				case ctx.Err() != nil:
					return
				case errors.Is(err, ErrCaptcha):
					cancel(ErrCaptcha)
					return
				case err != nil:
					ev.Failed(link, err)
				default:
					ev.Result(p)
				}
				// Jeda acak supaya tidak membanjiri server Google.
				pause := 500*time.Millisecond + rand.N(time.Second)
				if sleep(ctx, pause) != nil {
					return
				}
			}
		}()
	}
	wg.Wait()

	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return nil
}

// fetchPlace membuka satu halaman tempat, dengan satu kali percobaan ulang.
func fetchPlace(ctx context.Context, link string) (p Place, err error) {
	for attempt := 0; attempt < 2; attempt++ {
		err = runWithTimeout(ctx, placeTimeout,
			chromedp.Navigate(withLang(link)),
			chromedp.Poll(jsPlaceReady, nil, chromedp.WithPollingInterval(300*time.Millisecond), chromedp.WithPollingTimeout(0)),
		)
		if err == nil {
			if p, err = readPlace(ctx); err == nil {
				p.MapsURL = link
				return p, nil
			}
		}
		if errors.Is(err, ErrCaptcha) || ctx.Err() != nil {
			break
		}
	}
	return Place{}, err
}

// readPlace membaca panel detail yang sedang terbuka.
func readPlace(ctx context.Context) (Place, error) {
	// Sebagian tempat memang tidak punya info apa pun, jadi timeout di sini
	// bukan error.
	_ = runWithTimeout(ctx, 8*time.Second,
		chromedp.Poll(jsDetailsReady, nil, chromedp.WithPollingInterval(300*time.Millisecond), chromedp.WithPollingTimeout(0)))
	if err := sleep(ctx, 600*time.Millisecond); err != nil {
		return Place{}, err
	}

	var raw struct {
		Captcha bool   `json:"captcha"`
		Name    string `json:"name"`
		Address string `json:"address"`
		Website string `json:"website"`
		Phone   string `json:"phone"`
	}
	var location string
	if err := runWithTimeout(ctx, 15*time.Second,
		chromedp.Evaluate(jsExtract, &raw),
		chromedp.Location(&location),
	); err != nil {
		return Place{}, err
	}
	if raw.Captcha {
		return Place{}, ErrCaptcha
	}
	p := Place{
		Name:    cleanText(raw.Name),
		Address: cleanText(raw.Address),
		Website: cleanWebsite(raw.Website),
		Phone:   cleanText(raw.Phone),
		MapsURL: location,
	}
	if p.Name == "" {
		return Place{}, errors.New("nama bisnis tidak ditemukan di halaman")
	}
	return p, nil
}
