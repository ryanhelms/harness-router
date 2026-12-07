# Print the persistent verified path to the native Windows executable.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$arch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
if ($arch -eq 'x64') { $arch = 'amd64' }
if ($arch -notin @('amd64', 'arm64')) { throw "Unsupported Windows architecture: $arch" }
$target = "windows-$arch"
$state = if ($env:HARNESS_ROUTER_HOME) { $env:HARNESS_ROUTER_HOME } else { Join-Path $HOME '.harness-router' }
$cache = Join-Path $state "bin/$target"
$work = Join-Path $cache ([guid]::NewGuid().ToString())
$null = New-Item -ItemType Directory -Path $work -Force
$binary = Join-Path $work 'harness-router.exe'
function Digest($path) { (Get-FileHash -Algorithm SHA256 -LiteralPath $path).Hash.ToLowerInvariant() }
function Build($src) {
    Push-Location $src
    $keys = @('GOWORK','CGO_ENABLED','GOOS','GOARCH')
    $previous = @{}
    foreach ($key in $keys) { $previous[$key] = [Environment]::GetEnvironmentVariable($key) }
    try {
        $env:GOWORK = 'off'; $env:CGO_ENABLED = '0'; $env:GOOS = 'windows'; $env:GOARCH = $arch
        & go build -mod=readonly -trimpath -buildvcs=false '-ldflags=-s -w' -o $binary ./cmd/harness-router
        if ($LASTEXITCODE) { throw 'Go build failed.' }
    } finally {
        foreach ($key in $keys) { [Environment]::SetEnvironmentVariable($key, $previous[$key]) }
        Pop-Location
    }
}
function Get-GitHubReleaseAsset($base, $asset, $outputPath) {
    # Match the complete URL, including its exact host, before using any credentials.
    if ($base -cnotmatch '^https://github\.com/([a-zA-Z0-9][a-zA-Z0-9-]*)/([a-zA-Z0-9_.-]+)/releases/download/([a-zA-Z0-9._+/-]+)\z') { return $false }
    $owner = $Matches[1]; $repo = $Matches[2]; $tag = $Matches[3]
    if ($repo -in @('.', '..') -or $tag -in @('.', '..')) { return $false }
    if (!(Get-Command gh -CommandType Application -ErrorAction SilentlyContinue)) { return $false }
    $oldToken = $env:GH_TOKEN
    $oldPrompt = $env:GH_PROMPT_DISABLED
    try {
        $env:GH_PROMPT_DISABLED = '1'
        if (!$oldToken -and !$env:GITHUB_TOKEN) {
            # Other callers may only have an active collaborator login.
            try {
                $saved = & gh auth token --hostname github.com --user $owner 2>$null
                if ($LASTEXITCODE -eq 0 -and $saved) { $env:GH_TOKEN = $saved }
            } catch { }
        }
        & gh release download --repo "github.com/$owner/$repo" --pattern $asset --output $outputPath -- $tag 2>$null | Out-Null
        return ($LASTEXITCODE -eq 0)
    } catch {
        return $false
    } finally {
        [Environment]::SetEnvironmentVariable('GH_TOKEN', $oldToken)
        [Environment]::SetEnvironmentVariable('GH_PROMPT_DISABLED', $oldPrompt)
    }
}
try {
    $bundled = Join-Path $root "bin/$target/harness-router.exe"
    $release = Join-Path $root 'vendor/release-url.txt'
    if ((Test-Path (Join-Path $root "bin/$target") -PathType Container) -or (Test-Path $release)) {
        $manifest = Get-Content -Raw (Join-Path $root 'vendor/checksums.json') | ConvertFrom-Json
        $expected = $manifest.$target
        if ($expected -cnotmatch '^[0-9a-f]{64}$') { throw "Missing or invalid digest for $target" }
        if (!(Test-Path $bundled)) { $bundled = Join-Path $root "bin/$target/$expected/harness-router.exe" }
        if (!(Test-Path $bundled) -and !(Test-Path $release)) { throw "Missing pinned executable for $target." }
        $dest = Join-Path $cache "$expected/harness-router.exe"
        if ((Test-Path $dest) -and (Digest $dest) -eq $expected) { Write-Output $dest; return }
        if (Test-Path $bundled) { Copy-Item -LiteralPath $bundled -Destination $binary } else {
            $base = [string](Get-Content -Raw $release)
            if ($env:HARNESS_ROUTER_RELEASE_BASE_URL) { $base = $env:HARNESS_ROUTER_RELEASE_BASE_URL }
            $base = $base.Trim().TrimEnd('/')
            if (!$base) { throw 'Set HARNESS_ROUTER_RELEASE_BASE_URL to the HTTPS directory serving these pinned binaries.' }
            if (-not $base.StartsWith('https://')) { throw 'Expected a pinned HTTPS release URL.' }
            $asset = "harness-router-$target.exe"
            if (!(Get-GitHubReleaseAsset $base $asset $binary)) {
                & curl.exe -q --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --connect-timeout 15 --max-time 300 --output $binary "$base/$asset"
                if ($LASTEXITCODE) { throw 'Release download failed. For a private GitHub release, sign in to gh with repository read access.' }
            }
        }
        if ((Digest $binary) -ne $expected) { throw "SHA-256 mismatch for $target." }
    } elseif (Test-Path (Join-Path $root 'vendor/source.commit')) {
        $commit = (Get-Content -Raw (Join-Path $root 'vendor/source.commit')).Trim()
        $repo = Join-Path $root 'vendor/source'
        if ($commit -cnotmatch '^(?:[0-9a-f]{40}|[0-9a-f]{64})$' -or (& git -C $repo rev-parse HEAD) -ne $commit) { throw 'Expected an initialized submodule at the pinned commit.' }
        $src = Join-Path $work 'source'
        & git -C $repo archive --format=zip "--output=$work/source.zip" $commit
        if ($LASTEXITCODE) { throw 'Could not read pinned commit.' }
        Expand-Archive -Path "$work/source.zip" -DestinationPath $src
        if (Test-Path "$src/plugins/harness-router/go.mod") { $src = "$src/plugins/harness-router" }
        Build $src
        $expected = Digest $binary
    } elseif (Test-Path (Join-Path $root 'go.mod')) {
        Build $root
        $expected = Digest $binary
    } else { throw "No distribution or source for $target." }
    $dest = Join-Path $cache "$expected/harness-router.exe"
    $null = New-Item -ItemType Directory -Force -Path (Split-Path $dest)
    if ((Test-Path $dest) -and (Digest $dest) -eq $expected) { Write-Output $dest; return }
    try { Move-Item -LiteralPath $binary -Destination $dest -Force }
    catch { if (!(Test-Path $dest) -or (Digest $dest) -ne $expected) { throw } }
    try {
        & $dest version | Out-Null
        if ($LASTEXITCODE) { throw "Verified executable could not run on $target." }
    } catch {
        Remove-Item -LiteralPath $dest -Force -ErrorAction SilentlyContinue
        throw
    }
    Write-Output $dest
} finally { Remove-Item -LiteralPath $work -Force -Recurse -ErrorAction SilentlyContinue }
