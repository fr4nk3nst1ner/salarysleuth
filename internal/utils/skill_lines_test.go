package utils

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// The tracker finds skills in a resume by the same rules, checked with these lines.
func TestSkillLines(t *testing.T) {
	data, err := os.ReadFile("../../jobtracker/testdata/skill-lines.json")
	var lines [][2]json.RawMessage
	if err != nil || json.Unmarshal(data, &lines) != nil || len(lines) == 0 {
		t.Fatal("no lines", err)
	}
	for _, pair := range lines {
		var line string
		var want []string
		if json.Unmarshal(pair[0], &line) != nil || json.Unmarshal(pair[1], &want) != nil {
			t.Fatal("bad line", string(pair[0]))
		}
		if got := skillsIn(line); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", line, got, want)
		}
	}
}
