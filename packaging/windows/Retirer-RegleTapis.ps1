# Windows PowerShell 5.1. Audit by default. Never remove rules or enable access.
[CmdletBinding(SupportsShouldProcess=$true,ConfirmImpact='High')]
param(
    [Parameter(Mandatory=$true)][string]$AncienExe,
    [ValidateRange(1,65535)][int]$Port=47800,
    [switch]$Desactiver
)
$ErrorActionPreference='Stop'
if (-not [IO.Path]::IsPathRooted($AncienExe) -or [IO.Path]::GetExtension($AncienExe) -ne '.exe') {
    throw 'Indiquez le chemin complet du fichier de l''ancien executable Tapis.'
}
$path = [IO.Path]::GetFullPath($AncienExe)
$label = "Tapis (TCP $Port, local network)"
$description = 'Lets phones on the local network reach Tapis (phone trackpad and keyboard). Created by Tapis.'
$rules = @(Get-NetFirewallRule -PolicyStore PersistentStore | Where-Object {
    $_.DisplayName -ceq $label -and $_.Description -ceq $description -and
    $_.Direction -eq 'Inbound' -and $_.Action -eq 'Allow' -and $_.Enabled -eq 'True'
} | Where-Object {
    $app = $_ | Get-NetFirewallApplicationFilter
    $addr = $_ | Get-NetFirewallAddressFilter
    $ports = $_ | Get-NetFirewallPortFilter
    $app.Program -eq $path -and ($addr.RemoteAddress -join ',') -eq 'LocalSubnet' -and
    $ports.Protocol -eq 'TCP' -and ($ports.LocalPort -join ',') -eq "$Port"
})
if ($rules.Count -ne 1) {
    Write-Output "Aucune modification. Nombre de correspondances exactes : $($rules.Count)"
    return
}
$rules[0] | Select-Object Name, DisplayName, Description, Enabled
if ($Desactiver -and $PSCmdlet.ShouldProcess("$path ($label)",'Desactiver uniquement cette ancienne regle Tapis')) {
    $rules[0] | Disable-NetFirewallRule -Confirm:$false
}
