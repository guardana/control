package inventory_test

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/guardana/control/internal/formatseeds"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// FuzzReadInventory: what reads is within its bounds, is written back to what
// reads as itself, and holds nothing a redaction withholds.
func FuzzReadInventory(f *testing.F) {
	for _, raw := range formatseeds.Files(f, "mcp-setup-inventory") {
		f.Add(raw)
	}
	f.Add([]byte(document(f)))
	project, home := dirs(f)
	write(f, at(f, project, clients.ProjectMCPJSON), `{"mcpServers":{"a b":{"url":"http://[::1]:80/x"},"c":{"type":"sse","url":"https://h.example"},"d":{}}}`)
	write(f, at(f, home, clients.HomeStateJSON), `{"mcpServers":{"w":{"command":"npx x"}},"projects":{"`+project+`":{"mcpServers":{"l":{"command":"npx"}}},"/x":{}}}`)
	if err := os.Mkdir(at(f, home, clients.DesktopAppJSON), 0o700); err != nil {
		f.Fatal(err)
	}
	f.Add([]byte(readsBack(f, discover(f, home, project))))
	f.Add([]byte(readsBack(f, discover(f, home))))
	f.Fuzz(func(t *testing.T, raw []byte) {
		inv, err := inventory.Read(raw)
		if err != nil {
			if !reflect.DeepEqual(inv, inventory.Inventory{}) {
				t.Fatalf("an inventory beside the refusal %v", err)
			}
			return
		}
		if len(raw) > 1<<20 || len(inv.Projects) > 16 {
			t.Fatalf("read past a bound: %d bytes, %d projects", len(raw), len(inv.Projects))
		}
		for _, file := range inv.Files {
			if len(file.Servers) > 256 || (file.Servers != nil) != (file.State == "read") {
				t.Fatalf("a file that is %s with %d servers", file.State, len(file.Servers))
			}
			withheld(t, file)
		}
		readsBack(t, inv)
	})
}

func withheld(t *testing.T, file inventory.File) {
	t.Helper()
	for _, s := range file.Servers {
		words := strings.Join(append(append([]string{s.Name, s.Command}, s.Variables...), s.Headers...), "")
		if strings.ContainsAny(words, "=:/@?#\n\x1b") || strings.ContainsAny(strings.TrimPrefix(strings.TrimPrefix(s.Endpoint, "http://"), "https://"), "/@?#\n") {
			t.Fatalf("a part that is withheld is read: %+v", s)
		}
	}
}
