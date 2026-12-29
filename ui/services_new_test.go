package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/recipe"
	"github.com/alytaphoenix/argus/stack"
)

// newTestWizard builds a wizard with no clients, so no network commands fire.
func newTestWizard(t *testing.T) ServiceNewModel {
	t.Helper()
	t.Setenv("ARGUS_STACKS_DIR", t.TempDir())
	m := NewServiceNewModel(nil, nil, nil, config.Config{}, "")
	m.width, m.height = 100, 40
	return m
}

func pressKey(m ServiceNewModel, key string) ServiceNewModel {
	m2, _ := m.Update(keyMsg(key))
	return m2
}

func TestWizardStartsOnAppStep(t *testing.T) {
	m := newTestWizard(t)
	if m.step != newSvcStepApp {
		t.Fatalf("step = %v, want app step", m.step)
	}
	if len(m.catalog) == 0 {
		t.Fatal("catalog should be loaded")
	}
	if !m.minionsLoaded {
		t.Error("minions should be marked loaded when Salt is not configured")
	}
	if !m.capturesKeys() {
		t.Error("wizard should capture keys on the app step")
	}
}

func TestWizardAppFilter(t *testing.T) {
	m := newTestWizard(t)
	m.appFilter.SetValue("jellyfin")
	var names []string
	for _, row := range m.rows() {
		if row.kind == newSvcRowCatalog {
			names = append(names, row.app.ID)
		}
	}
	if len(names) != 1 || names[0] != "jellyfin" {
		t.Errorf("filtered = %v, want just jellyfin", names)
	}
	// Descriptions are searchable too: "subtitle" finds bazarr.
	m.appFilter.SetValue("subtitle")
	found := false
	for _, row := range m.rows() {
		if row.kind == newSvcRowCatalog && row.app.ID == "bazarr" {
			found = true
		}
	}
	if !found {
		t.Error("filtering by description should find bazarr")
	}
}

func TestWizardPickCatalogAppGoesToTarget(t *testing.T) {
	m := newTestWizard(t)
	// Cursor starts at the first catalog entry (sorted by name).
	first := m.rows()[0].app
	m = pressKey(m, "enter")
	if m.step != newSvcStepTarget {
		t.Fatalf("step = %v, want target step", m.step)
	}
	if m.appID != first.ID {
		t.Errorf("appID = %q, want %q", m.appID, first.ID)
	}
	if got := m.optFields[nwOptFieldName].Value(); got != first.ID {
		t.Errorf("options name = %q, want %q", got, first.ID)
	}
	if got := m.optFields[nwOptFieldInstallRoot].Value(); got != "/opt/argus/"+first.ID {
		t.Errorf("install root = %q", got)
	}
}

func TestWizardGenericEntryGoesToGenericForm(t *testing.T) {
	m := newTestWizard(t)
	// Move the cursor to the generic entry (last row).
	for i := 0; i < len(m.rows())-1; i++ {
		m = pressKey(m, "down")
	}
	m = pressKey(m, "enter")
	if m.step != newSvcStepGeneric {
		t.Fatalf("step = %v, want generic step", m.step)
	}

	// Fill the form and submit.
	m.genFields[nwGenFieldName].SetValue("myapp")
	m.genFields[nwGenFieldImage].SetValue("example/myapp:1")
	m.genFields[nwGenFieldPort].SetValue("8080")
	m.genFocus = nwGenFieldCount - 1
	m = pressKey(m, "enter")
	if m.step != newSvcStepTarget {
		t.Fatalf("step = %v, want target step", m.step)
	}
	if m.appID != "" {
		t.Errorf("appID = %q, want empty for generic", m.appID)
	}
}

func TestWizardGenericRequiresNameAndImage(t *testing.T) {
	m := newTestWizard(t)
	m.step = newSvcStepGeneric
	m.genFocus = nwGenFieldCount - 1
	m = pressKey(m, "enter")
	if m.step != newSvcStepGeneric {
		t.Fatalf("step = %v, want to stay on generic step", m.step)
	}
	if m.err == nil {
		t.Fatal("expected a validation error")
	}
}

func TestWizardTargetExistingMinion(t *testing.T) {
	m := newTestWizard(t)
	m.appID = "sonarr"
	m.prefillOptions("sonarr")
	m.step = newSvcStepTarget
	m.minions = []string{"media01", "media02"}
	m.minionsLoaded = true

	// Entry 0 is "new VM"; entry 1 is the first minion.
	m = pressKey(m, "down")
	m = pressKey(m, "enter")
	if m.step != newSvcStepOptions {
		t.Fatalf("step = %v, want options step", m.step)
	}
	if m.target != "media01" {
		t.Errorf("target = %q, want media01", m.target)
	}
	if m.provision != nil {
		t.Error("provision should be nil for an existing minion")
	}
}

func TestWizardTargetNewVMOpensProvisionForm(t *testing.T) {
	m := newTestWizard(t)
	m.appID = "jellyfin"
	m.prefillOptions("jellyfin")
	m.step = newSvcStepTarget
	m.nodes = []string{"proxmox"}

	m = pressKey(m, "enter") // entry 0 = new VM
	if m.step != newSvcStepProvision {
		t.Fatalf("step = %v, want provision step", m.step)
	}
	if got := m.provFields[nwProvFieldNode].Value(); got != "proxmox" {
		t.Errorf("node = %q, want prefilled proxmox", got)
	}
	if got := m.provFields[nwProvFieldName].Value(); got != "jellyfin" {
		t.Errorf("name = %q, want jellyfin", got)
	}
	if got := m.provFields[nwProvFieldBridge].Value(); got != "vmbr0" {
		t.Errorf("bridge = %q, want vmbr0 default", got)
	}
	if got := m.provFields[nwProvFieldIPConfig].Value(); got != "ip=dhcp" {
		t.Errorf("ipconfig = %q, want ip=dhcp default", got)
	}
}

// fillValidProvision sets the minimum fields Provision.Validate requires.
func fillValidProvision(m *ServiceNewModel) {
	m.provFields[nwProvFieldNode].SetValue("proxmox")
	m.provFields[nwProvFieldName].SetValue("phoenix-jellyfin")
	m.provFields[nwProvFieldStorage].SetValue("local-lvm")
	m.provFields[nwProvFieldCores].SetValue("2")
	m.provFields[nwProvFieldMemory].SetValue("4096")
	m.provFields[nwProvFieldCloudImage].SetValue("local:iso/noble-server-cloudimg-amd64.img")
	m.provFields[nwProvFieldSSHPublicKey].SetValue("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl argus")
}

func TestWizardProvisionSubmitSetsTarget(t *testing.T) {
	m := newTestWizard(t)
	m.appID = "jellyfin"
	m.prefillOptions("jellyfin")
	m.step = newSvcStepProvision
	fillValidProvision(&m)
	m.provFocus = nwProvFieldCount - 1

	m = pressKey(m, "enter")
	if m.step != newSvcStepOptions {
		t.Fatalf("step = %v, want options step (err: %v)", m.step, m.err)
	}
	if m.target != "phoenix-jellyfin" {
		t.Errorf("target = %q, want the VM name", m.target)
	}
	if m.provision == nil || m.provision.Node != "proxmox" {
		t.Fatalf("provision = %+v", m.provision)
	}
}

func TestWizardOptionsSubmitGeneratesValidStack(t *testing.T) {
	m := newTestWizard(t)
	m.appID = "radarr"
	m.prefillOptions("radarr")
	m.target = "media01"
	m.step = newSvcStepOptions
	m.optFocus = nwOptFieldCount - 1

	m = pressKey(m, "enter")
	if m.step != newSvcStepReview {
		t.Fatalf("step = %v, want review step (err: %v)", m.step, m.err)
	}
	if m.def.Name != "radarr" || m.def.Target != "media01" {
		t.Errorf("def = %+v", m.def)
	}
	if len(m.def.Services) != 1 || m.def.Services[0].Port != 7878 {
		t.Errorf("services = %+v", m.def.Services)
	}
	if !strings.Contains(m.tomlText, "lscr.io/linuxserver/radarr") {
		t.Error("TOML should contain the catalog image")
	}
}

func TestWizardOptionsSubmitSurfacesValidationErrors(t *testing.T) {
	m := newTestWizard(t)
	m.appID = "radarr"
	m.prefillOptions("radarr")
	m.target = "media01"
	m.step = newSvcStepOptions
	// An install root with .. fails validation.
	m.optFields[nwOptFieldInstallRoot].SetValue("/opt/../etc")
	m.optFocus = nwOptFieldCount - 1

	m = pressKey(m, "enter")
	if m.step != newSvcStepOptions {
		t.Fatalf("step = %v, want to stay on options", m.step)
	}
	if m.err == nil {
		t.Fatal("expected a validation error")
	}
}

func TestWizardFullFlowToReview(t *testing.T) {
	m := newTestWizard(t)
	// Pick the first catalog app.
	m = pressKey(m, "enter")
	// Target: first minion.
	m.minions = []string{"media01"}
	m.minionsLoaded = true
	m = pressKey(m, "down")
	m = pressKey(m, "enter")
	// Options: accept defaults.
	m.optFocus = nwOptFieldCount - 1
	m = pressKey(m, "enter")
	if m.step != newSvcStepReview {
		t.Fatalf("step = %v, want review (err: %v)", m.step, m.err)
	}
	if m.def.Target != "media01" {
		t.Errorf("target = %q", m.def.Target)
	}
}

func TestWizardSaveOnlyWritesStackFile(t *testing.T) {
	m := newTestWizard(t)
	m.appID = "gitea"
	m.prefillOptions("gitea")
	m.target = "git01"
	m.step = newSvcStepOptions
	m.optFocus = nwOptFieldCount - 1
	m = pressKey(m, "enter")
	if m.step != newSvcStepReview {
		t.Fatalf("step = %v (err: %v)", m.step, m.err)
	}

	m = pressKey(m, "s")
	if m.err != nil {
		t.Fatalf("save: %v", m.err)
	}
	path := filepath.Join(stack.DefaultDir(), "gitea.toml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("stack file not written: %v", err)
	}
	if !strings.Contains(string(data), "name = \"gitea\"") {
		t.Error("stack file should contain the stack name")
	}
	// The written file must round-trip through the loader.
	if _, err := stack.LoadFile(path); err != nil {
		t.Errorf("written file does not load: %v", err)
	}
	if m.savedPath != path {
		t.Errorf("savedPath = %q, want %q", m.savedPath, path)
	}
}

func TestWizardSaveAsksBeforeOverwrite(t *testing.T) {
	m := newTestWizard(t)
	m.appID = "gitea"
	m.prefillOptions("gitea")
	m.target = "git01"
	m.step = newSvcStepOptions
	m.optFocus = nwOptFieldCount - 1
	m = pressKey(m, "enter")

	// First save writes the file.
	m = pressKey(m, "s")
	if m.err != nil {
		t.Fatalf("first save: %v", m.err)
	}
	// Second save must ask for confirmation instead of overwriting.
	m = pressKey(m, "s")
	if m.confirmAction != "save" {
		t.Fatalf("confirmAction = %q, want save", m.confirmAction)
	}
	// Any key but y cancels.
	m = pressKey(m, "enter")
	if m.confirmAction != "" {
		t.Error("enter should cancel the overwrite confirmation")
	}
	// y confirms.
	m = pressKey(m, "s")
	m = pressKey(m, "y")
	if m.confirmAction != "" {
		t.Error("y should clear the confirmation")
	}
	if m.err != nil {
		t.Errorf("confirmed save: %v", m.err)
	}
}

func TestWizardReviewScrollClamps(t *testing.T) {
	m := newTestWizard(t)
	m.appID = "sonarr"
	m.prefillOptions("sonarr")
	m.target = "media01"
	m.step = newSvcStepOptions
	m.optFocus = nwOptFieldCount - 1
	m = pressKey(m, "enter")
	if m.step != newSvcStepReview {
		t.Fatalf("step = %v", m.step)
	}
	for i := 0; i < 500; i++ {
		m = pressKey(m, "down")
	}
	lines := strings.Count(m.tomlText, "\n") + 1
	maxScroll := lines - m.maxReviewLines()
	if maxScroll < 0 {
		maxScroll = 0
	}
	if m.reviewScroll > maxScroll {
		t.Errorf("reviewScroll = %d, want <= %d", m.reviewScroll, maxScroll)
	}
	for i := 0; i < 500; i++ {
		m = pressKey(m, "up")
	}
	if m.reviewScroll != 0 {
		t.Errorf("reviewScroll = %d, want 0 after scrolling up", m.reviewScroll)
	}
}

func TestWizardEscWalksBack(t *testing.T) {
	m := newTestWizard(t)
	m = pressKey(m, "enter") // app -> target
	if m.step != newSvcStepTarget {
		t.Fatalf("step = %v", m.step)
	}
	m = pressKey(m, "esc") // target -> app
	if m.step != newSvcStepApp {
		t.Errorf("step = %v, want app step", m.step)
	}
}

func TestWizardDoneSuccessEmitsServiceCreated(t *testing.T) {
	m := newTestWizard(t)
	m.step = newSvcStepDone
	m.done = true
	m2, cmd := m.Update(keyMsg("enter"))
	if cmd == nil {
		t.Fatal("expected a command")
	}
	if _, ok := cmd().(serviceCreatedMsg); !ok {
		t.Errorf("msg = %T, want serviceCreatedMsg", cmd())
	}
	_ = m2
}

func TestWizardDoneFailureReturnsToReview(t *testing.T) {
	m := newTestWizard(t)
	m.step = newSvcStepDone
	m.done = true
	m.err = os.ErrNotExist
	m = pressKey(m, "esc")
	if m.step != newSvcStepReview {
		t.Errorf("step = %v, want review", m.step)
	}
	if m.err != nil {
		t.Error("error should be cleared when returning to review")
	}
}

func TestWizardCapturesKeysExceptDone(t *testing.T) {
	m := newTestWizard(t)
	for _, step := range []newSvcStep{newSvcStepApp, newSvcStepGeneric, newSvcStepTarget, newSvcStepProvision, newSvcStepOptions, newSvcStepReview, newSvcStepApply} {
		m.step = step
		if !m.capturesKeys() {
			t.Errorf("step %v should capture keys", step)
		}
	}
	m.step = newSvcStepDone
	if m.capturesKeys() {
		t.Error("done step should not capture keys")
	}
}

func TestWizardViewRendersEveryStep(t *testing.T) {
	m := newTestWizard(t)
	m.appID = "sonarr"
	m.prefillOptions("sonarr")
	m.target = "media01"
	m.def, _ = stack.Generate(m.buildSpec())
	m.tomlText, _ = stack.Encode(m.def)
	for step := newSvcStepApp; step <= newSvcStepDone; step++ {
		m.step = step
		if m.step == newSvcStepDone {
			m.savedPath = "/tmp/x.toml"
		}
		view := m.View()
		if view == "" {
			t.Errorf("step %v rendered an empty view", step)
		}
	}
}

func TestAppOpensWizardFromServices(t *testing.T) {
	t.Setenv("ARGUS_STACKS_DIR", t.TempDir())
	a := App{screen: screenServices}
	a2, _ := a.Update(openServiceNewMsg{})
	app := a2.(App)
	if app.screen != screenServiceNew {
		t.Fatalf("screen = %v, want screenServiceNew", app.screen)
	}
	if sectionOf(app.screen) != screenServices {
		t.Errorf("sectionOf = %v, want screenServices", sectionOf(app.screen))
	}
	// The wizard was pushed onto the back-stack so esc returns to Services.
	if len(app.navStack) == 0 || app.navStack[len(app.navStack)-1] != screenServices {
		t.Errorf("navStack = %v, want screenServices on top", app.navStack)
	}
}

func TestAppServiceCreatedReturnsAndReloads(t *testing.T) {
	t.Setenv("ARGUS_STACKS_DIR", t.TempDir())
	a := App{screen: screenServiceNew, navStack: []screenID{screenServices}}
	a2, cmd := a.Update(serviceCreatedMsg{})
	app := a2.(App)
	if app.screen != screenServices {
		t.Fatalf("screen = %v, want screenServices", app.screen)
	}
	if len(app.navStack) != 0 {
		t.Errorf("navStack = %v, want empty after pop", app.navStack)
	}
	if cmd == nil {
		t.Error("expected a reload command for the Services screen")
	}
}

// ── Recipe mode ──────────────────────────────────────────────────────────────

// fakeRecipeClient returns a client whose FetchGET serves canned responses.
func fakeRecipeClient(t *testing.T, files map[string][]byte) *recipe.Client {
	t.Helper()
	return &recipe.Client{
		FetchGET: func(ctx context.Context, url, token string, maxBytes int64) ([]byte, error) {
			for suffix, body := range files {
				if strings.HasSuffix(url, suffix) {
					return body, nil
				}
			}
			return nil, fmt.Errorf("no fake file for %s", url)
		},
	}
}

const testRecipeTOML = `
name = "myrecipe"
description = "A shared test recipe"
target = "original-target"
install_root = "/opt/argus/myrecipe"

[recipe]
author = "tester"
version = "1.0.0"
tags = ["test"]

[[service]]
id = "app"
name = "App"
image = "example/app:1"
port = 8080
`

func recipeTestModel(t *testing.T) ServiceNewModel {
	m := newTestWizard(t)
	m.recipeServers = []recipe.Server{{Name: "local", URL: "http://recipes.test"}}
	m.recipeClient = fakeRecipeClient(t, map[string][]byte{
		"index.json":    []byte(`{"version":1,"recipes":[{"name":"myrecipe","description":"A shared test recipe","author":"tester","version":"1.0.0","tags":["test"],"file":"myrecipe.toml"}]}`),
		"myrecipe.toml": []byte(testRecipeTOML),
	})
	return m
}

func TestWizardRecipeIndexBatchLoads(t *testing.T) {
	m := recipeTestModel(t)
	m.recipeLoading = true
	cmd := m.loadRecipeIndexes()
	msg := cmd()
	batch, ok := msg.(newSvcIndexBatchMsg)
	if !ok {
		t.Fatalf("msg = %T, want newSvcIndexBatchMsg", msg)
	}
	m2, _ := m.Update(batch)
	if m2.recipeLoading {
		t.Error("recipeLoading should clear after the batch")
	}
	idx := m2.recipeIndexes["local"]
	if idx == nil || len(idx.Recipes) != 1 || idx.Recipes[0].Name != "myrecipe" {
		t.Errorf("index = %+v", idx)
	}
}

func TestWizardRecipeRowsAppear(t *testing.T) {
	m := recipeTestModel(t)
	m.recipeIndexes["local"] = &recipe.Index{
		Recipes: []recipe.Entry{{Name: "myrecipe", Description: "A shared test recipe", Version: "1.0.0", Tags: []string{"test"}, File: "myrecipe.toml"}},
	}
	var recipeRows []newSvcRow
	for _, row := range m.rows() {
		if row.kind == newSvcRowRecipe {
			recipeRows = append(recipeRows, row)
		}
	}
	if len(recipeRows) != 1 || recipeRows[0].server != "local" || recipeRows[0].entry.Name != "myrecipe" {
		t.Errorf("recipe rows = %+v", recipeRows)
	}
	// Tag filtering finds recipes.
	m.appFilter.SetValue("test")
	found := false
	for _, row := range m.rows() {
		if row.kind == newSvcRowRecipe {
			found = true
		}
	}
	if !found {
		t.Error("filtering by tag should find the recipe")
	}
	// The generic entry always stays last.
	rows := m.rows()
	if rows[len(rows)-1].kind != newSvcRowGeneric {
		t.Error("generic entry should be the last row")
	}
}

func TestWizardRecipeSelectLoadsIntoRecipeMode(t *testing.T) {
	m := recipeTestModel(t)
	m.recipeIndexes["local"] = &recipe.Index{
		Recipes: []recipe.Entry{{Name: "myrecipe", Description: "A shared test recipe", Version: "1.0.0", File: "myrecipe.toml"}},
	}
	// Cursor to the recipe row: catalog rows come first.
	rowIdx := -1
	for i, row := range m.rows() {
		if row.kind == newSvcRowRecipe {
			rowIdx = i
		}
	}
	if rowIdx < 0 {
		t.Fatal("no recipe row")
	}
	m.appCursor = rowIdx
	m2, cmd := m.Update(keyMsg("enter"))
	if cmd == nil {
		t.Fatal("selecting a recipe should fetch it")
	}
	if !m2.loadingRecipe {
		t.Error("loadingRecipe should be set while fetching")
	}
	msg := cmd()
	loaded, ok := msg.(newSvcRecipeMsg)
	if !ok {
		t.Fatalf("msg = %T, want newSvcRecipeMsg", msg)
	}
	if loaded.err != nil {
		t.Fatalf("fetch: %v", loaded.err)
	}
	m3, _ := m2.Update(loaded)
	if !m3.recipeMode {
		t.Error("recipeMode should be set")
	}
	if m3.step != newSvcStepTarget {
		t.Errorf("step = %v, want target", m3.step)
	}
	if m3.def.Name != "myrecipe" || m3.def.Target != "original-target" {
		t.Errorf("def = %+v", m3.def)
	}
	if m3.def.Recipe == nil || m3.def.Recipe.Author != "tester" {
		t.Errorf("recipe metadata not carried: %+v", m3.def.Recipe)
	}
}

func TestWizardRecipeModeTargetToReview(t *testing.T) {
	m := recipeTestModel(t)
	m.recipeMode = true
	m.def = stack.Definition{Name: "myrecipe", Target: "original-target", Services: []stack.Service{{ID: "app", Image: "example/app:1", Port: 8080}}}
	m.tomlText, _ = stack.Encode(m.def)
	m.step = newSvcStepTarget
	m.minions = []string{"media01"}
	m.minionsLoaded = true

	m = pressKey(m, "down") // past "new VM" to the minion
	m = pressKey(m, "enter")
	if m.step != newSvcStepReview {
		t.Fatalf("step = %v, want review", m.step)
	}
	if m.def.Target != "media01" {
		t.Errorf("target = %q, want media01", m.def.Target)
	}
	if m.def.Provision != nil {
		t.Error("provision should be dropped when targeting an existing minion")
	}
	// esc from review returns to the target step in recipe mode.
	m = pressKey(m, "esc")
	if m.step != newSvcStepTarget {
		t.Errorf("step = %v, want target", m.step)
	}
}

func TestWizardRecipeModeProvisionToReview(t *testing.T) {
	m := recipeTestModel(t)
	m.recipeMode = true
	m.def = stack.Definition{Name: "myrecipe", Target: "original-target", Services: []stack.Service{{ID: "app", Image: "example/app:1", Port: 8080}}}
	m.step = newSvcStepTarget
	m.nodes = []string{"proxmox"}

	m = pressKey(m, "enter") // new VM
	if m.step != newSvcStepProvision {
		t.Fatalf("step = %v, want provision", m.step)
	}
	if got := m.provFields[nwProvFieldName].Value(); got != "myrecipe" {
		t.Errorf("provision name = %q, want the recipe name", got)
	}
	fillValidProvision(&m)
	m.provFields[nwProvFieldName].SetValue("phoenix-myrecipe")
	m.provFocus = nwProvFieldCount - 1
	m = pressKey(m, "enter")
	if m.step != newSvcStepReview {
		t.Fatalf("step = %v, want review (err: %v)", m.step, m.err)
	}
	if m.def.Target != "phoenix-myrecipe" || m.def.Provision == nil {
		t.Errorf("def target/provision = %q/%+v", m.def.Target, m.def.Provision)
	}
	if m.def.Node != "proxmox" {
		t.Errorf("node = %q", m.def.Node)
	}
}

func TestWizardRecipeFetchErrorSurfaces(t *testing.T) {
	m := recipeTestModel(t)
	m.recipeClient = fakeRecipeClient(t, map[string][]byte{})
	m.recipeIndexes["local"] = &recipe.Index{
		Recipes: []recipe.Entry{{Name: "myrecipe", File: "myrecipe.toml"}},
	}
	m.loadingRecipe = true
	m2, _ := m.Update(newSvcRecipeMsg{server: "local", entry: recipe.Entry{Name: "myrecipe"}, err: fmt.Errorf("boom")})
	if m2.err == nil {
		t.Error("fetch error should surface")
	}
	if m2.recipeMode {
		t.Error("recipeMode should not be set on failure")
	}
	if m2.loadingRecipe {
		t.Error("loadingRecipe should clear on failure")
	}
}

// ── Local recipe repo dir ([recipes] dir) ────────────────────────────────────

// repoTestModel builds a wizard with a local recipe repo dir containing one
// published recipe.
func repoTestModel(t *testing.T) (ServiceNewModel, string) {
	t.Helper()
	dir := t.TempDir()
	def, err := stack.Decode(testRecipeTOML)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if err := recipe.Publish(dir, def); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	cfg := config.Config{}
	cfg.Recipes.Dir = dir
	m := NewServiceNewModel(nil, nil, nil, cfg, "")
	m.width, m.height = 100, 40
	return m, dir
}

func TestWizardRepoDirScannedIntoPicker(t *testing.T) {
	m, dir := repoTestModel(t)
	if m.repoDir != dir {
		t.Fatalf("repoDir = %q, want %q", m.repoDir, dir)
	}
	cmd := m.loadRecipeIndexes()
	batch, ok := cmd().(newSvcIndexBatchMsg)
	if !ok {
		t.Fatal("expected newSvcIndexBatchMsg")
	}
	m2, _ := m.Update(batch)
	idx := m2.recipeIndexes[repoServerName]
	if idx == nil || len(idx.Recipes) != 1 || idx.Recipes[0].Name != "myrecipe" {
		t.Fatalf("repo index = %+v", idx)
	}
	// The repo recipes appear in the picker rows under the repo server name.
	found := false
	for _, row := range m2.rows() {
		if row.kind == newSvcRowRecipe && row.server == repoServerName {
			found = true
		}
	}
	if !found {
		t.Error("repo recipes should appear in the picker rows")
	}
}

func TestWizardRepoRecipeFetchReadsFromDisk(t *testing.T) {
	m, _ := repoTestModel(t)
	idx, err := recipe.ScanDir(m.repoDir)
	if err != nil {
		t.Fatalf("ScanDir: %v", err)
	}
	m.recipeIndexes[repoServerName] = idx
	cmd := m.fetchRecipeCmd(repoServerName, idx.Recipes[0])
	msg, ok := cmd().(newSvcRecipeMsg)
	if !ok {
		t.Fatal("expected newSvcRecipeMsg")
	}
	if msg.err != nil {
		t.Fatalf("fetch from repo dir: %v", msg.err)
	}
	if msg.def == nil || msg.def.Name != "myrecipe" {
		t.Errorf("def = %+v", msg.def)
	}
}

// wizardAtReview builds a wizard parked on the review step with a valid def.
func wizardAtReview(t *testing.T, cfg config.Config) ServiceNewModel {
	t.Helper()
	t.Setenv("ARGUS_STACKS_DIR", t.TempDir())
	m := NewServiceNewModel(nil, nil, nil, cfg, "")
	m.width, m.height = 100, 40
	m.appID = "gitea"
	m.prefillOptions("gitea")
	m.target = "git01"
	m.step = newSvcStepOptions
	m.optFocus = nwOptFieldCount - 1
	m = pressKey(m, "enter")
	if m.step != newSvcStepReview {
		t.Fatalf("step = %v (err: %v)", m.step, m.err)
	}
	return m
}

func TestWizardSavePublishesToRepoDir(t *testing.T) {
	repoDir := t.TempDir()
	cfg := config.Config{}
	cfg.Recipes.Dir = repoDir
	m := wizardAtReview(t, cfg)

	m = pressKey(m, "s")
	if m.err != nil {
		t.Fatalf("save: %v", m.err)
	}
	// The stack file exists in both places.
	if _, err := os.Stat(filepath.Join(stack.DefaultDir(), "gitea.toml")); err != nil {
		t.Errorf("stacks dir file missing: %v", err)
	}
	repoFile := filepath.Join(repoDir, "gitea.toml")
	if _, err := os.Stat(repoFile); err != nil {
		t.Errorf("repo dir file missing: %v", err)
	}
	if m.repoPublished != repoFile {
		t.Errorf("repoPublished = %q, want %q", m.repoPublished, repoFile)
	}
	// The repo index was rebuilt and lists the new recipe.
	idx, err := recipe.ScanDir(repoDir)
	if err != nil {
		t.Fatalf("ScanDir: %v", err)
	}
	if len(idx.Recipes) != 1 || idx.Recipes[0].Name != "gitea" {
		t.Errorf("repo index = %+v", idx)
	}
	if !strings.Contains(m.notice, "published") {
		t.Errorf("notice = %q, want it to mention the publish", m.notice)
	}
}

func TestWizardRepoOverwriteAsksFirst(t *testing.T) {
	repoDir := t.TempDir()
	cfg := config.Config{}
	cfg.Recipes.Dir = repoDir
	m := wizardAtReview(t, cfg)

	// First save publishes; second save must ask before overwriting either file.
	m = pressKey(m, "s")
	if m.err != nil {
		t.Fatalf("first save: %v", m.err)
	}
	m = pressKey(m, "s")
	if m.confirmAction != "save" {
		t.Fatalf("confirmAction = %q, want save", m.confirmAction)
	}
	m = pressKey(m, "n") // anything but y cancels
	if m.confirmAction != "" {
		t.Error("confirmation should clear on cancel")
	}
}

func TestWizardRepoSkipsRepublishWhenSourceIsRepo(t *testing.T) {
	m, repoDir := repoTestModel(t)
	// Simulate having loaded the recipe from the repo dir itself.
	m.recipeMode = true
	m.recipeSource = repoServerName
	m.def = stack.Definition{Name: "myrecipe", Target: "minion1", Services: []stack.Service{{ID: "app", Image: "example/app:1", Port: 8080}}}
	m.def = m.def.Normalized()
	t.Setenv("ARGUS_STACKS_DIR", t.TempDir())

	if err := m.saveStack(); err != nil {
		t.Fatalf("saveStack: %v", err)
	}
	if m.repoPublished != "" {
		t.Errorf("repoPublished = %q, want empty (no republish of repo-sourced recipe)", m.repoPublished)
	}
	// The repo dir still holds exactly its original recipe and index.
	idx, err := recipe.ScanDir(repoDir)
	if err != nil {
		t.Fatalf("ScanDir: %v", err)
	}
	if len(idx.Recipes) != 1 {
		t.Errorf("repo dir should be untouched, found %d recipes", len(idx.Recipes))
	}
}

func TestWizardRepoPublishFailureIsNonFatal(t *testing.T) {
	// Point the repo dir at a regular file: publishing must fail, but the
	// local save must still succeed and the failure must be visible.
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{}
	cfg.Recipes.Dir = blocker
	m := wizardAtReview(t, cfg)

	m = pressKey(m, "s")
	if m.err != nil {
		t.Fatalf("local save should succeed despite repo failure: %v", m.err)
	}
	if _, err := os.Stat(filepath.Join(stack.DefaultDir(), "gitea.toml")); err != nil {
		t.Errorf("stacks dir file missing: %v", err)
	}
	if !strings.Contains(m.notice, "failed") {
		t.Errorf("notice = %q, want a repo failure warning", m.notice)
	}
}
