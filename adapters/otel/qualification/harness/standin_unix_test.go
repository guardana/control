//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// asHarness makes this test binary the harness, and asCollector the collector
// a case starts, whose defects the variable names.
const (
	asHarness   = "QUALIFY_TEST_AS_HARNESS"
	asCollector = "QUALIFY_TEST_AS_COLLECTOR"
	// planted is a variable of the harness's own environment, which a
	// stand-in refuses to be started with.
	planted = "QUALIFY_TEST_PLANTED"
)

func TestMain(m *testing.M) {
	if os.Getenv(asHarness) == "1" {
		os.Exit(notified(os.Args[1:], os.Stdout, os.Stderr))
	}
	if defects, ok := os.LookupEnv(asCollector); ok {
		if err := standIn(os.Args[1:], strings.Split(defects, ",")); err != nil {
			fmt.Fprintln(os.Stderr, "stand-in:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// standInConfig is the configuration a stand-in reads: every member the
// template can render and no other, so a misspelt one stops the stand-in.
type standInConfig struct {
	Receivers struct {
		OTLP struct {
			Protocols struct {
				HTTP struct {
					Endpoint           string `json:"endpoint"`
					MaxRequestBodySize int64  `json:"max_request_body_size"`
					Auth               struct {
						Authenticator string `json:"authenticator"`
					} `json:"auth"`
					TLS struct {
						CertFile string `json:"cert_file"`
						KeyFile  string `json:"key_file"`
					} `json:"tls"`
				} `json:"http"`
			} `json:"protocols"`
		} `json:"otlp"`
	} `json:"receivers"`
	Processors struct {
		MemoryLimiter struct {
			CheckInterval string `json:"check_interval"`
			LimitMiB      int    `json:"limit_mib"`
		} `json:"memory_limiter"`
	} `json:"processors"`
	Exporters struct {
		File struct {
			Path          string `json:"path"`
			Format        string `json:"format"`
			FlushInterval string `json:"flush_interval"`
		} `json:"file"`
	} `json:"exporters"`
	Extensions struct {
		BearerTokenAuth struct {
			Scheme string `json:"scheme"`
			Token  string `json:"token"`
		} `json:"bearertokenauth"`
	} `json:"extensions"`
	Service struct {
		Extensions []string `json:"extensions"`
		Telemetry  struct {
			Metrics struct {
				Level string `json:"level"`
			} `json:"metrics"`
		} `json:"telemetry"`
		Pipelines struct {
			Logs struct {
				Receivers  []string `json:"receivers"`
				Processors []string `json:"processors"`
				Exporters  []string `json:"exporters"`
			} `json:"logs"`
		} `json:"pipelines"`
	} `json:"service"`
}

// standInCollector answers as the collector is expected to: it is the test's own
// reading of the protocol, and a real run is what shows the collector agrees.
type standInCollector struct {
	cfg     standInConfig
	defects []string
	mu      sync.Mutex
	out     *os.File
	taken   int
}

func (s *standInCollector) has(defect string) bool { return slices.Contains(s.defects, defect) }

func standIn(args, defects []string) error {
	if len(args) != 2 || args[0] != "--config" {
		return fmt.Errorf("started with %q", args)
	}
	if os.Getenv(planted) != "" {
		return errors.New("started with the harness's environment")
	}
	s := &standInCollector{defects: defects}
	raw, err := os.ReadFile(args[1])
	if err != nil {
		return err
	}
	if err := decodeOne(raw, &s.cfg); err != nil {
		return err
	}
	if s.has("never-starts") || s.has("fails-"+filepath.Base(filepath.Dir(args[1]))) {
		return errors.New("told not to start")
	}
	if !s.has("no-file") {
		if s.out, err = os.OpenFile(s.cfg.Exporters.File.Path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600); err != nil {
			return err
		}
	}
	return s.serve()
}

func (s *standInCollector) serve() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	// A test binary that is killed, or whose time is up, stops nothing itself.
	go orphaned(ctx, os.Getppid(), func() { os.Exit(1) })
	http1 := s.cfg.Receivers.OTLP.Protocols.HTTP
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "tcp", http1.Endpoint)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- srv.ServeTLS(l, http1.TLS.CertFile, http1.TLS.KeyFile) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	if s.has("stops-badly") {
		return errors.New("told to stop badly")
	}
	if err := srv.Shutdown(context.Background()); err != nil {
		return err
	}
	if s.out == nil {
		return nil
	}
	return s.out.Close()
}

func (s *standInCollector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/v1/logs" {
		http.NotFound(w, r)
		return
	}
	if s.has("dies") {
		os.Exit(0)
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "the body cannot be read", http.StatusBadRequest)
		return
	}
	if status, text := s.refusal(r.Header.Get("Authorization"), int64(len(body))); status != 0 {
		http.Error(w, text, status)
		return
	}
	if err := s.store(body); err != nil {
		http.Error(w, "the request does not parse", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"partialSuccess":{}}`)
}

// refusal is the status and the text a request is turned away with, 0 for one
// that is taken.
func (s *standInCollector) refusal(authorization string, size int64) (int, string) {
	http1 := s.cfg.Receivers.OTLP.Protocols.HTTP
	switch {
	case http1.Auth.Authenticator != "" && authorization != "Bearer "+s.cfg.Extensions.BearerTokenAuth.Token && !s.has("no-auth"):
		return http.StatusUnauthorized, "authentication failed"
	case http1.MaxRequestBodySize > 0 && size > http1.MaxRequestBodySize && !s.has("no-size-bound"):
		return http.StatusBadRequest, "request body too large"
	case len(s.cfg.Service.Pipelines.Logs.Processors) > 0 && !s.has("no-memory-limit"):
		return http.StatusServiceUnavailable, "data refused due to high memory usage"
	}
	return 0, ""
}

// store writes the request as the file exporter does, one line of JSON in an
// encoder's own spelling, with the defects it was told to have.
func (s *standInCollector) store(body []byte) error {
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.taken++
	if s.out == nil || s.has("loses-the-first") && s.taken == 1 {
		return nil
	}
	if s.has("stores-nothing-parsable") {
		_, err := io.WriteString(s.out, "not JSON\n")
		return err
	}
	s.spoil(req)
	var line bytes.Buffer
	enc := json.NewEncoder(&line)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(req); err != nil {
		return err
	}
	text := line.Bytes()
	if s.has("cuts-its-last-line") {
		text = text[:len(text)-1]
	}
	if s.has("stores-twice") {
		text = append(text, text...)
	}
	_, err := s.out.Write(text)
	return err
}

// spoil changes the request's first record as the defects say.
func (s *standInCollector) spoil(req map[string]any) {
	scope := req["resourceLogs"].([]any)[0].(map[string]any)["scopeLogs"].([]any)[0].(map[string]any)
	records := scope["logRecords"].([]any)
	record := records[0].(map[string]any)
	attributes := record["attributes"].([]any)
	body := record["body"].(map[string]any)
	text := []byte(body["stringValue"].(string))
	if s.has("changes-a-byte") {
		text[len(text)/2] ^= 1
	}
	if s.has("adds-a-byte") {
		text = append(text, ' ')
	}
	body["stringValue"] = string(text)
	if s.has("changes-an-attribute") {
		attributes[0].(map[string]any)["value"] = map[string]any{"stringValue": "another"}
	}
	if s.has("drops-an-attribute") {
		record["attributes"] = attributes[1:]
	}
	if s.has("adds-an-attribute") {
		record["attributes"] = append(attributes, map[string]any{"key": "more", "value": map[string]any{"stringValue": "x"}})
	}
	if s.has("drops-a-record") {
		scope["logRecords"] = records[1:]
	}
}
