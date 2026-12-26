package backend

import (
	"bytes"
	"encoding/json"
)

func muxListBrowserProcessesOS() ([]browserUserDataProcess, error) {
	output, err := runPowerShellJSON(`$ErrorActionPreference = 'SilentlyContinue'
$items = @()
Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -and $_.CommandLine -match '--user-data-dir' -and $_.CommandLine -notmatch '--type=' } | ForEach-Object {
  $items += [pscustomobject]@{ pid = [int]$_.ProcessId; commandLine = [string]$_.CommandLine }
}
ConvertTo-Json -Compress -InputObject $items`)
	if err != nil {
		return nil, err
	}
	var processes []browserUserDataProcess
	if output = bytes.TrimSpace(output); len(output) == 0 {
		return nil, nil
	}
	return processes, json.Unmarshal(output, &processes)
}
