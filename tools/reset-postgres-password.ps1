# Mengatur ulang password PostgreSQL yang lupa. Jalankan di PowerShell
# "Run as administrator".
#
# Langkah yang dilakukan:
#   1. Backup pg_hba.conf.
#   2. Sementara mengizinkan user tersebut login TANPA password, hanya dari
#      komputer ini (127.0.0.1).
#   3. Meminta password baru (diketik langsung ke psql, tidak disimpan skrip).
#   4. Mengembalikan pg_hba.conf seperti semula, walaupun langkah 3 gagal.
param(
    [string]$ServiceName = 'postgresql-x64-17',
    [string]$User = 'postgres',
    [int]$Port = 5432,
    # Diisi hanya untuk server yang bukan Windows service.
    [string]$DataDir = '',
    [string]$BinDir = '',
    # Cara mengganti password; default: prompt interaktif psql.
    [scriptblock]$SetPassword = $null
)

$ErrorActionPreference = 'Stop'

if ($User -notmatch '^[A-Za-z_][A-Za-z0-9_]*$') {
    throw "Nama user tidak valid: $User"
}

$useService = -not $DataDir
if ($useService) {
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $principal = New-Object Security.Principal.WindowsPrincipal($identity)
    if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw 'Jalankan di PowerShell "Run as administrator".'
    }
    $service = Get-CimInstance Win32_Service -Filter "Name='$ServiceName'"
    if (-not $service) { throw "Service $ServiceName tidak ditemukan." }
    if ($service.PathName -notmatch '^"(?<exe>[^"]+)".*\s-D\s+"(?<data>[^"]+)"') {
        throw "Tidak bisa membaca lokasi data dari service: $($service.PathName)"
    }
    $BinDir = Split-Path $Matches.exe
    $DataDir = $Matches.data
}

$psql = Join-Path $BinDir 'psql.exe'
$pgCtl = Join-Path $BinDir 'pg_ctl.exe'
$hba = Join-Path $DataDir 'pg_hba.conf'
$backup = "$hba.sebelum-reset"
foreach ($file in $psql, $pgCtl, $hba) {
    if (-not (Test-Path -LiteralPath $file)) { throw "File tidak ditemukan: $file" }
}

function Update-Server {
    if ($useService) {
        Restart-Service -Name $ServiceName -Force
    }
    else {
        & $pgCtl reload -D $DataDir | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'pg_ctl reload gagal.' }
    }
    Start-Sleep -Seconds 3
}

# Backup yang tertinggal berarti proses sebelumnya terputus: itulah file asli.
if (Test-Path -LiteralPath $backup) {
    Write-Host 'Memulihkan pg_hba.conf dari proses sebelumnya yang terputus...'
    Copy-Item -LiteralPath $backup -Destination $hba -Force
}
Copy-Item -LiteralPath $hba -Destination $backup

try {
    $rule = "host    all    $User    127.0.0.1/32    trust`r`n"
    $original = [IO.File]::ReadAllBytes($hba)
    $ruleBytes = [Text.Encoding]::ASCII.GetBytes($rule)
    [IO.File]::WriteAllBytes($hba, [byte[]]($ruleBytes + $original))
    Update-Server

    Write-Host ''
    Write-Host "Ketik password BARU untuk user '$User' (dua kali, tidak tampil di layar)."
    if ($SetPassword) {
        & $SetPassword $psql $Port $User
    }
    else {
        & $psql -h 127.0.0.1 -p $Port -U $User -d postgres -w -c "\password $User"
    }
    if ($LASTEXITCODE -ne 0) { throw 'Password gagal diganti.' }
    $changed = $true
}
finally {
    Copy-Item -LiteralPath $backup -Destination $hba -Force
    Update-Server
    Remove-Item -LiteralPath $backup -Force
    Write-Host 'pg_hba.conf sudah dikembalikan seperti semula.'
}

# Pastikan login tanpa password sudah ditolak lagi.
$ErrorActionPreference = 'Continue'
& $psql -h 127.0.0.1 -p $Port -U $User -d postgres -w -c 'select 1' *> $null
if ($LASTEXITCODE -eq 0) {
    Write-Warning "Login tanpa password masih diterima. Periksa $hba (mungkin sudah 'trust' sebelumnya)."
}
elseif ($changed) {
    Write-Host ''
    Write-Host 'Berhasil. Isi password baru itu di baris PGPASSWORD= pada backend\.env' -ForegroundColor Green
}
