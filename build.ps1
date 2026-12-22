# 划词译 Go 版 · 一键构建：生成图标/清单/版本信息 → 编译 → 打包成 zip
#
#   powershell -File build.ps1                  # 版本号取源码里的（在 v* 标签上则取标签）
#   powershell -File build.ps1 -Version 1.2.3   # 指定版本号
#   powershell -File build.ps1 -Console         # 保留控制台窗口（调试用；平时是 -H windowsgui）
#
# 产物在 build/：huaci.exe 和 huaci-go-v<版本>-win64.zip
param(
    [string]$Version = "",
    [switch]$Console
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location $root

if (-not $Version) {
    # 正好在版本标签上（v1.2.3，或者沿用旧的 go-v1.2.3）就用标签；不在标签上时 git 会往 stderr 报一句，不算错
    $ErrorActionPreference = "SilentlyContinue"
    $tag = git describe --tags --exact-match 2>$null
    $ErrorActionPreference = "Stop"
    if ($tag -match "^(go-)?v\d") { $Version = $tag -replace "^(go-)?v", "" }
}
if (-not $Version) {
    $m = Select-String -Path main.go -Pattern 'var Version = "([^"]+)"' | Select-Object -First 1
    $Version = $m.Matches[0].Groups[1].Value
}
if ($Version -notmatch '^\d+\.\d+\.\d+(-(alpha|beta|rc)\d*)?$') {
    throw "版本号不对：'$Version'（应为 1.2.3 这种）"
}
$numeric = ($Version -split "-")[0]
Write-Host "版本：$Version"

New-Item -ItemType Directory -Force -Path build | Out-Null

# 1) 图标、清单（高 DPI、不申请管理员权限）、版本信息 → rsrc_windows_amd64.syso（go build 会自动带上）
go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64 --product-version $numeric --file-version "$numeric.0"
if ($LASTEXITCODE -ne 0) { throw "生成资源失败" }

# 2) 编译
$flags = "-s -w -X main.Version=$Version -H windowsgui"
if ($Console) { $flags = "-s -w -X main.Version=$Version" }
go build -trimpath -ldflags $flags -o build/huaci.exe .
if ($LASTEXITCODE -ne 0) { throw "编译失败" }

# 3) 打包。包里只有 exe、说明和许可证：程序的配置都有内置默认值，不需要带配置文件，解压出来双击就能用
$stage = Join-Path $root "build\huaci-go-v$Version-win64"
if (Test-Path $stage) { Remove-Item $stage -Recurse -Force }
New-Item -ItemType Directory -Force -Path $stage | Out-Null
Copy-Item build\huaci.exe $stage
Copy-Item README.md $stage
Copy-Item LICENSE $stage
$zip = Join-Path $root "build\huaci-go-v$Version-win64.zip"
if (Test-Path $zip) { Remove-Item $zip -Force }
Compress-Archive -Path "$stage\*" -DestinationPath $zip
Remove-Item $stage -Recurse -Force

$size = [math]::Round((Get-Item build\huaci.exe).Length / 1MB, 1)
Write-Host ""
Write-Host "exe: build\huaci.exe（$size MB）"
Write-Host "zip: build\huaci-go-v$Version-win64.zip"
