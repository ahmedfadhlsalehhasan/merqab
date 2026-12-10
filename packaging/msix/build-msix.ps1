# يبني حزمة MSIX لمتجر مايكروسوفت من Merqab.exe
# Builds the Microsoft Store MSIX package from Merqab.exe (runs on Windows with the Windows 10/11 SDK)
#
#   pwsh packaging/msix/build-msix.ps1 -Exe dist/Merqab.exe -Version 2.2.6 `
#        -IdentityName "12345Publisher.Merqab" -Publisher "CN=XXXXXXXX-XXXX-..." `
#        -PublisherDisplayName "Ahmed Shalabi" -DisplayName "مِرْقاب – MERQAB" [-Test]
#
# -Test  signs a COPY with a temporary self-signed certificate, installs it, checks that
#        Windows accepts the package, then uninstalls it. The Store upload stays unsigned
#        (Microsoft signs Store packages itself).
param(
  [Parameter(Mandatory)] [string] $Exe,
  [Parameter(Mandatory)] [string] $Version,
  [Parameter(Mandatory)] [string] $IdentityName,
  [Parameter(Mandatory)] [string] $Publisher,
  [Parameter(Mandatory)] [string] $PublisherDisplayName,
  [Parameter(Mandatory)] [string] $DisplayName,
  [string] $OutDir = "dist",
  [switch] $Test
)
$ErrorActionPreference = "Stop"
$here = Split-Path -Parent $MyInvocation.MyCommand.Path

if ($Version -notmatch '^\d+\.\d+\.\d+$') { throw "Version must look like 2.2.6 (got '$Version')" }
$version4 = "$Version.0"   # المتجر يشترط أن يكون الجزء الرابع صفرًا

function Find-SdkTool([string] $name) {
  $t = Get-ChildItem "${env:ProgramFiles(x86)}\Windows Kits\10\bin\*\x64\$name" -ErrorAction SilentlyContinue |
       Sort-Object { [version]($_.Directory.Parent.Name) } | Select-Object -Last 1
  if (-not $t) { throw "$name not found — install the Windows 10/11 SDK" }
  return $t.FullName
}
$makeappx = Find-SdkTool "makeappx.exe"
$makepri  = Find-SdkTool "makepri.exe"
Write-Host "makeappx: $makeappx"
Write-Host "makepri : $makepri"

$stage = Join-Path ([IO.Path]::GetTempPath()) ("merqab-msix-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $stage, "$stage\Assets" | Out-Null
Copy-Item $Exe "$stage\Merqab.exe"
Copy-Item "$here\Assets\*.png" "$stage\Assets\"

function XmlEsc([string] $s) { [Security.SecurityElement]::Escape($s) }
$manifest = [IO.File]::ReadAllText("$here\AppxManifest.xml.in", [Text.Encoding]::UTF8)
$manifest = $manifest.Replace("@IDENTITY_NAME@", (XmlEsc $IdentityName))
$manifest = $manifest.Replace("@PUBLISHER@", (XmlEsc $Publisher))
$manifest = $manifest.Replace("@PUBLISHER_DISPLAY_NAME@", (XmlEsc $PublisherDisplayName))
$manifest = $manifest.Replace("@DISPLAY_NAME@", (XmlEsc $DisplayName))
$manifest = $manifest.Replace("@VERSION4@", $version4)
if ($manifest -match '@[A-Z0-9_]+@') { throw "Unreplaced placeholder in manifest: $($Matches[0])" }
[IO.File]::WriteAllText("$stage\AppxManifest.xml", $manifest, (New-Object Text.UTF8Encoding $false))
try { [void][xml]$manifest } catch { throw "AppxManifest is not valid XML: $_" }

# resources.pri — يربط أحجام الأيقونات واللغتين بالحزمة
$cfg = Join-Path ([IO.Path]::GetTempPath()) ("merqab-priconfig-" + [guid]::NewGuid() + ".xml")
Push-Location $stage
& $makepri createconfig /cf $cfg /dq "ar_en-US" /pv 10.0.0 /o
if ($LASTEXITCODE) { throw "makepri createconfig failed" }
# حزمة واحدة فقط: نحذف تقسيم الموارد إلى حزم فرعية (يُستخدم مع bundles فقط)
[xml]$pc = Get-Content $cfg -Raw
$pk = $pc.SelectSingleNode("//packaging")
if ($pk) { [void]$pk.ParentNode.RemoveChild($pk); $pc.Save($cfg) }
& $makepri new /pr $stage /cf $cfg /mn "$stage\AppxManifest.xml" /of "$stage\resources.pri" /o
if ($LASTEXITCODE) { throw "makepri new failed" }
Remove-Item $cfg
Pop-Location

New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
$msix = Join-Path (Resolve-Path $OutDir) "Merqab-$Version-x64.msix"
& $makeappx pack /d $stage /p $msix /o
if ($LASTEXITCODE) { throw "makeappx pack failed" }
Write-Host "Built $msix"

if ($Test) {
  $signtool = Find-SdkTool "signtool.exe"
  $testMsix = Join-Path ([IO.Path]::GetTempPath()) "Merqab-test.msix"
  Copy-Item $msix $testMsix -Force
  $cert = New-SelfSignedCertificate -Type Custom -Subject $Publisher -KeyUsage DigitalSignature `
          -FriendlyName "Merqab test" -CertStoreLocation "Cert:\CurrentUser\My" `
          -TextExtension @("2.5.29.37={text}1.3.6.1.5.5.7.3.3", "2.5.29.19={text}")
  $pfx = Join-Path ([IO.Path]::GetTempPath()) "merqab-test.pfx"
  $pw = ConvertTo-SecureString -String "merqab-test" -Force -AsPlainText
  Export-PfxCertificate -Cert $cert -FilePath $pfx -Password $pw | Out-Null
  Import-PfxCertificate -FilePath $pfx -CertStoreLocation "Cert:\LocalMachine\TrustedPeople" -Password $pw | Out-Null
  & $signtool sign /fd SHA256 /f $pfx /p "merqab-test" $testMsix
  if ($LASTEXITCODE) { throw "test signing failed" }
  Add-AppxPackage -Path $testMsix
  $pkg = Get-AppxPackage -Name $IdentityName
  if (-not $pkg) { throw "Package did not install" }
  Write-Host "Installed OK: $($pkg.PackageFullName)"
  $exePath = Join-Path $pkg.InstallLocation "Merqab.exe"
  if (-not (Test-Path $exePath)) { throw "Merqab.exe missing from the installed package" }
  Remove-AppxPackage -Package $pkg.PackageFullName
  Write-Host "MSIX install test passed"
}
