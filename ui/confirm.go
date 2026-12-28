package ui

// Confirmation dialogs share one uniform rule app-wide:
//
//   - only an explicit "y"/"Y" confirms;
//   - enter, esc, and every other key never confirm (they cancel or are
//     ignored, depending on the screen's existing stray-key policy).
//
// This replaces the old per-screen mix in which most dialogs also accepted
// enter — so the muscle-memory "open" key could fire destructive actions —
// while the prompt label claimed "[y/N]". Every prompt now renders
// confirmLabel so the label always matches the behavior.
const confirmLabel = "[y/N]"

// confirmAnswer reports whether key confirms a pending confirmation dialog.
// Screens should route every mutating action through a dialog whose key
// handling uses this function, so no destructive action fires on enter or a
// stray keypress.
func confirmAnswer(key string) bool {
	return key == "y" || key == "Y"
}
