package pm

import "strings"

// Capabilities describes operations exposed by a driver, independent of host availability.
type Capabilities struct {
	NativeSecurity bool `json:"native_security"`
	Exact          bool `json:"exact_upgrade"`
	Offline        bool `json:"offline_upgrade"`
	Inventory      bool `json:"inventory"`
	Install        bool `json:"install"`
	Rollback       bool `json:"rollback"`
	Bulk           bool `json:"bulk"`
	Refresh        bool `json:"refresh"`
	Remote         bool `json:"remote_discovery"`
	Elevation      bool `json:"may_elevate"`
}

func Describe(m Manager) Capabilities {
	var c Capabilities
	_, c.NativeSecurity = m.(SecurityProvider)
	_, c.Exact = m.(VersionedUpgrader)
	c.Offline = CanUpgradeOffline(m)
	_, c.Inventory = m.(Lister)
	if _, ok := m.(VerificationInventory); ok {
		c.Inventory = true
	}
	_, c.Install = m.(Installer)
	_, c.Rollback = m.(Rollbackable)
	_, c.Bulk = m.(BulkUpgrader)
	if _, ok := m.(DetailedBulkUpgrader); ok {
		c.Bulk = true
	}
	_, c.Refresh = m.(Refresher)
	if n, ok := m.(NetworkDependent); ok {
		c.Remote = n.RequiresNetwork()
	}
	switch m.Name() {
	case "apt", "dnf", "pacman", "zypper", "snap", "choco", "winget", "flatpak":
		c.Elevation = true
	}
	return c
}
func (c Capabilities) String() string {
	var names []string
	for _, v := range []struct {
		name string
		yes  bool
	}{{"native security", c.NativeSecurity}, {"exact", c.Exact}, {"offline", c.Offline}, {"inventory", c.Inventory}, {"install", c.Install}, {"rollback", c.Rollback}, {"bulk", c.Bulk}, {"refresh", c.Refresh}, {"remote discovery", c.Remote}, {"may elevate", c.Elevation}} {
		if v.yes {
			names = append(names, v.name)
		}
	}
	return strings.Join(names, ", ")
}
