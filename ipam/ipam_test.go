package ipam

import (
	"strings"
	"testing"

	"github.com/alytaphoenix/argus/db"
)

func TestParseSubnet(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"192.168.0.0/24", "192.168.0.0/24"},
		{"192.168.0.7/24", "192.168.0.0/24"}, // masked
		{"10.0.0.5", "10.0.0.5/32"},          // bare IP → host route
		{"::1", "::1/128"},
	} {
		p, err := ParseSubnet(tc.in)
		if err != nil {
			t.Errorf("ParseSubnet(%q): %v", tc.in, err)
			continue
		}
		if p.String() != tc.want {
			t.Errorf("ParseSubnet(%q) = %s, want %s", tc.in, p, tc.want)
		}
	}
	if _, err := ParseSubnet("not-a-subnet"); err == nil {
		t.Error("ParseSubnet should reject garbage")
	}
}

func TestContainsAndSubnetOf(t *testing.T) {
	subnets := []db.Subnet{
		{ID: 1, CIDR: "192.168.0.0/24", Name: "lan"},
		{ID: 2, CIDR: "10.0.0.0/8", Name: "vpn"},
	}
	if !Contains(subnets, "192.168.0.42") {
		t.Error("192.168.0.42 should be contained")
	}
	if Contains(subnets, "172.16.0.1") {
		t.Error("172.16.0.1 should not be contained")
	}
	if Contains(subnets, "not-an-ip") {
		t.Error("garbage should not be contained")
	}
	if got := SubnetOf(subnets, "192.168.0.42"); got != "lan" {
		t.Errorf("SubnetOf = %q, want lan", got)
	}
	if got := SubnetOf(subnets, "172.16.0.1"); got != "" {
		t.Errorf("SubnetOf outside = %q, want empty", got)
	}
}

func TestDetectDuplicateAssignment(t *testing.T) {
	// The db enforces UNIQUE(ip), so duplicates can only arise from
	// case/whitespace variants — Detect still guards the pure-logic path.
	conflicts := Detect(nil,
		[]db.IPAssignment{{IP: "192.168.0.5", Hostname: "a"}, {IP: "192.168.0.5", Hostname: "b"}},
		nil)
	if len(conflicts) != 1 || conflicts[0].Kind != ConflictDuplicateAssignment {
		t.Errorf("expected 1 duplicate-assignment conflict, got %+v", conflicts)
	}
}

func TestDetectOutsideSubnet(t *testing.T) {
	subnets := []db.Subnet{{ID: 1, CIDR: "192.168.0.0/24"}}
	conflicts := Detect(subnets,
		[]db.IPAssignment{{IP: "10.1.2.3", Hostname: "stray"}}, nil)
	if len(conflicts) != 1 || conflicts[0].Kind != ConflictOutsideSubnet {
		t.Errorf("expected outside-subnet conflict, got %+v", conflicts)
	}

	// No subnets tracked at all → nothing is "outside".
	conflicts = Detect(nil, []db.IPAssignment{{IP: "10.1.2.3", Hostname: "stray"}}, nil)
	if len(conflicts) != 0 {
		t.Errorf("no subnets means no outside-subnet conflicts, got %+v", conflicts)
	}
}

func TestDetectObservedMismatch(t *testing.T) {
	subnets := []db.Subnet{{ID: 1, CIDR: "192.168.0.0/24"}}
	assignments := []db.IPAssignment{{IP: "192.168.0.10", Hostname: "sonarr"}}
	observed := []ObservedHost{
		// Host-identity observation under a different name: real mismatch.
		{IP: "192.168.0.10", Hostname: "radarr", Source: "provisioned-vm:101"},
		// Service observations name the service, not the host machine:
		// several services legitimately share their host's assigned IP,
		// so these must NOT be reported as mismatches.
		{IP: "192.168.0.10", Hostname: "radarr", Source: "service:Radarr"},
		{IP: "192.168.0.10", Hostname: "sonarr", Source: "service:Sonarr"},
		{IP: "phoenix-servarr.phoenix.arpa", Hostname: "x", Source: "service:X"}, // hostname, skipped
	}
	conflicts := Detect(subnets, assignments, observed)
	if len(conflicts) != 1 || conflicts[0].Kind != ConflictObservedMismatch {
		t.Fatalf("expected 1 observed-mismatch, got %+v", conflicts)
	}
	if !strings.Contains(conflicts[0].Detail, "radarr") || !strings.Contains(conflicts[0].Detail, "provisioned-vm") {
		t.Errorf("detail should name the observed hostname and source: %q", conflicts[0].Detail)
	}
}

func TestDetectUnassignedObserved(t *testing.T) {
	subnets := []db.Subnet{{ID: 1, CIDR: "192.168.0.0/24"}}
	observed := []ObservedHost{
		{IP: "192.168.0.99", Hostname: "mystery", Source: "provisioned-vm:199"},
		{IP: "172.16.0.5", Hostname: "outside", Source: "service:X"}, // outside subnets → ignored
	}
	conflicts := Detect(subnets, nil, observed)
	if len(conflicts) != 1 || conflicts[0].Kind != ConflictUnassignedObserved {
		t.Errorf("expected 1 unassigned-observed, got %+v", conflicts)
	}
}

func TestDetectSubnetOverlap(t *testing.T) {
	subnets := []db.Subnet{
		{ID: 1, CIDR: "192.168.0.0/24"},
		{ID: 2, CIDR: "192.168.0.0/25"},
		{ID: 3, CIDR: "10.0.0.0/8"},
	}
	conflicts := Detect(subnets, nil, nil)
	if len(conflicts) != 1 || conflicts[0].Kind != ConflictSubnetOverlap {
		t.Errorf("expected 1 subnet-overlap, got %+v", conflicts)
	}
}

func TestDetectInvalidAssignmentIP(t *testing.T) {
	conflicts := Detect([]db.Subnet{{ID: 1, CIDR: "192.168.0.0/24"}},
		[]db.IPAssignment{{IP: "999.1.1.1", Hostname: "bad"}}, nil)
	if len(conflicts) != 1 || conflicts[0].Kind != ConflictOutsideSubnet {
		t.Errorf("expected invalid-IP conflict, got %+v", conflicts)
	}
}

func TestDetectSorting(t *testing.T) {
	subnets := []db.Subnet{{ID: 1, CIDR: "192.168.0.0/24"}}
	conflicts := Detect(subnets,
		[]db.IPAssignment{{IP: "10.0.0.9", Hostname: "warn"}},
		[]ObservedHost{{IP: "192.168.0.10", Hostname: "a", Source: "s"}})
	// unassigned-observed (info) must sort after outside-subnet (warn).
	if len(conflicts) != 2 {
		t.Fatalf("expected 2 conflicts, got %+v", conflicts)
	}
	if conflicts[0].Kind != ConflictOutsideSubnet || conflicts[1].Kind != ConflictUnassignedObserved {
		t.Errorf("wrong severity order: %+v", conflicts)
	}
}

func TestUsage(t *testing.T) {
	subnets := []db.Subnet{
		{ID: 1, CIDR: "192.168.0.0/24"},
		{ID: 2, CIDR: "10.0.0.0/8"},
	}
	assignments := []db.IPAssignment{
		{IP: "192.168.0.10"}, {IP: "192.168.0.11"}, {IP: "10.1.2.3"}, {IP: "172.16.0.1"},
	}
	counts := Usage(subnets, assignments)
	if counts[1] != 2 || counts[2] != 1 {
		t.Errorf("Usage = %v, want {1:2, 2:1}", counts)
	}
}
