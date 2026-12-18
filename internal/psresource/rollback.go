package psresource

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

var _ pm.Rollbackable = (*PSResourceManager)(nil)

// RollbackPackage installs a specific target version of a PowerShell PSResource module.
func (p *PSResourceManager) RollbackPackage(ctx context.Context, id, targetVersion string) error {
	if err := p.ValidateID(id); err != nil {
		return err
	}
	if err := pm.ValidateVersion(targetVersion); err != nil {
		return err
	}

	runner := p.runner
	exe, err := p.resolveExe()
	if err != nil {
		return err
	}
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	stdout := p.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := p.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	preFlag := ""
	if strings.Contains(targetVersion, "-") {
		preFlag = " -Prerelease"
	}
	trustFlag := ""
	if p.TrustRepository {
		trustFlag = " -TrustRepository"
	}
	scriptBlock := fmt.Sprintf("& { param([string]$n, [string]$v) $ErrorActionPreference = 'Stop'; try { Install-PSResource -Name $n -Version $v -Reinstall%s%s -Confirm:$false -ErrorAction Stop; $installed = Get-InstalledPSResource -Name $n -ErrorAction SilentlyContinue; if ($installed) { $tBase = $v -replace '[-+].*$',''; $tPre = if ($v -match '[-+](.+)$') { $Matches[1] } else { '' }; foreach ($item in $installed) { $iv = if ($item.Prerelease) { \"$($item.Version)-$($item.Prerelease)\" } else { [string]$item.Version }; if ($iv -eq $v) { continue }; $iBase = ([string]$item.Version) -replace '[-+].*$',''; $iPre = if ($item.Prerelease) { [string]$item.Prerelease } else { '' }; $newer = $false; try { $cmp = ([version]$iBase).CompareTo([version]$tBase); if ($cmp -gt 0) { $newer = $true } elseif ($cmp -eq 0 -and (($tPre -ne '' -and $iPre -eq '') -or ($tPre -ne '' -and $iPre -ne '' -and $iPre -gt $tPre))) { $newer = $true } } catch { }; if ($newer) { Uninstall-PSResource -Name $n -Version $iv -Confirm:$false -ErrorAction Stop } } } } catch { [Console]::Error.WriteLine($_.Exception.Message); exit 1 } }", preFlag, trustFlag)

	var stderrBuf bytes.Buffer
	args := []string{"-NoProfile", "-NonInteractive", "-Command", scriptBlock, id, targetVersion}
	if err := runner.Run(ctx, exe, args, p.stdin, stdout, io.MultiWriter(stderr, &stderrBuf)); err != nil {
		errText := strings.TrimSpace(stderrBuf.String())
		if !p.TrustRepository && (strings.Contains(strings.ToLower(errText), "untrusted") || strings.Contains(strings.ToLower(errText), "trust")) {
			return fmt.Errorf("psresource rollback failed for %s@%s (repository is not trusted; run Set-PSResourceRepository -Trusted or pass --trust-repository): %w", id, targetVersion, err)
		}
		return fmt.Errorf("psresource rollback failed for %s@%s: %w", id, targetVersion, err)
	}
	return nil
}
