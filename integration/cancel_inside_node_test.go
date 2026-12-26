package integration

import (
	gocontext "context"
	"errors"
	"strings"
	"testing"

	"github.com/Notifuse/liquidgo/v5/liquid"
)

// cancelingCounter counts the work a template asks for, and cancels the render
// during the call number cancelAt (0: never).
type cancelingCounter struct {
	cancel   gocontext.CancelFunc
	cancelAt int
	calls    int
}

func (c *cancelingCounter) count() {
	c.calls++
	if c.calls == c.cancelAt {
		c.cancel()
	}
}

// LiquidGet counts a read of c.n, whose value is 1.
func (c *cancelingCounter) LiquidGet(_ *liquid.Context, key string) (interface{}, bool, error) {
	if key != "n" {
		return nil, false, nil
	}
	c.count()
	return 1, true, nil
}

// One node can hold as many filters or comparisons as its author wants, so a
// cancelled render stops between two of them and not at the next node.
func TestCancellationStopsInsideANode(t *testing.T) {
	const units = 50
	repeat := func(s string) string { return strings.Repeat(s, units) }

	for _, tc := range []struct{ name, src string }{
		{"filters of an output", `{{ "x"` + repeat(" | count") + ` }}`},
		{"filters of an assign", `{% assign v = "x"` + repeat(" | count") + ` %}`},
		{"filters of an echo", `{% echo "x"` + repeat(" | count") + ` %}`},
		{"filters of a liquid tag", "{% liquid\n assign v = 'x'" + repeat(" | count") + "\n%}"},
		{"or", `{% if ` + repeat("c.n == 2 or ") + `false %}{% endif %}`},
		{"or without an operator", `{% if ` + repeat("c.n == 2 or ") + `c.none %}{% endif %}`},
		{"and", `{% if ` + repeat("c.n == 1 and ") + `false %}{% endif %}`},
		{"unless", `{% unless ` + repeat("c.n == 2 or ") + `true %}{% endunless %}`},
		{"elsif", `{% if false %}` + repeat("{% elsif c.n == 2 %}") + `{% endif %}`},
		{"values of a when", `{% case 2 %}{% when ` + repeat("c.n, ") + `3 %}{% endcase %}`},
		{"many when", `{% case 2 %}` + repeat("{% when c.n %}") + `{% endcase %}`},
		{"inside a partial", `{% render "p", c: c %}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			render := func(cancelAt int) (int, error) {
				ctx, cancel := gocontext.WithCancel(gocontext.Background())
				defer cancel()
				counter := &cancelingCounter{cancel: cancel, cancelAt: cancelAt}
				config := rcConfig()
				config.Filters = []liquid.FilterDef{liquid.Filter("count",
					func(_ *liquid.Context, input interface{}, _ ...interface{}) (interface{}, error) {
						counter.count()
						return input, nil
					})}
				config.FileSystem = &mapFileSystem{templates: map[string]string{
					"p": `{% if ` + repeat("c.n == 2 or ") + `false %}{% endif %}`,
				}}
				_, err := rcParse(t, mustEnv(config), tc.src).Render(ctx, map[string]interface{}{"c": counter})
				return counter.calls, err
			}

			if calls, err := render(0); err != nil || calls != units {
				t.Fatalf("not cancelled: %d calls, err %v; want %d and no error", calls, err, units)
			}
			calls, err := render(3)
			var canceled *liquid.CanceledError
			if !errors.As(err, &canceled) || !errors.Is(err, gocontext.Canceled) {
				t.Errorf("err = %v, want a CanceledError wrapping context.Canceled", err)
			}
			if calls != 3 {
				t.Errorf("%d calls, want the render to stop after the third", calls)
			}
		})
	}
}
