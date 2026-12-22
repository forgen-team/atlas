package changes

// Line is a changed line of a symbol: "-" as it was (Old: its line number
// then), "+" as it is (New: its line number now).
type Line struct {
	Op   string `json:"op"`
	Old  int    `json:"old,omitempty"`
	New  int    `json:"new,omitempty"`
	Text string `json:"text"`
	// Gap: unchanged (or left out) lines come between the line before and this one.
	Gap bool `json:"gap,omitempty"`
}

// maxEdits bounds the alignment (Myers, edits found one by one); a change
// with more edits shows its old lines, then its new ones.
const maxEdits = 2000

// lineDiff is the removed and added lines between a (first line number
// aFrom) and b (bFrom), in order: the common head and tail are cut, the
// middle aligned by the shortest edit script (Myers), so a few changed
// lines in a long class stay a few lines.
func lineDiff(a, b []string, aFrom, bFrom int) []Line {
	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	am, bm := a[head:len(a)-tail], b[head:len(b)-tail]
	ao, bo := aFrom+head, bFrom+head
	var out []Line
	del := func(i int) { out = append(out, Line{Op: "-", Old: ao + i, Text: am[i]}) }
	add := func(j int) { out = append(out, Line{Op: "+", New: bo + j, Text: bm[j]}) }
	ops, ok := myers(am, bm)
	if !ok {
		for i := range am {
			del(i)
		}
		for j := range bm {
			add(j)
		}
		return out
	}
	x, y := 0, 0 // the next line of am and bm not passed yet
	for _, o := range ops {
		skipped := false
		if o.del {
			skipped = o.i > x
			y += o.i - x
			x = o.i + 1
			del(o.i)
		} else {
			skipped = o.i > y
			x += o.i - y
			y = o.i + 1
			add(o.i)
		}
		out[len(out)-1].Gap = skipped && len(out) > 1
	}
	return out
}

type edit struct {
	del bool
	i   int // index in a (del) or b (add)
}

// myers is the shortest edit script from a to b; ok is false past maxEdits.
func myers(a, b []string) ([]edit, bool) {
	n, m := len(a), len(b)
	if n == 0 || m == 0 {
		var out []edit
		for i := range a {
			out = append(out, edit{del: true, i: i})
		}
		for j := range b {
			out = append(out, edit{i: j})
		}
		return out, true
	}
	limit := min(n+m, maxEdits)
	off := limit + 1
	v := make([]int, 2*limit+3)
	// trace[d]: v for k in [-d, d] before round d
	var trace [][]int
	end := -1
	for d := 0; d <= limit && end < 0; d++ {
		trace = append(trace, append([]int(nil), v[off-d:off+d+1]...))
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1]
			} else {
				x = v[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x, y = x+1, y+1
			}
			v[off+k] = x
			if x >= n && y >= m {
				end = d
				break
			}
		}
	}
	if end < 0 {
		return nil, false
	}
	var rev []edit
	x, y := n, m
	for d := end; d > 0; d-- {
		w := trace[d]
		at := func(k int) int { return w[k+d] }
		k := x - y
		var pk int
		if k == -d || (k != d && at(k-1) < at(k+1)) {
			pk = k + 1
		} else {
			pk = k - 1
		}
		px := at(pk)
		py := px - pk
		for x > px && y > py {
			x, y = x-1, y-1
		}
		if x == px {
			rev = append(rev, edit{i: py})
		} else {
			rev = append(rev, edit{del: true, i: px})
		}
		x, y = px, py
	}
	out := make([]edit, len(rev))
	for i, e := range rev {
		out[len(rev)-1-i] = e
	}
	return out, true
}
