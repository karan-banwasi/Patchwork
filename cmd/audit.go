package cmd

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/karan-banwasi/patchwork/internal/advisory"
	"github.com/karan-banwasi/patchwork/internal/application"
	"github.com/karan-banwasi/patchwork/internal/httputil"
	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/upgrade"
	pmversion "github.com/karan-banwasi/patchwork/internal/version"
	"github.com/spf13/cobra"
)

var auditHTTPClient *http.Client

func newAuditCmd() *cobra.Command {
	var (
		manager string
		asJSON  bool
		offline bool
		timeout time.Duration
	)
	cmd := &cobra.Command{Use: "audit", Short: "Query OSV for known advisories on installed packages", Long: "Send supported installed package names and versions to OSV. Reports unsupported managers and incomplete coverage.", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if offline || isEnvTruthy("PATCHWORK_OFFLINE") {
			return fmt.Errorf("audit requires network access")
		}
		r, cfg, err := getDefaultRegistryAndConfig()
		if err != nil {
			return err
		}
		hydrateCommonDefaults(cmd, cfg, &timeout, nil, nil, nil)
		if timeout > 0 {
			r.FetchTimeout = timeout
		}
		configureRegistryIO(r, nil, io.Discard, cmd.ErrOrStderr())
		var managers []pm.Manager
		if manager != "" {
			m, err := resolveManager(cmd.Context(), r, manager, true, true)
			if err != nil {
				return err
			}
			managers = []pm.Manager{m}
		} else {
			managers = r.ActiveManagers(cmd.Context())
		}
		type finding struct {
			Manager    string   `json:"manager"`
			ID         string   `json:"id"`
			Version    string   `json:"version"`
			Advisories []string `json:"advisories"`
		}
		var pkgs []pm.InstalledPackage
		gaps := []string{}
		findings := []finding{}
		checked := 0
		for _, m := range managers {
			eco := advisory.Ecosystem(m.Name())
			secProvider, hasNativeSec := m.(pm.SecurityProvider)
			if eco != "" {
				lister, ok := m.(pm.Lister)
				if !ok {
					gaps = append(gaps, m.Name())
					continue
				}
				cctx, cancel := context.WithTimeout(cmd.Context(), r.ManagerTimeout(m))
				installed, err := lister.ListInstalled(cctx)
				cancel()
				if err != nil {
					gaps = append(gaps, m.Name())
					continue
				}
				for _, inst := range installed {
					if application.UnknownVersion(inst.Version) {
						gaps = append(gaps, m.Name()+":"+inst.ID)
						continue
					}
					pkgs = append(pkgs, pm.InstalledPackage{ManagerName: m.Name(), ID: inst.ID, Version: inst.Version})
				}
				continue
			}
			if hasNativeSec {
				cctx, cancel := context.WithTimeout(cmd.Context(), r.ManagerTimeout(m))
				secUpdates, err := secProvider.SecurityUpdates(cctx)
				cancel()
				if err != nil {
					gaps = append(gaps, m.Name())
					continue
				}
				for _, u := range secUpdates {
					findings = append(findings, finding{
						Manager:    m.Name(),
						ID:         u.Id,
						Version:    u.Version,
						Advisories: []string{"native-security-update"},
					})
				}
				if lister, ok := m.(pm.Lister); ok {
					cctx, cancel := context.WithTimeout(cmd.Context(), r.ManagerTimeout(m))
					installed, listErr := lister.ListInstalled(cctx)
					cancel()
					if listErr == nil {
						checked += len(installed)
						continue
					}
				}
				checked += len(secUpdates)
				continue
			}
			gaps = append(gaps, m.Name())
		}
		if len(pkgs) > 0 {
			sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].ManagerName+":"+pkgs[i].ID < pkgs[j].ManagerName+":"+pkgs[j].ID })
			client := auditHTTPClient
			if client == nil {
				client = httputil.NewClient()
			}
			ids, err := advisory.Lookup(cmd.Context(), client, pkgs)
			if err != nil {
				return err
			}
			checked += len(pkgs)
			for i, p := range pkgs {
				if len(ids[i]) > 0 {
					findings = append(findings, finding{p.ManagerName, p.ID, p.Version, ids[i]})
				}
			}
		}
		sort.Slice(findings, func(i, j int) bool {
			if findings[i].Manager != findings[j].Manager {
				return findings[i].Manager < findings[j].Manager
			}
			if findings[i].ID != findings[j].ID {
				return findings[i].ID < findings[j].ID
			}
			return findings[i].Version < findings[j].Version
		})
		if asJSON {
			return encodeIndentedJSON(cmd.OutOrStdout(), map[string]any{"schema_version": upgrade.CurrentSchemaVersion, "checked": checked, "findings": findings, "unassessed": gaps})
		}
		for _, f := range findings {
			fmt.Fprintf(cmd.OutOrStdout(), "%s:%s %s  %s\n", f.Manager, f.ID, f.Version, strings.Join(f.Advisories, ", "))
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Checked %d packages, %d with known advisories.\n", checked, len(findings))
		if len(gaps) > 0 {
			fmt.Fprintln(cmd.ErrOrStderr(), "Unassessed:", strings.Join(gaps, ", "))
		}
		return nil
	}}
	cmd.Flags().StringVarP(&manager, "manager", "m", "", "Limit disclosure to one manager")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print JSON results")
	cmd.Flags().BoolVar(&offline, "offline", false, "Disable network access")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "Per-package-manager timeout (e.g. 30s, 2m)")
	_ = cmd.RegisterFlagCompletionFunc("manager", completeManagerNames)
	return cmd
}

type releasePolicy struct {
	security, except bool
	age              string
	duration         time.Duration
}

func (p *releasePolicy) bind(cmd *cobra.Command, securityFlag string) {
	cmd.Flags().BoolVar(&p.security, securityFlag, false, "Only security updates (uses native metadata or sends package names and versions to OSV)")
	cmd.Flags().StringVar(&p.age, "minimum-age", "", "Minimum release age, e.g. 7d (queries public registries)")
	cmd.Flags().BoolVar(&p.except, "allow-new-security-fixes", false, "Exempt verified fixes from minimum age (queries OSV)")
}

func (p *releasePolicy) active() bool { return p.security || p.age != "" || p.except }
func (p *releasePolicy) validate(offline bool) error {
	if !p.active() {
		return nil
	}
	if offline {
		return fmt.Errorf("advisory and age filters require network access")
	}
	if p.except && p.age == "" {
		return fmt.Errorf("--allow-new-security-fixes requires --minimum-age")
	}
	d, err := parseAge(p.age)
	p.duration = d
	return err
}

func (p *releasePolicy) selectReleases(cmd *cobra.Command, r *pm.Registry, pkgs []pm.PackageUpdate) ([]pm.PackageUpdate, error) {
	if !p.active() {
		return pkgs, nil
	}
	var public, native []pm.PackageUpdate
	fixes := map[string]map[string]string{}
	for _, pkg := range pkgs {
		m, _ := r.GetManager(pkg.ManagerName)
		provider, ok := m.(pm.SecurityProvider)
		if !ok || !(p.security || p.except) {
			public = append(public, pkg)
			continue
		}
		if fixes[m.Name()] == nil {
			ctx, cancel := context.WithTimeout(cmd.Context(), r.ManagerTimeout(m))
			updates, err := provider.SecurityUpdates(ctx)
			cancel()
			if err != nil {
				return nil, err
			}
			fixes[m.Name()] = map[string]string{}
			for _, u := range updates {
				k := strings.ToLower(u.Id)
				if prev := fixes[m.Name()][k]; prev == "" || pmversion.Compare(m.Name(), prev, u.AvailableVersion) < 0 {
					fixes[m.Name()][k] = u.AvailableVersion
				}
			}
		}
		if p.duration > 0 && !p.except {
			fmt.Fprintf(cmd.ErrOrStderr(), "Publication date unavailable for %s:%s\n", m.Name(), pkg.Id)
			continue
		}
		secVer := fixes[m.Name()][strings.ToLower(pkg.Id)]
		if pkg.AvailableVersion != "" && secVer != "" && pmversion.Compare(m.Name(), pkg.AvailableVersion, secVer) >= 0 {
			native = append(native, pkg)
		}
	}
	client := auditHTTPClient
	if client == nil {
		client = httputil.NewClient()
	}
	selected, err := advisory.Filter(cmd.Context(), client, public, p.security, p.duration, p.except, cmd.ErrOrStderr())
	return append(selected, native...), err
}

// filter runs only after local exclusions and pins, so excluded IDs are never
// sent to public registry or advisory APIs.
func (p *releasePolicy) filter(cmd *cobra.Command, r *pm.Registry, pkgs []pm.PackageUpdate, skipped []upgrade.Result) ([]pm.PackageUpdate, []upgrade.Result, error) {
	if !p.active() || len(pkgs) == 0 {
		return pkgs, skipped, nil
	}
	selected, err := p.selectReleases(cmd, r, pkgs)
	if err != nil {
		return nil, nil, err
	}
	matches := make(map[pm.PackageUpdate]bool, len(selected))
	for _, u := range selected {
		matches[u] = true
	}
	allowed := make([]pm.PackageUpdate, 0, len(selected))
	for _, u := range pkgs {
		if matches[u] {
			allowed = append(allowed, u)
		} else {
			skipped = append(skipped, upgrade.Result{Package: u, Status: "Skipped (release policy)"})
		}
	}
	return allowed, skipped, nil
}
