param(
    [string]$Commit = "",
    [switch]$ListOnly
)
$ErrorActionPreference = "Stop"
$repoRoot = Resolve-Path (Join-Path $PSScriptRoot "..\..\..")
Set-Location $repoRoot

$hasUpstream = (git remote) -contains "upstream"
if (-not $hasUpstream) {
    git remote add upstream https://github.com/luyuan-cpp/xuanming-server-mmo.git
}
$baseSha = (Get-Content ".upstream-base-sha" -Raw).Trim()
Write-Output "Current recorded upstream base SHA: $baseSha"

if ($Commit -ne "") {
    git fetch --depth 1 upstream $Commit
    git cherry-pick -x $Commit
    Write-Output "Cherry-picked upstream commit $Commit. Remember to update .upstream-base-sha if advancing baseline."
    exit 0
}

git fetch --depth 30 upstream main
if ($ListOnly -or $Commit -eq "") {
    Write-Output "Recent upstream/main commits:"
    git log --oneline -n 20 upstream/main
}
