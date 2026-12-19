# Instalador de power-agent para Windows (PowerShell como administrador).
#
#   irm https://raw.githubusercontent.com/STR4NG3R/power-control/main/install.ps1 | iex
#
# Con opciones de "power-agent install":
#   & ([scriptblock]::Create((irm https://raw.githubusercontent.com/STR4NG3R/power-control/main/install.ps1))) --actions suspend
#
# Variable: $env:POWER_AGENT_VERSION = 'v1.0.0'  (por defecto, la ultima)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'   # Invoke-WebRequest es muy lento con la barra de progreso
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$repo = 'STR4NG3R/power-control'
$base = "https://github.com/$repo/releases"

$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole(
    [Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $admin) { throw 'Abre PowerShell como administrador y vuelve a ejecutar el instalador.' }

switch ($env:PROCESSOR_ARCHITECTURE) {
    'AMD64' { $arch = 'amd64' }
    'ARM64' { $arch = 'arm64' }
    default { throw "Arquitectura no soportada: $env:PROCESSOR_ARCHITECTURE" }
}

$version = $env:POWER_AGENT_VERSION
if (-not $version) {
    $version = (Invoke-RestMethod "https://api.github.com/repos/$repo/releases/latest" -UseBasicParsing).tag_name
}
if ($version -notmatch '^v\d') { throw "Version invalida: '$version'" }

$name = "power-agent_${version}_windows_$arch"
Write-Host "==> power-agent $version para windows/$arch"

$tmp = Join-Path ([IO.Path]::GetTempPath()) ("power-agent-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    $zip = Join-Path $tmp "$name.zip"
    $sums = Join-Path $tmp 'SHA256SUMS'
    Invoke-WebRequest "$base/download/$version/$name.zip" -OutFile $zip -UseBasicParsing
    Invoke-WebRequest "$base/download/$version/SHA256SUMS" -OutFile $sums -UseBasicParsing

    $line = Get-Content $sums | Where-Object { ($_ -split '\s+')[1] -eq "$name.zip" } | Select-Object -First 1
    if (-not $line) { throw "$name.zip no aparece en SHA256SUMS" }
    $want = ($line -split '\s+')[0].ToLower()
    $got = (Get-FileHash $zip -Algorithm SHA256).Hash.ToLower()
    if ($want -ne $got) { throw 'El SHA256 no coincide (descarga corrupta o alterada).' }
    Write-Host '==> SHA256 verificado'

    Expand-Archive $zip -DestinationPath $tmp
    $exe = Join-Path $tmp "$name\power-agent.exe"
    & $exe install @args
    if ($LASTEXITCODE -ne 0) { throw "power-agent install termino con codigo $LASTEXITCODE" }
}
finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}
