package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/evidence"
)

// maxStoredBytes bounds what is read of one of the collector's files.
const maxStoredBytes = 64 << 20

// storedRecord is one log record of the collector's file.
type storedRecord struct {
	body       string
	attributes map[string]string
}

// The members of the file exporter's JSON a verdict reads. Others are the
// collector's own and are left alone.
type (
	storedRequest struct {
		ResourceLogs []struct {
			ScopeLogs []struct {
				LogRecords []struct {
					Body       storedValue `json:"body"`
					Attributes []struct {
						Key   string      `json:"key"`
						Value storedValue `json:"value"`
					} `json:"attributes"`
				} `json:"logRecords"`
			} `json:"scopeLogs"`
		} `json:"resourceLogs"`
	}
	storedValue struct {
		StringValue *string `json:"stringValue"`
	}
)

// readStored reads what a stopped collector's file exporter wrote. The
// exporter makes its file as it starts, so a file that is not there says the
// collector was not set up as the case needs, not that it took nothing.
func readStored(path string) ([]storedRecord, error) {
	f, err := os.Open(path) //nolint:gosec // G304: a file of this run's work directory
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // read only
	var out []storedRecord
	bounded := &io.LimitedReader{R: f, N: maxStoredBytes}
	r := bufio.NewReader(bounded)
	for n := 1; ; n++ {
		line, err := r.ReadBytes('\n')
		if bounded.N == 0 {
			return nil, fmt.Errorf("the collector's file is over %d bytes", int64(maxStoredBytes)-1)
		}
		if errors.Is(err, io.EOF) && len(line) == 0 {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("line %d of the collector's file does not end: %w", n, err)
		}
		records, err := storedRecords(line)
		if err != nil {
			return nil, fmt.Errorf("line %d of the collector's file: %w", n, err)
		}
		out = append(out, records...)
	}
}

func storedRecords(line []byte) ([]storedRecord, error) {
	var req storedRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return nil, err
	}
	var out []storedRecord
	for _, rl := range req.ResourceLogs {
		for _, sl := range rl.ScopeLogs {
			for _, lr := range sl.LogRecords {
				if lr.Body.StringValue == nil {
					return nil, errors.New("a log record whose body is no string")
				}
				rec := storedRecord{body: *lr.Body.StringValue, attributes: map[string]string{}}
				for _, a := range lr.Attributes {
					if _, twice := rec.attributes[a.Key]; twice || a.Value.StringValue == nil {
						return nil, errors.New("an attribute that is no string, or is there twice")
					}
					rec.attributes[a.Key] = *a.Value.StringValue
				}
				out = append(out, rec)
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no log record")
	}
	return out, nil
}

// attributesOf is what the exporter has to send beside line, read from the
// line's own JSON and not through the exporter's reading of it.
func attributesOf(kind string, line []byte) (map[string]string, error) {
	if kind == recordsCheckpoints {
		return map[string]string{brand.OTelNamespace + ".record_type": "checkpoint"}, nil
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(line, &members); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for attribute, member := range map[string]string{
		"event_id": "eventId", "request_id": "requestId", "run_id": "runId", "project_id": "projectId", "tenant_id": "tenantId",
		"kind": "kind", "enforcement_mode": "enforcementMode",
	} {
		var value string
		if err := json.Unmarshal(members[member], &value); err != nil || value == "" {
			return nil, fmt.Errorf("the line has no %s", member)
		}
		out[brand.OTelNamespace+"."+attribute] = value
	}
	return out, nil
}

// matchStored numbers each stored record by the line it equals, body and
// attributes both, in the order they lie in the file. One that equals no line
// is a stranger, described without its text.
func matchStored(kind string, lines [][]byte, stored []storedRecord) (numbers []int, strangers []string, err error) {
	numbers = []int{}
	for _, rec := range stored {
		n := numberOf(lines, []byte(rec.body))
		if n == 0 {
			strangers = append(strangers, describe("a stored body", []byte(rec.body)))
			continue
		}
		want, err := attributesOf(kind, lines[n-1])
		if err != nil {
			return nil, nil, fmt.Errorf("record %d: %w", n, err)
		}
		if !maps.Equal(rec.attributes, want) {
			strangers = append(strangers, fmt.Sprintf("record %d is stored with other attributes than its line's", n))
			continue
		}
		numbers = append(numbers, n)
	}
	return numbers, strangers, nil
}

// matchQuarantined numbers each line of a drained quarantine as matchStored
// does a stored body.
func matchQuarantined(lines [][]byte, path string) (numbers []int, strangers []string, err error) {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a file of this run's work directory
	if err != nil {
		return nil, nil, err
	}
	numbers = []int{}
	for len(raw) > 0 {
		line, rest, ended := bytes.Cut(raw, []byte{'\n'})
		if !ended || len(line) > evidence.MaxLineBytes {
			return nil, nil, errors.New("the drained quarantine holds a line that does not end")
		}
		if n := numberOf(lines, line); n > 0 {
			numbers = append(numbers, n)
		} else {
			strangers = append(strangers, describe("a quarantined line", line))
		}
		raw = rest
	}
	return numbers, strangers, nil
}

func numberOf(lines [][]byte, body []byte) int {
	for i, line := range lines {
		if bytes.Equal(line, body) {
			return i + 1
		}
	}
	return 0
}

func describe(what string, text []byte) string {
	return fmt.Sprintf("%s of %d bytes, sha256 %x, equals no line the spool held", what, len(text), sha256.Sum256(text))
}
