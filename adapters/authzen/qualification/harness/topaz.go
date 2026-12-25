package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// freePorts holds n loopback listeners open at once, so no two ports repeat,
// and returns their ports once they are closed.
func freePorts(n int) ([]int, error) {
	var lc net.ListenConfig
	listeners := make([]net.Listener, 0, n)
	defer func() {
		for _, l := range listeners {
			_ = l.Close()
		}
	}()
	ports := make([]int, 0, n)
	for range n {
		l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		listeners = append(listeners, l)
		addr, ok := l.Addr().(*net.TCPAddr)
		if !ok {
			return nil, errors.New("a loopback listener without a TCP address")
		}
		ports = append(ports, addr.Port)
	}
	return ports, nil
}

// waitFor polls url until any HTTP answer comes back, or the deadline passes.
func waitFor(ctx context.Context, url string, within time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		if resp, err := loopbackHTTP.Do(req); err == nil {
			_ = resp.Body.Close()
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("nothing answered at %s within %s", url, within)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// load writes the objects, then the relations, of dir into the directory
// through its writer, one request each. Every line has to be one JSON object,
// and every write a 200; anything else stops the load.
func load(ctx context.Context, directory, dir string) (int, error) {
	written := 0
	for _, part := range []struct{ file, member, path string }{
		{"objects.jsonl", "object", "/api/v3/directory/object"},
		{"relations.jsonl", "relation", "/api/v3/directory/relation"},
	} {
		lines, err := jsonLines(filepath.Join(dir, part.file))
		if err != nil {
			return written, err
		}
		for i, line := range lines {
			if err := write(ctx, strings.TrimSuffix(directory, "/")+part.path, part.member, line); err != nil {
				return written, fmt.Errorf("%s line %d: %w", part.file, i+1, err)
			}
			written++
		}
	}
	return written, nil
}

func jsonLines(path string) ([]json.RawMessage, error) {
	f, err := os.Open(path) //nolint:gosec // G304: a data file of the qualification
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // read only
	var out []json.RawMessage
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if _, err := members(line); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", path, n, err)
		}
		out = append(out, json.RawMessage(bytes.Clone(line)))
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s holds nothing", path)
	}
	return out, nil
}

// members refuses anything but one JSON object.
func members(raw []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var m map[string]json.RawMessage
	if err := dec.Decode(&m); err != nil || m == nil {
		return nil, errors.New("not one JSON object")
	}
	if dec.More() {
		return nil, errors.New("more than one JSON value")
	}
	return m, nil
}

func write(ctx context.Context, url, member string, value json.RawMessage) error {
	body, err := json.Marshal(map[string]json.RawMessage{member: value})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := loopbackHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck // the status decides
	text, err := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the directory answered %d: %s", resp.StatusCode, bytes.TrimSpace(text))
	}
	return err
}
