// Package ipam provides IP address management logic for argus: subnet
// containment checks and conflict detection across assignments and the
// observed inventory (service registry, service hosts, provisioned VMs).
package ipam

import (
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"

	"github.com/alytaphoenix/argus/db"
)

// ObservedHost is an IP address seen in the inventory, with its source.
type ObservedHost struct {
	IP       string
	Hostname string
	Source   string // e.g. "service:Sonarr", "service-host", "provisioned-vm:101"
}

// IsServiceObservation reports whether the observation names a service
// running on an IP rather than the host machine itself.
func IsServiceObservation(source string) bool {
	return strings.HasPrefix(source, "service:") || source == "service-host"
}

// ObservedFromDB builds the observed-IP inventory from everything argus
// tracks in its local database: the service registry, registered service
// hosts, and provisioned VMs. Hostnames (non-IP hosts) are included; Detect
// skips them.
func ObservedFromDB(d *db.DB) []ObservedHost {
	if d == nil {
		return nil
	}
	var out []ObservedHost
	if services, err := d.Services(); err == nil {
		for _, s := range services {
			out = append(out, ObservedHost{
				IP: s.Host, Hostname: s.Name, Source: "service:" + s.Name,
			})
		}
	}
	if hosts, err := d.ServiceHosts(); err == nil {
		for host := range hosts {
			out = append(out, ObservedHost{IP: host, Source: "service-host"})
		}
	}
	if vms, err := d.ProvisionedVMs(); err == nil {
		for _, vm := range vms {
			if vm.VMIP == "" {
				continue
			}
			out = append(out, ObservedHost{
				IP: vm.VMIP, Hostname: vm.Name,
				Source: "provisioned-vm:" + strconv.Itoa(vm.VMID),
			})
		}
	}
	return out
}

// ConflictKind classifies a detected problem.
type ConflictKind string

const (
	// ConflictDuplicateAssignment — two assignments claim the same IP.
	ConflictDuplicateAssignment ConflictKind = "duplicate-assignment"
	// ConflictOutsideSubnet — an assignment is not contained in any subnet.
	ConflictOutsideSubnet ConflictKind = "outside-subnet"
	// ConflictObservedMismatch — an assignment's IP is observed in the
	// inventory under a different hostname.
	ConflictObservedMismatch ConflictKind = "observed-mismatch"
	// ConflictUnassignedObserved — an observed IP inside a subnet has no
	// assignment (informational).
	ConflictUnassignedObserved ConflictKind = "unassigned-observed"
	// ConflictSubnetOverlap — two tracked subnets overlap.
	ConflictSubnetOverlap ConflictKind = "subnet-overlap"
)

// Conflict is one detected IPAM problem.
type Conflict struct {
	Kind   ConflictKind
	IP     string
	Detail string
}

// Severity ranks conflicts for display ordering.
func (c Conflict) Severity() int {
	switch c.Kind {
	case ConflictDuplicateAssignment, ConflictObservedMismatch, ConflictSubnetOverlap:
		return 0 // errors
	case ConflictOutsideSubnet:
		return 1 // warnings
	default:
		return 2 // informational
	}
}

// ParseSubnet parses a CIDR string, accepting a bare IP as a /32 (v4) or
// /128 (v6) host route.
func ParseSubnet(cidr string) (netip.Prefix, error) {
	cidr = strings.TrimSpace(cidr)
	if p, err := netip.ParsePrefix(cidr); err == nil {
		return p.Masked(), nil
	}
	if addr, err := netip.ParseAddr(cidr); err == nil {
		return netip.PrefixFrom(addr, addr.BitLen()), nil
	}
	return netip.Prefix{}, fmt.Errorf("invalid subnet %q (use CIDR, e.g. 192.168.0.0/24)", cidr)
}

// Contains reports whether any tracked subnet contains the IP.
func Contains(subnets []db.Subnet, ip string) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return false
	}
	for _, s := range subnets {
		p, err := ParseSubnet(s.CIDR)
		if err == nil && p.Contains(addr) {
			return true
		}
	}
	return false
}

// SubnetOf returns the name (or CIDR) of the first subnet containing the IP.
func SubnetOf(subnets []db.Subnet, ip string) string {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return ""
	}
	for _, s := range subnets {
		p, err := ParseSubnet(s.CIDR)
		if err == nil && p.Contains(addr) {
			if s.Name != "" {
				return s.Name
			}
			return s.CIDR
		}
	}
	return ""
}

// Detect runs all conflict checks and returns the findings sorted by
// severity then IP. Invalid assignment IPs are reported as outside-subnet
// conflicts with the parse error in the detail.
func Detect(subnets []db.Subnet, assignments []db.IPAssignment, observed []ObservedHost) []Conflict {
	var out []Conflict

	// ── Subnet overlap ───────────────────────────────────────────────────
	prefixes := make([]netip.Prefix, 0, len(subnets))
	for _, s := range subnets {
		p, err := ParseSubnet(s.CIDR)
		if err != nil {
			out = append(out, Conflict{Kind: ConflictOutsideSubnet, IP: s.CIDR,
				Detail: fmt.Sprintf("subnet %q is invalid: %v", s.CIDR, err)})
			continue
		}
		prefixes = append(prefixes, p)
	}
	for i := 0; i < len(prefixes); i++ {
		for j := i + 1; j < len(prefixes); j++ {
			if prefixes[i].Overlaps(prefixes[j]) {
				out = append(out, Conflict{Kind: ConflictSubnetOverlap, IP: prefixes[i].String(),
					Detail: fmt.Sprintf("subnets %s and %s overlap", prefixes[i], prefixes[j])})
			}
		}
	}

	// ── Assignments ──────────────────────────────────────────────────────
	assigned := make(map[string]db.IPAssignment, len(assignments))
	for _, a := range assignments {
		ip := strings.TrimSpace(a.IP)
		if prev, dup := assigned[ip]; dup {
			out = append(out, Conflict{Kind: ConflictDuplicateAssignment, IP: ip,
				Detail: fmt.Sprintf("assigned to both %q and %q", prev.Hostname, a.Hostname)})
			continue
		}
		assigned[ip] = a
		addr, err := netip.ParseAddr(ip)
		if err != nil {
			out = append(out, Conflict{Kind: ConflictOutsideSubnet, IP: ip,
				Detail: fmt.Sprintf("invalid IP: %v", err)})
			continue
		}
		if len(prefixes) > 0 && !Contains(subnets, ip) {
			out = append(out, Conflict{Kind: ConflictOutsideSubnet, IP: ip,
				Detail: fmt.Sprintf("%q is not inside any tracked subnet", a.Hostname)})
		}
		_ = addr
	}

	// ── Observed inventory ───────────────────────────────────────────────
	for _, o := range observed {
		ip := strings.TrimSpace(o.IP)
		if _, err := netip.ParseAddr(ip); err != nil {
			continue // hostnames in the inventory are not IP conflicts
		}
		if a, ok := assigned[ip]; ok {
			// Service observations name the service, not the host machine:
			// several services legitimately share their host's assigned IP
			// (the whole servarr stack on one VM, platform services on the
			// Proxmox host). Comparing names here only produced false
			// positives, so only host-identity observations (provisioned
			// VMs, guest discoveries) are checked for mismatches.
			if !IsServiceObservation(o.Source) && a.Hostname != "" && o.Hostname != "" && !strings.EqualFold(a.Hostname, o.Hostname) {
				out = append(out, Conflict{Kind: ConflictObservedMismatch, IP: ip,
					Detail: fmt.Sprintf("assigned to %q but observed as %q (%s)", a.Hostname, o.Hostname, o.Source)})
			}
			continue
		}
		if len(prefixes) > 0 && Contains(subnets, ip) {
			out = append(out, Conflict{Kind: ConflictUnassignedObserved, IP: ip,
				Detail: fmt.Sprintf("%q (%s) has no assignment", o.Hostname, o.Source)})
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Severity() != out[j].Severity() {
			return out[i].Severity() < out[j].Severity()
		}
		return out[i].IP < out[j].IP
	})
	return out
}

// Usage counts how many assignments fall inside each subnet, for display.
func Usage(subnets []db.Subnet, assignments []db.IPAssignment) map[int64]int {
	counts := make(map[int64]int, len(subnets))
	for _, s := range subnets {
		p, err := ParseSubnet(s.CIDR)
		if err != nil {
			continue
		}
		for _, a := range assignments {
			addr, err := netip.ParseAddr(strings.TrimSpace(a.IP))
			if err == nil && p.Contains(addr) {
				counts[s.ID]++
			}
		}
	}
	return counts
}
