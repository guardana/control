package mcp

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// cursorPage is one page of a list and the cursor to the next, empty on the
// last.
type cursorPage struct {
	items  []string
	cursor string
}

// TestCursorsCountTowardTheByteBudget: a list's cursors are what its upstream
// had the adapter hold and send back, so their JSON takes its share of the
// budget: 16 MiB of items and cursors is read, and one byte more is refused
// before the cursor that brings it is sent.
func TestCursorsCountTowardTheByteBudget(t *testing.T) {
	for name, tc := range map[string]struct {
		pages   []cursorPage
		asked   int
		refused bool
	}{
		"an item and a cursor at the budget":      {[]cursorPage{{[]string{quoted(budget / 2)}, unquoted(budget / 2)}, {}}, 2, false},
		"the cursor a byte over":                  {[]cursorPage{{[]string{quoted(budget / 2)}, unquoted(budget/2 + 1)}, {}}, 1, true},
		"a cursor alone at the budget":            {[]cursorPage{{nil, unquoted(budget)}, {}}, 2, false},
		"a cursor alone a byte over":              {[]cursorPage{{nil, unquoted(budget + 1)}, {}}, 1, true},
		"cursors of two pages at the budget":      {[]cursorPage{{nil, unquoted(budget / 2)}, {nil, unquoted(budget / 2)}, {}}, 3, false},
		"cursors of two pages a byte over":        {[]cursorPage{{nil, unquoted(budget / 2)}, {nil, unquoted(budget/2 + 1)}, {}}, 2, true},
		"an item after a cursor, together a byte": {[]cursorPage{{nil, unquoted(budget / 2)}, {[]string{quoted(budget/2 + 1)}, ""}}, 2, true},
	} {
		asked := 0
		_, err := readAll(context.Background(), func(context.Context, string) ([]string, string, error) {
			p := tc.pages[asked]
			asked++
			return p.items, p.cursor, nil
		})
		if tc.refused != errors.Is(err, ErrListBound) || !tc.refused && err != nil {
			t.Errorf("%s: %v; want refused %v", name, err, tc.refused)
		}
		if asked != tc.asked {
			t.Errorf("%s: %d pages asked for, want %d", name, asked, tc.asked)
		}
	}
}

// unquoted is a string whose JSON, quotes included, is n bytes.
func unquoted(n int) string { return strings.Repeat("c", n-2) }

// listsTools is the options of an upstream that says it has tools and
// registers none.
var listsTools = &mcp.ServerOptions{Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}}}

// growing is an upstream that answers each page of its list with the next of
// cursors, and the last one with a tool.
func growing(cursors ...string) (*mcp.Server, *atomic.Int64) {
	server := mcp.NewServer(&mcp.Implementation{Name: "upstream", Version: "0"}, listsTools)
	asked := new(atomic.Int64)
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method != methodListTools {
				return next(ctx, method, req)
			}
			if n := asked.Add(1); n <= int64(len(cursors)) {
				return &mcp.ListToolsResult{NextCursor: cursors[n-1]}, nil
			}
			return &mcp.ListToolsResult{Tools: []*mcp.Tool{{Name: "read", InputSchema: map[string]any{"type": "object"}}}}, nil
		}
	})
	return server, asked
}

// TestAnUpstreamThatGrowsItsCursorsIsRefused: an upstream that answers page
// after page with no tool and a cursor of several megabytes is refused at the
// byte budget, long before the bound on pages.
func TestAnUpstreamThatGrowsItsCursorsIsRefused(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := strings.Repeat("c", 6<<20)
	server, asked := growing(c+"1", c+"2", c+"3")
	m := newManifest(nil, emptySecrets(t))
	if err := m.refresh(ctx, "up", overPipe(ctx, t, server)); !errors.Is(err, ErrListBound) {
		t.Errorf("the read = %v, want ErrListBound", err)
	}
	if n := asked.Load(); n != 3 {
		t.Errorf("the upstream was asked for %d pages, want the three that fit and the third's cursor refused", n)
	}
}

// overPipe is a session with server over a pipe, as the plane opens one.
func overPipe(ctx context.Context, t testing.TB, server *mcp.Server) *mcp.ClientSession {
	t.Helper()
	near, far := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, far, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "plane", Version: "0"}, nil)
	client.AddSendingMiddleware(libraryTools)
	cs, err := client.Connect(ctx, near, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// cachedCursors is the cursors cs keeps pages of a tool list under.
func cachedCursors(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	pages := reflect.ValueOf(cs).Elem().FieldByName("toolsCache").FieldByName("cachedValues")
	if pages.Kind() != reflect.Map {
		t.Fatalf("the library's cache of tools is a %v, so its keys were not read", pages.Kind())
	}
	var out []string
	for _, k := range pages.MapKeys() {
		out = append(out, k.String())
	}
	slices.Sort(out)
	return out
}

// TestAReadLeavesNoCursorBehind: once a read has ended, whole or refused at
// its last page, the library keeps none of its cursors.
func TestAReadLeavesNoCursorBehind(t *testing.T) {
	for name, bound := range map[string]bool{"a whole read": false, "a read refused at its third page": true} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cursors := []string{"second", "third"}
			if bound {
				cursors = append(cursors, strings.Repeat("c", budget))
			}
			server, _ := growing(cursors...)
			cs := overPipe(ctx, t, server)
			m := newManifest(nil, emptySecrets(t))
			if err := m.refresh(ctx, "notes", cs); (err != nil) != bound {
				t.Fatalf("the read = %v, want an error %v", err, bound)
			}
			if got := cachedCursors(t, cs); !slices.Equal(got, []string{""}) {
				t.Errorf("the library keeps pages under %q, want the first page's empty cursor alone", got)
			}
		})
	}
}
