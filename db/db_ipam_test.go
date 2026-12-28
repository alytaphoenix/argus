package db

import "testing"

func TestSubnetCRUD(t *testing.T) {
	d := openTestDB(t)

	if _, err := d.SaveSubnet(Subnet{CIDR: "192.168.0.0/24", Name: "lan", VLAN: 10, Notes: "main"}); err != nil {
		t.Fatalf("SaveSubnet: %v", err)
	}
	// Upsert on conflict updates instead of failing.
	if _, err := d.SaveSubnet(Subnet{CIDR: "192.168.0.0/24", Name: "lan2", VLAN: 20}); err != nil {
		t.Fatalf("SaveSubnet upsert: %v", err)
	}
	subnets, err := d.Subnets()
	if err != nil {
		t.Fatalf("Subnets: %v", err)
	}
	if len(subnets) != 1 || subnets[0].Name != "lan2" || subnets[0].VLAN != 20 {
		t.Errorf("upsert did not update: %+v", subnets)
	}
	if err := d.DeleteSubnet(subnets[0].ID); err != nil {
		t.Fatalf("DeleteSubnet: %v", err)
	}
	subnets, _ = d.Subnets()
	if len(subnets) != 0 {
		t.Errorf("delete failed: %+v", subnets)
	}
}

func TestIPAssignmentCRUD(t *testing.T) {
	d := openTestDB(t)

	if _, err := d.SaveIPAssignment(IPAssignment{IP: "192.168.0.10", Hostname: "sonarr"}); err != nil {
		t.Fatalf("SaveIPAssignment: %v", err)
	}
	if _, err := d.SaveIPAssignment(IPAssignment{IP: "192.168.0.10", Hostname: "sonarr2", Notes: "moved"}); err != nil {
		t.Fatalf("SaveIPAssignment upsert: %v", err)
	}
	list, err := d.IPAssignments()
	if err != nil {
		t.Fatalf("IPAssignments: %v", err)
	}
	if len(list) != 1 || list[0].Hostname != "sonarr2" || list[0].Notes != "moved" {
		t.Errorf("upsert did not update: %+v", list)
	}
	if err := d.DeleteIPAssignment(list[0].ID); err != nil {
		t.Fatalf("DeleteIPAssignment: %v", err)
	}
	list, _ = d.IPAssignments()
	if len(list) != 0 {
		t.Errorf("delete failed: %+v", list)
	}
}
