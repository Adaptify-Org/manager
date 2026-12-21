package cli

import (
	"strings"
	"testing"
)

func TestOutlinePrefix(t *testing.T) {
	const wide = 80

	tests := []struct {
		name    string
		more    []bool
		branch  bool
		folded  bool
		columns int
		want    string
	}{
		// Full layout.
		{"root branch open", nil, true, false, wide, "▼ "},
		{"root branch folded", nil, true, true, wide, "▶ "},
		{"root leaf", nil, false, false, wide, "• "},
		{"child leaf with sibling", []bool{true}, false, false, wide, "  ├── "},
		{"child leaf last", []bool{false}, false, false, wide, "  └── "},
		{"child branch open", []bool{true}, true, false, wide, "  ▼ "},
		{"child branch folded", []bool{false}, true, true, wide, "  ▶ "},
		{"grandchild leaf with guide", []bool{true, true}, false, false, wide, "  │   ├── "},
		{"grandchild last leaf with guide", []bool{true, false}, false, false, wide, "  │   └── "},
		{"grandchild leaf without guide", []bool{false, true}, false, false, wide, "      ├── "},
		{"grandchild folded branch without guide", []bool{false, false}, true, true, wide, "      ▶ "},
		{"deep mixed guides", []bool{true, false, true, false}, false, false, wide, "  │       │   └── "},
		{"exact fit", []bool{true, true, true}, false, false, 14, "  │   │   ├── "},

		// Truncation.
		{"one cell short keeps all guides", []bool{true, true, true}, false, false, 13, " │   │   ├── "},
		{"drops outer guide", []bool{true, true, true}, false, false, 12, "…│   ├── "},
		{"drops all guides", []bool{true, true, true}, false, false, 5, "…├── "},
		{"compact connector four cells", []bool{true, true, true}, false, false, 4, "…├ "},
		{"compact connector three cells", []bool{true, true, true}, false, false, 3, "…├ "},
		{"two cells", []bool{true, true, false}, false, false, 2, "└ "},
		{"one cell", []bool{true, true, true}, false, false, 1, "├"},
		{"child branch one cell short", []bool{true}, true, false, 3, " ▼ "},
		{"child branch two cells", []bool{true}, true, false, 2, "▼ "},
		{"nested branch three cells", []bool{false, true}, true, false, 3, "…▼ "},
		{"root branch one cell", nil, true, true, 1, "▶"},
		{"root leaf one cell", nil, false, false, 1, "•"},
		{"zero budget", []bool{true}, false, false, 0, ""},
		{"negative budget", nil, true, false, -3, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := outlinePrefix(tt.more, tt.branch, tt.folded, tt.columns)
			if got != tt.want {
				t.Errorf("outlinePrefix(%v, %t, %t, %d) = %q, want %q",
					tt.more, tt.branch, tt.folded, tt.columns, got, tt.want)
			}
		})
	}
}

func TestOutlinePrefixExample(t *testing.T) {
	rows := []struct {
		more   []bool
		branch bool
		label  string
	}{
		{nil, true, "Improve workspace isolation"},
		{[]bool{true}, false, "Understand existing workspace mechanisms"},
		{[]bool{true}, true, "Implement workspace ownership"},
		{[]bool{true, true}, false, "Handle directory renaming"},
		{[]bool{true, false}, false, "Prevent accidental chat inheritance"},
		{[]bool{true}, false, "Handle concurrent writers"},
		{[]bool{false}, false, "Verify isolation"},
	}

	var b strings.Builder
	for _, r := range rows {
		b.WriteString(outlinePrefix(r.more, r.branch, false, 80))
		b.WriteString(r.label)
		b.WriteString("\n")
	}

	want := strings.Join([]string{
		"▼ Improve workspace isolation",
		"  ├── Understand existing workspace mechanisms",
		"  ▼ Implement workspace ownership",
		"  │   ├── Handle directory renaming",
		"  │   └── Prevent accidental chat inheritance",
		"  ├── Handle concurrent writers",
		"  └── Verify isolation",
		"",
	}, "\n")

	if got := b.String(); got != want {
		t.Errorf("rendered outline mismatch\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestOutlinePrefixRespectsBudget(t *testing.T) {
	for depth := 0; depth <= 6; depth++ {
		for mask := 0; mask < 1<<depth; mask++ {
			more := make([]bool, depth)
			for i := range more {
				more[i] = mask&(1<<i) != 0
			}
			for _, branch := range []bool{false, true} {
				for _, folded := range []bool{false, true} {
					for columns := -1; columns <= 32; columns++ {
						got := outlinePrefix(more, branch, folded, columns)
						width := len([]rune(got))
						if columns <= 0 {
							if got != "" {
								t.Errorf("outlinePrefix(%v, %t, %t, %d) = %q, want empty",
									more, branch, folded, columns, got)
							}
							continue
						}
						if width > columns {
							t.Errorf("outlinePrefix(%v, %t, %t, %d) = %q is %d cells wide",
								more, branch, folded, columns, got, width)
						}
						if got == "" {
							t.Errorf("outlinePrefix(%v, %t, %t, %d) is empty with a positive budget",
								more, branch, folded, columns)
						}
					}
				}
			}
		}
	}
}

func TestOutlinePrefixDoesNotMutateInput(t *testing.T) {
	more := []bool{true, false, true}
	_ = outlinePrefix(more, false, false, 6)
	if want := []bool{true, false, true}; more[0] != want[0] || more[1] != want[1] || more[2] != want[2] {
		t.Errorf("input slice was modified: %v", more)
	}
}
