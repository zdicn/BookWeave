package analyzer

import "strings"

// Selection is the user's explicit configuration for product generation.
//
// It is program state, not generated content. The LLM must never invent or
// overwrite these values: they come from the job settings (this run) or from
// the persisted selection (previous runs). Keeping them in one typed value is
// what removes the old "generate → discover it was reset → backfill" patch.
type Selection struct {
	SelectedDirection  string
	SelectedRole       string
	CustomRoleIdea     string
	MemoryModule       bool
	EncyclopediaModule bool
}

// SelectionKeys are the brief keys owned by Selection.
var SelectionKeys = []string{
	"selected_direction", "selected_role", "custom_role_idea",
	"memory_module", "encyclopedia_module",
}

// ReadSelection loads the selection from a brief payload. Missing or
// malformed values fall back to zero values (empty / false) — an absent user
// choice is a legitimate state, not an error.
func ReadSelection(brief map[string]any) Selection {
	var s Selection
	if brief == nil {
		return s
	}
	s.SelectedDirection = stringValue(brief["selected_direction"])
	s.SelectedRole = stringValue(brief["selected_role"])
	s.CustomRoleIdea = stringValue(brief["custom_role_idea"])
	s.MemoryModule = boolValue(brief["memory_module"])
	s.EncyclopediaModule = boolValue(brief["encyclopedia_module"])
	return s
}

// Merge applies job settings over a base selection. A setting is present only
// when its key exists; this distinguishes "user chose false/empty" from "user
// did not touch this field" — critical for switches that default to false.
func (s Selection) Merge(settings map[string]any) Selection {
	if settings == nil {
		return s
	}
	if v, ok := settings["selected_direction"]; ok {
		s.SelectedDirection = stringValue(v)
	}
	if v, ok := settings["selected_role"]; ok {
		s.SelectedRole = stringValue(v)
	}
	if v, ok := settings["custom_role_idea"]; ok {
		s.CustomRoleIdea = stringValue(v)
	}
	if v, ok := settings["memory_module"]; ok {
		s.MemoryModule = boolValue(v)
	}
	if v, ok := settings["encyclopedia_module"]; ok {
		s.EncyclopediaModule = boolValue(v)
	}
	return s
}

// Apply writes the selection into a brief payload. This runs once at brief
// assembly time, so downstream stages (prompt / worldbook / landing / package)
// all see the same authoritative values.
func (s Selection) Apply(brief map[string]any) {
	if brief == nil {
		return
	}
	brief["selected_direction"] = s.SelectedDirection
	brief["selected_role"] = s.SelectedRole
	brief["custom_role_idea"] = s.CustomRoleIdea
	brief["memory_module"] = s.MemoryModule
	brief["encyclopedia_module"] = s.EncyclopediaModule
}

// FillDefaults resolves blank choices from the generated brief itself:
// direction falls back to the first (recommended) direction, role falls back
// to a custom-role idea or the lead role. Returns true if anything changed.
// Unlike the old scattered patches, this is the single explicit place where
// "user left it blank" is turned into a concrete default.
func (s *Selection) FillDefaults(brief map[string]any) bool {
	changed := false
	if s.SelectedDirection == "" {
		if dirs, ok := brief["directions"].([]any); ok && len(dirs) > 0 {
			if first, ok := dirs[0].(map[string]any); ok {
				if name := stringValue(first["name"]); name != "" {
					s.SelectedDirection = name
					changed = true
				}
			}
		}
	}
	if s.SelectedRole == "" {
		if s.CustomRoleIdea != "" {
			s.SelectedRole = "玩家自定义"
			changed = true
		} else if name := leadRole(brief); name != "" {
			s.SelectedRole = name
			changed = true
		}
	}
	return changed
}

// leadRole picks a playable lead: prefer protagonist if it is in the playable
// list, otherwise take the first playable role.
func leadRole(brief map[string]any) string {
	lead := nestedStringValue(brief, "protagonist", "name")
	roles, _ := brief["playable_roles"].([]any)
	first := ""
	inRoles := false
	for _, raw := range roles {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		name := stringValue(m["name"])
		if name == "" || name == "玩家自定义" {
			continue
		}
		if first == "" {
			first = name
		}
		if lead != "" && name == lead {
			inRoles = true
		}
	}
	if !inRoles || lead == "玩家自定义" {
		lead = first
	}
	return lead
}

func stringValue(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func boolValue(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "true" || s == "1" || s == "yes" || s == "on"
	case float64:
		return x != 0
	case int:
		return x != 0
	}
	return false
}

func nestedStringValue(m map[string]any, key, sub string) string {
	child, ok := m[key].(map[string]any)
	if !ok {
		return ""
	}
	return stringValue(child[sub])
}
