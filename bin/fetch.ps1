# Downloads agentic1c.exe of the given version from the GitHub release and checks its SHA-256.
# Runs in Windows PowerShell 5.1, which every Windows has. ASCII only: 5.1 reads files without BOM as ANSI.
# Uses .NET only, no cmdlets: started from PowerShell 7, 5.1 inherits its PSModulePath and cannot load
# its own modules (Get-FileHash, Join-Path, Test-Path...).
param(
    [Parameter(Mandatory = $true)][string]$Version,
    [Parameter(Mandatory = $true)][string]$Destination
)
$ErrorActionPreference = 'Stop'
if ($Version -notmatch '^\d+\.\d+\.\d+$') { throw "agentic1c: bad version '$Version'" }

[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$base = "https://github.com/alisher-nil/agentic1c/releases/download/v$Version"
$target = [IO.Path]::Combine($Destination, 'agentic1c.exe')
$tmp = [IO.Path]::Combine($Destination, "agentic1c.$PID.download")
[void][IO.Directory]::CreateDirectory($Destination)

$client = New-Object Net.WebClient
try {
    $sums = $client.DownloadString("$base/SHA256SUMS")
    $expected = $null
    foreach ($line in ($sums -split "`n")) {
        if ($line -match '^\s*([0-9a-fA-F]{64})\s+\*?agentic1c\.exe\s*$') { $expected = $Matches[1].ToLowerInvariant() }
    }
    if (-not $expected) { throw "agentic1c: no checksum for agentic1c.exe in release v$Version" }

    [Console]::Error.WriteLine("agentic1c: downloading v$Version ...")
    $client.DownloadFile("$base/agentic1c.exe", $tmp)

    $sha = [Security.Cryptography.SHA256]::Create()
    $stream = [IO.File]::OpenRead($tmp)
    try { $hash = $sha.ComputeHash($stream) } finally { $stream.Dispose(); $sha.Dispose() }
    $actual = -join ($hash | ForEach-Object { $_.ToString('x2') })
    if ($actual -ne $expected) { throw "agentic1c: checksum mismatch for v$Version" }

    # Another process may have finished first: keep its copy.
    if ([IO.File]::Exists($target)) { [IO.File]::Delete($tmp) } else { [IO.File]::Move($tmp, $target) }
    [Console]::Error.WriteLine("agentic1c: v$Version ready in $Destination")
}
finally {
    $client.Dispose()
    if ([IO.File]::Exists($tmp)) { try { [IO.File]::Delete($tmp) } catch { } }
}
