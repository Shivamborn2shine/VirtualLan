$ErrorActionPreference = 'Stop'
Write-Host "Adding Windows Defender Firewall inbound rules for VLan HyperBeam..." -ForegroundColor Cyan

# Remove old rules with the same name to stay idempotent
Remove-NetFirewallRule -DisplayName "VLan HyperBeam" -ErrorAction SilentlyContinue

New-NetFirewallRule -DisplayName "VLan HyperBeam" -Direction Inbound -Action Allow -Protocol UDP -LocalPort 47890 -Profile Private,Domain,Public -Description "VLan LAN discovery beacons (UDP 47890)" | Out-Null
New-NetFirewallRule -DisplayName "VLan HyperBeam" -Direction Inbound -Action Allow -Protocol TCP -LocalPort 47891,47892 -Profile Private,Domain,Public -Description "VLan Control/Guest HTTP (47891) & HyperLane Data (47892)" | Out-Null

Write-Host "SUCCESS: Firewall rules configured for UDP 47890 and TCP 47891-47892." -ForegroundColor Green
Write-Host "Both Windows laptops on the same Wi-Fi will now discover each other instantly." -ForegroundColor Gray
