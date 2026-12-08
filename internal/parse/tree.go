package parse

// Node is one syntax node. Kind is the tree-sitter node type ("ERROR" for
// error nodes; a MISSING node keeps the kind of the token it stands for).
// Field is the field name under the parent ("" if none). Rows are 0-based.
type Node struct {
	Kind, Field      string
	Start, End       uint32 // byte offsets into Tree.Src
	StartRow, EndRow uint32
	Parent           int32 // index in Tree.Nodes, -1 for the root
	Named, IsError   bool
	IsMissing, Extra bool // Extra: comments and other tokens allowed anywhere
}

// Tree holds every node in pre-order; Nodes[0] is the root.
type Tree struct {
	Src   []byte
	Nodes []Node
	end   []int32 // end[i]: index just past the subtree of i
}

func newTree(src []byte, nodes []Node) *Tree {
	end := make([]int32, len(nodes))
	for i := range end {
		end[i] = int32(i + 1)
	}
	for i := len(nodes) - 1; i > 0; i-- {
		if p := nodes[i].Parent; p >= 0 && end[i] > end[p] {
			end[p] = end[i]
		}
	}
	return &Tree{Src: src, Nodes: nodes, end: end}
}

// Children returns the indexes of i's direct children (named and anonymous) in order.
func (t *Tree) Children(i int) []int {
	var out []int
	for j := i + 1; j < int(t.end[i]); j = int(t.end[j]) {
		out = append(out, j)
	}
	return out
}

// Text returns the source text of node i.
func (t *Tree) Text(i int) string {
	n := &t.Nodes[i]
	return string(t.Src[n.Start:n.End])
}

// ChildByField returns the first child of i under field, or -1.
func (t *Tree) ChildByField(i int, field string) int {
	for j := i + 1; j < int(t.end[i]); j = int(t.end[j]) {
		if t.Nodes[j].Field == field {
			return j
		}
	}
	return -1
}

// Walk visits the subtree of i in pre-order. Returning false from fn skips
// that node's descendants.
func (t *Tree) Walk(i int, fn func(i int) bool) {
	for j := i; j < int(t.end[i]); {
		if fn(j) {
			j++
		} else {
			j = int(t.end[j])
		}
	}
}

// ErrorRanges returns the merged byte ranges of ERROR and MISSING nodes —
// the parts of the file the parser could not read (shown as "not seen").
func ErrorRanges(t *Tree) [][2]uint32 {
	var out [][2]uint32
	if len(t.Nodes) == 0 {
		return nil
	}
	t.Walk(0, func(i int) bool {
		n := &t.Nodes[i]
		if !n.IsError && !n.IsMissing {
			return true
		}
		if k := len(out) - 1; k >= 0 && n.Start <= out[k][1] {
			out[k][1] = max(out[k][1], n.End)
		} else {
			out = append(out, [2]uint32{n.Start, n.End})
		}
		return false
	})
	return out
}
