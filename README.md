# GMaps Scraper

Mengumpulkan **nama bisnis, alamat, website, dan nomor telepon** dari Google Maps.

- `backend/`: server Go. Menjalankan Chrome (headless) lewat [chromedp](https://github.com/chromedp/chromedp) untuk scraping, menyimpan hasilnya ke PostgreSQL, lalu menyediakan API dan export CSV/Excel. Bisa dijalankan di komputer sendiri atau di server.
- `extension/`: ekstensi **DIVINE Leads Generator** untuk Chrome/Edge, dengan tab **Scraper** dan **WA Companion**. Tidak perlu build.
- Dashboard web (dibuka di alamat server) untuk melihat lead dan menandai yang sudah dihubungi. Halamannya ada di `backend/internal/web/static/`.

## Kebutuhan

- Go 1.24 atau lebih baru
- Google Chrome atau Microsoft Edge (versi 116+)
- PostgreSQL 12 atau lebih baru

## Deploy ke server (Dokploy)

[docker-compose.yml](docker-compose.yml) menjalankan aplikasi (beserta Chromium) dan PostgreSQL-nya.

1. Buat record DNS `A` untuk domain aplikasi (misalnya `leads.divine.co.id`) ke IP server.
2. Di Dokploy, buat service **Compose** dari repository ini, branch `main`, compose path `./docker-compose.yml`.
3. Tab **Environment**, isi `API_TOKEN`, `POSTGRES_PASSWORD`, dan `ADMIN_PASSWORD` (login dashboard, minimal 10 karakter; username default `admin`, ganti lewat `ADMIN_USERNAME`). Nilai acak bisa dibuat dengan perintah ini:

   ```powershell
   $b = New-Object byte[] 32; [Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($b); -join ($b | ForEach-Object { $_.ToString('x2') })
   ```

4. Klik **Deploy**. Aplikasi terbuka di `127.0.0.1:8787` pada server (ganti lewat variabel `APP_HOST_PORT` kalau port itu sudah dipakai).
5. Sambungkan domain, sesuai reverse proxy di server:
   - **nginx di host** (dipakai di server `leads.divine.co.id`): login SSH ke server, lalu jalankan skrip di bawah. Butuh `certbot` dengan plugin nginx.

     ```bash
     curl -fsSLO https://raw.githubusercontent.com/divinecoid/gmapscrapper/main/deploy/setup-nginx.sh
     sudo bash setup-nginx.sh leads.divine.co.id 8787
     ```

     [Skrip itu](deploy/setup-nginx.sh) hanya menambah satu file konfigurasi, dan membatalkannya kalau gagal.
   - **Traefik bawaan Dokploy**: tab **Domains**, service `app`, port `8787`, HTTPS dengan Let's Encrypt, lalu deploy ulang.
6. Di ekstensi, cek alamat di **Pengaturan server**, lalu masuk memakai `ADMIN_USERNAME` dan `ADMIN_PASSWORD` yang sama dengan dashboard.
7. Untuk memindahkan data lama, klik **Import CSV ke database** dan pilih file CSV-nya.

Hal yang perlu diperhatikan:

- Siapa pun yang punya `API_TOKEN` bisa menjalankan scraping dan mengunduh seluruh data. Jangan commit atau bagikan sembarangan.
- Extension hanya diberi izin untuk `*.divine.co.id`. Untuk domain lain, tambahkan di `host_permissions` pada `extension/manifest.json`.
- `POSTGRES_PASSWORD` hanya dipakai saat database pertama kali dibuat. Data ada di volume `pgdata`; backup volume atau pakai `pg_dump`.
- IP server (data center) lebih mudah terkena CAPTCHA dari Google dibanding koneksi rumah.
- Chrome di container berjalan tanpa sandbox bawaannya (sebagai user biasa).
- Opsi "Tampilkan jendela browser" tidak tersedia di server.

## Dashboard lead

Buka alamat server di browser (`https://leads.divine.co.id`), lalu masuk dengan `ADMIN_USERNAME` dan `ADMIN_PASSWORD`.

- Daftar lead, terbaru di atas, 50 per halaman, dengan pencarian nama, alamat, dan telepon.
- Kolom **Nama Getcontact** diisi manual: ketik langsung di tabel, tersimpan saat menekan Enter atau pindah dari kolom (Esc membatalkan).
- Centang **Dihubungi** untuk menandai lead yang sudah dikontak; waktunya ikut dicatat. Hilangkan centang untuk membatalkan.
- Saring **Semua**, **Belum dihubungi**, atau **Sudah dihubungi**.
- Dengan ekstensi aktif, tombol **Chat WhatsApp** membuka chat di WhatsApp Web. Tanpa ekstensi, tombol membuka tautan `wa.me`.
- Saring jenis nomor, bisa digabung dengan saringan status:

  | Pilihan | Nomor |
  |---|---|
  | HP (08 / 628) | Awalan 081, 082, 083, 085, 087, 088, 089, juga ditulis `628…` atau `+628…` |
  | Kantor (021 dll.) | Nomor berkode area, misalnya 021, 022, 0251 |
  | Lainnya | Hotline seperti 1500xxx dan nomor bebas pulsa 0800 |
  | Tanpa nomor | Tidak mencantumkan nomor |

- Export Excel/CSV mengikuti saringan dan pencarian yang sedang dipakai.
- **Import CSV** untuk memasukkan file hasil export.

Satu akun dipakai bersama; tidak dicatat siapa yang menandai. Sesi login berlaku 7 hari dan berakhir saat server dijalankan ulang (misalnya setelah deploy). Lima kali gagal login dari satu IP memblokir IP itu selama 15 menit. Ganti password dengan mengubah `ADMIN_PASSWORD` lalu deploy ulang.

Di komputer sendiri (tanpa `API_TOKEN`), dashboard dan ekstensi bisa memakai server `http://127.0.0.1:8787` tanpa login.

## WA Companion

1. Masuk ke ekstensi dan buka WhatsApp Web. Tab **WA Companion** aktif selama tab browser yang dipilih adalah WhatsApp Web.
2. Cari kontak atau gabungkan filter **Status** dan **Tipe lead**. Klik kontak untuk mencarinya lewat **Chat baru** di halaman WhatsApp yang sama.
3. Pilih **Template chat**, lalu klik **Pesan 1**, **Pesan 2**, atau **Pesan 3** untuk mengisi draf. Tekan Enter di WhatsApp untuk mengirim.
4. Ketika pesan pertama muncul sebagai pesan keluar, lead otomatis ditandai **Sudah dihubungi**. Saat **Pesan 3** dari template muncul sebagai pesan keluar, tipe lead diubah ke **COLD** dan status **Sudah dihubungi** disimpan bersamaan. Centang atau hapus centang **Sudah dihubungi** untuk mengubah status kontak langsung dari Companion.
5. Pilih **PENDING**, **COLD**, **WARM**, **HOT**, **CLOSE WON**, **CLOSE LOST**, **INVALID**, atau **DO NOT CONTACT** untuk menyimpan tipe lead. Lead baru dan data lama mulai dari **PENDING**. Pilih **INVALID** jika nomor tidak terdaftar di WhatsApp. Tombol ini tetap tersedia jika chat gagal dibuka. Gunakan **DO NOT CONTACT** untuk lead yang ingin dilewati.
6. Ubah **Sudah dihubungi**, **Tipe lead**, atau **Nama Getcontact** langsung pada kartu di daftar. Nama tersimpan otomatis dan border kolom menjadi hijau setelah penyimpanan berhasil.

Pembaruan ini memerlukan backend yang sudah mendukung login ekstensi. Sesi ekstensi berlaku sampai keluar dari ekstensi, browser ditutup, server dimulai ulang, atau masa sesi server habis.

Menu **Template WhatsApp** di dashboard memuat empat template awal. Klik nama template untuk mengedit, atau klik **Tambah template** untuk membuat rangkaian tiga intro baru. Gunakan `<COMPANY>` di pesan untuk menyisipkan nama perusahaan. Pilih ulang lead di WA Companion untuk mengambil versi terbaru.

## Cara pakai di komputer sendiri

### 1. Atur koneksi database, lalu jalankan server

Salin `backend/.env.example` menjadi `backend/.env`, lalu isi `PGPASSWORD`. File `.env` tidak ikut di-commit. Database `gmapscraper` dan tabelnya dibuat otomatis (user-nya perlu hak `CREATEDB`, atau buat database-nya sendiri lebih dulu).

```powershell
cd backend
go run .
```

Biarkan terminalnya terbuka. Server hanya bisa diakses dari komputer ini (`http://127.0.0.1:8787`).

Opsi:

| Flag | Default | Fungsi |
|---|---|---|
| `-listen` | `127.0.0.1:8787` | Alamat server (env `LISTEN_ADDR`). Samakan dengan "Pengaturan server" di extension. Selain loopback wajib memakai env `API_TOKEN`. |
| `-chrome` | otomatis | Path `chrome.exe` atau `msedge.exe` (env `CHROME_PATH`). |
| `-env` | `.env` | File pengaturan. Variabel environment yang sudah ada didahulukan. |
| `-import` | | Import file CSV ke database lalu keluar. |

### 2. Pasang extension

1. Buka `chrome://extensions` (Edge: `edge://extensions`).
2. Aktifkan **Developer mode**.
3. Klik **Load unpacked**, pilih folder `extension`.
4. Klik ikon **DIVINE Leads Generator** di toolbar. Side panel akan terbuka.

Kalau ekstensi sudah terpasang, klik **Reload** di halaman ekstensi dan muat ulang tab dashboard dan WhatsApp Web yang masih terbuka.

### 3. Scrape

1. Isi kata kunci, satu per baris (maks. 50). Atau buka Google Maps, cari sesuatu, lalu klik **Tambah dari tab Google Maps aktif** supaya kata kunci ditambahkan dan area petanya terisi.
2. Atur **Maks. per kata kunci** (1-500) dan **Tab paralel** (1-5).
3. Klik **Mulai scrape**. Hasil muncul satu per satu.
4. Download hasilnya: **data baru** (hanya yang baru disimpan oleh proses terakhir) atau **semua data** (seluruh isi database).

### Banyak kata kunci

Kata kunci dijalankan berurutan dan hasilnya digabung jadi satu. Tempat yang sama (berdasarkan ID tempat di Google Maps) hanya diambil sekali. Cabang berbeda tetap dihitung sebagai tempat berbeda, walaupun namanya sama.

- Kalau satu kata kunci gagal atau tidak ada hasil, yang lain tetap jalan dan kegagalannya ditampilkan di panel.
- Kalau muncul CAPTCHA, seluruh proses berhenti.
- Area peta (kalau diisi) berlaku untuk semua kata kunci. Kalau kata kuncinya sudah menyebut daerah yang berbeda-beda, hapus areanya.

Side panel boleh ditutup, proses tetap jalan di server.

## Database dan anti-duplikat

Setiap data langsung disimpan ke PostgreSQL begitu diambil, jadi tidak hilang kalau proses dihentikan atau server mati. Tabelnya `places`:

| Kolom | Isi |
|---|---|
| `name`, `address`, `website`, `phone` | Data bisnis |
| `maps_url` | Link Google Maps |
| `created_at` | Waktu pertama kali disimpan (`timestamptz`; waktu lokal di extension dan export) |
| `place_key` | ID tempat di Google Maps (unik) |
| `identity_key` | Nama + alamat, atau nama + telepon, yang sudah dinormalkan (unik) |
| `contacted_at` | Waktu ditandai sudah dihubungi; kosong berarti belum |

Data dianggap sudah ada kalau salah satu cocok:

1. **ID tempat Google Maps sama.** Detailnya tidak diambil lagi, jadi proses ulang jauh lebih cepat.
2. **Nama dan alamat sama**, tanpa melihat huruf besar/kecil, tanda baca, dan spasi.
3. **Nama dan nomor telepon sama**, khusus untuk data tanpa alamat.

Nama yang sama dengan alamat berbeda dianggap cabang berbeda. Aturan ini dijaga oleh constraint `UNIQUE` di database.

Data yang sudah ada **tidak diubah**, termasuk `created_at`-nya. Kalau nomor telepon atau website sebuah bisnis berubah di Maps, database tetap menyimpan yang lama; hapus barisnya untuk mengambil ulang.

**Maks. per kata kunci** menghitung semua tempat yang dilihat, termasuk yang sudah ada. Untuk mendapat lebih banyak data baru dari kata kunci yang sama, naikkan nilainya.

Untuk backup:

```powershell
pg_dump -h 127.0.0.1 -U postgres -d gmapscraper -f gmapscraper-backup.sql
```

### Import file CSV

Memasukkan CSV hasil export aplikasi ini ke database. Aturan anti-duplikat tetap berlaku, jadi aman dijalankan berulang.

```powershell
cd backend
go run . -import "output/*.csv"
```

Bisa juga lewat tombol **Import CSV ke database** di extension (maks. 20 MB per file).

File lama yang belum punya kolom Created At memakai waktu scrape dari nama filenya. CSV yang sudah disimpan ulang oleh Excel dengan pemisah `;` tidak bisa diimport.

Untuk Excel, pakai **Download Excel**: nomor telepon disimpan sebagai teks. Di CSV, isi yang diawali `=`, `+`, `-`, atau `@` diberi tanda `'` di depannya supaya tidak dijalankan sebagai rumus.

## Batasan

- Google Maps hanya menampilkan sekitar 120 hasil per pencarian, berapa pun nilai "Maks. per kata kunci". Untuk data lebih banyak, masukkan beberapa kata kunci per daerah (`pabrik plastik batuceper`, `pabrik plastik cikupa`, ...).
- Kolom kosong biasanya berarti bisnisnya memang tidak mencantumkan data itu di Maps.
- Hanya satu proses scraping dalam satu waktu.
- Scraping otomatis melanggar [Ketentuan Layanan Google Maps](https://maps.google.com/help/terms_maps/). Pakai sewajarnya; Google bisa meminta CAPTCHA atau memblokir sementara. Kalau itu terjadi, scraper berhenti dan tidak mencoba melewatinya. Alternatif resminya adalah Places API.

## Kalau ada masalah

| Gejala | Solusi |
|---|---|
| "Server mati" di extension | Pastikan server (`go run .` atau container) jalan dan alamatnya benar. |
| "Perlu login" di ekstensi | Masuk dengan akun dashboard. Deploy backend terbaru jika endpoint login ekstensi belum tersedia. |
| "Login belum dikonfigurasi" di dashboard | Isi `ADMIN_PASSWORD` (min. 10 karakter) di environment server, lalu deploy ulang. |
| "gagal terhubung ke PostgreSQL" | Pastikan service PostgreSQL jalan dan isi `backend/.env` benar. |
| Lupa password PostgreSQL | Jalankan `tools/reset-postgres-password.ps1` di PowerShell "Run as administrator". Aplikasi lain yang memakai user yang sama harus ikut diperbarui password-nya. |
| "gagal menjalankan Chrome/Edge" | Jalankan dengan `go run . -chrome "C:\path\ke\chrome.exe"`. |
| Muncul pesan CAPTCHA | Tunggu beberapa saat, set Tab paralel ke 1. |
| Tidak ada hasil / data kosong semua | Centang **Tampilkan jendela browser** untuk melihat apa yang terjadi. Kalau tampilan Google Maps berubah, perbaiki selector di `backend/internal/scraper/scripts.go`. |

## Test

```powershell
cd backend
go test ./...
```

Test yang butuh database dilewati kecuali `TEST_DATABASE_URL` diisi dengan server PostgreSQL **khusus percobaan** (test membuat schema dan database sementara di sana):

```powershell
$env:TEST_DATABASE_URL = "postgres://postgres:password@127.0.0.1:5432/postgres"
```
