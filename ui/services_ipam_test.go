package ui

import (
	"strings"
	"testing"

	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
)

// newIPAMTestModel builds a ServicesModel on the IPAM tab backed by a real
// (temp) database.
func newIPAMTestModel(t *testing.T) (ServicesModel, *db.DB) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	database, err := db.Open()
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })

	cfg := config.Config{Host: "https://pve.example.com:8006"}
	m := NewServicesModel(nil, nil, nil, nil, database, cfg, db.AppSettings{}, nil)
	m.width, m.height = 100, 40
	m.tab = svcTabIPAM
	return m, database
}

// feedIPAM runs the load command and feeds the result back into the model.
func feedIPAM(t *testing.T, m ServicesModel) ServicesModel {
	t.Helper()
	cmd := m.loadIPAM()
	msg := cmd()
	loaded, ok := msg.(ipamLoadedMsg)
	if !ok {
		t.Fatalf("loadIPAM produced %T, want ipamLoadedMsg", msg)
	}
	if loaded.err != nil {
		t.Fatalf("loadIPAM: %v", loaded.err)
	}
	next, _ := m.Update(msg)
	return next
}

func TestIPAMAddSubnetAndAssignment(t *testing.T) {
	m, database := newIPAMTestModel(t)

	// Add a subnet via the form.
	m.openIPAMForm("subnet")
	m.ipamFields[0].SetValue("192.168.0.0/24")
	m.ipamFields[1].SetValue("lan")
	m.ipamFields[2].SetValue("10")
	next, cmd := m.handleIPAMForm("enter", keyMsg("enter")) // focus 0 → 1
	m = next
	m, cmd = m.handleIPAMForm("enter", keyMsg("enter")) // 1 → 2
	_ = cmd
	m, cmd = m.handleIPAMForm("enter", keyMsg("enter")) // 2 → 3
	_ = cmd
	m, cmd = m.handleIPAMForm("enter", keyMsg("enter")) // last field → submit
	if cmd == nil {
		t.Fatal("submit should produce a command")
	}
	msg := cmd()
	if saved, ok := msg.(ipamSavedMsg); !ok || saved.err != nil {
		t.Fatalf("subnet save: %+v", msg)
	}
	next, _ = m.Update(msg)
	m = next

	// Add an assignment inside the subnet.
	m.openIPAMForm("assignment")
	m.ipamFields[0].SetValue("192.168.0.10")
	m.ipamFields[1].SetValue("sonarr")
	m, _ = m.handleIPAMForm("enter", keyMsg("enter")) // 0 → 1
	m, _ = m.handleIPAMForm("enter", keyMsg("enter")) // 1 → 2 (notes)
	m, cmd = m.handleIPAMForm("enter", keyMsg("enter"))
	if cmd == nil {
		t.Fatal("assignment submit should produce a command")
	}
	msg = cmd()
	if saved, ok := msg.(ipamSavedMsg); !ok || saved.err != nil {
		t.Fatalf("assignment save: %+v", msg)
	}
	next, _ = m.Update(msg)
	m = next

	// Both persisted.
	subnets, _ := database.Subnets()
	assignments, _ := database.IPAssignments()
	if len(subnets) != 1 || subnets[0].CIDR != "192.168.0.0/24" || subnets[0].VLAN != 10 {
		t.Errorf("subnet not persisted: %+v", subnets)
	}
	if len(assignments) != 1 || assignments[0].IP != "192.168.0.10" {
		t.Errorf("assignment not persisted: %+v", assignments)
	}

	// Reload: no conflicts expected (assignment is inside the subnet).
	m = feedIPAM(t, m)
	if len(m.ipamConflicts) != 0 {
		t.Errorf("expected no conflicts, got %+v", m.ipamConflicts)
	}
	view := m.viewIPAM(40)
	if !strings.Contains(view, "192.168.0.0/24") || !strings.Contains(view, "sonarr") {
		t.Errorf("view missing data:\n%s", view)
	}
}

func TestIPAMFormValidation(t *testing.T) {
	m, _ := newIPAMTestModel(t)

	// Invalid CIDR is rejected without touching the db.
	m.openIPAMForm("subnet")
	m.ipamFields[0].SetValue("not-a-cidr")
	m.ipamFieldFocus = 3 // last field
	_, cmd := m.handleIPAMForm("enter", keyMsg("enter"))
	msg := cmd()
	saved, ok := msg.(ipamSavedMsg)
	if !ok || saved.err == nil {
		t.Fatalf("invalid cidr should fail, got %+v", msg)
	}

	// Invalid IP is rejected.
	m.openIPAMForm("assignment")
	m.ipamFields[0].SetValue("999.1.1.1")
	m.ipamFields[1].SetValue("host")
	m.ipamFieldFocus = 2
	_, cmd = m.handleIPAMForm("enter", keyMsg("enter"))
	saved = cmd().(ipamSavedMsg)
	if saved.err == nil {
		t.Error("invalid ip should fail")
	}

	// Missing hostname is rejected.
	m.openIPAMForm("assignment")
	m.ipamFields[0].SetValue("192.168.0.5")
	m.ipamFieldFocus = 2
	_, cmd = m.handleIPAMForm("enter", keyMsg("enter"))
	saved = cmd().(ipamSavedMsg)
	if saved.err == nil {
		t.Error("missing hostname should fail")
	}
}

func TestIPAMConflictDetectionSurfacesInView(t *testing.T) {
	m, database := newIPAMTestModel(t)

	// Subnet + an assignment that conflicts with an observed host identity.
	if _, err := database.SaveSubnet(db.Subnet{CIDR: "192.168.0.0/24", Name: "lan"}); err != nil {
		t.Fatalf("SaveSubnet: %v", err)
	}
	if _, err := database.SaveIPAssignment(db.IPAssignment{IP: "192.168.0.20", Hostname: "sonarr"}); err != nil {
		t.Fatalf("SaveIPAssignment: %v", err)
	}
	// A tracked service observing the same IP under a different name is NOT
	// a conflict: services share their host machine's IP by design.
	if _, err := database.SaveService(db.Service{
		Name: "Radarr", Host: "192.168.0.20", Port: 7878, Scheme: "http", Enabled: true,
	}); err != nil {
		t.Fatalf("SaveService: %v", err)
	}
	// A provisioned VM observing the assigned IP under a different hostname
	// IS a real mismatch (host identity, not a service name).
	if err := database.RecordProvisionedVM(db.ProvisionedVM{
		VMID: 101, Name: "other-box", Node: "proxmox", VMType: "qemu",
	}); err != nil {
		t.Fatalf("RecordProvisionedVM: %v", err)
	}
	if err := database.UpdateVMStatus(101, "running", "192.168.0.20", "qemu"); err != nil {
		t.Fatalf("UpdateVMStatus: %v", err)
	}
	// An assignment outside every subnet.
	if _, err := database.SaveIPAssignment(db.IPAssignment{IP: "10.9.9.9", Hostname: "stray"}); err != nil {
		t.Fatalf("SaveIPAssignment stray: %v", err)
	}

	m = feedIPAM(t, m)
	if len(m.ipamConflicts) < 2 {
		t.Fatalf("expected at least 2 conflicts, got %+v", m.ipamConflicts)
	}
	view := m.viewIPAM(40)
	if !strings.Contains(view, "Conflicts") {
		t.Errorf("view should have a Conflicts section:\n%s", view)
	}
	if !strings.Contains(view, "observed as") && !strings.Contains(view, "other-box") {
		t.Errorf("view should surface the observed mismatch:\n%s", view)
	}
}

func TestIPAMDeleteWithConfirm(t *testing.T) {
	m, database := newIPAMTestModel(t)
	if _, err := database.SaveIPAssignment(db.IPAssignment{IP: "192.168.0.10", Hostname: "sonarr"}); err != nil {
		t.Fatalf("SaveIPAssignment: %v", err)
	}
	m = feedIPAM(t, m)

	// Cursor starts on the first selectable row (the assignment).
	next, _ := m.Update(keyMsg("d"))
	m = next
	if !m.ipamConfirmDelete {
		t.Fatal("d should arm the delete confirm")
	}
	// Prompt is visible.
	if view := m.View(); !strings.Contains(view, "Delete assignment") {
		t.Errorf("confirm prompt missing:\n%s", view)
	}
	// "n" cancels.
	next, _ = m.Update(keyMsg("n"))
	m = next
	if m.ipamConfirmDelete {
		t.Error("n should cancel")
	}
	list, _ := database.IPAssignments()
	if len(list) != 1 {
		t.Error("cancelled delete must not remove the row")
	}

	// "y" deletes.
	next, _ = m.Update(keyMsg("d"))
	m = next
	next, cmd := m.Update(keyMsg("y"))
	m = next
	if cmd == nil {
		t.Fatal("confirmed delete should produce a command")
	}
	msg := cmd()
	if deleted, ok := msg.(ipamDeletedMsg); !ok || deleted.err != nil {
		t.Fatalf("delete: %+v", msg)
	}
	list, _ = database.IPAssignments()
	if len(list) != 0 {
		t.Errorf("row not deleted: %+v", list)
	}
}

func TestIPAMCursorSkipsHeaders(t *testing.T) {
	m, database := newIPAMTestModel(t)
	if _, err := database.SaveSubnet(db.Subnet{CIDR: "192.168.0.0/24"}); err != nil {
		t.Fatalf("SaveSubnet: %v", err)
	}
	if _, err := database.SaveIPAssignment(db.IPAssignment{IP: "192.168.0.10", Hostname: "a"}); err != nil {
		t.Fatalf("SaveIPAssignment: %v", err)
	}
	m = feedIPAM(t, m)

	if got := m.ipamSelectableCount(); got != 2 {
		t.Fatalf("selectable count = %d, want 2 (1 subnet + 1 assignment)", got)
	}
	row, ok := m.ipamRowAt(0)
	if !ok || row.kind != ipamRowSubnet {
		t.Errorf("row 0 = %+v, want subnet", row)
	}
	row, ok = m.ipamRowAt(1)
	if !ok || row.kind != ipamRowAssignment {
		t.Errorf("row 1 = %+v, want assignment", row)
	}
	if _, ok := m.ipamRowAt(2); ok {
		t.Error("row 2 should not exist")
	}

	// Down past the last row clamps.
	next, _ := m.Update(keyMsg("down"))
	m = next
	next, _ = m.Update(keyMsg("down"))
	m = next
	if m.ipamCursor != 1 {
		t.Errorf("cursor = %d, want clamped at 1", m.ipamCursor)
	}
}
