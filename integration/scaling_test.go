package integration

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Notifuse/liquidgo/v5/liquid"
)

// scalingFamily builds a template of size n from one shape of input: a large
// but ordinary template, an author's mistake, or a hostile template. The test
// renders it at n and 4n.
type scalingFamily struct {
	name  string
	n     int
	build func(n int) string
}

// A loop that appends to a string with assign is not a family: as in
// Shopify, append copies the string, so the loop is quadratic by nature, and
// assign_score_limit bounds it.
//
// The sizes are chosen so that a render at 4n fits in the memory of a CI
// runner on a quadratic or exponential implementation, so that a listed
// family fails slowly instead of ending the test binary.
var scalingFamilies = []scalingFamily{
	// Output written by loops and tags.
	{"for-output", 5000, func(n int) string { return fmt.Sprintf("{%% for i in (1..%d) %%}x{%% endfor %%}", n) }},
	{"flat-variables", 500, func(n int) string { return rep("{{ long }}", n) }},
	{"tablerow", 1000, func(n int) string { return fmt.Sprintf("{%% tablerow i in (1..%d) %%}{{ i }}{%% endtablerow %%}", n) }},
	{"cycle", 5000, func(n int) string {
		return fmt.Sprintf("{%% for i in (1..%d) %%}{%% cycle 'a', 'b' %%}{%% endfor %%}", n)
	}},
	{"capture-linear", 5000, func(n int) string {
		return fmt.Sprintf("{%% capture s %%}{%% for i in (1..%d) %%}x{%% endfor %%}{%% endcapture %%}{{ s.size }}", n)
	}},
	{"for-nested2", 500, func(n int) string {
		return fmt.Sprintf("{%% for i in (1..%d) %%}{%% for j in (1..10) %%}x{%% endfor %%}{%% endfor %%}", n)
	}},
	// One item per level, so that the work is linear in the depth when
	// each block renders its body once.
	{"nested-tablerow", 3, func(n int) string {
		return rep("{% tablerow i in (1..1) %}", n) + "x" + rep("{% endtablerow %}", n)
	}},
	{"nested-ifchanged", 3, func(n int) string { return rep("{% ifchanged %}", n) + "x" + rep("{% endifchanged %}", n) }},
	// Nesting, under the depth limit of blocks at 4n.
	{"nested-if", 20, func(n int) string { return rep("{% if true %}", n) + "x" + rep("{% endif %}", n) }},
	{"nested-for", 20, func(n int) string { return rep("{% for i in (1..1) %}", n) + "x" + rep("{% endfor %}", n) }},
	// Parsing.
	{"nested-brackets", 2000, func(n int) string { return "{{ " + rep("a[", n) + "0" + rep("]", n) + " }}" }},
	{"nested-paren", 2000, func(n int) string { return "{{ " + rep("(", n) + "1..2" + rep(")", n) + " }}" }},
	{"nested-liquid", 500, func(n int) string { return "{% liquid " + rep("liquid ", n) + "echo 1 %}" }},
	{"raw-body", 2500, func(n int) string { return "{% raw %}" + rep("{{ x }} {% y %}", n) + "{% endraw %}" }},
	{"unclosed-raw", 2500, func(n int) string { return rep("{% raw %}", n) }},
	{"comment-unclosed", 5000, func(n int) string { return rep("{% comment %}", n) }},
	{"unclosed-var", 5000, func(n int) string { return rep("{{ a ", n) }},
	{"unclosed-tag", 5000, func(n int) string { return rep("{% if a ", n) }},
	{"many-tags", 5000, func(n int) string { return rep("{% assign a = 1 %}", n) }},
	{"liquid-tag-lines", 5000, func(n int) string { return "{% liquid\n" + rep("assign a = 1\n", n) + "%}" }},
	{"long-filter-chain", 8000, func(n int) string { return "{{ 'x'" + rep(" | upcase", n) + " }}" }},
	// Filters on a string whose length grows with n.
	{"slice-loop", 2000, func(n int) string {
		return fmt.Sprintf("{%% assign s = '%s' %%}{%% for i in (1..%d) %%}{{ s | slice: 1, 1 }}{%% endfor %%}", rep("a", n), n)
	}},
	{"truncate-loop", 2000, func(n int) string {
		return fmt.Sprintf("{%% assign s = '%s' %%}{%% for i in (1..%d) %%}{{ s | truncate: 4 }}{%% endfor %%}", rep("a", n), n)
	}},
	{"split-sort-uniq", 20000, func(n int) string {
		return fmt.Sprintf("{%% assign parts = '%s' | split: '' %%}{%% assign b = parts | sort | uniq | join: ',' %%}{{ b.size }}", rep("ab", n))
	}},
	{"strip-html", 5000, func(n int) string { return fmt.Sprintf("{{ '%s' | strip_html | size }}", rep("<a", n)) }},
	{"when-many-values", 1000, func(n int) string {
		return "{% case 1 %}{% when 1" + rep(",1", n) + " %}x{% endcase %}"
	}},
	{"quoted-unclosed-brackets", 5000, func(n int) string {
		return "{% cycle a'" + rep("[", n) + "' %}"
	}},
	{"truncatewords", 5000, func(n int) string { return fmt.Sprintf("{{ '%s' | truncatewords: 1000000 | size }}", rep("a ", n)) }},
}

// TestStripHTMLDataScalesLinearly keeps the trusted template fixed while the
// data passed to its filter grows. Parsing a growing literal would measure a
// different path and obscure the cost of the filter.
func TestStripHTMLDataScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test")
	}
	env := newEnv("", emailLimits)
	tmpl, err := liquid.ParseTemplate("{{ data | strip_html | size }}", &liquid.TemplateOptions{Environment: env})
	if err != nil {
		t.Fatal(err)
	}
	render := func(data map[string]interface{}) {
		if _, err := tmpl.Render(context.Background(), data); err != nil {
			t.Fatal(err)
		}
	}
	measure := func(data map[string]interface{}) time.Duration {
		best := time.Duration(0)
		for range 3 {
			start := time.Now()
			render(data)
			if d := time.Since(start); best == 0 || d < best {
				best = d
			}
		}
		return best
	}
	const small, large = 500, 2000
	smallData := map[string]interface{}{"data": rep("<script<!---->", small)}
	largeData := map[string]interface{}{"data": rep("<script<!---->", large)}
	measure(smallData)
	allocSmall := allocated(func() { render(smallData) })
	allocLarge := allocated(func() { render(largeData) })
	if ratio := float64(allocLarge) / float64(max(allocSmall, 1)); ratio > 9 && allocLarge > 16<<20 {
		t.Errorf("strip_html allocated x%.1f for x4 data", ratio)
	}
	for round := 0; round < 3; round++ {
		base, got := measure(smallData), measure(largeData)
		ratio := float64(got) / float64(max(base, time.Microsecond))
		t.Logf("strip_html x4 data: %v to %v (x%.1f time), %s to %s allocation", base, got, ratio, mb(allocSmall), mb(allocLarge))
		if ratio <= 9 || got <= 20*time.Millisecond {
			return
		}
		if round == 2 {
			t.Errorf("strip_html took x%.1f for x4 data (%v, %v)", ratio, base, got)
		}
	}
}

// knownSuperLinear lists the families known to cost more than linear time,
// with the reason. A listed family that becomes linear fails the test until
// its line is removed.
var knownSuperLinear = map[string]string{}

// TestRenderScalesLinearly parses and renders each family at n and 4n. A
// family is super-linear when 4 times the input takes more than 9 times as
// long (16 times for a quadratic cost), or allocates more than 9 times as
// much. The allocation ratio does not depend on the machine or its load; the
// time ratio does, so it is only read above 20 ms, and a family that is not
// listed fails only when it is super-linear in each of three measures.
func TestRenderScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test")
	}
	env := newEnv("", emailLimits)
	render := func(t *testing.T, source string) {
		var r result
		requireNoPanicEscapes(t, func() { r = renderWith(env, source, hostileData()) })
		if err := r.internalError(); err != nil {
			t.Fatalf("panic in the render: %v", err)
		}
	}
	measure := func(t *testing.T, source string) time.Duration {
		best := time.Duration(0)
		for range 3 {
			start := time.Now()
			render(t, source)
			if d := time.Since(start); best == 0 || d < best {
				best = d
			}
		}
		return best
	}
	const longEnough, largeEnough = 20 * time.Millisecond, 16 << 20
	seen := map[string]bool{}
	for _, f := range scalingFamilies {
		seen[f.name] = true
		t.Run(f.name, func(t *testing.T) {
			if _, known := knownSuperLinear[f.name]; known && raceEnabled {
				// A known family only shows that it is still slow,
				// which the run without the race detector checks.
				t.Skip("known super-linear family, measured without -race")
			}
			small, large := f.build(f.n), f.build(4*f.n)
			measure(t, small) // warm up
			allocBase := allocated(func() { render(t, small) })
			allocGot := allocated(func() { render(t, large) })
			allocRatio := float64(allocGot) / float64(max(allocBase, 1))
			allocSuper := allocRatio > 9 && allocGot > largeEnough
			reason, known := knownSuperLinear[f.name]
			var timeSuper, clearlyLinear bool
			var sizes string
			// The time of a render on a loaded machine can jump: a family
			// that is not listed is measured again before it fails.
			for round := 0; round < 3; round++ {
				base, got := measure(t, small), measure(t, large)
				ratio := float64(got) / float64(max(base, time.Microsecond))
				timeSuper = ratio > 9 && got > longEnough
				clearlyLinear = (ratio <= 5 || got <= longEnough) && (allocRatio <= 6 || allocGot <= largeEnough)
				sizes = fmt.Sprintf("%d bytes in %v and %s, %d bytes in %v and %s (x%.1f in time, x%.1f in allocation)",
					len(small), base, mb(allocBase), len(large), got, mb(allocGot), ratio, allocRatio)
				if known || allocSuper || !timeSuper {
					break
				}
			}
			switch {
			case (timeSuper || allocSuper) && known:
				t.Logf("known (%s): %s", reason, sizes)
			case timeSuper || allocSuper:
				t.Errorf("%s for x4 input", sizes)
			case known && clearlyLinear:
				t.Errorf("knownSuperLinear lists %s, which is now linear: %s: remove it", f.name, sizes)
			case known:
				t.Logf("known (%s), inconclusive: %s", reason, sizes)
			default:
				t.Logf("%s", sizes)
			}
		})
	}
	for name := range knownSuperLinear {
		if !seen[name] {
			t.Errorf("knownSuperLinear lists %s, which is not a family", name)
		}
	}
}
