<#
.SYNOPSIS
Windows 原生构建脚本，支持编译 pocketuni-bridge.exe、pocketuni.exe、C-ABI libpocketuni.dll 与 WASM 纯计算产物。

.EXAMPLE
.\scripts\build-windows.ps1 -Target sidecar
.\scripts\build-windows.ps1 -Target cli -Version v0.2.0
.\scripts\build-windows.ps1 -Target desktop -Version v0.2.0
.\scripts\build-windows.ps1 -Target wasm
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [ValidateSet("sidecar", "cli", "desktop", "wasm")]
    [string]$Target,

    [string]$Version = "dev",
    [string]$DistDir = "",
    [string]$GoTags = ""
)

$ErrorActionPreference = "Stop"

$RootDir = Split-Path -Parent $PSScriptRoot
if ([string]::IsNullOrWhiteSpace($DistDir)) {
    $DistDir = Join-Path $RootDir "dist"
}
New-Item -ItemType Directory -Force -Path $DistDir | Out-Null
$DistDir = (Resolve-Path -LiteralPath $DistDir).Path

$OrigGOOS = $env:GOOS
$OrigGOARCH = $env:GOARCH
$OrigCGO = $env:CGO_ENABLED
Push-Location $RootDir
try {

    $LdFlags = "-s -w -X github.com/onprs/PocketUni/bridge.BuildVersion=$Version"
    $CliLdFlags = "-s -w -X main.buildVersion=$Version"
    $TagArgs = @()
    if (-not [string]::IsNullOrWhiteSpace($GoTags)) {
        $TagArgs = @("-tags", $GoTags)
    }

    switch ($Target) {
        "sidecar" {
            $OutExe = Join-Path $DistDir "pocketuni-bridge.exe"
            $env:CGO_ENABLED = "0"
            & go build @TagArgs "-ldflags=$LdFlags" -o $OutExe ./cmd/pocketuni-bridge
            if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
            Write-Host "已输出 Sidecar 二进制：$OutExe"
        }
        "cli" {
            $OutExe = Join-Path $DistDir "pocketuni.exe"
            $env:CGO_ENABLED = "0"
            & go build @TagArgs "-ldflags=$CliLdFlags" -o $OutExe ./cmd/pocketuni
            if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
            Write-Host "已输出 CLI 二进制：$OutExe"
        }
        "desktop" {
            $Arch = (& go env GOARCH).Trim()
            $OutDir = Join-Path $DistDir "cabi-windows-$Arch"
            $IncDir = Join-Path $OutDir "include"
            New-Item -ItemType Directory -Force -Path $IncDir | Out-Null
            Copy-Item (Join-Path $RootDir "adapters\cabi\include\pocketuni.h") (Join-Path $IncDir "pocketuni.h") -Force
            $OutDll = Join-Path $OutDir "libpocketuni.dll"
            $env:CGO_ENABLED = "1"
            & go build @TagArgs -buildmode=c-shared "-ldflags=$LdFlags" -o $OutDll ./adapters/cabi
            if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
            Remove-Item (Join-Path $OutDir "libpocketuni.h") -ErrorAction SilentlyContinue
            Write-Host "已输出 C-ABI 产物：$OutDir"
        }
        "wasm" {
            $WasmDir = Join-Path $DistDir "wasm"
            New-Item -ItemType Directory -Force -Path $WasmDir | Out-Null
            $env:GOARCH = "wasm"
            $env:GOOS = "wasip1"
            & go build @TagArgs "-ldflags=$LdFlags" -o (Join-Path $WasmDir "pocketuni-compute.wasip1.wasm") ./adapters/wasm
            if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
            $env:GOOS = "js"
            & go build @TagArgs "-ldflags=$LdFlags" -o (Join-Path $WasmDir "pocketuni-compute.js.wasm") ./adapters/wasm
            if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
            Write-Host "已输出 WASM 纯计算产物：$WasmDir"
        }
    }
} finally {
    if ($null -eq $OrigGOOS) { Remove-Item Env:GOOS -ErrorAction SilentlyContinue } else { $env:GOOS = $OrigGOOS }
    if ($null -eq $OrigGOARCH) { Remove-Item Env:GOARCH -ErrorAction SilentlyContinue } else { $env:GOARCH = $OrigGOARCH }
    if ($null -eq $OrigCGO) { Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue } else { $env:CGO_ENABLED = $OrigCGO }
    Pop-Location
}
