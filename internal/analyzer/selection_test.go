package analyzer

import (
	"reflect"
	"testing"
)

func TestSelectionMergeExplicitFalse(t *testing.T) {
	// Base has switches on; settings explicitly turn them off. The merge must
	// honor "false" as a real choice rather than treating it as "not provided".
	base := Selection{MemoryModule: true, EncyclopediaModule: true}
	got := base.Merge(map[string]any{"memory_module": false, "encyclopedia_module": false})
	if got.MemoryModule || got.EncyclopediaModule {
		t.Fatalf("explicit false ignored: %+v", got)
	}
}

func TestSelectionMergePreservesAbsent(t *testing.T) {
	base := Selection{SelectedDirection: "推荐方向", SelectedRole: "宝玉", MemoryModule: true}
	got := base.Merge(map[string]any{"selected_role": "黛玉"})
	if got.SelectedDirection != "推荐方向" || got.SelectedRole != "黛玉" || !got.MemoryModule {
		t.Fatalf("absent keys must be preserved: %+v", got)
	}
}

func TestSelectionApplyWritesAllKeys(t *testing.T) {
	brief := map[string]any{}
	Selection{SelectedDirection: "D", SelectedRole: "R", CustomRoleIdea: "I", MemoryModule: true}.Apply(brief)
	want := map[string]any{
		"selected_direction": "D", "selected_role": "R", "custom_role_idea": "I",
		"memory_module": true, "encyclopedia_module": false,
	}
	if !reflect.DeepEqual(brief, want) {
		t.Fatalf("apply: got %v want %v", brief, want)
	}
}

func TestSelectionFillDefaultsDirectionAndRole(t *testing.T) {
	brief := map[string]any{
		"directions":     []any{map[string]any{"name": "推荐项"}, map[string]any{"name": "备选"}},
		"playable_roles": []any{map[string]any{"name": "主角"}, map[string]any{"name": "配角"}},
		"protagonist":    map[string]any{"name": "主角"},
	}
	sel := Selection{}
	if !sel.FillDefaults(brief) {
		t.Fatal("expected defaults to be filled")
	}
	if sel.SelectedDirection != "推荐项" {
		t.Fatalf("direction: got %q", sel.SelectedDirection)
	}
	if sel.SelectedRole != "主角" {
		t.Fatalf("role: got %q", sel.SelectedRole)
	}
	// A second pass is a no-op — defaults must be stable.
	if sel.FillDefaults(brief) {
		t.Fatal("defaults should be idempotent")
	}
}

func TestSelectionFillDefaultsCustomIdea(t *testing.T) {
	brief := map[string]any{"directions": []any{map[string]any{"name": "推荐项"}}}
	sel := Selection{CustomRoleIdea: "我要当游方郎中"}
	if !sel.FillDefaults(brief) {
		t.Fatal("expected default role from custom idea")
	}
	if sel.SelectedRole != "玩家自定义" {
		t.Fatalf("role: got %q", sel.SelectedRole)
	}
}

func TestSelectionRegenerationSurvives(t *testing.T) {
	// Regression: regenerating a brief must not reset the user's choices.
	persisted := Selection{SelectedDirection: "暗线", SelectedRole: "黛玉", MemoryModule: true}
	thisRun := persisted.Merge(nil) // regeneration with no new settings
	thisRun.Apply(map[string]any{})
	if thisRun != persisted {
		t.Fatalf("regeneration lost choices: got %+v want %+v", thisRun, persisted)
	}
}
