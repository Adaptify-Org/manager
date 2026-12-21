package cli

import (
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"manager/internal/direct"
)

// Only explicit Markdown links in this entry, never images, code examples,
// bare strings or links in the destination. Missing tasks stay inert. Use
// the loaded tree for titles, not a link's (possibly misleading) caption.
func taskLinks(n direct.TaskNode) []string {
	if !strings.Contains(n.Text, "../..") || !strings.Contains(n.Text, "/.work/") {
		return nil
	}
	doc := chatMarkdown.Parser().Parse(text.NewReader([]byte(n.Text)))
	var ids []string
	seen := map[string]bool{}
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch link := node.(type) {
		case *ast.Image:
			return ast.WalkSkipChildren, nil
		case *ast.Link:
			if id := n.RelatedID(string(link.Destination)); id != "" && !seen[id] {
				ids = append(ids, id)
				seen[id] = true
			}
		}
		return ast.WalkContinue, nil
	})
	return ids
}

// A shortcut has no task, lease or operations of its own. Its row belongs
// to the source; only the preview looks at the destination.
func (v *treeView) link() string {
	if v.cursor < 0 || v.cursor >= len(v.rows) {
		return ""
	}
	return v.rows[v.cursor].link
}

func (v *treeView) preview() direct.TaskNode {
	if id := v.link(); id != "" {
		return v.tree.Node(id)
	}
	return v.tree.Node(v.selected())
}

// The first activation only reveals the canonical row. Opening it still
// takes the normal live-worker, draft, access and subtree checks.
func (v *treeView) jump() bool {
	id := v.link()
	if id == "" {
		return false
	}
	if v.tree.Node(id).ID == "" {
		v.notice = "Linked task unavailable"
		return true
	}
	v.origin = v.tree.Node(v.selected())
	delete(v.folded, id)
	v.show(v.tree, id)
	v.top = v.cursor
	return true
}

func (v *treeView) returnToOrigin() {
	if v.origin.ID == "" {
		return
	}
	source := v.origin
	v.origin = direct.TaskNode{}
	if source.SameEntry(v.tree.Node(source.ID)) {
		v.show(v.tree, source.ID)
	} else {
		v.notice = "Source task unavailable"
	}
}
