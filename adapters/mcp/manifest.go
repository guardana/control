package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/guardana/control/internal/canon"
	"github.com/guardana/control/internal/classify"
	"github.com/guardana/control/internal/gateway"
	"github.com/guardana/control/internal/secretscan"
)

// fingerprintDomain separates a tool fingerprint from every other digest
// this module computes.
const fingerprintDomain = "mcp-tool-fingerprint/v1\n"

// Override is the operator's classification of one tool definition. The
// fingerprint pins the definition it classifies: a tool whose name matches
// and whose fingerprint does not is unclassified until the operator looks
// again (ADR-0013). Annotations never classify; only this does. The promoted
// Check covers the classification alone; New checks the rest of the override.
type Override struct {
	// Upstream names the server that serves the tool.
	Upstream string
	// Tool is the tool's name as the upstream lists it.
	Tool string
	// Fingerprint is Fingerprint of the definition the operator classified.
	Fingerprint string
	classify.Classification
}

// Entry is one tool as the manifest holds it: the upstream's definition and,
// when an override pins its fingerprint, its classification. The promoted
// Check covers the classification alone, and an unclassified entry holds the
// zero one, which it refuses; New checked the override it was copied from.
type Entry struct {
	Upstream    string
	Tool        *mcp.Tool
	Fingerprint string
	// Classified is false for a definition no override pins; a call to it
	// is refused before the policy sees it.
	Classified bool
	classify.Classification
	// Ambiguous marks a name two upstreams serve: no call can be routed.
	Ambiguous bool
	// why is the reason a listed definition is not classified.
	why string
	// withheld marks a definition that quoted a secret or could not be
	// scanned: it is never classified and never listed; verdict says why.
	withheld bool
	verdict  secretscan.Verdict
}

// Fingerprint identifies a tool definition by all of it as the library types
// it: name, title, description, input schema, output schema, annotations,
// icons and _meta, canonicalized through canon.FingerprintJSON and hashed under
// a domain tag. That form takes any finite number and member names that fold
// together, which a schema holds and a definition authorizes nothing by; a
// definition it still refuses, one with a duplicate key for instance, has no
// fingerprint and so cannot be classified.
func Fingerprint(t *mcp.Tool) (string, error) {
	if t == nil {
		return "", errors.New("mcp: no tool")
	}
	raw, err := json.Marshal(map[string]any{
		"name":         t.Name,
		"title":        t.Title,
		"description":  t.Description,
		"inputSchema":  t.InputSchema,
		"outputSchema": t.OutputSchema,
		"annotations":  t.Annotations,
		"icons":        t.Icons,
		"_meta":        t.Meta,
	})
	if err != nil {
		return "", fmt.Errorf("mcp: fingerprint: %w", err)
	}
	body, err := canon.FingerprintJSON(raw)
	if err != nil {
		return "", fmt.Errorf("mcp: fingerprint: %w", err)
	}
	sum := sha256.Sum256(append([]byte(fingerprintDomain), body...))
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// manifest is the adapter's own view of every upstream's tools, keyed by
// name across upstreams, rebuilt per upstream from its tools/list. An entry
// is never written after it is published: a refresh builds new entries and a
// new index, so a reader holding an entry sees what was classified when it
// looked.
type manifest struct {
	overrides map[string]Override // upstream + "\x00" + tool
	secrets   *secretscan.Set

	mu        sync.RWMutex
	perUp     map[string][]*Entry
	byName    map[string]*Entry
	ambiguous map[string]bool
	// generation counts replacements, so a list shaped from an older
	// manifest is never cached as current.
	generation uint64
	// begun numbers the list reads in the order they begin, and installed is
	// the number of the read behind each upstream's entries.
	begun     uint64
	installed map[string]uint64
	// settling orders the ends of the reads, each of which has the library
	// filter what it found and installs the rest.
	settling sync.Mutex
	// libraries holds, for each upstream, the lock on the definitions its
	// library client keeps, which are what a call's headers are composed from.
	libraries map[string]*sync.Mutex
}

func newManifest(overrides []Override, secrets *secretscan.Set) *manifest {
	m := &manifest{
		overrides: make(map[string]Override, len(overrides)),
		secrets:   secrets,
		perUp:     map[string][]*Entry{},
		byName:    map[string]*Entry{},
		ambiguous: map[string]bool{},
		installed: map[string]uint64{},
		libraries: map[string]*sync.Mutex{},
	}
	for _, o := range overrides {
		m.overrides[o.Upstream+"\x00"+o.Tool] = o
	}
	return m
}

// reading is one read of an upstream's list: its number, the tools it found,
// and why it found none.
type reading struct {
	number uint64
	tools  []*mcp.Tool
	err    error
}

// read asks upstream for its whole list and installs nothing.
func (m *manifest) read(ctx context.Context, upstream string, cs *mcp.ClientSession) reading {
	r := reading{number: m.begin()}
	r.tools, r.err = readAll(ctx, func(ctx context.Context, cursor string) ([]*mcp.Tool, string, error) {
		page, err := m.readPage(ctx, upstream, cs, cursor)
		if err != nil {
			return nil, "", err
		}
		return page.Tools, page.NextCursor, nil
	})
	return r
}

// install ends a read: it replaces upstream's entries with what r found. A
// list that could not be read, or is longer than the bound, drops the
// upstream's entries: a manifest that kept the old ones would classify a
// definition it can no longer see. Of two reads that overlap, what the later
// one to begin found stays, whichever ends last.
func (m *manifest) install(ctx context.Context, upstream string, cs *mcp.ClientSession, r reading) error {
	if r.err != nil {
		return errors.Join(r.err, m.settle(ctx, upstream, r.number, nil, cs))
	}
	entries := make([]*Entry, 0, len(r.tools))
	for _, tool := range r.tools {
		if tool != nil {
			entries = append(entries, m.classify(upstream, tool))
		}
	}
	return m.settle(ctx, upstream, r.number, entries, cs)
}

// settle installs entries as read's, unless a later read is installed. The
// library is handed their definitions first, and one it does not keep, for a
// header binding it finds invalid, is not installed: no call to it could carry
// the headers its definition asks for.
func (m *manifest) settle(ctx context.Context, upstream string, read uint64, entries []*Entry, cs *mcp.ClientSession) error {
	m.settling.Lock()
	defer m.settling.Unlock()
	if m.superseded(upstream, read) {
		return nil
	}
	kept, err := m.sift(ctx, upstream, entries, cs)
	m.replace(upstream, read, kept)
	return err
}

// handedAtOnce and handedBytes bound what a refresh hands the library under its
// lock: the library checks and copies each schema, which takes longer the
// longer it is, and a call to the upstream waits meanwhile. A definition longer
// than handedBytes goes alone, as it does for a call to it.
const (
	handedAtOnce = 256
	handedBytes  = 256 << 10
)

// hands splits entries into what the library is handed at once, in order. A
// definition whose size is not known goes alone.
func hands(entries []*Entry) iter.Seq[[]*Entry] {
	return func(yield func([]*Entry) bool) {
		from, size := 0, 0
		for i, e := range entries {
			n, err := jsonBytes(e.Tool)
			if err != nil {
				n = handedBytes
			}
			if i > from && (i-from == handedAtOnce || size+n > handedBytes) {
				if !yield(entries[from:i]) {
					return
				}
				from, size = i, 0
			}
			size += n
		}
		if from < len(entries) {
			yield(entries[from:])
		}
	}
}

// sift is the entries whose definitions the library keeps, none after an
// error.
func (m *manifest) sift(ctx context.Context, upstream string, entries []*Entry, cs *mcp.ClientSession) ([]*Entry, error) {
	mu := m.library(upstream)
	hand := func(tools []*mcp.Tool) ([]*mcp.Tool, error) {
		mu.Lock()
		defer mu.Unlock()
		return handLibrary(ctx, cs, tools)
	}
	if len(entries) == 0 {
		_, err := hand(nil)
		return nil, err
	}
	out := make([]*Entry, 0, len(entries))
	for chunk := range hands(entries) {
		tools := make([]*mcp.Tool, 0, len(chunk))
		for _, e := range chunk {
			tools = append(tools, e.Tool)
		}
		kept, err := hand(tools)
		if err != nil {
			return nil, err
		}
		for _, e := range chunk {
			if len(kept) > 0 && kept[0] == e.Tool {
				out, kept = append(out, e), kept[1:]
			}
		}
	}
	return out, nil
}

// library is the lock on what upstream's library client holds of its tools.
// Whoever changes that takes it, and nothing waits on an upstream under it.
func (m *manifest) library(upstream string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	mu := m.libraries[upstream]
	if mu == nil {
		mu = &sync.Mutex{}
		m.libraries[upstream] = mu
	}
	return mu
}

// lend leaves the library with the one definition a call over cs was judged
// by, e's, or with none for a call to a tool nothing lists, and keeps it there
// until release is called, once the library has composed the call from it.
// With held set, e must still be classified as it was. An error lends nothing:
// the call is not sent.
func (m *manifest) lend(ctx context.Context, upstream string, cs *mcp.ClientSession, e *Entry, held bool) (release func(), err error) {
	mu := m.library(upstream)
	mu.Lock()
	release = sync.OnceFunc(mu.Unlock)
	defer func() {
		if err != nil {
			release()
			release = nil
		}
	}()
	if held && !m.holds(e) {
		return release, ErrReclassified
	}
	if e == nil {
		_, err = handLibrary(ctx, cs, nil)
		return release, err
	}
	kept, err := handLibrary(ctx, cs, []*mcp.Tool{e.Tool})
	if err == nil && (len(kept) != 1 || kept[0] != e.Tool) {
		err = ErrDefinitionNotKept
	}
	return release, err
}

// handedKey carries, on the context of a tools/list, the page the library is
// handed in place of asking the upstream.
type handedKey struct{}

// handLibrary leaves the library holding tools and nothing else, and returns
// the ones it keeps. Nothing is sent.
func handLibrary(ctx context.Context, cs *mcp.ClientSession, tools []*mcp.Tool) ([]*mcp.Tool, error) {
	ctx = context.WithValue(ctx, handedKey{}, &mcp.ListToolsResult{Tools: tools})
	res, err := cs.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		return nil, err
	}
	return res.Tools, nil
}

// privateKey carries, on the context of a tools/list, the privatePage its
// answer is put in.
type privateKey struct{}

// privatePage is a page of a list that the library does not see: sending is
// called as the request leaves, and page is the upstream's answer.
type privatePage struct {
	sending func()
	page    *mcp.ListToolsResult
}

// errPrivatePage is what the library is told of a page kept from it. It caches
// no page and no cursor of a request that failed.
const errPrivatePage Error = "mcp: the page is not the library's"

// readPage asks upstream for the page at cursor. The library drops the page it
// holds as it begins a request for the first one, so the lock is held until
// the request leaves.
func (m *manifest) readPage(ctx context.Context, upstream string, cs *mcp.ClientSession, cursor string) (*mcp.ListToolsResult, error) {
	mu := m.library(upstream)
	mu.Lock()
	release := sync.OnceFunc(mu.Unlock)
	defer release()
	p := &privatePage{sending: release}
	_, err := cs.ListTools(context.WithValue(ctx, privateKey{}, p), &mcp.ListToolsParams{Cursor: cursor})
	if p.page != nil {
		return p.page, nil
	}
	if err == nil {
		err = errPrivatePage
	}
	return nil, err
}

// begin numbers a read about to be made. Reads are ordered by number and not
// by a lock held across them: the library runs an upstream's notifications
// and its requests in one queue, so a refresh waiting there for another read
// would keep the upstream from an answer that read may depend on.
func (m *manifest) begin() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.begun++
	return m.begun
}

// classify builds the entry for one listed tool from its fingerprint and the
// override that pins it, if any. A definition the scan withholds is neither
// fingerprinted nor classified, whatever pins it.
func (m *manifest) classify(upstream string, tool *mcp.Tool) *Entry {
	e := &Entry{Upstream: upstream, Tool: tool}
	if v := scanned(m.secrets, tool); v.Withhold() {
		e.withheld, e.verdict, e.why = true, v, definitionWithheld(v)
		return e
	}
	fp, err := Fingerprint(tool)
	if err != nil {
		e.why = err.Error()
		return e
	}
	e.Fingerprint = fp
	o, ok := m.overrides[upstream+"\x00"+tool.Name]
	switch {
	case !ok:
		e.why = "no override classifies it"
	case o.Fingerprint != fp:
		e.why = "the definition changed since it was classified"
	default:
		e.Classified = true
		e.Classification = o.Classification
	}
	return e
}

// superseded reports whether a read of upstream that began after read is
// installed.
func (m *manifest) superseded(upstream string, read uint64) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return read < m.installed[upstream]
}

// replace installs upstream's entries as read found them, unless a read that
// began later is installed already, and rebuilds the name index from every
// upstream's, marking a name listed twice ambiguous in the index and never
// on an entry.
func (m *manifest) replace(upstream string, read uint64, entries []*Entry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if read < m.installed[upstream] {
		return
	}
	m.installed[upstream] = read
	m.perUp[upstream] = entries
	byName := map[string]*Entry{}
	ambiguous := map[string]bool{}
	for _, list := range m.perUp {
		for _, e := range list {
			if _, dup := byName[e.Tool.Name]; dup {
				ambiguous[e.Tool.Name] = true
				continue
			}
			byName[e.Tool.Name] = e
		}
	}
	m.byName, m.ambiguous = byName, ambiguous
	m.generation++
}

// holds reports whether the manifest still classifies e's tool as e does: the
// same upstream, definition and classification. A refresh builds new entries,
// so they are compared by value.
func (m *manifest) holds(e *Entry) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cur, ok := m.byName[e.Tool.Name]
	return ok && !m.ambiguous[e.Tool.Name] && cur.Classified &&
		cur.Upstream == e.Upstream && cur.Fingerprint == e.Fingerprint && cur.Classification == e.Classification
}

// route returns the entry for name and, when a call to it cannot be
// classified, gateway.ErrUnclassified wrapped with the reason. The entry is
// nil when no upstream, or more than one, lists the name.
func (m *manifest) route(name string) (*Entry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.byName[name]
	switch {
	case !ok:
		return nil, fmt.Errorf("%w: no upstream lists it", gateway.ErrUnclassified)
	case m.ambiguous[name]:
		return nil, fmt.Errorf("%w: two upstreams list it", gateway.ErrUnclassified)
	case !e.Classified:
		return e, fmt.Errorf("%w: %s", gateway.ErrUnclassified, e.why)
	}
	return e, nil
}

// snapshot returns a copy of every entry, in upstream order then list
// order, each marked with the index's ambiguity, and the generation they
// belong to.
func (m *manifest) snapshot(upstreams []string) ([]Entry, uint64) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Entry
	for _, up := range upstreams {
		for _, e := range m.perUp[up] {
			c := *e
			c.Ambiguous = m.ambiguous[e.Tool.Name]
			out = append(out, c)
		}
	}
	return out, m.generation
}

// currentGeneration is the manifest's generation as it stands.
func (m *manifest) currentGeneration() uint64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.generation
}
