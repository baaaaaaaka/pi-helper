package harness

import (
	"fmt"
	"strings"
)

const maxLCSCells = 16_000_000
const diffContext = 3

// UnifiedDiff returns a unified line diff of want and got, or "" when equal.
func UnifiedDiff(want, got, wantName, gotName string) string {
	return UnifiedDiffLines(strings.Split(want, "\n"), strings.Split(got, "\n"), wantName, gotName, nil)
}

// UnifiedDiffLines permits one additional spelling per baseline line. The
// alignment still follows the order and multiplicity of the original lines.
func UnifiedDiffLines(a, b []string, wantName, gotName string, alternate []string) string {
	equal := func(i, j int) bool {
		return a[i] == b[j] || (i < len(alternate) && alternate[i] == b[j])
	}
	pre := 0
	for pre < len(a) && pre < len(b) && equal(pre, pre) {
		pre++
	}
	if pre == len(a) && pre == len(b) {
		return ""
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && equal(len(a)-1-suf, len(b)-1-suf) {
		suf++
	}
	ma, mb := a[pre:len(a)-suf], b[pre:len(b)-suf]
	var all []op
	for i := max(0, pre-diffContext); i < pre; i++ {
		all = append(all, op{' ', b[i], i, i})
	}
	all = append(all, diffOperations(ma, mb, pre, equal)...)
	for k := 0; k < min(diffContext, suf); k++ {
		i, j := len(a)-suf+k, len(b)-suf+k
		all = append(all, op{' ', b[j], i, j})
	}
	return renderDiff(all, wantName, gotName)
}

type op struct {
	kind byte
	text string
	ai   int
	bi   int
}

func diffOperations(a, b []string, pre int, equal func(int, int) bool) []op {
	var ops []op
	if len(a) > maxLCSCells/max(1, len(b)) {
		for i, l := range a {
			ops = append(ops, op{'-', l, pre + i, -1})
		}
		for i, l := range b {
			ops = append(ops, op{'+', l, -1, pre + i})
		}
		return ops
	}
	same := func(i, j int) bool { return equal(pre+i, pre+j) }
	n, m := len(a), len(b)
	lcs := diffMatches(n, m, same)
	for i, j := 0, 0; i < n || j < m; {
		switch {
		case i < n && j < m && same(i, j):
			ops = append(ops, op{' ', b[j], pre + i, pre + j})
			i++
			j++
		case j < m && (i == n || lcs[i*(m+1)+j+1] >= lcs[(i+1)*(m+1)+j]):
			ops = append(ops, op{'+', b[j], -1, pre + j})
			j++
		default:
			ops = append(ops, op{'-', a[i], pre + i, -1})
			i++
		}
	}
	return ops
}

func diffMatches(n, m int, same func(int, int) bool) []int32 {
	width := m + 1
	lcs := make([]int32, (n+1)*width)
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			at := i*width + j
			if same(i, j) {
				lcs[at] = lcs[at+width+1] + 1
			} else {
				lcs[at] = max(lcs[at+width], lcs[at+1])
			}
		}
	}
	return lcs
}

func renderDiff(all []op, wantName, gotName string) string {
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", wantName, gotName)
	for i := 0; i < len(all); {
		if all[i].kind == ' ' {
			i++
			continue
		}
		start, end := diffHunk(all, i)
		writeDiffHunk(&out, all[start:end])
		i = end
	}
	return out.String()
}

func diffHunk(all []op, i int) (int, int) {
	end := i + 1
	for next := i + 1; next < len(all) && next-end < 2*diffContext; next++ {
		if all[next].kind != ' ' {
			end = next + 1
		}
	}
	return max(0, i-diffContext), min(len(all), end+diffContext)
}

func writeDiffHunk(out *strings.Builder, hunk []op) {
	aStart, bStart := -1, -1
	for _, o := range hunk {
		if aStart < 0 && o.ai >= 0 {
			aStart = o.ai
		}
		if bStart < 0 && o.bi >= 0 {
			bStart = o.bi
		}
	}
	fmt.Fprintf(out, "@@ -%d +%d @@\n", aStart+1, bStart+1)
	for _, o := range hunk {
		out.WriteByte(o.kind)
		out.WriteString(o.text)
		out.WriteByte('\n')
	}
}
