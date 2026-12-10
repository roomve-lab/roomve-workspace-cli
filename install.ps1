# Installs wr, the command line of Roomve Workspace, on Windows from the latest GitHub release.
#   irm https://raw.githubusercontent.com/roomve-lab/roomve-workspace-cli/main/install.ps1 | iex
$ErrorActionPreference = 'Stop'
$repo = 'roomve-lab/roomve-workspace-cli'
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$version = $env:WR_VERSION
if (-not $version) {
  $version = (Invoke-RestMethod "https://api.github.com/repos/$repo/releases/latest").tag_name
}
$version = $version.TrimStart('v')
$zip = "wr_${version}_windows_${arch}.zip"
$base = "https://github.com/$repo/releases/download/v$version"
$tmp = Join-Path ([IO.Path]::GetTempPath()) ("wr-" + [Guid]::NewGuid())
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
  Write-Host "Downloading wr $version (windows/$arch)..."
  Invoke-WebRequest "$base/$zip" -OutFile "$tmp\$zip" -UseBasicParsing
  Invoke-WebRequest "$base/checksums.txt" -OutFile "$tmp\checksums.txt" -UseBasicParsing
  $line = Get-Content "$tmp\checksums.txt" | Where-Object { $_ -match " $([regex]::Escape($zip))$" }
  if (-not $line) { throw "no checksum for $zip" }
  $expected = ($line -split ' ')[0]
  $actual = (Get-FileHash "$tmp\$zip" -Algorithm SHA256).Hash.ToLower()
  if ($expected -ne $actual) { throw "checksum mismatch for $zip" }
  $dir = if ($env:WR_INSTALL_DIR) { $env:WR_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\wr' }
  New-Item -ItemType Directory -Force -Path $dir | Out-Null
  Expand-Archive "$tmp\$zip" -DestinationPath $tmp -Force
  Copy-Item "$tmp\wr.exe" (Join-Path $dir 'wr.exe') -Force
  $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
  if (($userPath -split ';') -notcontains $dir) {
    [Environment]::SetEnvironmentVariable('Path', "$userPath;$dir", 'User')
    Write-Host "Added $dir to your PATH: open a new terminal."
  }
  Write-Host "wr $version installed in $dir\wr.exe"
  Write-Host "Next: wr login"
} finally {
  Remove-Item -Recurse -Force $tmp
}
